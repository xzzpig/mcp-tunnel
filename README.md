<img src="docs/logo.svg" alt="MCP Tunnel" width="64">

# MCP Tunnel

[![CI](https://github.com/xzzpig/mcp-tunnel/actions/workflows/ci.yaml/badge.svg?branch=dev)](https://github.com/xzzpig/mcp-tunnel/actions/workflows/ci.yaml)
[![Version](https://img.shields.io/badge/version-1.0.0--rc.1-blue)](https://github.com/xzzpig/mcp-tunnel/releases)
[![MIT](https://img.shields.io/badge/license-MIT-087665)](LICENSE)

English · [简体中文](README.zh-CN.md)

Connect MCP clients to tools, resources and prompts on private networks. The Agent opens an outbound WebSocket to your Relay. Clients use Streamable HTTP over HTTPS without installing tunnel software.

The full binary runs either role. Private devices can use the [standalone Agent](docs/deployment.md#builds) without the Relay or web console. The Relay supports a read-only filesystem and needs no database. The Agent connects to stdio, Streamable HTTP and legacy SSE servers. Define `mcpServers` inline or [select services from an existing `.mcp.json`](docs/configuration.md#agent).

By default, stdio services start on demand and cache their catalogs in memory. Startup mode and idle timeout are configurable per service.

[Quick start](docs/quickstart.md) · [Configuration center](docs/center.md) · [Configuration](docs/configuration.md) · [Deployment](docs/deployment.md) · [Helm (OCI)](docs/deployment.md#kubernetes) · [Operations & API](docs/operations.md)

[Helm values example](deploy/chart/values.example.yaml) · Use `config` to let Helm create the Relay Secret or `existingSecret` to reference one.

Enable Ingress and omit `paths` to serve the console at `https://<host>/` and MCP at `https://<host>/mcp`. Configure TLS first. This also routes the admin API and metrics.

![Relay console with two connected devices](docs/images/overview.png)

For [ChatGPT on the web](docs/center.md#chatgpt), optionally set `pathAuth: true` on a dedicated client to use its token in the URL after configuring HTTPS and proxy log redaction.

## Try it locally

MCP Tunnel is in development. Download `mcp-tunnel-binaries` from a successful [dev build](https://github.com/xzzpig/mcp-tunnel/actions/workflows/ci.yaml?query=branch%3Adev). Rename the full executable for your platform (`mcp-tunnel-<os>-<arch>`) to `mcp-tunnel` and make it executable.

```sh
# Terminal 1
./mcp-tunnel init
./mcp-tunnel relay -config mcp-tunnel.local/relay.json

# Terminal 2, same directory
./mcp-tunnel agent -config mcp-tunnel.local/agent.json
```

Open the [console](http://127.0.0.1:3000/) with `admin` from `mcp-tunnel.local/relay.json`. [Call your first tool](docs/quickstart.md) or [deploy the dev image](docs/deployment.md).

## Build from source

Use the Go version in [go.mod](go.mod), Node.js 24 and npm at the repository root. The resulting binary embeds the frontend and runs without Node.js.

```sh
go generate ./...
go build -o mcp-tunnel .
```

[Measurements](docs/measurements.md) · [Contributing](CONTRIBUTING.md) · [Security](SECURITY.md) · [Changelog](CHANGELOG.md)

## Acknowledgements

[domdomegg/mcp-local-tunnel](https://github.com/domdomegg/mcp-local-tunnel) inspired the reverse tunnel design. MCP Tunnel is an independent Go implementation under the [MIT License](LICENSE).
