package provider

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type streamedFrame struct {
	Choices []struct {
		Delta struct {
			Content          string `json:"content"`
			ReasoningContent string `json:"reasoning_content"`
			ToolCalls        []struct {
				Index    int    `json:"index"`
				ID       string `json:"id"`
				Type     string `json:"type"`
				Function struct {
					Name      string `json:"name"`
					Arguments string `json:"arguments"`
				} `json:"function"`
			} `json:"tool_calls"`
		} `json:"delta"`
		FinishReason *string `json:"finish_reason"`
	} `json:"choices"`
	Usage map[string]any `json:"usage"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error"`
}

func readStreamFrames(t *testing.T, rc io.ReadCloser) []streamedFrame {
	t.Helper()
	defer rc.Close()
	var frames []streamedFrame
	sc := bufio.NewScanner(rc)
	for sc.Scan() {
		line := sc.Text()
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if payload == "[DONE]" {
			continue
		}
		var f streamedFrame
		if err := json.Unmarshal([]byte(payload), &f); err != nil {
			t.Fatalf("bad frame %q: %v", payload, err)
		}
		frames = append(frames, f)
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	return frames
}

func TestResponsesStreamParallelToolCalls(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		events := []string{
			`{"type":"response.created","response":{"id":"resp_1","status":"in_progress"}}`,
			`{"type":"response.output_item.added","output_index":0,"item":{"id":"fc_1","type":"function_call","call_id":"call_1","name":"get_weather","arguments":""}}`,
			`{"type":"response.function_call_arguments.delta","item_id":"fc_1","output_index":0,"delta":"{\"city\":"}`,
			`{"type":"response.function_call_arguments.delta","item_id":"fc_1","output_index":0,"delta":"\"Paris\"}"}`,
			`{"type":"response.output_item.added","output_index":1,"item":{"id":"fc_2","type":"function_call","call_id":"call_2","name":"get_time","arguments":""}}`,
			`{"type":"response.function_call_arguments.delta","item_id":"fc_2","output_index":1,"delta":"{\"tz\":\"UTC\"}"}`,
			`{"type":"response.completed","response":{"usage":{"input_tokens":10,"output_tokens":5,"total_tokens":15}}}`,
		}
		for _, e := range events {
			_, _ = io.WriteString(w, "data: "+e+"\n\n")
		}
	}))
	defer srv.Close()

	c := New([]Config{{Name: "resp", BaseURL: srv.URL + "/v1", Protocol: "responses"}})
	rc, _, _, err := c.Stream(context.Background(), "resp", "m", []byte(`{"model":"resp:m","stream":true,"messages":[{"role":"user","content":"hi"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	frames := readStreamFrames(t, rc)

	names := map[int]string{}
	ids := map[int]string{}
	args := map[int]string{}
	var finish string
	var usage map[string]any
	for _, f := range frames {
		if f.Error != nil {
			t.Fatalf("unexpected error frame: %+v", f.Error)
		}
		if len(f.Choices) > 0 && f.Choices[0].FinishReason != nil && *f.Choices[0].FinishReason != "" {
			finish = *f.Choices[0].FinishReason
		}
		if len(f.Choices) > 0 {
			for _, tc := range f.Choices[0].Delta.ToolCalls {
				if tc.Function.Name != "" {
					names[tc.Index] = tc.Function.Name
				}
				if tc.ID != "" {
					ids[tc.Index] = tc.ID
				}
				args[tc.Index] += tc.Function.Arguments
			}
		}
		if f.Usage != nil {
			usage = f.Usage
		}
	}
	if names[0] != "get_weather" || names[1] != "get_time" {
		t.Fatalf("tool names by index = %v", names)
	}
	if ids[0] != "call_1" || ids[1] != "call_2" {
		t.Fatalf("tool ids by index = %v", ids)
	}
	if args[0] != `{"city":"Paris"}` || args[1] != `{"tz":"UTC"}` {
		t.Fatalf("tool args by index = %v", args)
	}
	if finish != "tool_calls" {
		t.Fatalf("finish_reason=%q want tool_calls", finish)
	}
	if usage == nil || usage["prompt_tokens"] != float64(10) || usage["completion_tokens"] != float64(5) || usage["total_tokens"] != float64(15) {
		t.Fatalf("usage=%v", usage)
	}
}

func TestResponsesStreamFailedEvent(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"type\":\"response.output_text.delta\",\"delta\":\"hello\"}\n\n")
		_, _ = io.WriteString(w, "data: {\"type\":\"response.failed\",\"response\":{\"error\":{\"message\":\"boom\",\"code\":\"rate_limit\"}}}\n\n")
	}))
	defer srv.Close()
	c := New([]Config{{Name: "resp", BaseURL: srv.URL + "/v1", Protocol: "responses"}})
	rc, _, _, err := c.Stream(context.Background(), "resp", "m", []byte(`{"model":"resp:m","stream":true,"messages":[]}`))
	if err != nil {
		t.Fatal(err)
	}
	frames := readStreamFrames(t, rc)
	foundErr := false
	for _, f := range frames {
		if f.Error != nil && strings.Contains(f.Error.Message, "boom") {
			foundErr = true
		}
	}
	if !foundErr {
		t.Fatalf("missing error frame in %+v", frames)
	}
}

func TestResponsesStreamDoneDoesNotEmitEmptyContent(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"type\":\"response.output_text.delta\",\"delta\":\"hi\"}\n\n")
		_, _ = io.WriteString(w, "data: {\"type\":\"response.output_text.done\",\"text\":\"hi\"}\n\n")
		_, _ = io.WriteString(w, "data: {\"type\":\"response.completed\",\"response\":{}}\n\n")
	}))
	defer srv.Close()
	c := New([]Config{{Name: "resp", BaseURL: srv.URL + "/v1", Protocol: "responses"}})
	rc, _, _, err := c.Stream(context.Background(), "resp", "m", []byte(`{"model":"resp:m","stream":true,"messages":[]}`))
	if err != nil {
		t.Fatal(err)
	}
	frames := readStreamFrames(t, rc)
	for _, f := range frames {
		if len(f.Choices) > 0 && f.Choices[0].Delta.Content == "" && f.Choices[0].FinishReason == nil {
			t.Fatalf("unexpected empty content frame: %+v", f)
		}
	}
}

func TestResponsesNonStreamFinishReasonAndUsage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"resp_1","model":"up","output":[{"type":"reasoning","summary":[{"text":"a"},{"text":"b"}]},{"type":"function_call","call_id":"call_1","name":"f","arguments":"{}"}],"usage":{"input_tokens":10,"output_tokens":5,"total_tokens":15,"input_tokens_details":{"cached_tokens":3},"output_tokens_details":{"reasoning_tokens":2}}}`)
	}))
	defer srv.Close()
	c := New([]Config{{Name: "resp", BaseURL: srv.URL + "/v1", Protocol: "responses"}})
	rc, _, _, err := c.Stream(context.Background(), "resp", "m", []byte(`{"model":"resp:m","messages":[]}`))
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(rc)
	rc.Close()
	var out struct {
		Choices []struct {
			FinishReason string `json:"finish_reason"`
		} `json:"choices"`
		Usage map[string]any `json:"usage"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	if out.Choices[0].FinishReason != "tool_calls" {
		t.Fatalf("finish_reason=%q", out.Choices[0].FinishReason)
	}
	if out.Usage["prompt_tokens"] != float64(10) || out.Usage["completion_tokens"] != float64(5) {
		t.Fatalf("usage=%v", out.Usage)
	}
	details, _ := out.Usage["completion_tokens_details"].(map[string]any)
	if details == nil || details["reasoning_tokens"] != float64(2) {
		t.Fatalf("completion_tokens_details=%v", out.Usage["completion_tokens_details"])
	}
}

func TestChatToResponsesRolesToolsStrictStreamOptionsEfforts(t *testing.T) {
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &got)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"r","output":[]}`)
	}))
	defer srv.Close()
	c := New([]Config{
		{Name: "resp", BaseURL: srv.URL + "/v1", Protocol: "responses"},
		{Name: "resp2", BaseURL: srv.URL + "/v1", Protocol: "responses", Models: []Model{{ID: "m", Efforts: []string{"low", "high"}}}},
	})
	body := `{"model":"x","stream_options":{"include_usage":true},"messages":[{"role":"user","content":"hi"},{"role":"assistant","content":null,"tool_calls":[{"id":"call_1","type":"function","function":{"name":"f","arguments":"{}"}}]},{"role":"tool","tool_call_id":"call_1","content":"result"},{"role":"assistant","content":"done"}],"tools":[{"type":"function","function":{"name":"f","description":"d","parameters":{"type":"object"},"strict":true}}]}`
	rc, _, _, err := c.Stream(context.Background(), "resp", "m", []byte(body))
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.ReadAll(rc)
	rc.Close()

	input, _ := got["input"].([]any)
	if len(input) != 4 {
		t.Fatalf("input items = %d (%v), want 4 (user, function_call, function_call_output, assistant)", len(input), input)
	}
	foundAssistantText := false
	for _, it := range input {
		m, _ := it.(map[string]any)
		if m == nil {
			continue
		}
		if m["type"] == "function_call_output" {
			if _, hasRole := m["role"]; hasRole {
				t.Fatalf("function_call_output must not carry role: %v", m)
			}
			if m["output"] != "result" {
				t.Fatalf("function_call_output.output=%v", m["output"])
			}
		}
		if m["role"] == "assistant" {
			content, _ := m["content"].([]any)
			if len(content) == 0 {
				t.Fatalf("assistant item without content: %v", m)
			}
			if part, _ := content[0].(map[string]any); part["type"] != "output_text" {
				t.Fatalf("assistant content part type=%v want output_text", part["type"])
			}
			foundAssistantText = true
		}
	}
	if !foundAssistantText {
		t.Fatalf("assistant text item missing: %v", input)
	}
	tools, _ := got["tools"].([]any)
	if len(tools) != 1 {
		t.Fatalf("tools=%v", tools)
	}
	tool, _ := tools[0].(map[string]any)
	if tool["strict"] != true {
		t.Fatalf("strict dropped: %v", tool)
	}
	if got["stream_options"] == nil {
		t.Fatalf("stream_options dropped: %v", got)
	}
	if _, hasReasoning := got["reasoning"]; hasReasoning {
		t.Fatalf("undeclared efforts must strip reasoning_effort: %v", got["reasoning"])
	}

	// 声明了 efforts 的模型：reasoning_effort 应映射到 reasoning.effort。
	got = nil
	body2 := `{"model":"x","reasoning_effort":"high","messages":[{"role":"user","content":"hi"}]}`
	rc2, _, _, err := c.Stream(context.Background(), "resp2", "m", []byte(body2))
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.ReadAll(rc2)
	rc2.Close()
	reas, _ := got["reasoning"].(map[string]any)
	if reas == nil || reas["effort"] != "high" {
		t.Fatalf("declared efforts reasoning=%v", got["reasoning"])
	}
}
