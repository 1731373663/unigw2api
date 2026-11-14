# 服务器部署

## Docker Compose

推荐在 Linux 服务器上从源码构建 Docker 镜像。需要 Git、Docker Engine 和 Compose 插件；容器内已包含网关、网页控制台和历史活动任务所需的 Python 3，宿主机无需安装 Go、Node.js 或 Python。

以下命令中的 `config.json` 必须是从示例复制的文件，不能是目录。先将 `api_key`、`ui.password` 改成自己的强随机值，再启动。

```bash
git clone https://github.com/1731373663/unigw2api.git
cd unigw2api
cp config.example.json config.json
# 用编辑器修改 api_key、ui.password，保留 listen 为 :7863
mkdir -p auths data
sudo chown -R 10001:10001 auths data
sudo chown 10001:10001 config.json
sudo chmod 700 auths data
sudo chmod 600 config.json
docker compose up -d --build
docker compose ps
docker compose logs --tail=100 unigw
curl -i http://127.0.0.1:7863/api/session
```

镜像以 UID 10001 非 root 用户运行。容器内监听 `:7863`，Compose 将它映射到服务器的 `127.0.0.1:7863`。Linux 绑定目录必须允许 UID 10001 读写；配置文件需要允许该用户读取。采用 rootless Docker 或用户命名空间映射时，需按实际 UID 映射调整宿主机权限。

`/api/session` 返回 200 表示控制台可访问；未登录时会显示未认证状态。无可服务账号时 `/healthz` 返回 503，这是账号就绪检查，不能据此认定容器启动失败。健康检查包含 CN、Global、CodeArts；CodeArts 页面显示独立统计，仪表盘账号明细与积分仍是 WorkBuddy 口径。

## 访问与反向代理

默认端口只允许服务器本机连接。从自己电脑访问时，先建立 SSH 隧道：

```bash
ssh -N -L 7863:127.0.0.1:7863 user@your-server
```

将 SSH 用户与地址换成自己的服务器信息，保持隧道终端运行，然后在电脑上打开 `http://127.0.0.1:7863`。正式对外使用时，建议通过已有的 HTTPS 站点反向代理整个服务。

下例放入**与网关在同一宿主机运行的 Nginx**、已经配置域名和 TLS 证书的 `server {}` 中：

```nginx
location / {
    proxy_pass http://127.0.0.1:7863;
    proxy_http_version 1.1;
    proxy_set_header Host $host;
    proxy_set_header X-Real-IP $remote_addr;
    proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
    proxy_set_header X-Forwarded-Proto $scheme;
    proxy_set_header Connection "";
    proxy_buffering off;
    proxy_request_buffering off;
    proxy_read_timeout 3600s;
    proxy_send_timeout 3600s;
    client_max_body_size 8m;
}
```

该配置同时转发控制台、`/api/`、`/v1/`、`/codearts-api/` 和 `/oauth/callback`，关闭缓冲以便 SSE 及时输出。使用域名时，API 客户端的 Base URL 为 `https://你的域名/v1`，管理页面为 `https://你的域名/`。修改后用 `sudo nginx -t` 检查，再重载 Nginx。

如果 Nginx 也在容器中，`127.0.0.1` 指向 Nginx 容器自身；应让两者加入同一 Docker 网络，改为 `proxy_pass http://unigw:7863`。部署在子路径的方式未验证，建议使用独立域名根路径。

## 数据与配置

以下三个位置必须保留并备份：

| 宿主机路径 | 内容 |
| --- | --- |
| `config.json` | API Key、初始管理账号、网关配置 |
| `auths/` | WorkBuddy / CodeArts 凭证、令牌及 DPoP 私钥 |
| `data/` | 账号状态、模型缓存、管理口令、统计及配置备份 |

这些内容均在 `.gitignore` 中，不会随源码推送到 GitHub。备份同样含敏感凭据，应限制访问。需要一致备份时，先执行 `docker compose stop unigw`，保存上述文件与目录，再用 `docker compose start unigw` 启动。恢复后重新检查 UID 10001 的读取和写入权限。

Compose 默认只读挂载 `config.json`，面板在线配置保存不可用。推荐在宿主机修改：

```bash
sudoedit config.json
docker compose up -d --force-recreate
```

使用重建容器而非仅重启，保证采用编辑器原子替换后的新配置文件。配置与第三方供应商修改需要重新加载进程；账号新增、刷新和删除会同步运行中的账号池。若需要面板在线保存配置，需自行改为可写目录挂载，并同步调整启动参数与文件权限。

网页改密码写入 `data/credentials.json`，重启后优先于配置与环境变量。要重置管理口令，先停止服务，备份并移走该文件，设置新的 `ui.password`，再重建容器。不要把真实配置复制进 Dockerfile 或提交到仓库。

WorkBuddy 的历史活动任务会调用容器中的 `scripts/`；不使用时，可在配置中关闭 `schedule.school_enabled` 和 `schedule.cat_enabled`。

## 远程账号授权

WorkBuddy 账号从“添加账号”页面添加，CodeArts 账号从“CodeArts”页面授权或导入凭证。CodeArts 上游授权默认回到浏览器所在电脑的 `127.0.0.1:7863/oauth/callback`；这不等于远端服务器地址。

远程部署时，可将浏览器得到的完整回调地址粘贴到 CodeArts 页面的回调导入框，继续打开返回的授权链接，再提交最终回调地址。回调中可能含短期授权信息，不要公开分享。OAuth 会话只在内存保存 15 分钟，重启后需重新开始，也不能跨实例共享。

## 更新与运维

更新前备份配置和数据，然后在仓库目录执行：

```bash
git pull --ff-only
docker compose up -d --build --force-recreate
docker compose ps
docker compose logs --tail=100 unigw
```

本地配置和持久化目录不会被 `git pull` 覆盖。常用操作：

```bash
docker compose logs -f --tail=100 unigw
docker compose restart unigw
docker compose stop unigw
docker compose start unigw
```

遇到问题先看日志：`permission denied` 通常需检查挂载目录和配置文件权限；`/healthz` 为 503 时先确认已导入可用账号；流式内容集中到结束才出现时检查反向代理和 CDN 缓冲。

## 开发与测试

以下用于修改源码后的开发验证，普通服务器部署无需执行。需要 Go 1.23+ 和 Node.js 22.12+：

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
