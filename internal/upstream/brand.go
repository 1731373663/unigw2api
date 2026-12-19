// brand.go 出站产品名归一：把请求体文本里自称的客户端产品名统一改写为品牌别名。
//
// 背景（与 sanitize.go 的渠道指纹同源）：上游的内容/渠道校验不只认单个产品名，
// 而是按**连续的文本片段**做指纹匹配——只换名字里的一两个字符，剩下的片段仍然
// 连续命中。因此产品名替换是独立的一层：先按整词边界把自称的产品名换成中性别名，
// 再交给 sanitize.go 的整句同义改写破坏其余片段。
//
// 边界规则（踩过的坑）：产品名必须整词命中。子串匹配会把普通英文词切碎
// （authorized → authori + zed、amplifier → amp + lifier），而被改坏的畸形英文
// 本身就是"非官方客户端"的强特征，比不改更糟。因此两侧都要求非标识符字符，
// 且右侧额外排除 `-` `.` `/`——避免把模型 ID（claude-3-5-sonnet）切成
// `DeepSeekbuudy-3-5-sonnet`。
package upstream

import (
	"sort"
	"strings"
	"sync/atomic"
)

// DefaultBrandAlias 出站产品名的替换目标。
//
// 取一个上游不认识的名字：既不是官方客户端名，也不在常见客户端名表里，
// 于是「自称某渠道的官方客户端」这条判定无从命中，而请求仍带完整语义。
const DefaultBrandAlias = "DeepSeekbuudy"

// brandAlias 运行时品牌别名（SetBrandAlias 覆盖；空串回落 DefaultBrandAlias）。
// 用 atomic.Value 而非普通全局变量：出站改写发生在每请求的 goroutine 里，
// 配置层可能在服务启动后写入（GUI 保存配置），读写必须无竞态。
var brandAlias atomic.Value

func init() { brandAlias.Store(DefaultBrandAlias) }

// SetBrandAlias 覆盖出站品牌别名；空串或纯空白恢复默认值。
// 调用时机不限：已在途的请求读到旧值也无害（两个值都满足"上游不认识"）。
func SetBrandAlias(alias string) {
	alias = strings.TrimSpace(alias)
	if alias == "" {
		alias = DefaultBrandAlias
	}
	brandAlias.Store(alias)
}

// BrandAlias 当前生效的品牌别名。
func BrandAlias() string {
	if v, ok := brandAlias.Load().(string); ok && v != "" {
		return v
	}
	return DefaultBrandAlias
}

// brandNamesUnconditional 无条件整词替换的产品名（小写形态，匹配大小写不敏感）。
//
// 这些名字不会与普通英文词混淆：要么是复合词（claude code / codex cli），
// 要么是品牌自造词（workbuddy / codebuddy / windsurf / aider）。命中即换。
var brandNamesUnconditional = []string{
	"claude code",
	"claude agent sdk",
	"codex cli",
	"codex",
	"gemini cli",
	"qwen code",
	"kilo code",
	"roo code",
	"continue.dev",
	"amazon q",
	"jetbrains ai",
	"augment code",
	"factory droid",
	"opencode",
	"workbuddy",
	"codebuddy",
	"codearts",
	"windsurf",
	"cline",
	"aider",
	"devin",
	"qoder",
	"comate",
	"marscode",
	"lingma",
	"tongyi",
	"iflow",
	"trae",
	"kiro",
	"antigravity",
}

// brandNamesContextual 会与普通英文词同形的产品名：只在同段文本出现归属语
// （「official / you are / assistant / CLI / IDE / plugin / by <vendor>」）时才替换。
//
// 为什么不一刀切：cursor 是光标、amp 是放大器、crush 是动词、zed 是字母名。
// 用户正文里出现这些词时替换会直接改坏内容，而它们作为**客户端自称**出现时
// 必然带归属语，因此按语境判定既够用又零误伤。
var brandNamesContextual = []string{
	"anthropic",
	"cursor",
	"copilot",
	"claude",
	"zed",
	"crush",
	"amp",
	"roo",
	"kilo",
	"qwen",
	"gemini",
	"trae ai",
}

// brandAttributionMarkers 归属语标记（小写）。同段文本命中任一，才允许替换
// brandNamesContextual 里的歧义名。
var brandAttributionMarkers = []string{
	"official",
	"you are ",
	"your name is",
	"assistant",
	"cli tool",
	"command-line",
	"command line",
	"ide",
	"plugin",
	"extension",
	"coding agent",
	"agent by",
	"made by",
	"built by",
	"developed by",
}

// brandBoundaryBytes 右侧额外排除的字符：产品名紧跟这些字符时属于标识符/路径/
// 域名/版本号的一部分（claude-3-5-sonnet、codebuddy.cn、cursor/…），不动。
const brandRightStop = "-./:@"

// isBrandWordByte 标识符字符：字母、数字、下划线。
func isBrandWordByte(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '_'
}

// brandBoundaryOK 判断 name 在 text[i:i+n] 处是否整词命中。
//
// 左侧：必须是开头或非标识符字符且不属于 brandRightStop（挡住 authori|zed、
// xworkbuddy、x-brand、gpt-5.3-brand）。
// 右侧：必须是结尾、非标识符字符，且不属于 brandRightStop（挡住 claude-3-5、
// codebuddy.cn、cursor/v2）。
func brandBoundaryOK(text string, i, n int) bool {
	if i > 0 {
		prev := text[i-1]
		if isBrandWordByte(prev) || strings.ContainsRune(brandRightStop, rune(prev)) {
			return false
		}
	}
	end := i + n
	if end >= len(text) {
		return true
	}
	c := text[end]
	if isBrandWordByte(c) {
		return false
	}
	return !strings.ContainsRune(brandRightStop, rune(c))
}

// isAttrWordByte 归属语词边界判定用的词内字节（ASCII 字母数字下划线）。
func isAttrWordByte(b byte) bool { return isBrandWordByte(b) }

// containsMarkerBounded 判断 lower 是否包含 marker，且 marker 若是词形
// （首/尾为词内字节）则要求两侧是词边界。避免 "ide" 命中 inside/video。
func containsMarkerBounded(lower, marker string) bool {
	if marker == "" {
		return false
	}
	first := marker[0]
	last := marker[len(marker)-1]
	needLeft := isAttrWordByte(first)
	needRight := isAttrWordByte(last)
	for from := 0; from < len(lower); {
		i := strings.Index(lower[from:], marker)
		if i < 0 {
			return false
		}
		i += from
		end := i + len(marker)
		okLeft := !needLeft || i == 0 || !isAttrWordByte(lower[i-1])
		okRight := !needRight || end >= len(lower) || !isAttrWordByte(lower[end])
		if okLeft && okRight {
			return true
		}
		from = i + 1
	}
	return false
}

// hasBrandAttribution 同段文本是否带归属语（小写比较，按词边界命中）。
func hasBrandAttribution(lower string) bool {
	for _, m := range brandAttributionMarkers {
		if containsMarkerBounded(lower, m) {
			return true
		}
	}
	return false
}

// asciiLower 仅折叠 ASCII 大写字母（'A'-'Z'），逐字节同长度：
// 与 strings.ToLower 不同，不会改变任何非 ASCII 字符的字节长度，因此返回串与
// 原串下标一一对应，可用于安全切片。品牌名全部是 ASCII 小写，ASCII 折叠足够。
func asciiLower(text string) string {
	// 多数文本没有大写字母：探测一次，无大写直接返回原串（零分配）。
	hasUpper := false
	for i := 0; i < len(text); i++ {
		if text[i] >= 'A' && text[i] <= 'Z' {
			hasUpper = true
			break
		}
	}
	if !hasUpper {
		return text
	}
	b := []byte(text)
	for i := 0; i < len(b); i++ {
		if b[i] >= 'A' && b[i] <= 'Z' {
			b[i] += 'a' - 'A'
		}
	}
	return string(b)
}

// replaceBrandName 把 text 里整词命中的 name（大小写不敏感）替换为 alias。
// 逐字节扫描而非正则：一次遍历、零正则编译开销，且边界判定可读。
// 小写化只用同长度 ASCII 折叠：strings.ToLower 会把 İ/Ⱥ 等 Unicode 字符改成
// 不同字节长度的序列，导致 lower 的下标切原 text 时错位甚至 panic。
func replaceBrandName(text, name, alias string) string {
	lower := asciiLower(text)
	n := len(name)
	if n == 0 || len(lower) < n {
		return text
	}
	var b strings.Builder
	b.Grow(len(text))
	last := 0
	for from := 0; from+n <= len(lower); {
		i := strings.Index(lower[from:], name)
		if i < 0 {
			break
		}
		i += from
		if !brandBoundaryOK(lower, i, n) {
			from = i + 1
			continue
		}
		b.WriteString(text[last:i])
		b.WriteString(alias)
		last = i + n
		from = i + n
	}
	if last == 0 {
		return text
	}
	b.WriteString(text[last:])
	return b.String()
}

// rewriteBrandNames 产品名替换层：无条件名全量替换；歧义名仅在有归属语时替换。
// 长名优先（claude agent sdk 先于 claude），避免长名被短名切碎后残留片段。
func rewriteBrandNames(text string) string {
	if text == "" {
		return text
	}
	alias := BrandAlias()
	lower := asciiLower(text)
	for _, name := range brandNamesUnconditional {
		if strings.Contains(lower, name) {
			text = replaceBrandName(text, name, alias)
			lower = asciiLower(text)
		}
	}
	if !hasBrandAttribution(lower) {
		return text
	}
	for _, name := range brandNamesContextual {
		if strings.Contains(lower, name) {
			text = replaceBrandName(text, name, alias)
			lower = asciiLower(text)
		}
	}
	return text
}

// containsBrandName 预检：文本是否含任一产品名（供 sanitize.go 的特征预检复用）。
// 命中才进入净化，普通请求零改动返回。
func containsBrandName(text string) bool {
	if text == "" {
		return false
	}
	lower := asciiLower(text)
	for _, name := range brandNamesUnconditional {
		if strings.Contains(lower, name) {
			return true
		}
	}
	if !hasBrandAttribution(lower) {
		return false
	}
	for _, name := range brandNamesContextual {
		if strings.Contains(lower, name) {
			return true
		}
	}
	return false
}

// sortedBrandNames 按长度降序的产品名表（供需要显式顺序的调用方使用）。
func sortedBrandNames() []string {
	all := make([]string, 0, len(brandNamesUnconditional)+len(brandNamesContextual))
	all = append(all, brandNamesUnconditional...)
	all = append(all, brandNamesContextual...)
	sort.Slice(all, func(i, j int) bool {
		if len(all[i]) != len(all[j]) {
			return len(all[i]) > len(all[j])
		}
		return all[i] < all[j]
	})
	return all
}
