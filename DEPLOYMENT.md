# 部署

## 本机

复制 `config.example.json` 为 `config.json`，填写 API Key 和管理口令。运行 `./unigw -config config.json`，Windows 使用 `.\unigw.exe`。访问 `http://127.0.0.1:7863`。

无账号时 `/healthz` 返回 503，GUI 仍可添加账号。健康检查包含 CN、Global、CodeArts；CodeArts 页面显示独立统计，仪表盘账号明细与积分仍是 WorkBuddy 口径。

反向代理需转发 `/`、`/api/`、`/v1/`、`/oauth/callback`，允许 SSE 长连接并关闭响应缓冲。远程 CodeArts 授权可粘贴回调地址完成。OAuth 会话在内存中，不能跨实例共享。

网页改密码写入 `data/credentials.json`，重启后优先于配置与环境变量。要重置口令，在停止服务后删除该文件并设置新口令。配置与第三方供应商修改后需重启；账号变更会自动同步。

发布包的 API 与控制台不需要 Node.js 或 Go。WorkBuddy 的历史活动任务会调用 `scripts/` 中的 Python 脚本，需另行安装 Python 3；Windows 可通过 `WB2A_PYTHON` 指定解释器路径。不使用这些任务时，可关闭 `schedule.school_enabled` 和 `schedule.cat_enabled`。

## Docker

```bash
cp config.example.json config.json
# 编辑 api_key、ui.password
mkdir -p auths data
sudo chown -R 10001:10001 auths data
docker compose up -d --build
```

镜像以 UID 10001 运行，构建时编译 React 和 `cmd/unigw`。默认只向宿主机 `127.0.0.1:7863` 暴露端口。Linux bind mount 需有读写权限，`auths/`、`data/` 必须持久化。

Compose 默认只读挂载配置文件，在线配置编辑会失败。需要在线编辑时，将配置放在可写目录中并挂载整个目录，调整启动参数。不要将真实口令打入镜像。

## 构建和测试

```bash
cd web
npm ci
npm run build
cd ..
go test ./...
go vet ./...
go build -o unigw ./cmd/unigw
```

浏览器测试会导入并删除 `ui-test-user`，必须使用专门的空目录和端口，不能指向生产实例：

```bash
WB2A_LISTEN=127.0.0.1:17863 \
WB2A_API_KEY=integration-key \
WB2A_AUTH_DIR=./data/e2e-auths \
WB2A_STATE_FILE=./data/e2e-state.json \
WBGUI_CREDENTIALS_FILE=./data/e2e-ui.json \
WBGUI_PASSWORD=integration-password \
WBGUI_DANGEROUS_OPS=true \
./unigw
```

另一个终端：

```bash
cd web
npx playwright install chromium
npm run test:e2e
```

`UNIGW_TEST_URL`、`UNIGW_TEST_PASSWORD` 可覆盖测试地址与口令。覆盖桌面、手机、登录、CodeArts 导入/禁用/启用/删除、授权链接和深链接刷新。PowerShell 用 `$env:变量名='值'` 设置环境变量。
