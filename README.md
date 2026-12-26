# human-api · 让程序在关键一步问你

[![CI](https://github.com/iiishop/human-api/actions/workflows/ci.yml/badge.svg)](https://github.com/iiishop/human-api/actions/workflows/ci.yml)
![Go](https://img.shields.io/badge/Go-1.27-007d9c)
![MCP](https://img.shields.io/badge/MCP-stdio-303649)
![SQLite](https://img.shields.io/badge/SQLite-local-005785)

**Give a script a way to ask you.** A render job finishes while you’re away. Quote the numbered sheet in BB and reply `3,1`. The waiting process gets your picks in order. For precise feedback, draw on the original in the local browser.

[agent-api](https://github.com/iiishop/agent-api) 让程序调用模型。**human-api 让程序调用人**。LoRA 出图后，用手机在 BB 引用回复编号，或在本机圈出要改的区域。脚本拿到结构化 JSON，再决定下一步。

```sh
./human review a.png b.png c.png --select 2 --annotate
```

选第 3、1 张，在第 3 张上反向拉框。返回的 `response_json` 如下。
Pick 3 then 1 and mark part of image 3. Indices start at one. Coordinates are fractions of the original image from the top left.

```json
{
  "action": "answer",
  "selected": [3, 1],
  "annotations": [
    {"index": 3, "x": 0.1, "y": 0.2, "width": 0.4, "height": 0.4, "note": "加深左边缘"}
  ]
}
```

## 跑起来 · Quick start

Go 1.27 + Node.js 24 + npm. 在仓库根目录执行。Run from the repository root.

```sh
go build -o human ./cmd/human
(cd web && npm ci && npm run build)
./human serve --web-dir web/dist
```

打开 [本机收件箱](http://127.0.0.1:8787/)，在第二个终端任选一行。首次体验无需聊天账号。
Open the [local inbox](http://127.0.0.1:8787/) and try one line in another terminal. Local requests work without a chat account. Supply your own images for the LoRA example.

```sh
./human ask "这次预览叫什么？"
./human confirm "Keep this render?" --timeout 10m
./human choose "Rank the exports" --options "PNG,JPEG,WebP" --sort
./human review lora-1.png lora-2.png lora-3.png --select 2 --annotate
./human input "补交说明或文件" --multiline --allow-file
```

| 入口 · Entry | 用法 · What happens |
| --- | --- |
| `/` | 待办按截止时间排列。断线时保留快照，重连核对后再提交。Live queue with server deadlines and reconnect checks. |
| `/r/{id}` | 单卡。放大与选择分开，框选和圈选都按外框提交。Compare images independently of selection. Use **添加区域** for keyboard entry. |
| `/history` | 组合筛选、实际投递、答复来源与 JSON。Filter by status, kind, host or acknowledged delivery. Expand the timeline and copy JSON. |
| `/channels` | 按已注册类型配置、启停和发测试卡。Tests send a real synthetic message to the saved target. They do not create a pending request. |

`--sort` 默认全排，`--select N` 限定数量，`--require-annotate` 要求至少一个有意见的区域，请保留 local 路由。用 `confirm "Review changes?" --diff change.patch --danger` 查看差异并复核风险。稍后会从原截止时间顺延。草稿只在当前页面保留。

Use `--channel local` to restrict delivery. By default, enabled channels receive new requests. `--async` returns immediately. Use `./human list`, `./human status ID` and `./human cancel ID` to manage work. A waiting command exits with 0 for an answer, 2 for rejection, 3 for expiry and 4 for cancellation. Check the persisted status before acting. Approval records a decision. The caller executes any approved operation.

## 核心与通道 · Architecture

```mermaid
flowchart LR
  CLI[human CLI] --> API[Loopback HTTP]
  MCP[MCP stdio] --> API
  Script[Script] --> API
  API <--> Core[Go core + SQLite]
  Core --> A{ChannelAdapter}
  A --> Local[local · SSE]
  Local --> Web[React console]
  Web --> API
  A --> Hook[webhook]
  Hook <--> Bridge[Your bot bridge]
  Bridge --> API
  A --> BB[BB outbound client]
  BB <-->|send and poll| Chat[BB server]
  Chat <--> Phone[Phone · quote reply]
  BB --> Core
```

每台电脑使用专用 BB 账号，主动出站发送、拉取回复。手机只需访问 BB，无需电脑公网 IP、端口映射或隧道。每个引用按消息和会话绑定，先完成的答复生效。网页遇到 409 会重新读取同一请求。精确批注在本机完成。

Each node connects outbound to BB with its own account. No public listener, port forwarding or tunnel is needed for BB. The core owns decisions and delivery records. An adapter handles transport. A later answer receives HTTP 409.

## HTTP 与 MCP · Automate it

```sh
curl -sS http://127.0.0.1:8787/api/requests \
  -H 'Content-Type: application/json' \
  -d '{"kind":"confirm","title":"Keep preview?","channels":["local"]}'
```

用返回的 ID 查询 `GET /api/requests/{id}`，或调用 `GET /api/requests/{id}/wait` 后检查状态。用 `Idempotency-Key` 去重创建。
To answer locally, POST `{"action":"approve"}` to `/api/requests/{id}/respond` with `If-Match` set to the original `updated_at`. After a timeout, read the request before retrying.

保持服务运行，把路径换成已构建的绝对路径。Keep the service running and substitute the absolute path to the binary.

**Codex** · `config.toml`

```toml
[mcp_servers.human]
command = "/absolute/path/human"
args = ["mcp"]
```

**Claude Code** · `.mcp.json`

```json
{"mcpServers":{"human":{"command":"/absolute/path/human","args":["mcp"]}}}
```

Tools · `human_ask`, `human_choose`, `human_confirm`, `human_review`, `human_input`, `human_get_status`. 长任务使用 `async: true` 后按 ID 查结果。Use async mode for long waits.

## 20 分钟接入练习 · A 20-minute bridge walkthrough

目标是跑通已有机器人与本地请求的最小闭环。准备好自己的机器人权限和同机桥接服务。Telegram、飞书、钉钉和 Discord 需自行接入。
Start with an authorized bot and a bridge running on the same computer. These platforms are examples for your own integration. Production setup depends on provider permissions.

1. **0–5 min** · 在服务环境中设置 `HUMAN_WEBHOOK_TEAM`，重启服务。在通道页添加 webhook 实例 `team`，填写接收地址和环境变量名。Configure a trusted endpoint without URL credentials, query or fragment. Supply the variable name only. Send a test card.
2. **5–10 min** · 在桥接服务校验原始请求体的 `X-Human-Signature`（`sha256=` 加 HMAC-SHA256 十六进制值）。Verify before parsing. Deduplicate by channel and sequence, handle `test` separately, then render `request.title` and numbered options. Keep the access token on the bridge.
3. **10–15 min** · 保存机器人消息 ID、会话和请求 ID 的映射。Verify the sender and conversation. On a quoted approval, POST `{"id":"…","access_token":"…","action":"approve"}` to `http://127.0.0.1:8787/api/channels/team/inbound` from the bridge.
4. **15–20 min** · 用 `./human confirm "Ship preview?" --channel team,local` 试答，再看历史。Check `answered_via`, ignore duplicate decisions and process reminders and resolutions separately.

Go 扩展可实现 [ChannelAdapter](internal/core/channel.go)，在启动时加入注册表。Declare capabilities, schema and validation, implement delivery and inbound handling, and test retry and correlation against [the built-in adapters](internal/channels). The UI consumes the registered schema. Adding new server-side field semantics may require contract changes.

## BB direct messages

Use a dedicated machine account and one trusted recipient on the same BB
server. Both modes use outbound HTTP. Keep the local API on loopback. Set
these environment variables for the service and the test command.

| Variable | Value |
| --- | --- |
| `HUMAN_BB_MODE` | `local` for a signed-in bb_client_api v2 or `server` for direct login |
| `HUMAN_BB_URL` | Origin only. Use a loopback IP and port for local mode, HTTPS for a remote server |
| `HUMAN_BB_ACCOUNT` | Dedicated eight-digit machine account |
| `HUMAN_BB_PEER` | Authorized eight-digit recipient account |
| `HUMAN_BB_CONSUMER_KEY` | Local mode only. Generate a private, stable base64url key from 32 random bytes for this installation |
| `HUMAN_BB_PASSWORD` | Server mode only. Supply through a secret manager |
| `HUMAN_BB_ORIGINALS` | Set to `1` to send original images after the numbered review and question |

Run `human channel test bb` to send a test message. Start `human serve`
with the same environment and database. BB joins the default enabled
channels. Use `--channel local` for local-only work or try
`human review a.png b.png c.png --select 2 --channel bb`.
Only use `serve --public-url https://cards.example.org` with a separately
hosted, access-controlled card viewer at `/requests/{id}`. No viewer is
served by this command.

Quote the question, overview or original. Alternatively prefix the reply
with the displayed code. In a dedicated conversation **a direct message
can answer the only pending request**. Confirm with `y`, `n` or
`later 30m`. Choose with `1,3 optional note`. Send text or attachments
for ask, or enable uploads on input with `--allow-file`. Files share an
8 MiB limit per reply. The waiting command and `human status` return
`response_json.local_paths` in message order. Treat downloaded files as
untrusted. Keep the database and adjacent `.downloads` directory private.

Use one service per database. The database pins the local consumer identity.
After an account or binding change, restore the original binding or start a
fresh database with a new dedicated key after resolving old work locally.
Unset the mode and restart to disable BB. Outstanding deliveries retain
their original destination and can resume when that configuration returns.

## 安全与验证 · Safety and verification

仅在可信单用户机器运行。回环 API 对本机进程开放，单卡地址也属于同一信任边界。不要公网转发。默认数据库在用户配置目录。保护数据库、下载目录、终端输出和附件。清除或更换签名前先核对目标，旧明文配置需重新设置，旧数据库及待投递记录不会自动清洗。通道启停影响新请求，原投递保留原目标。

Keep the loopback API private. Local processes can read and answer requests. Treat all user-supplied text and downloads as untrusted. Avoid secrets in prompts and URLs. Existing plaintext signing configurations require reconfiguration. Protect historical database copies and queued deliveries.

```sh
go vet ./...
go test -race ./...
go build -o human ./cmd/human
cd web
npm ci && npm test && npm run build
npx playwright install chromium
npm run e2e
```

浏览器测试在临时数据库上启动真实二进制，使用合成图片及本地 Mock BB。Browser tests use the built console and real CLI with a simulated BB server.

## 许可 · License

仓库尚未声明开源许可证。复用、修改或再分发前请联系作者确认授权。
No open-source license has been declared. Contact the author for permission before reuse, modification or redistribution.
