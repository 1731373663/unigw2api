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
