# Changelog

## Unreleased · 1.0.0-rc.1

First standalone development snapshot of MCP Tunnel.

- Agent service definitions use `mcpServers` with optional `include` selections from trusted `.mcp.json` files. The old `servers` format is no longer accepted.
- One native executable for the Relay, Agent and local demo on Linux, macOS and Windows.
- Outbound WebSocket connections, scoped MCP endpoints, client grants, aliases and virtual groups.
- Embedded management console, browser-local YAML generator, read-only Relay, automatic config reload and Prometheus metrics.
- Streamable HTTP, legacy SSE and stdio upstreams with tool, prompt and resource support.
