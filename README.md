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
service. The built-in channels are local and webhook. BB is planned.
