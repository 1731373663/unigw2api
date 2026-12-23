# 更新日志

本文件记录相对 GitHub `main` 上一版本（`bdfa187`，2026-12-06）之后的源码变更。

## 2026-12-17

### 第三方供应商：推理档位支持
- 供应商模型声明了 `efforts` 时，请求里的 `reasoning_effort` / `reasoningEffort` 会转发给上游（此前一律被删除）；未声明 `efforts` 的模型保持原有剥离行为，兼容不接受该字段的上游。
- Responses 协议转发时，把 Chat 请求的 `reasoning_effort` 转换为 Responses 的 `reasoning.effort`。
- Responses 响应的推理摘要转换回 Chat 的 `reasoning_content`：流式支持 `response.reasoning_summary_text.delta` / `response.reasoning_text.delta`，非流式读取 `reasoning` output item 的 `summary`。
- 供应商模型的推理档位输入支持中文全角逗号（如 `low，high` 可正确拆分）。

### Docker 容器控制
- 运行镜像安装 `docker-cli`，供面板查询容器状态和执行重启。
- 面板与网关同处一个容器时，重启改为先返回「容器 xxx 正在重启」再异步执行 `docker restart`，避免进程被终止导致浏览器收到空响应、误报「重启失败」；新增 `isSelfContainer()`，用主机名（容器短 ID）判断当前是否在目标容器内。

### 统计页
- 「统计 → 模型明细」的排序下拉新增「按最近请求」：按 `last_seen` 倒序排列，选中后模型行显示最近请求时间。

### 其他
- 重新构建并提交 `gui/webui/dist` 前端产物。

## 2026-12-23

### 系统页显示版本
- 构建时自动读取当前 Git 提交 SHA 并注入 `unigw2api`（Docker 构建也支持通过 `GIT_COMMIT` 覆盖），系统页「运行状态」显示 7 位短 SHA，完整值由 `/api/system` 的 `version` 字段返回。
- 以后更新代码后重新构建镜像，版本号会自动跟随 GitHub 最新提交变化。

## 2026-12-21

### CodeArts 模块同步 codearts2api 最新版（4047d1f）
- 同步 `HITZY2002/codearts2api` 的 `internal/{auth,pool,scheduler,server,upstream}` 到 `codearts/` 包：账号池并发槽位预占/轮转、排队限流改道、网关级错误不误伤账号、参数错误不冷却账号、`max_tokens` 按模型输出上限校验、签到活动 34、模型 ID 大小写匹配、积分余额与调用历史等修复。
- 新增调用历史与遥测（`codearts/server/history.go`、`codearts/server/telemetry.go`、`codearts/upstream/credits.go`、`codearts/upstream/request_errors.go` 及对应回归测试）。
- 宿主接线补充 `HistoryFile`/`HistoryLimit` 与 pool `UpstreamTimeout`。
- 保留 unigw2api 适配层：`ServeChat`/`ModelEntries`/`ServeUnifiedModels`/`Readiness`、`accounts/import` 导入与带确认的 `accounts/delete` 删除接口、`codearts:` 模型前缀剥离、OAuth 回调 redirect 与 ticket 校验。

