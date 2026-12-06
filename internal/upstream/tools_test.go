package upstream

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// 工具声明净化层（tools.go）回归。
//
// 测试向量复用 sanitize_vectors_test.go 的 ccIdentity（上游原文触发串）与
// wantIdentity（改写目标串），不在这里手写字面量：上游按连续片段匹配，
// 手抄一处笔误就会让用例失去意义。

// decodeToolBody 把出站 body 解回 map，方便按字段断言（payload_test.go 已有 decodeBody，避免重名）。
func decodeToolBody(t *testing.T, body []byte) map[string]any {
	t.Helper()
	var obj map[string]any
	if err := json.Unmarshal(body, &obj); err != nil {
		t.Fatalf("decode body: %v", err)
	}
	return obj
}

// toolEnvelope 构造带一条 function 工具的请求体。
func toolEnvelope(t *testing.T, fn map[string]any) []byte {
	t.Helper()
	body, err := json.Marshal(map[string]any{
		"model":    "cn:deepseek-v4.1-flash",
		"messages": []any{map[string]any{"role": "user", "content": "hi"}},
		"tools":    []any{map[string]any{"type": "function", "function": fn}},
	})
	if err != nil {
		t.Fatalf("marshal body: %v", err)
	}
	return body
}

// functionOf 取出净化后 body 里的第一条 function 声明。
func functionOf(t *testing.T, out []byte) map[string]any {
	t.Helper()
	tools, ok := decodeToolBody(t, out)["tools"].([]any)
	if !ok || len(tools) == 0 {
		t.Fatalf("tools missing after sanitize: %s", out)
	}
	fn, ok := tools[0].(map[string]any)["function"].(map[string]any)
	if !ok {
		t.Fatalf("function missing after sanitize: %s", out)
	}
	return fn
}

// 描述里的触发句必须被改写：这是本次修复的核心断言。
func TestToolDescriptionSanitized(t *testing.T) {
	src := toolEnvelope(t, map[string]any{"name": "search", "description": ccIdentity})
	out := PrepareBodyOptWithEffortsAndDefault(src, true, nil, nil)

	desc, _ := functionOf(t, out)["description"].(string)
	if strings.Contains(desc, ccIdentity) {
		t.Errorf("tool description still carries the fingerprint: %q", desc)
	}
	if !strings.Contains(desc, wantIdentity) {
		t.Errorf("tool description not rewritten as expected: %q", desc)
	}
}

// parameters 子树里的 description 同样净化（含 properties / items 嵌套）。
func TestToolParamDescriptionSanitized(t *testing.T) {
	src := toolEnvelope(t, map[string]any{
		"name":        "search",
		"description": "plain description",
		"parameters": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"query": map[string]any{"type": "string", "description": ccIdentity},
				"filters": map[string]any{
					"type": "array",
					"items": map[string]any{
						"type":        "string",
						"description": ccIdentity,
					},
				},
			},
		},
	})
	out := PrepareBodyOptWithEffortsAndDefault(src, true, nil, nil)

	raw, err := json.Marshal(functionOf(t, out)["parameters"])
	if err != nil {
		t.Fatalf("marshal parameters: %v", err)
	}
	if strings.Contains(string(raw), ccIdentity) {
		t.Errorf("nested parameter description still carries the fingerprint: %s", raw)
	}
	if !strings.Contains(string(raw), wantIdentity) {
		t.Errorf("nested parameter description not rewritten: %s", raw)
	}
}

// 工具名一律不动：模型用这个名字发调用，改了会变成「工具不存在」。
// 名字直接取品牌表的真实条目拼装，不手写字面量——表变了这条用例跟着变。
func TestToolNameUntouched(t *testing.T) {
	names := []string{
		brandNamesUnconditional[0] + "_search",
		brandNamesContextual[0],
		"search",
	}
	for _, name := range names {
		src := toolEnvelope(t, map[string]any{"name": name, "description": ccIdentity})
		out := PrepareBodyOptWithEffortsAndDefault(src, true, nil, nil)

		got, _ := functionOf(t, out)["name"].(string)
		if got != name {
			t.Errorf("tool name mutated: %q -> %q", name, got)
		}
	}
}

// 除 description 外的 schema 结构必须逐字节等价（防手滑改了 enum/required）。
// 期望值从 JSON 字面量解出而非 Go 字面量：出站 body 经过 json.Marshal/Unmarshal，
// 数字统一成 float64，用 Go 字面量比较会误报类型差异。
func TestToolSchemaStructureIntact(t *testing.T) {
	const paramsJSON = `{
		"type": "object",
		"required": ["mode"],
		"properties": {
			"mode": {
				"type": "string",
				"enum": ["fast", "thorough"],
				"default": "fast",
				"description": "pick one",
				"title": "Mode"
			},
			"count": {"type": "integer", "const": 3}
		},
		"$defs": {
			"unused": {"type": "boolean", "description": "kept"}
		}
	}`
	var params map[string]any
	if err := json.Unmarshal([]byte(paramsJSON), &params); err != nil {
		t.Fatalf("decode params: %v", err)
	}
	src := toolEnvelope(t, map[string]any{"name": "search", "description": "plain", "parameters": params})
	out := PrepareBodyOptWithEffortsAndDefault(src, true, nil, nil)

	got := functionOf(t, out)["parameters"]
	if !reflect.DeepEqual(got, params) {
		t.Errorf("schema without fingerprints must be untouched:\n got=%#v\nwant=%#v", got, params)
	}
}

// 干净的工具声明出站必须字节级不变（除管线固有的 stream/stream_options 注入）。
func TestToolNoFingerprintByteIdentical(t *testing.T) {
	const fnJSON = `{
		"name": "search",
		"description": "Search the local index and return matching documents.",
		"parameters": {
			"type": "object",
			"properties": {
				"query": {"type": "string", "description": "search terms"}
			}
		}
	}`
	var fn map[string]any
	if err := json.Unmarshal([]byte(fnJSON), &fn); err != nil {
		t.Fatalf("decode function: %v", err)
	}
	src := toolEnvelope(t, fn)
	out := PrepareBodyOptWithEffortsAndDefault(src, true, nil, nil)

	if !reflect.DeepEqual(functionOf(t, out), fn) {
		t.Errorf("clean function declaration must be byte-identical:\n got=%#v\nwant=%#v", functionOf(t, out), fn)
	}
}

// sanitize=false 时 tools 完全不动（与既有「关闭即还原」语义一致）。
func TestToolUntouchedWhenSanitizeOff(t *testing.T) {
	src := toolEnvelope(t, map[string]any{"name": "search", "description": ccIdentity})
	out := PrepareBodyOptWithEffortsAndDefault(src, false, nil, nil)

	desc, _ := functionOf(t, out)["description"].(string)
	if desc != ccIdentity {
		t.Errorf("sanitize=false must leave tools untouched: %q", desc)
	}
}

// 超深 schema 不爆栈：超过 maxSchemaDepth 的子树原样返回。
func TestDeepSchemaBounded(t *testing.T) {
	root := map[string]any{"type": "object"}
	cur := root
	for i := 0; i < 500; i++ {
		nxt := map[string]any{"type": "object"}
		cur["properties"] = map[string]any{"level": nxt}
		cur = nxt
	}
	cur["description"] = ccIdentity

	src := toolEnvelope(t, map[string]any{"name": "deep", "description": "plain", "parameters": root})
	out := PrepareBodyOptWithEffortsAndDefault(src, true, nil, nil)

	if !strings.Contains(string(out), "deep") {
		t.Errorf("deep schema broke the payload: %s", out)
	}
}

// 非 function 形态的工具（如 custom / web_search）跳过，其余工具照常处理。
func TestNonFunctionToolSkipped(t *testing.T) {
	body, err := json.Marshal(map[string]any{
		"model":    "cn:deepseek-v4.1-flash",
		"messages": []any{map[string]any{"role": "user", "content": "hi"}},
		"tools": []any{
			map[string]any{"type": "web_search"},
			map[string]any{"type": "function", "function": map[string]any{
				"name": "search", "description": ccIdentity,
			}},
		},
	})
	if err != nil {
		t.Fatalf("marshal body: %v", err)
	}
	out := PrepareBodyOptWithEffortsAndDefault(body, true, nil, nil)

	tools, ok := decodeToolBody(t, out)["tools"].([]any)
	if !ok || len(tools) != 2 {
		t.Fatalf("tools length changed: %s", out)
	}
	if typ, _ := tools[0].(map[string]any)["type"].(string); typ != "web_search" {
		t.Errorf("non-function tool mutated: %#v", tools[0])
	}
	fn := tools[1].(map[string]any)["function"].(map[string]any)
	desc, _ := fn["description"].(string)
	if strings.Contains(desc, ccIdentity) {
		t.Errorf("function tool after non-function one not sanitized: %q", desc)
	}
}

// tools 字段缺失或类型不符时不 panic，其余字段照常。
func TestToolsMalformedNoPanic(t *testing.T) {
	cases := []string{
		`{"model":"cn:deepseek-v4.1-flash","messages":[{"role":"user","content":"hi"}]}`,
		`{"model":"cn:deepseek-v4.1-flash","messages":[{"role":"user","content":"hi"}],"tools":"not-an-array"}`,
		`{"model":"cn:deepseek-v4.1-flash","messages":[{"role":"user","content":"hi"}],"tools":[]}`,
	}
	for _, src := range cases {
		out := PrepareBodyOptWithEffortsAndDefault([]byte(src), true, nil, nil)
		if len(out) == 0 {
			t.Errorf("payload dropped for input %s", src)
		}
	}
}
