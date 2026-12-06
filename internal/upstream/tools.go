// tools.go 出站工具声明净化：把黑名单指纹改写层扩展到 tools[]。
//
// 背景（与 sanitize.go 同源）：上游按**连续文本片段**做渠道指纹匹配，扫的是整个
// 请求体，不是只扫 messages。工具声明里的自然语言描述（MCP server、插件、内置
// 工具自带的散文说明）同样会被扫——只净化 messages 时，描述里的触发句原样出站，
// 照样整单 400 code 11-128。
//
// 影响被 degradeGate 放大：一次命中会让网关整天降级到中性提示词，降级期内
// 该类请求连重试机会都没有（见 internal/server/handler.go）。因此这一层不是优化，
// 是把「一条脏描述 = 全天降级」的触发面收窄。
//
// 边界：只动描述性文本，不动任何结构性字段。
package upstream

// maxSchemaDepth 防御畸形/超深 schema：超过即原样返回，不净化也不递归爆栈。
// 正常 JSON Schema 深度个位数，32 层足够覆盖 $defs / anyOf / items 的常见嵌套。
const maxSchemaDepth = 32

// sanitizeTools 净化工具声明里的描述性文本，任一命中返回 true。
//
// 覆盖：
//   - tools[].function.description
//   - tools[].function.parameters 子树里所有 "description" 字符串
//
// 不动（改了会破坏协议语义）：
//   - function.name / type / enum / const / required / default / 属性名 / $ref
//   - tools[].type、tool_choice
//
// 非 function 形态的工具（custom / web_search 等）没有 function 键，直接跳过：
// 它们的描述字段位置随类型而异，也未在实测中携带指纹。
func sanitizeTools(tools []any) bool {
	changed := false
	for _, raw := range tools {
		t, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		fn, ok := t["function"].(map[string]any)
		if !ok {
			continue
		}
		if s, ok := fn["description"].(string); ok {
			if ns := sanitizeText(s); ns != s {
				fn["description"] = ns
				changed = true
			}
		}
		if p, ok := fn["parameters"]; ok {
			if np, ch := sanitizeSchema(p, 0); ch {
				fn["parameters"] = np
				changed = true
			}
		}
	}
	return changed
}

// sanitizeSchema 递归净化 JSON Schema 子树里的 description 值。
//
// 只认 "description" 键：其余键名（title、examples、enum 值、属性名）保持原样，
// 避免改动 schema 约束语义。map 与 slice 都递归，覆盖 properties / items /
// anyOf / oneOf / allOf / $defs / definitions。
func sanitizeSchema(v any, depth int) (any, bool) {
	if depth > maxSchemaDepth {
		return v, false
	}
	switch node := v.(type) {
	case map[string]any:
		changed := false
		for k, child := range node {
			if k == "description" {
				if s, ok := child.(string); ok {
					if ns := sanitizeText(s); ns != s {
						node[k] = ns
						changed = true
					}
				}
				continue
			}
			if nv, ch := sanitizeSchema(child, depth+1); ch {
				node[k] = nv
				changed = true
			}
		}
		return node, changed
	case []any:
		changed := false
		for i, child := range node {
			if nv, ch := sanitizeSchema(child, depth+1); ch {
				node[i] = nv
				changed = true
			}
		}
		return node, changed
	}
	return v, false
}
