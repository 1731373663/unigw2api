package upstream

// 上游触发串与改写目标串的测试向量。
// 触发串逐字取自仓库原文；改写目标串取自当前 sanitizeRewrites 表，
// 由生成脚本同步，不要在测试里手写这些字面量——上游按连续片段匹配，
// 任何一处笔误都会让回归用例失去意义。
const (
	ccIdentity        = "You are Claude Code, Anthropic's official CLI for Claude."
	ccBranch          = "Main branch (you will usually use this for PRs)"
	ccHeader          = "x-anthropic-billing-header: cc_version=1.0; cc_entrypoint=cli;"
	codexInstructions = "You are a coding agent running in the Codex CLI, a terminal-based coding assistant. Codex CLI is an open source project led by OpenAI. You are expected to be precise, safe, and helpful."

	wantIdentity = "You are a terminal coding assistant, a command-line helper maintained independently"
	wantBranch   = "Primary branch (normally the one used for pull requests)"
	wantCodex    = "You are a coding assistant working inside a command-line coding tool, a terminal-based helper."
	wantFeedback = "To send feedback, please file an issue at https://github.com/independent-tools/cli/issues"

	bareHdr  = "x-anthropic-billing-header"
	kvSample = "...; cc_version=1.0.0; cc_entrypoint=cli; "
)
