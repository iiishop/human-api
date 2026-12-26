# human-api
🙋 human-api — Turn yourself into a programmable API for AI agents &amp; scripts. Standard CLI, HTTP API, MCP server &amp; chat-first (BB / Webhook) human-in-the-loop primitives.

## Run locally

With Go 1.27, run `go build ./cmd/human` and `./human serve`. The service
listens on `127.0.0.1:8787` and keeps SQLite data in your user config directory.
Use a trusted single-user machine. Local processes can read and answer requests.

```sh
./human choose "Pick a color" --options "blue,green" --async
./human list
# Set id to the returned request ID.
read -r id
./human respond "$id" --select 2
./human status "$id"
```

Omit `--async` to wait. Run `./human mcp` as a stdio server alongside the
service. The built-in channels are local, webhook and optional BB.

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
