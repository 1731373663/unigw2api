# 验证记录

验证日期：2026-11-14。此记录覆盖整合版本及服务器部署检查。

## 合并基线

| 项目 | 提交 |
| --- | --- |
| CodeArts | `ee754d8849bd71e02b8255d1621f5801c52e66e4` |
| WorkBuddy Global Fix | `3f8661601520a2d46fc786f2e8cb57b07c8ea3ed` |
| WorkBuddy GUI | `8ab7c12c191c5aad02505cfeaa709b3c21904abc` |

原始地址、许可证与修改说明见 [README.md](README.md) 和 [NOTICE](NOTICE)。

## 已完成的本地检查

Windows amd64，Go 1.27.4、Node.js 26.13.0、npm 11.20.0：

- `go test ./...`：通过，涵盖原 WorkBuddy、CodeArts、GUI 与新增整合测试。
- `go vet ./...`：通过。
- `npm run build`：TypeScript 检查与前端生产构建通过，产物嵌入 Go 程序。
- `npm audit --audit-level=high`：未报告已知漏洞。
- `govulncheck ./...`：未报告已知漏洞；这是执行当时漏洞库的检查结果。
- Playwright Chromium：桌面和手机两项通过；人工检查对应截图。
- Windows amd64、Linux amd64 无 CGO 构建：通过。
- 最终 Windows 程序的 HTTP 启动检查：通过；验证控制台、静态资源、API 鉴权、无账号健康状态，以及关闭 GUI / CodeArts 的行为。

新增整合测试用本地模拟上游验证 Chat Completions、Responses、Anthropic Messages 的同步与流式请求、工具调用、用量统计、公开模型命名空间、错误和 API Key 校验。流式测试检查上游结束前即可收到首段内容。

管理端测试覆盖 CodeArts 会话鉴权、动作白名单、只读模式、高危操作开关、凭证导入与删除、实时账号池同步，以及 WorkBuddy 凭证变更后的重载。浏览器测试覆盖登录、导航、授权链接、CodeArts 导入 / 禁用 / 启用 / 删除、深链接刷新、页面脚本错误和布局溢出。

## GitHub Actions 验证

2026-11-14，[完整 CI 运行](https://github.com/1731373663/unigw2api/actions/runs/43592431607)的四个任务全部通过，验证提交为 `1d79e369a88978d7f0db484e752e403afd9212cd`：

- Windows 和 Ubuntu：前端依赖安装、生产构建、依赖审计、全量 Go 测试、静态检查和网关构建。
- Ubuntu：`go test -race ./...` 全量竞态检查。
- Ubuntu Chromium：从缺失配置文件、仅环境变量的状态启动网关，桌面和手机浏览器测试通过。
- Docker Compose：按部署文档设置挂载目录和配置文件权限，完成多阶段镜像构建，并以 UID 10001 非 root 用户启动容器；控制台会话接口、未鉴权 API 返回 401、空账号池健康接口返回 503 均通过。
- 挂载与持久化：实际尝试非截断写打开，确认配置挂载只读；容器可写入 `auths/` 和 `data/`，强制重建容器后两个目录的数据均保留。

首轮 CI 发现配置文件读取错误被包装后无法触发默认配置回退，已改用 `errors.Is` 判断，并在本机与后续 CI 中重新验证环境变量启动。此修复已包含在仓库源码与 Docker 构建中。项目按服务器源码 / Docker 部署交付，不发布桌面安装包。

## 尚未验证的范围

- 未提供真实账号，因此未执行真实 WorkBuddy CN / Global 或 CodeArts 登录、令牌续期、聊天、签到及福利领取。模拟测试不等于真实平台验证；模型权限和端点变化仍需实际账号确认。
- 本机没有 Docker 和 C 编译器，容器与 Linux 竞态检查在 GitHub Actions 执行；未验证 Windows Docker 或其他容器运行时。
- Linux 源码构建、测试与容器启动在 CI 中通过。未测试 macOS、ARM、Redis 生产部署和高并发长期运行；未在用户的实际服务器上部署，也未连接其实际 Nginx / CDN 验证。
- 未对导入的历史活动脚本进行真实平台验证；相关活动是否仍开放由上游决定。

测试通过表示已列出的检查没有发现失败，不代表项目不存在任何缺陷。仪表盘账号与积分明细保留 WorkBuddy 口径；CodeArts 独立账号统计在 CodeArts 页面显示。修改配置及第三方供应商后需要重启进程。
