# Changelog

## Unreleased · 1.0.0-rc.1

First standalone development snapshot of MCP Tunnel.

- Add opt-in `pathAuth` using the existing client token, ChatGPT URL export and native 2026-07-28 discovery and subscriptions across authentication methods.
- Agent service definitions use `mcpServers` with optional `include` selections from trusted `.mcp.json` files. The old `servers` format is no longer accepted.
- Optional standalone Agent builds for all six targets and standalone Relay builds with the console for Linux amd64 and arm64.
- One native executable for the Relay, Agent and local demo on Linux, macOS and Windows.
- Outbound WebSocket connections, scoped MCP endpoints, client grants, aliases and virtual groups.
- Embedded management console, browser-local configuration center with first deployment, read-only Relay, automatic config reload and Prometheus metrics.
- Streamable HTTP, legacy SSE and stdio upstreams with tool, prompt and resource support.
