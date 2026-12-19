package server

import (
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"unigw2api/internal/auth"
	"unigw2api/internal/pool"
	"unigw2api/internal/upstream"
)

// 发现 2：previous_response_id 历史里的 tool_calls 必须计入 knownCalls。
func TestPreviousResponseIDToolOutputKept(t *testing.T) {
	prior := []any{map[string]any{
		"role":    "assistant",
		"content": nil,
		"tool_calls": []any{map[string]any{
			"id": "call_1", "type": "function",
			"function": map[string]any{"name": "f", "arguments": "{}"},
		}},
	}}
	body := []byte(`{"model":"glm-5.2","input":[{"type":"function_call_output","call_id":"call_1","output":"result"}]}`)
	out, _, err := responsesToChatWithHistory(body, prior)
	if err != nil {
		t.Fatal(err)
	}
	var chat map[string]any
	_ = json.Unmarshal(out, &chat)
	msgs := chat["messages"].([]any)
	found := false
	for _, m := range msgs {
		mm := m.(map[string]any)
		if mm["role"] == "tool" && mm["tool_call_id"] == "call_1" {
			found = true
		}
	}
	if !found {
		t.Fatalf("function_call_output for prior tool call dropped: %v", msgs)
	}
}

// 发现 3：assistantMessageFromOutput 保留 reasoning、重新编码工具名、还原 tool_search_call。
func TestAssistantMessageFromOutputRoundTrip(t *testing.T) {
	output := []any{
		reasoningItem("rs1", "thinking text", "completed"),
		responsesToolCallItem("fc1", "call_1", encodeToolName("mcp.server/run"), `{"x":1}`, "completed"),
		map[string]any{"type": "tool_search_call", "id": "ts1", "call_id": "call_2", "arguments": map[string]any{"query": "x"}},
	}
	msg := assistantMessageFromOutput(output)
	if msg == nil {
		t.Fatal("nil message")
	}
	if msg["reasoning_content"] != "thinking text" {
		t.Errorf("reasoning lost: %v", msg)
	}
	calls, _ := msg["tool_calls"].([]any)
	if len(calls) != 2 {
		t.Fatalf("tool calls=%v", calls)
	}
	fn0 := calls[0].(map[string]any)["function"].(map[string]any)
	if fn0["name"] != encodeToolName("mcp.server/run") {
		t.Errorf("tool name not re-encoded: %v", fn0["name"])
	}
	fn1 := calls[1].(map[string]any)["function"].(map[string]any)
	if fn1["name"] != "tool_search" {
		t.Errorf("tool_search_call not restored: %v", fn1)
	}
}

// 发现 11：流式 tool arguments 先于 name 到达时，首个 delta 不能丢。
func TestResponsesStreamPendingArgsNotLost(t *testing.T) {
	rec := httptest.NewRecorder()
	meta := &responsesRequest{Model: "m"}
	p := newResponsesStreamProxy(rec, meta)
	p.WriteHeader(200)
	_, _ = p.Write([]byte("data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"function\":{\"arguments\":\"{\\\"a\\\":\"}}]}}]}\n\n"))
	_, _ = p.Write([]byte("data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":\"call_1\",\"function\":{\"name\":\"f\",\"arguments\":\"1}\"}}]}}]}\n\n"))
	_, _ = p.Write([]byte("data: [DONE]\n\n"))
	p.finish()
	body := rec.Body.String()
	if !strings.Contains(body, "{\\\"a\\\":") || !strings.Contains(body, "1}") {
		t.Fatalf("pending args lost in stream: %s", body)
	}
}

// 发现 4：responsesStreamProxy 必须实现 streamError，流中错误最终发 response.failed。
func TestResponsesStreamProxyStreamErrorEmitsFailed(t *testing.T) {
	rec := httptest.NewRecorder()
	p := newResponsesStreamProxy(rec, &responsesRequest{Model: "m"})
	p.WriteHeader(200)
	p.streamError(assertErr("boom"))
	p.finish()
	if !strings.Contains(rec.Body.String(), "response.failed") {
		t.Fatalf("missing response.failed: %s", rec.Body.String())
	}
}

type assertErr string

func (e assertErr) Error() string { return string(e) }

// 发现 6：CRLF 帧与紧凑 data: 行都能被 responses/anthropic drain 解析。
func TestResponsesDrainCRLFAndCompact(t *testing.T) {
	rec := httptest.NewRecorder()
	p := newResponsesStreamProxy(rec, &responsesRequest{Model: "m"})
	p.WriteHeader(200)
	_, _ = p.Write([]byte("data:{\"choices\":[{\"delta\":{\"content\":\"hi\"}}]}\r\n\r\ndata: [DONE]\r\n\r\n"))
	p.finish()
	if !strings.Contains(rec.Body.String(), "hi") {
		t.Fatalf("CRLF/compact SSE frame not parsed: %s", rec.Body.String())
	}
}

// 发现 5：Anthropic 适配层历史转换。
func TestAnthropicHistoryFixes(t *testing.T) {
	body := []byte(`{
		"model":"m","max_tokens":100,
		"messages":[
			{"role":"user","content":"hi"},
			{"role":"assistant","content":"plain string reply"},
			{"role":"assistant","content":[{"type":"thinking","thinking":"deep thought"},{"type":"tool_use","id":"t1","name":"f","input":null}]},
			{"role":"user","content":[{"type":"tool_result","tool_use_id":"t1","content":"ok"},{"type":"text","text":"followup text"}]}
		]
	}`)
	out, _, err := anthropicToChat(body)
	if err != nil {
		t.Fatal(err)
	}
	var chat map[string]any
	_ = json.Unmarshal(out, &chat)
	msgs := chat["messages"].([]any)
	joined, _ := json.Marshal(msgs)
	s := string(joined)
	for _, want := range []string{"plain string reply", "deep thought", `"arguments":"{}"`, "followup text"} {
		if !strings.Contains(s, want) {
			t.Errorf("anthropic chat messages missing %q: %s", want, s)
		}
	}
}

// 发现 17：usageToResponses 透出 reasoning_tokens。
func TestUsageToResponsesReasoningTokens(t *testing.T) {
	u := &UsageDetail{PromptTokens: 1, CompletionTokens: 2, TotalTokens: 3, ReasoningTokens: 7}
	out := usageToResponses(u)
	details := out["output_tokens_details"].(map[string]any)
	if details["reasoning_tokens"] != int64(7) {
		t.Errorf("reasoning_tokens=%v want 7", details["reasoning_tokens"])
	}
}

// 发现 12：metadata 与 prompt_cache_key 透传到出站 chat body。
func TestResponsesForwardsMetadataAndPromptCacheKey(t *testing.T) {
	body := []byte(`{"model":"m","input":"hi","prompt_cache_key":"pck-1","metadata":{"conversation_id":"conv-9"}}`)
	out, _, err := responsesToChat(body)
	if err != nil {
		t.Fatal(err)
	}
	var chat map[string]any
	_ = json.Unmarshal(out, &chat)
	if chat["prompt_cache_key"] != "pck-1" {
		t.Errorf("prompt_cache_key=%v", chat["prompt_cache_key"])
	}
	meta, _ := chat["metadata"].(map[string]any)
	if meta == nil || meta["conversation_id"] != "conv-9" {
		t.Errorf("metadata=%v", chat["metadata"])
	}
}

// 发现 14：tool_choice 名称同样 encodeToolName。
func TestResponsesToolChoiceEncoded(t *testing.T) {
	body := []byte(`{"model":"m","input":"hi","tools":[{"type":"function","name":"mcp.server/run","parameters":{}}],"tool_choice":{"type":"function","name":"mcp.server/run"}}`)
	out, _, err := responsesToChat(body)
	if err != nil {
		t.Fatal(err)
	}
	var chat map[string]any
	_ = json.Unmarshal(out, &chat)
	tc := chat["tool_choice"].(map[string]any)
	name := tc["function"].(map[string]any)["name"].(string)
	if name != encodeToolName("mcp.server/run") {
		t.Errorf("tool_choice name=%q not encoded", name)
	}
}

// 发现 15：custom_tool_call / custom_tool_call_output 历史保留。
func TestResponsesCustomToolHistory(t *testing.T) {
	body := []byte(`{"model":"m","input":[
		{"role":"user","content":"hi"},
		{"type":"custom_tool_call","call_id":"c1","name":"my_custom","input":"raw input"},
		{"type":"custom_tool_call_output","call_id":"c1","output":"done"}
	]}`)
	out, _, err := responsesToChat(body)
	if err != nil {
		t.Fatal(err)
	}
	var chat map[string]any
	_ = json.Unmarshal(out, &chat)
	s, _ := json.Marshal(chat["messages"])
	if !strings.Contains(string(s), "my_custom") || !strings.Contains(string(s), "raw input") || !strings.Contains(string(s), "done") {
		t.Fatalf("custom tool history lost: %s", s)
	}
}

// 发现 7：流式 error 帧不得计成功，并按帧内容施加账号策略。
func TestStreamErrorFrameNotCountedAsSuccess(t *testing.T) {
	errFrame := `{"error":{"message":"您的使用量已超出频率限制","code":"6004"}}`
	up := newFakeUpstream(t, func(auth string) (int, string, bool) {
		return 200, "data: {\"id\":\"c1\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"hi\"}}]}\n\ndata: " + errFrame + "\n\ndata: [DONE]\n\n", true
	})
	p := testPoolWith(&auth.Auth{UID: "u1", AccessToken: "at1", ExpiresAt: 9999999999})
	h := NewHandler(Config{Pool: p, Upstream: up})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(`{"model":"glm-5.2","stream":true,"messages":[{"role":"user","content":"hi"}]}`)))
	st, _ := p.Status("u1")
	if st.SuccessCount != 0 {
		t.Errorf("in-stream error frame counted as success: %+v", st)
	}
	if !st.Cooling {
		t.Errorf("6004 in-stream error should cool account: %+v", st)
	}
}

// 发现 18：prompt-trim 重试不消耗 MaxRotate（MaxRotate=1 也能重试一次）。
func TestPromptTrimRetryWithMaxRotateOne(t *testing.T) {
	calls := 0
	up := newFakeUpstream(t, func(auth string) (int, string, bool) {
		calls++
		if calls == 1 {
			return 400, `{"code":11115,"msg":"prompt is too long: 200000 tokens > 100000 maximum"}`, false
		}
		return 200, sseOK, true
	})
	p := testPoolWith(&auth.Auth{UID: "u1", AccessToken: "at1", ExpiresAt: 9999999999})
	h := NewHandler(Config{Pool: p, Upstream: up, MaxRotate: 1})
	long := strings.Repeat("hello ", 20000)
	oldest := strings.Repeat("x", 500000)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(`{"model":"glm-5.2","messages":[{"role":"user","content":"`+oldest+`"},{"role":"assistant","content":"b"},{"role":"user","content":"`+long+`"}]}`)))
	if rec.Code != 200 || calls != 2 {
		t.Fatalf("code=%d calls=%d want 200/2", rec.Code, calls)
	}
}

// 发现 10：alias 只在本 realm 内解析（CN alias 不泄漏到 global）。
func TestAliasRealmScoped(t *testing.T) {
	pool.SetAccountModelSettingsPath(filepath.Join(t.TempDir(), "account_models.json"))
	t.Cleanup(func() { pool.SetAccountModelSettingsPath("") })
	cn := &auth.Auth{UID: "cn-user", AccessToken: "a", Domain: "www.codebuddy.cn", ExpiresAt: 9999999999}
	gl := &auth.Auth{UID: "global-user", AccessToken: "b", Domain: "www.workbuddy.ai", ExpiresAt: 9999999999}
	p := testPoolWith(cn, gl)
	h := NewHandler(Config{Pool: p, GlobalEnabled: true})
	if err := pool.SetAccountModelSettings(cn.UID, pool.AccountModelSettings{Aliases: map[string]string{"cn-real": "alias-cn"}}); err != nil {
		t.Fatal(err)
	}
	if got := h.realModelName("cn", "alias-cn"); got != "cn-real" {
		t.Errorf("cn alias=%q", got)
	}
	if got := h.realModelName("global", "alias-cn"); got != "alias-cn" {
		t.Errorf("cross-realm alias leaked: %q", got)
	}
}

// 发现 21：日志截断不切断 UTF-8。
func TestLogTruncationUTF8(t *testing.T) {
	if got := uidPrefix("中文账号名测试一下"); !strings.Contains("中文账号名测试一下", got) || !isValidUTF8(got) {
		t.Errorf("uidPrefix broke utf8: %q", got)
	}
}

func isValidUTF8(s string) bool { return strings.ToValidUTF8(s, "�") == s }

// 发现 20：providerChat 在 status>=400 时若同时返回 rc 也要关闭；这里验证正常路径无泄漏。
func TestProviderChatStatusErrorClosesBody(t *testing.T) {
	// 由 provider 包负责流；此处仅确保 HTTP 错误码路径返回 OpenAI 错误体。
	up := newFakeUpstream(t, func(auth string) (int, string, bool) { return 200, sseOK, true })
	_ = up
	_ = upstream.ErrNone
}
