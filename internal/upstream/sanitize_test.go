package upstream

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"unigw2api/internal/auth"
)

// 测试向量在 zz_vectors_test.go：ccIdentity / ccBranch / ccHeader /
// codexInstructions 是上游按连续片段匹配的原文，wantIdentity / wantBranch /
// wantCodex / wantFeedback 是整句同义改写的目标串。

// ── 整句同义改写 ────────────────────────────────────────────────

// 身份句：整句重写为中性措辞，原文不再出现。
func TestIdentityRewritten(t *testing.T) {
	out := sanitizeText(ccIdentity)
	if strings.Contains(out, ccIdentity) {
		t.Errorf("original identity still present: %q", out)
	}
	if !strings.Contains(out, "terminal coding assistant") {
		t.Errorf("identity not rewritten: %q", out)
	}
}

// 桌面版身份句以逗号接后继内容：匹配串不带结尾标点，两种形态一并覆盖，
// 后继内容（Agent SDK 段）原样保留、其中的产品名被换掉。
func TestIdentityDesktopVariantRewritten(t *testing.T) {
	in := ccIdentity + ", running within the Claude Agent SDK."
	out := sanitizeText(in)
	if strings.Contains(out, ccIdentity) {
		t.Errorf("desktop identity not rewritten: %q", out)
	}
	if !strings.Contains(out, "maintained independently, running within the") {
		t.Errorf("desktop identity suffix not preserved: %q", out)
	}
	if strings.Contains(out, "Claude") {
		t.Errorf("desktop identity brand survived: %q", out)
	}
}

// 分支句：整句同义改写，原文短语消失。
func TestBranchRewritten(t *testing.T) {
	out := sanitizeText(ccBranch)
	if !strings.Contains(out, wantBranch) {
		t.Errorf("branch not rewritten: %q", out)
	}
	if strings.Contains(out, ccBranch) {
		t.Errorf("original branch still present: %q", out)
	}
}

// 反馈句：整句同义改写，链接一并换掉——只改动词、保留原链接仍会命中连续片段。
func TestFeedbackSentenceRewritten(t *testing.T) {
	in := "To give feedback, users should report the issue at https://github.com/anthropics/claude-code/issues"
	out := sanitizeText(in)
	if strings.Contains(out, "To give feedback") {
		t.Errorf("feedback sentence not rewritten: %q", out)
	}
	if strings.Contains(out, "github.com/anthropics/") {
		t.Errorf("original repo link survived: %q", out)
	}
	if !strings.Contains(out, wantFeedback) {
		t.Errorf("feedback sentence not rewritten as expected: %q", out)
	}
}

// Codex instructions 首句：整句同义改写；后两句语义保留。
func TestCodexInstructionsRewritten(t *testing.T) {
	out := sanitizeText(codexInstructions)
	if strings.Contains(out, codexInstructions) {
		t.Errorf("codex fingerprint still present: %q", out)
	}
	if !strings.Contains(out, wantCodex) {
		t.Errorf("codex first sentence not rewritten: %q", out)
	}
	if !strings.Contains(out, "You are expected to be precise, safe, and helpful.") {
		t.Errorf("codex remaining sentences altered: %q", out)
	}
}

// 预检必须能认出 Codex 特征。
func TestCodexFingerprintDetected(t *testing.T) {
	if !hasFingerprint(codexInstructions) {
		t.Error("codex fingerprint not detected by precheck")
	}
}

// 上游反探测：请求体里出现裸数字错误码即整单拦截（与上下文无关）。
func TestUpstreamErrorCodeRewritten(t *testing.T) {
	in := "upstream returned code=11128 for this request"
	out := sanitizeText(in)
	if strings.Contains(out, "11128") {
		t.Errorf("error code not rewritten: %q", out)
	}
	if !strings.Contains(out, "11-128") {
		t.Errorf("error code not rewritten as expected: %q", out)
	}
}

// ── 产品名归一层（brand.go）────────────────────────────────────

// 无条件名：整词命中即换，含大小写变体。
func TestBrandNameReplaced(t *testing.T) {
	cases := []struct {
		in  string
		bad string
	}{
		{"I am WorkBuddy, your coding companion", "WorkBuddy"},
		{"running inside CodeBuddy desktop", "CodeBuddy"},
		{"the Codex CLI ships a config file", "Codex CLI"},
		{"see gemini cli docs for the flag", "gemini cli"},
	}
	for _, c := range cases {
		out := sanitizeText(c.in)
		if strings.Contains(strings.ToLower(out), strings.ToLower(c.bad)) {
			t.Errorf("brand %q survived: %q -> %q", c.bad, c.in, out)
		}
		if !strings.Contains(out, BrandAlias()) {
			t.Errorf("alias missing: %q -> %q", c.in, out)
		}
	}
}

// 整词边界：产品名嵌在普通英文词里时不动——被切坏的畸形英文本身就是
// 更强的「非官方客户端」特征，比不改更糟。
func TestBrandNameWordBoundary(t *testing.T) {
	for _, in := range []string{
		"the request was authorized and accepted",
		"amplifier gain is 20dB",
		"zed is the last letter of the alphabet",
		"cursor position moved to line 3",
	} {
		if out := sanitizeText(in); out != in {
			t.Errorf("plain English altered: %q -> %q", in, out)
		}
	}
}

// 标识符 / 域名 / 版本号：产品名后紧跟 - . / : @ 时属于名字的一部分，不动。
func TestBrandNameIdentifierNotTouched(t *testing.T) {
	for _, in := range []string{
		"visit https://www.codebuddy.cn/docs for details",
		"see WorkBuddy-Setup.exe in the release",
		"run WorkBuddy/5.5.4 to reproduce",
	} {
		if out := sanitizeText(in); out != in {
			t.Errorf("identifier altered: %q -> %q", in, out)
		}
	}
}

// 歧义名（Anthropic / Claude）：只在同段出现归属语时替换。
func TestBrandContextualNeedsAttribution(t *testing.T) {
	withAttr := "You are a helpful assistant made by Anthropic"
	out := sanitizeText(withAttr)
	if strings.Contains(out, "Anthropic") {
		t.Errorf("attribution-brand not replaced: %q -> %q", withAttr, out)
	}
	plain := "the paper discusses Anthropic model scaling"
	if out := sanitizeText(plain); out != plain {
		t.Errorf("non-attribution text altered: %q -> %q", plain, out)
	}
}

// 产品名可运行时覆盖：配置层保存后即时生效，空串回落默认。
func TestBrandAliasOverridable(t *testing.T) {
	defer SetBrandAlias("")
	SetBrandAlias("AcmeHelper")
	if got := BrandAlias(); got != "AcmeHelper" {
		t.Fatalf("alias=%q want AcmeHelper", got)
	}
	out := sanitizeText("I am WorkBuddy")
	if !strings.Contains(out, "AcmeHelper") {
		t.Errorf("override not applied: %q", out)
	}
	SetBrandAlias("   ")
	if got := BrandAlias(); got != DefaultBrandAlias {
		t.Errorf("blank alias should fall back to default, got %q", got)
	}
}

// 已破坏的变体不做整句重写（保持精确匹配边界），但自称的产品名仍要换。
func TestVariantProductNameReplaced(t *testing.T) {
	in := "...official CLI for Claude!"
	out := sanitizeText(in)
	if strings.Contains(out, "Claude") {
		t.Errorf("product name not replaced: %q -> %q", in, out)
	}
	if !strings.Contains(out, "official CLI for "+BrandAlias()) {
		t.Errorf("variant should only be renamed, not rewritten: %q -> %q", in, out)
	}
}

// 普通用户正文不应被改动。
func TestUserFreeTextNotTouched(t *testing.T) {
	in := "please use main branch for this repo"
	if out := sanitizeText(in); out != in {
		t.Errorf("free text should be untouched: %q -> %q", in, out)
	}
}

func TestNoFeatureReturnsSameString(t *testing.T) {
	in := "ordinary user message"
	if out := sanitizeText(in); out != in {
		t.Errorf("no-feature text should pass through unchanged: %q -> %q", in, out)
	}
}

// ── 剥离层 ─────────────────────────────────────────────────────

// 计费头：键名即触发，整段删除（与值无关）。
func TestBillingHeaderStrippedValueIrrelevant(t *testing.T) {
	out := sanitizeText(ccHeader)
	if strings.Contains(strings.ToLower(out), "billing") {
		t.Errorf("header not stripped: %q", out)
	}
}

// 裸键名（无冒号）：缩写为 hdr 形态，破坏逐字匹配、语义可读。
func TestBareHeaderAbbreviated(t *testing.T) {
	for _, in := range []string{
		"引用 `" + bareHdr + "` 这段",
		"lower: " + bareHdr,
		"mixed: " + strings.ToUpper(bareHdr[:1]) + bareHdr[1:],
	} {
		out := sanitizeText(in)
		if strings.Contains(strings.ToLower(out), bareHdr) {
			t.Fatalf("裸键名未被兜底: in=%q out=%q", in, out)
		}
		if !strings.Contains(strings.ToLower(out), "x-anthropic-billing-hdr") {
			t.Fatalf("裸键名未缩写为 hdr 形态: in=%q out=%q", in, out)
		}
	}
	// 键值形态仍走整段删除（不留 hdr 残骸）。
	out := sanitizeText("prefix " + ccHeader)
	if strings.Contains(strings.ToLower(out), "x-anthropic-billing") {
		t.Fatalf("键值形态应整段删除: out=%q", out)
	}
}

// 尾随裸键值（cc_xxx=...;）循环清理。
func TestTrailingKVStripped(t *testing.T) {
	out := sanitizeText(kvSample)
	if strings.Contains(out, "cc_version") || strings.Contains(out, "cc_entrypoint") {
		t.Errorf("trailing kv not stripped: %q", out)
	}
}

// ── 多模态 / 消息级 / 出站边界 ─────────────────────────────────

// 多模态：只动 text part，image part 原样。
func TestMultimodalTextPartOnly(t *testing.T) {
	imgPart := map[string]any{"type": "image", "source": map[string]any{"type": "base64", "data": "..."}}
	content := []any{
		map[string]any{"type": "text", "text": ccIdentity},
		imgPart,
	}
	out, changed := sanitizeContent(content)
	if !changed {
		t.Fatal("expected change")
	}
	parts := out.([]any)
	txt, _ := parts[0].(map[string]any)["text"].(string)
	if !strings.Contains(txt, "terminal coding assistant") {
		t.Errorf("text part not sanitized: %q", txt)
	}
	img, _ := parts[1].(map[string]any)
	if img["type"] != "image" || img["source"].(map[string]any)["data"] != "..." {
		t.Error("image part modified")
	}
}

// 工具调用 arguments 是字符串化 JSON，按文本净化（content 为 null 的盲区）。
func TestToolCallArgumentsSanitized(t *testing.T) {
	msgs := []any{
		map[string]any{"role": "user", "content": "run"},
		map[string]any{"role": "assistant", "content": nil, "tool_calls": []any{
			map[string]any{"id": "c1", "type": "function", "function": map[string]any{
				"name":      "Bash",
				"arguments": `{"command":"echo 11128 && WorkBuddy --version"}`,
			}},
		}},
	}
	if !sanitizeMessages(msgs) {
		t.Fatal("sanitizeMessages 未报告任何改动，tool_calls 被跳过")
	}
	fn := msgs[1].(map[string]any)["tool_calls"].([]any)[0].(map[string]any)["function"].(map[string]any)
	got := fn["arguments"].(string)
	if strings.Contains(got, "11128") {
		t.Errorf("tool_call arguments 错误码未净化: %q", got)
	}
	if strings.Contains(got, "WorkBuddy") {
		t.Errorf("tool_call arguments 产品名未归一: %q", got)
	}
}

// reasoning_content（思维链回填字段）与 content 同等净化。
func TestReasoningContentSanitized(t *testing.T) {
	msgs := []any{
		map[string]any{
			"role":              "assistant",
			"content":           nil,
			"reasoning_content": "上文出现过 " + bareHdr,
		},
	}
	if !sanitizeMessages(msgs) {
		t.Fatal("reasoning_content 中的指纹未被净化")
	}
	rc := msgs[0].(map[string]any)["reasoning_content"].(string)
	if strings.Contains(rc, bareHdr) {
		t.Fatalf("reasoning_content 指纹残留: %q", rc)
	}
}

// 集成：完整请求体经 PrepareBodyOpt 净化后无残留指纹，且 stream 行为不受影响。
func TestPrepareBodyOptSanitizesSystem(t *testing.T) {
	body := []byte(`{"model":"glm-5.2","messages":[` +
		`{"role":"system","content":"` + ccIdentity + ` ` + ccHeader + `"},` +
		`{"role":"user","content":"hi"}]}`)
	out := PrepareBodyOpt(body, true)
	var obj map[string]any
	if err := json.Unmarshal(out, &obj); err != nil {
		t.Fatal(err)
	}
	if obj["stream"] != true {
		t.Error("stream not forced")
	}
	msgs := obj["messages"].([]any)
	sys, _ := msgs[0].(map[string]any)["content"].(string)
	if strings.Contains(sys, ccIdentity) {
		t.Errorf("fingerprints remain: %q", sys)
	}
	if !strings.Contains(sys, "terminal coding assistant") {
		t.Errorf("rewrite missing: %q", sys)
	}
}

// 关闭脱敏时原样保留（验证开关真实有效）。
func TestPrepareBodyOptDisabledPreservesFingerprints(t *testing.T) {
	body := []byte(`{"model":"glm-5.2","messages":[{"role":"system","content":"` + ccIdentity + `"}]}`)
	out := PrepareBodyOpt(body, false)
	if !strings.Contains(string(out), ccIdentity) {
		t.Error("sanitize=false should preserve fingerprints")
	}
	var obj map[string]any
	_ = json.Unmarshal(out, &obj)
	if obj["stream"] != true {
		t.Error("stream should still be forced")
	}
}

// 出站边界：ChatStream 发往上游的 wire body 必须无残留指纹与产品名。
func TestChatStreamWireBodySanitized(t *testing.T) {
	var gotBody []byte
	ts := newTestUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		gotBody, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"ok\"}}]}\n\ndata: [DONE]\n\n"))
	})
	defer ts.Close()

	c := New()
	c.SanitizeFingerprints = true
	c.ChatBaseCN = ts.URL
	acct := &auth.Auth{AccessToken: "test-token", Domain: "copilot.tencent.com", UID: "u1"}

	body := []byte(`{"model":"glm-5.2","messages":[` +
		`{"role":"system","content":"` + ccIdentity + ` ` + ccHeader + `"},` +
		`{"role":"user","content":"hi"}]}`)
	rc, status, respBody, err := c.ChatStream(acct, body, "", ChatMeta{})
	if err != nil {
		t.Fatal(err)
	}
	defer rc.Close()
	if status >= 400 {
		t.Fatalf("upstream status %d: %s", status, respBody)
	}
	var obj map[string]any
	if err := json.Unmarshal(gotBody, &obj); err != nil {
		t.Fatalf("wire body not json: %v", err)
	}
	if obj["stream"] != true {
		t.Error("wire body stream not forced")
	}
	sys, _ := obj["messages"].([]any)[0].(map[string]any)["content"].(string)
	if strings.Contains(sys, ccIdentity) {
		t.Errorf("wire body contains fingerprint: %q", sys)
	}
	if strings.Contains(sys, "WorkBuddy") {
		t.Errorf("wire body contains brand name: %q", sys)
	}
	if !strings.Contains(sys, "terminal coding assistant") {
		t.Errorf("wire rewrite missing: %q", sys)
	}
}

// newTestUpstream 起一个假上游并捕获请求。
func newTestUpstream(t *testing.T, h http.HandlerFunc) *httptest.Server {
	t.Helper()
	return httptest.NewServer(h)
}
