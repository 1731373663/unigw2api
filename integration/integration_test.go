package integration_test

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	caauth "unigw2api/codearts/auth"
	capool "unigw2api/codearts/pool"
	caserver "unigw2api/codearts/server"
	caupstream "unigw2api/codearts/upstream"
	"unigw2api/integration"
	"unigw2api/internal/metrics"
	"unigw2api/internal/pool"
	"unigw2api/internal/server"
	"unigw2api/internal/upstream"
)

const toolSSE = "data: " + `{"id":"mock-1","choices":[{"index":0,"delta":{"role":"assistant","reasoning_content":"checking"}}]}` + "\n\n" +
	"data: " + `{"id":"mock-1","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_test","type":"function","function":{"name":"lookup","arguments":"{\"q\":\"hello\"}"}}]},"finish_reason":"tool_calls"}]}` + "\n\n" +
	"data: [DONE]\n\n"

func integrated(t *testing.T, ca *caserver.Handler, m *metrics.Collector) http.Handler {
	t.Helper()
	p := pool.New("")
	t.Cleanup(p.Close)
	adapter := integration.NewCodeArtsAdapter(ca)
	return server.NewHandler(server.Config{
		Pool: p, Upstream: upstream.New(), APIKey: "test-key", Metrics: m,
		CodeArtsChat: adapter.Chat, CodeArtsModelEntries: adapter.ModelEntries,
	})
}

func caHandler(t *testing.T, remote string) *caserver.Handler {
	t.Helper()
	a := caauth.New("mock-account", "tester", "domain", "mock-token", "ak", "sk", time.Now().Add(time.Hour).Format(time.RFC3339), "", "")
	p, err := capool.New([]*caauth.Auth{a}, capool.Config{MaxConcurrent: 1}, "")
	if err != nil {
		t.Fatal(err)
	}
	p.Accounts()[0].Client = caupstream.NewWithChatEndpoint(3*time.Second, remote)
	return caserver.NewHandler(caserver.Config{Pool: p, MaxRotate: 1})
}

func call(t *testing.T, h http.Handler, path, body, key string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+key)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w
}

func TestCodeArtsProtocolsToolsAndUsage(t *testing.T) {
	var requests atomic.Int32
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
			return
		}
		if body["model"] != "GLM-5.2" {
			t.Errorf("namespace leaked to upstream: %v", body["model"])
		}
		if tools, _ := body["tools"].([]any); len(tools) != 1 {
			t.Errorf("tools lost: %#v", body)
		}
		if r.Header.Get("X-Auth-Token") != "mock-token" {
			t.Error("CodeArts credentials missing")
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, toolSSE)
	}))
	defer remote.Close()
	for _, tc := range []struct {
		name, path, body, marker string
	}{
		{"chat", "/v1/chat/completions", `{"model":"codearts:GLM-5.2","messages":[{"role":"user","content":"hello"}],"tools":[{"type":"function","function":{"name":"lookup","parameters":{"type":"object"}}}]}`, `"tool_calls"`},
		{"chat-stream", "/v1/chat/completions", `{"model":"codearts:GLM-5.2","stream":true,"stream_options":{"include_usage":true},"messages":[{"role":"user","content":"hello"}],"tools":[{"type":"function","function":{"name":"lookup","parameters":{"type":"object"}}}]}`, `"tool_calls"`},
		{"responses", "/v1/responses", `{"model":"codearts:GLM-5.2","input":"hello","tools":[{"type":"function","name":"lookup","parameters":{"type":"object"}}]}`, `"function_call"`},
		{"responses-stream", "/v1/responses", `{"model":"codearts:GLM-5.2","stream":true,"input":"hello","tools":[{"type":"function","name":"lookup","parameters":{"type":"object"}}]}`, `response.completed`},
		{"anthropic", "/v1/messages", `{"model":"codearts:GLM-5.2","max_tokens":64,"messages":[{"role":"user","content":"hello"}],"tools":[{"name":"lookup","input_schema":{"type":"object"}}]}`, `"tool_use"`},
		{"anthropic-stream", "/v1/messages", `{"model":"codearts:GLM-5.2","stream":true,"max_tokens":64,"messages":[{"role":"user","content":"hello"}],"tools":[{"name":"lookup","input_schema":{"type":"object"}}]}`, `message_stop`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := metrics.New("")
			h := integrated(t, caHandler(t, remote.URL), m)
			w := call(t, h, tc.path, tc.body, "test-key")
			if w.Code != 200 || !strings.Contains(w.Body.String(), tc.marker) {
				t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
			}
			if !strings.Contains(w.Body.String(), "codearts:GLM-5.2") {
				t.Errorf("public model namespace lost: %s", w.Body.String())
			}
			stats := m.Snapshot()
			if stats.Total.Success != 1 || stats.Total.Failed != 0 || stats.Total.UsageReported != 1 || stats.Total.CompletionTokens <= 0 {
				t.Errorf("wrong metrics: %+v", stats.Total)
			}
		})
	}
	if requests.Load() != 6 {
		t.Errorf("unexpected upstream requests: %d", requests.Load())
	}
}

func TestCodeArtsErrorsStayInNamespace(t *testing.T) {
	p, _ := capool.New(nil, capool.Config{}, "")
	m := metrics.New("")
	h := integrated(t, caserver.NewHandler(caserver.Config{Pool: p}), m)
	w := call(t, h, "/v1/chat/completions", `{"model":"codearts:gpt-test","messages":[{"role":"user","content":"hi"}]}`, "wrong-key")
	if w.Code != 401 {
		t.Fatalf("wrong key status=%d", w.Code)
	}
	w = call(t, h, "/v1/chat/completions", `{"model":"codearts:gpt-test","messages":[{"role":"user","content":"hi"}]}`, "test-key")
	if w.Code != 503 || !strings.Contains(w.Body.String(), "codearts_no_account") {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	stats := m.Snapshot()
	if stats.Total.Requests != 1 || stats.Total.Failed != 1 {
		t.Errorf("failed request not recorded: %+v", stats.Total)
	}
	models := integration.NewCodeArtsAdapter(caserver.NewHandler(caserver.Config{Pool: p})).ModelEntries(context.Background())
	for _, model := range models {
		if !strings.HasPrefix(model["id"].(string), "codearts:") {
			t.Fatal("model without namespace")
		}
	}
}

func TestCodeArtsStreamFlushesBeforeUpstreamFinishes(t *testing.T) {
	release := make(chan struct{})
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: "+`{"choices":[{"index":0,"delta":{"content":"hello"}}]}`+"\n\n")
		w.(http.Flusher).Flush()
		select {
		case <-release:
		case <-r.Context().Done():
			return
		}
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	defer remote.Close()
	api := httptest.NewServer(integrated(t, caHandler(t, remote.URL), nil))
	defer api.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, api.URL+"/v1/chat/completions", strings.NewReader(`{"model":"codearts:GLM-5.2","stream":true,"messages":[{"role":"user","content":"hello"}]}`))
	req.Header.Set("Authorization", "Bearer test-key")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		close(release)
		t.Fatal(err)
	}
	defer resp.Body.Close()
	line, err := bufio.NewReader(resp.Body).ReadString('\n')
	close(release)
	if err != nil || !strings.Contains(line, `"content":"hello"`) {
		t.Fatalf("first event was buffered: %q %v", line, err)
	}
}
