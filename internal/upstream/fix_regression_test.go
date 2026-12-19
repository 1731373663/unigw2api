package upstream

import (
	"errors"
	"strings"
	"testing"
)

// 发现 1：Unicode 字符小写折叠改变字节长度时不得 panic 或切坏正文。
func TestBrandUnicodeFoldNoPanic(t *testing.T) {
	for _, in := range []string{
		"ȺȺȺȺȺȺȺȺȺȺ workbuddy hello",
		"İİİİİİİİİİ workbuddy hello",
		"prefix İ workbuddy suffix",
	} {
		out := sanitizeText(in)
		if !strings.Contains(out, BrandAlias()) {
			t.Errorf("brand not replaced for %q -> %q", in, out)
		}
		if strings.Contains(strings.ToLower(out), "workbuddy") {
			t.Errorf("brand survived: %q", out)
		}
	}
}

// 发现 9：归属语按词边界判定；左侧 '-' 也属于标识符形态。
func TestBrandAttributionWordBoundaryAndLeftHyphen(t *testing.T) {
	plain := "the video shows a cursor inside a box"
	if out := sanitizeText(plain); out != plain {
		t.Errorf("plain text altered by substring attribution: %q -> %q", plain, out)
	}
	id := "official x-workbuddy model gpt-5.3-claude"
	out := sanitizeText(id)
	if !strings.Contains(out, "x-workbuddy") || !strings.Contains(out, "gpt-5.3-claude") {
		t.Errorf("hyphen-joined identifier altered: %q -> %q", id, out)
	}
}

// 发现 8：旧 reasoning 字段同样要净化。
func TestSanitizeLegacyReasoningField(t *testing.T) {
	msg := map[string]any{"role": "assistant", "content": nil, "reasoning": "leak x-anthropic-billing-header: cc_entrypoint=cli"}
	msgs := []any{msg}
	if !sanitizeMessages(msgs) {
		t.Fatal("legacy reasoning fingerprint not detected")
	}
	r, _ := msg["reasoning"].(string)
	if strings.Contains(strings.ToLower(r), "x-anthropic-billing-header") {
		t.Errorf("legacy reasoning still carries fingerprint: %q", r)
	}
}

// 发现 16：首帧无 name、后续帧才出现 name 时不得把真实 name 删掉。
func TestStripToolCallNamesLateName(t *testing.T) {
	seen := map[int]bool{}
	f0 := map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"tool_calls": []any{
		map[string]any{"index": float64(0), "function": map[string]any{"arguments": "a"}},
	}}}}}
	stripToolCallNames(f0, seen)
	if seen[0] {
		t.Fatal("empty-name frame must not mark index seen")
	}
	f1 := map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"tool_calls": []any{
		map[string]any{"index": float64(0), "function": map[string]any{"name": "Bash", "arguments": "b"}},
	}}}}}
	stripToolCallNames(f1, seen)
	fn := f1["choices"].([]any)[0].(map[string]any)["delta"].(map[string]any)["tool_calls"].([]any)[0].(map[string]any)["function"].(map[string]any)
	if fn["name"] != "Bash" {
		t.Fatalf("late name lost: %#v", fn)
	}
	if !seen[0] {
		t.Fatal("seen not marked after non-empty name")
	}
}

// 发现 6/7：紧凑 data: 行与流内 error 帧。
func TestAggregateCompactDataAndErrorFrame(t *testing.T) {
	raw := "data:{\"id\":\"c1\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"hi\"}}]}\n\ndata: [DONE]\n\n"
	resp, err := Aggregate(strings.NewReader(raw))
	if err != nil {
		t.Fatalf("compact data line not parsed: %v", err)
	}
	msg := resp["choices"].([]any)[0].(map[string]any)["message"].(map[string]any)
	if msg["content"] != "hi" {
		t.Fatalf("content=%v", msg["content"])
	}
	_, err = Aggregate(strings.NewReader(`data: {"error":{"message":"rate limited","code":"6004"}}` + "\n\n"))
	var se *StreamError
	if !errors.As(err, &se) {
		t.Fatalf("error frame aggregate err=%v want *StreamError", err)
	}
}

// 发现 22：空会话不得固定复用同一 cache key。
func TestEmptyConversationCacheKeyNotReused(t *testing.T) {
	body := []byte(`{"model":"glm-5.2","messages":[]}`)
	k1 := string(InjectPromptCacheKey(body, "uid-123456", ""))
	k2 := string(InjectPromptCacheKey(body, "uid-123456", ""))
	if k1 == k2 {
		t.Fatalf("empty-conversation cache key reused: %s", k1)
	}
	conv := []byte(`{"model":"glm-5.2","messages":[],"conversation_id":"conv-1"}`)
	if string(InjectPromptCacheKey(conv, "uid-123456", "")) != string(InjectPromptCacheKey(conv, "uid-123456", "")) {
		t.Fatal("same conversation must map to stable cache key")
	}
}

// 发现 13：global 业务 403 不再触发 /console fallback。
func TestChatFallbackStatus403(t *testing.T) {
	if chatFallbackStatus(403, `<html>blocked</html>`) != true {
		t.Error("WAF 403 should fallback")
	}
	if chatFallbackStatus(403, `{"code":6004,"msg":"limit"}`) != true {
		t.Error("6004 403 should fallback")
	}
	if chatFallbackStatus(403, `{"error":{"data":{"code":11140,"msg":"request illegal"}}}`) {
		t.Error("business 403 must not fallback")
	}
}
