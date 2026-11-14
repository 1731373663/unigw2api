# 验证记录

验证日期：2026-11-14。此记录对应本仓库的初始整合版本。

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

## 尚未验证的范围

- 未提供真实账号，因此未执行真实 WorkBuddy CN / Global 或 CodeArts 登录、令牌续期、聊天、签到及福利领取。模拟测试不等于真实平台验证；模型权限和端点变化仍需实际账号确认。
- 本机没有 Docker，未实际构建或运行容器。
- 本机没有 C 编译器，未在本机执行 `go test -race`。Linux 竞态检查已写入 GitHub Actions，需上传后以实际 CI 结果为准。
- Linux 产物经过交叉编译，未在本机执行；也未测试 macOS、ARM、Redis 生产部署和高并发长期运行。
- 未对导入的历史活动脚本进行真实平台验证；相关活动是否仍开放由上游决定。

测试通过表示已列出的检查没有发现失败，不代表项目不存在任何缺陷。仪表盘账号与积分明细保留 WorkBuddy 口径；CodeArts 独立账号统计在 CodeArts 页面显示。修改配置及第三方供应商后需要重启进程。
