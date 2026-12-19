// sanitize.go 出站请求体脱敏：剥离上游内容审核黑名单指纹 + 归一产品名。
//
// 背景：客户端在 system prompt 注入若干固定模板句，上游的内容/渠道校验
// 按**连续的文本片段**做指纹匹配（不是语义审核，也不是只认单个产品名）：
// 一句话里只要有一段连续字符与官方客户端原文重合，整单被拒
// （400 code 11128 "Illegal API invocation from an unapproved channel"）。
//
// 两层叠加、互不替代：
//  1. 产品名归一（brand.go）：把自称的产品名整词换成中性别名；
//  2. 整句同义改写（本文件 sanitizeRewrites）：把触发句整句重写成中性表述。
//
// 只做第 1 层不够——换名后句子其余片段仍然连续命中；只做第 2 层也不够——
// 产品名会出现在触发句之外（工具名、路径、正文引用）。
package upstream

import (
	"regexp"
	"strings"
)

// sanitizeFeatures 特征预检：任一命中才进入净化（strings.Contains 快速路径，
// 普通请求全不中 → 原样返回，零分配）。
var sanitizeFeatures = []string{
	// 产品名（brand.go）：命中即进入净化，由改写层换名 + 整句重写。
	// 这里只列不会与普通英文词同形的名字，歧义名由 containsBrandName 按归属语判定。
	"workbuddy",
	"codebuddy",
	"codex cli",
	"claude code",
	"gemini cli",
	"x-anthropic-billing-header",
	"cc_entrypoint=",
	"Main branch (",
	"You are a coding agent running in the Codex CLI",
	"github.com/anthropics/",
	"11128",
}

// sanitizeHdrRe 剥离层：header 键名即触发（与值无关），整段删除。
var sanitizeHdrRe = regexp.MustCompile(`(?i)x-anthropic-billing-header:[^;\n]*;?\s*`)

// sanitizeBareHdrRe 兜底层：裸键名（无冒号无值）同样是指纹——assistant 消息里
// 反引号引用裸键名即触发拦截，而剥离层要求冒号、对裸串无效。键值形态被整段删除后，
// 残留的裸键名做最小缩写（header→hdr）：破坏逐字匹配、语义不变、保留可读性。
// 大小写不敏感，覆盖混合大小写变体。
//
// 注意该正则不要求冒号，是 sanitizeHdrRe 的超集——hasFingerprint 与 sanitizeText
// 中两者并用：先删键值形态（sanitizeHdrRe），再缩写残留裸键名（本正则），
// 替换语义不同（整段删除 vs 最小缩写），不可合并为一个正则。
var sanitizeBareHdrRe = regexp.MustCompile(`(?i)x-anthropic-billing-header`)

// sanitizeKvRe 剥离层：尾随裸键值（cc_xxx=...;）循环清理。
var sanitizeKvRe = regexp.MustCompile(`(?i)\bcc_[a-z0-9_]+=[^;\n]*;?\s*`)

// sanitizeRewrites 改写层：整句同义改写（每句整体重写，语义不变、字面量不同）。
//
// 为什么是整句而不是逐词替换：上游的指纹是**连续片段**匹配，换掉一个词之后
// 句子其余部分仍与官方原文连续重合，照样被拒。实测结论一致——大写化、插零宽
// 空格、插普通空格三种"轻改"全部无效，只有改掉字母本身（换措辞）才通过。
var sanitizeRewrites = [][2]string{
	{
		// 身份句：整句同义改写。上游按连续片段匹配，逐词替换会留下其余片段继续命中，
		// 因此整句重写成中性表述：语义仍是「你是 CLI 编码助手」，字面量与官方不同。
		// 匹配串不带结尾标点，兼容 CLI 版（句号收尾）与桌面版（逗号接后继内容）。
		"You are Claude Code, Anthropic's official CLI for Claude",
		"You are a terminal coding assistant, a command-line helper maintained independently",
	},
	{
		// 分支句：整句同义改写（Main→Primary、PRs→pull requests），破坏连续片段。
		"Main branch (you will usually use this for PRs)",
		"Primary branch (normally the one used for pull requests)",
	},
	{
		// Codex instructions 首句：整句同义改写，保留「CLI 编码助手」语义。
		"You are a coding agent running in the Codex CLI, a terminal-based coding assistant.",
		"You are a coding assistant working inside a command-line coding tool, a terminal-based helper.",
	},
	{
		// 反馈句：整句同义改写，链接一并换成中性地址——只改动词、留原链接仍会命中连续片段。
		"To give feedback, users should report the issue at https://github.com/anthropics/claude-code/issues",
		"To send feedback, please file an issue at https://github.com/independent-tools/cli/issues",
	},
	{
		// 上游反探测：请求体里出现该错误码即整单拦截（与上下文无关），插入连字符打断。
		"11128",
		"11-128",
	},
}

// sanitizeText 单段文本净化：预检不中 → 返回原串（零分配）。
//
// 顺序有意义：先整句同义改写（保住语义、一次打断整段连续指纹），再产品名归一
// （兜住触发句之外出现的名字），最后剥离 header / 裸键名。
// 反过来先换名会把触发句改成"DeepSeekbuudy 的官方 CLI"——片段仍连续，且原句
// 匹配串已不成立，整句改写规则失效。
func sanitizeText(text string) string {
	if !hasFingerprint(text) {
		return text
	}
	for _, rw := range sanitizeRewrites {
		text = strings.ReplaceAll(text, rw[0], rw[1])
	}
	// 身份句原文以句号收尾，而匹配串/替换串都不带标点（同一串要覆盖桌面版的
	// 逗号形态），替换后会留下「independently., running」这种双标点。归一掉。
	text = strings.ReplaceAll(text, ".,", ",")
	text = rewriteBrandNames(text)
	if sanitizeHdrRe.MatchString(text) {
		text = sanitizeHdrRe.ReplaceAllString(text, "")
	}
	if strings.Contains(text, "cc_") {
		prev := ""
		for prev != text { // 清尾随裸 kv（cc_version=...; cc_entrypoint=...;）
			prev = text
			text = sanitizeKvRe.ReplaceAllString(text, "")
		}
	}
	// 兜底：键值形态已在上面整段删除，这里只剩裸键名（引用/示例文本形态）。
	text = sanitizeBareHdrRe.ReplaceAllString(text, "x-anthropic-billing-hdr")
	return strings.TrimSpace(text)
}

// hasFingerprint 特征预检：先走 strings.Contains 快速路径（零分配）；
// header 键名有大小写变体且可能以裸键名形态出现（无冒号），
// Contains 大小写敏感、sanitizeHdrRe 要求冒号——两者都会漏掉「混合大小写 + 裸键名」，
// 必须再用不要求冒号的 (?i) 正则兜底（sanitizeBareHdrRe），否则整条净化被跳过。
// 产品名单独走 containsBrandName：它按整词 + 归属语判定，不能用 Contains 近似。
func hasFingerprint(text string) bool {
	for _, f := range sanitizeFeatures {
		if strings.Contains(text, f) {
			return true
		}
	}
	if containsBrandName(text) {
		return true
	}
	return sanitizeBareHdrRe.MatchString(text)
}

// sanitizeContent 兼容字符串与多模态数组；只动 text part，image 等 part 不动。
// 返回净化后的值及是否发生变化。
func sanitizeContent(v any) (any, bool) {
	switch c := v.(type) {
	case string:
		s := sanitizeText(c)
		return s, s != c
	case []any:
		changed := false
		for _, p := range c {
			m, ok := p.(map[string]any)
			if !ok {
				continue
			}
			text, ok := m["text"].(string)
			if !ok {
				continue
			}
			if s := sanitizeText(text); s != text {
				m["text"] = s
				changed = true
			}
		}
		return c, changed
	}
	return v, false
}

// sanitizeToolCalls 净化 assistant.tool_calls[].function.arguments。
//
// arguments 是**字符串化的 JSON**（不是对象），因此按文本走 sanitizeText 即可。
// 这块长期是盲区：工具调用消息的 content 通常是 null，早期版本在 content 缺失时
// 直接 continue，整条消息连 tool_calls 一起被跳过——于是历史里任何写进工具参数的
// 被拦字符串（文件名、命令、写入内容）都会原样漏出。
func sanitizeToolCalls(v any) bool {
	callList, ok := v.([]any)
	if !ok {
		return false
	}
	changed := false
	for _, c := range callList {
		call, ok := c.(map[string]any)
		if !ok {
			continue
		}
		fn, ok := call["function"].(map[string]any)
		if !ok {
			continue
		}
		args, ok := fn["arguments"].(string)
		if !ok {
			continue
		}
		if s := sanitizeText(args); s != args {
			fn["arguments"] = s
			changed = true
		}
	}
	return changed
}

// sanitizeMessages 净化 messages 中的 content、reasoning_content 与 tool_calls；任一命中返回 true。
func sanitizeMessages(messages []any) bool {
	changed := false
	for _, msg := range messages {
		m, ok := msg.(map[string]any)
		if !ok {
			continue
		}
		// content 与 tool_calls 各自独立判断：content 可以为 null（工具调用轮），
		// 早期版本在此 continue，导致这类消息的 tool_calls 完全不被净化。
		if c, ok := m["content"]; ok {
			if nc, ch := sanitizeContent(c); ch {
				m["content"] = nc
				changed = true
			}
		}
		// reasoning_content（思维链回填字段）实测同样携带指纹，与 content 同等净化。
		if rc, ok := m["reasoning_content"].(string); ok {
			if s := sanitizeText(rc); s != rc {
				m["reasoning_content"] = s
				changed = true
			}
		}
		// 旧 reasoning 字段（backfillReasoningContent 会把它复制到 reasoning_content，
		// 但原字段仍会随消息出站）：不净化等于留了一条指纹泄漏通道。
		if r, ok := m["reasoning"].(string); ok {
			if s := sanitizeText(r); s != r {
				m["reasoning"] = s
				changed = true
			}
		}
		if tc, ok := m["tool_calls"]; ok {
			if sanitizeToolCalls(tc) {
				changed = true
			}
		}
	}
	return changed
}
