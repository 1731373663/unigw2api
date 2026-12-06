# UniGW2API

WorkBuddy 国内版、国际版和华为云 CodeArts 的统一 API 网关，内置中文 iOS 风格管理控制台。单进程、单端口，提供 OpenAI Chat Completions、Responses 和 Anthropic Messages 兼容接口。

本项目是独立的社区整合版本，与腾讯、华为及上游作者没有官方关联。请只使用自己有权使用的账号，并遵守平台使用条款与配额。

## 功能

- 保留 WorkBuddy CN / Global 账号池、会话粘性、冷却、重试、签到和第三方供应商功能。
- 复用 CodeArts 原有 OAuth / PKCE / DPoP 登录、续期、模型发现、工具调用和流式处理。
- CodeArts 使用 `codearts:<模型 ID>` 路由，凭证与 WorkBuddy 分池管理。
- 同一控制台提供 CodeArts 授权、回调导入、凭证导入、签到、状态校验、启用、禁用、清除冷却和删除。
- 账号新增、刷新和删除后同步运行中的账号池；配置与第三方供应商修改后需重启进程。
- 保留指定 GUI 提交的视觉设计，补充 CodeArts 页面，并更新有已知漏洞的前端依赖。

## 服务器部署（Docker Compose）

在已安装 Git、Docker Engine 和 Compose 插件的 Linux 服务器上执行。镜像构建包含前端和 Go 网关，服务器无需另装 Node.js 或 Go。

```bash
git clone https://github.com/1731373663/unigw2api.git
cd unigw2api
cp config.example.json config.json
# 用编辑器修改 config.json，设置自己的 api_key 和 ui.password
mkdir -p auths data
sudo chown -R 10001:10001 auths data
sudo chown 10001:10001 config.json
sudo chmod 700 auths data
sudo chmod 600 config.json
docker compose up -d --build
docker compose ps
```

默认只绑定服务器的 `127.0.0.1:7863`，不会直接开放公网端口。通过同机 Nginx 的 HTTPS 站点反向代理后访问域名；也可先在自己电脑建立 SSH 隧道，再打开 <http://127.0.0.1:7863/>：

```bash
ssh -N -L 7863:127.0.0.1:7863 user@your-server
```

将 `user@your-server` 替换为服务器的 SSH 用户和地址。控制台与 API 在同一服务中运行；WorkBuddy 账号在“添加账号”页面添加，CodeArts 账号在“CodeArts”页面添加。尚无可服务账号时 `/healthz` 返回 503，控制台仍可使用。

更新前备份 `config.json`、`auths/` 和 `data/`，然后执行：

```bash
git pull --ff-only
docker compose up -d --build --force-recreate
```

Nginx 配置、持久化、日志及配置修改方式见 [服务器部署文档](DEPLOYMENT.md)。Compose 默认只读挂载 `config.json`，请在服务器上编辑配置并重建容器，面板在线配置保存不可用。

默认控制台用户名为 `admin`。网页改密码后的凭据存入 `data/credentials.json`，重启后优先于配置与环境变量。

两类账号共用 `auths/` 目录，凭证分别为 `workbuddy-*.json` 和 `codearts-*.json`。CodeArts 授权默认回调到浏览器所在机器的 `127.0.0.1:7863/oauth/callback`；网关在远端时，可在控制台提交完整回调地址，继续打开返回的授权链接，再提交最终回调。会话在内存中保存 15 分钟，重启后需重新授权。

## API

Base URL：服务器本机或 SSH 隧道使用 `http://127.0.0.1:7863/v1`；配置 HTTPS 反向代理后使用 `https://你的域名/v1`。鉴权：`Authorization: Bearer <api_key>`。面板 Cookie 用于 `/api/*`，与 API Key 分开。

| 路径 | 用途 |
| --- | --- |
| `GET /v1/models` | 统一模型列表 |
| `POST /v1/chat/completions` | Chat Completions、SSE、工具调用 |
| `POST /v1/responses` | Responses 兼容转换 |
| `POST /v1/messages` | Anthropic Messages 兼容转换 |
| `GET /v1/stats` | 请求与用量统计 |
| `GET /healthz` | 无鉴权；无可服务账号时返回 503，GUI 仍可使用 |
| `GET /status` | WorkBuddy 池状态，需 API Key |
| `/api/codearts/*` | CodeArts 控制台接口，需面板会话 |
| `/codearts-api/` | 保留的 CodeArts 原始面板，管理 API 需 API Key |

模型 ID 以 `/v1/models` 的实际返回值为准。例如：

```bash
curl http://127.0.0.1:7863/v1/chat/completions \
  -H "Authorization: Bearer your-api-key" \
  -H "Content-Type: application/json" \
  -d '{"model":"codearts:GLM-5.2","messages":[{"role":"user","content":"Hello"}],"stream":true,"stream_options":{"include_usage":true}}'
```

`cn:`、`global:` 沿用 WorkBuddy 原路由；裸名 `gpt-*` 默认进入 Global。第三方供应商使用 `<name>:<model>`，名称不能为 `cn`、`global` 或 `codearts`。

CodeArts 保留上游静态模型兜底，列出模型不代表当前账号有调用权限。实际权限、福利和配额由上游决定。首次动态模型发现可能较慢；管理账号列表使用缓存模型，避免模型发现失败阻塞管理操作。

CodeArts 在上游未返回 usage 时沿用原项目的估算逻辑，不能据此推定真实账单。Chat 流式请求需设置 `stream_options.include_usage=true` 才有终帧用量；Responses / Messages 流式转换会主动请求用量。未报告的用量保持缺失。

## 配置

| 配置 | 默认值与作用 |
| --- | --- |
| `listen` | `:7863` |
| `api_key` | 必填；也可用 `WB2A_API_KEY` |
| `gui_enabled` | `true`；环境变量 `WB2A_GUI_ENABLED` |
| `codearts_enabled` | `true`；环境变量 `WB2A_CODEARTS_ENABLED` |
| `codearts_max_concurrent` | 每账号并发上限，默认 1 |
| `codearts.watch_enabled` | `true`，自动校验与临期续期 |
| `codearts.credits_auto_claim` | `false`，自动签到积分 |
| `codearts.benefit_auto_claim` | `false`，发现模型时领取福利 |
| `codearts.oauth_callback_host` | 可选，沿用上游回调端口覆盖逻辑 |
| `ui` | 管理账号及会话有效期 |
| `read_only` | `false`，关闭面板写操作 |
| `dangerous_ops` | `false`，解锁删除、启用和清冷却 |
| `upstream.brand_alias` | `DeepSeekbuudy`；出站产品名归一的目标名，也可用 `WB2A_BRAND_ALIAS` |
| `features.sanitize_blacklist_fingerprints` | `true`；出站请求体指纹脱敏，`false` 完全还原 |

只读与高危开关是面板权限。API Key 仍可调用原始网关管理接口，应视为管理凭据。`auths/`、`data/` 和本地配置不进入版本库。数据目录含令牌、DPoP 私钥、管理口令与请求统计。CodeArts 状态保存在 `data/state.json.codearts.json`。

## 出站改写层

上游的内容/渠道校验按**连续的文本片段**做指纹匹配：请求体里只要有一段连续字符与官方客户端原文重合，整单被拒（`400`，`code=11128`，`Illegal API invocation from an unapproved channel`）。它不只认产品名，所以换掉一个词、插零宽空格、转大写都无效——实测只有改掉字母本身才通过。

网关在出站方向做两层改写，两层叠加、互不替代，实现见 `internal/upstream/brand.go` 与 `internal/upstream/sanitize.go`：

1. **产品名归一**：请求体里自称的客户端产品名整词替换为 `upstream.brand_alias`（默认 `DeepSeekbuudy`）。匹配要求两侧都是词边界，且右侧排除 `-` `.` `/` `:` `@`，因此 `authorized`、`amplifier`、`codebuddy.cn`、`WorkBuddy/5.5.4` 这类标识符不会被切坏——被改坏的畸形英文本身就是更强的"非官方客户端"特征。`claude` / `cursor` / `copilot` / `gemini` 等与普通英文词同形的名字，只在同段出现归属语（`official` / `you are` / `assistant` / `CLI` / `made by` …）时才替换。
2. **触发句整句同义改写**：身份句、分支句、Codex instructions 首句、反馈句（含仓库链接）整句重写成中性表述，语义保留、字面量与官方不同。逐词替换会留下其余片段继续连续命中，因此不采用。

另外沿用既有的剥离层：计费归属头键值整段删除、裸键名缩写、`cc_*` 尾随键值清理，以及裸错误码 `11128` 的连字符打断。改写作用于出站请求体的 `messages[].content` / `reasoning_content` / `tool_calls[].function.arguments`，以及 `tools[].function.description` 和 `parameters` 树内的 `description`（实现见 `internal/upstream/tools.go`）；不动多模态的 image part、工具名、调用编号、`enum` / `required` / `default` 等结构性字段，客户端收到的响应不受影响。

把 `tools` 纳入范围是必要的：上游扫的是整个请求体，不是只扫 `messages`。工具描述常常是成段的散文（MCP server、插件、内置工具自带的说明），只净化 `messages` 会让其中的触发句原样出站。而被拦截一次会让网关按降级状态机切换到中性提示词直到次日 00:00 CST，降级期内的同类请求连重试机会都没有——所以这不是优化，是把触发面收窄。

关闭方式：`features.sanitize_blacklist_fingerprints=false`（或 `WB2A_SANITIZE_FINGERPRINTS=false`）完全还原原始请求体。

## 开发构建

需要 Go 1.23+、Node.js 22.12+：

```bash
cd web
npm ci
npm run build
cd ..
go test ./...
go vet ./...
go build -trimpath -o unigw ./cmd/unigw
```

源码包含已构建的前端资源，纯 Go 构建可直接使用。修改 React 后需重新构建前端。服务器部署使用上面的 Compose 流程即可。浏览器测试见 [DEPLOYMENT.md](DEPLOYMENT.md)，验证范围见 [VALIDATION.md](VALIDATION.md)。

## 原项目与许可证

2026-11-14 再次核对，前两个项目远端 HEAD 与下表一致：

| 原项目 | 使用版本 |
| --- | --- |
| [HITZY2002/codearts2api](https://github.com/HITZY2002/codearts2api) | `ee754d8849bd71e02b8255d1621f5801c52e66e4` |
| [1731373663/workbuddy2api-global-fix](https://github.com/1731373663/workbuddy2api-global-fix) | `3f8661601520a2d46fc786f2e8cb57b07c8ea3ed` |
| [1731373663/workbuddy2api-gui-enhanced](https://github.com/1731373663/workbuddy2api-gui-enhanced/tree/codex/ios27-full-redesign) | 指定提交 `8ab7c12c191c5aad02505cfeaa709b3c21904abc` |

WorkBuddy 原作者为 [Sliverkiss](https://github.com/Sliverkiss/workbuddy2api)，Global 分支还注明参考 [287775856/workbuddy2api](https://github.com/287775856/workbuddy2api)。CodeArts 原作者为 HITZY2002。感谢所有上游贡献者。

采用 MIT 许可证，保留原版权声明。详见 [LICENSE](LICENSE)、[NOTICE](NOTICE) 和 [licenses/](licenses/)。整合新增代码同样按 MIT 发布。
