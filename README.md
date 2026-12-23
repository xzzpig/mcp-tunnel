<img src="docs/logo.svg" alt="MCP Tunnel" width="64">

# MCP Tunnel

[![CI](https://github.com/xzzpig/mcp-tunnel/actions/workflows/ci.yaml/badge.svg?branch=dev)](https://github.com/xzzpig/mcp-tunnel/actions/workflows/ci.yaml)
[![Version](https://img.shields.io/badge/version-1.0.0--rc.1-blue)](https://github.com/xzzpig/mcp-tunnel/releases)
[![MIT](https://img.shields.io/badge/license-MIT-087665)](LICENSE)

English · [简体中文](README.zh-CN.md) · [Operations](docs/operations.md) · [Local measurements](docs/measurements.md)

Expose selected MCP tools, prompts and resources from a private network through a self-hosted gateway. One native executable runs the Relay, the Agent and a built-in demo. The Relay serves the management console. No Node.js, Go runtime installation or database is required on the target machine. An upstream program can still require its own runtime.

```mermaid
flowchart LR
  Client -->|Streamable HTTP · HTTPS| Relay
  Agent -->|outbound WSS| Relay
  Agent -->|stdio| Process
  Agent -->|HTTP / SSE| Server
```

Start with the built-in demo or follow the [migration guide](docs/upgrade.md) for an existing deployment.

## Get the development build

The `dev` branch tracks `1.0.0-rc.1`. Get the matching binary from the `mcp-tunnel-binaries` artifact of a successful [Actions run](https://github.com/xzzpig/mcp-tunnel/actions/workflows/ci.yaml?query=branch%3Adev). Choose linux, darwin (macOS) or windows and amd64 (Intel/AMD) or arm64 (including Apple Silicon). Rename it to `mcp-tunnel` or `mcp-tunnel.exe`. On Unix, run `chmod +x ./mcp-tunnel`.

To build from source, use the Go version in [go.mod](go.mod). On Windows use `mcp-tunnel.exe` as the output filename.

```sh
git clone --branch dev https://github.com/xzzpig/mcp-tunnel.git
cd mcp-tunnel
go build -o mcp-tunnel .
```

## Development image

After a push to `dev` passes CI, GitHub Actions updates the Linux amd64 and arm64 image. Pull again before testing. The Relay runs with a read-only filesystem. [Migrate old state](docs/upgrade.md) before replacing an existing deployment.

```sh
docker pull ghcr.io/xzzpig/mcp-tunnel:dev
```

## Run the local demo

In the first terminal, create a new private directory with randomly generated credentials and start the Relay. In PowerShell, use `.\mcp-tunnel.exe` in place of `./mcp-tunnel`.

```sh
./mcp-tunnel init
./mcp-tunnel relay -config mcp-tunnel.local/relay.json
```

Start the Agent in a second terminal in the same working directory.

```sh
./mcp-tunnel agent -config mcp-tunnel.local/agent.json
```

1. Open [the console](http://127.0.0.1:3000/) and enter the `admin` value from `mcp-tunnel.local/relay.json`. Check that `home/demo` is online. The console currently uses Simplified Chinese.
2. Set your MCP client to Streamable HTTP, URL `http://127.0.0.1:3000/mcp/home/demo`. Send `Authorization: Bearer <key>`, replacing `<key>` with `clients.assistant.token` from the same file. Keep the admin and device keys private.
3. Call `hello` with `{}`. Expect `Hello from the private network`. Stop each terminal with Ctrl+C. The demo records the current executable path, so update the command if you move the binary.

## Route and authorize

| URL | Demo tool | Scope |
| --- | --- | --- |
| `/mcp` | `home__demo__hello` | All authorized devices |
| `/mcp/home` | `demo__hello` | One device |
| `/mcp/home/demo` | `hello` | One service |
| `/mcp/groups/desk` | `home__demo__hello` | Client grants intersected with group rules |

Rules use `device/service/originalTool`. A single `*` matches a whole segment. The last `*` covers tools only. Grant `home/demo/@resources` or `home/demo/@prompts` explicitly for all resources or prompts of a service. Aliases change display names only. The [example Relay](examples/relay.yaml) renames `hello` to `greet`. The generated demo keeps `hello`.

## Connect a private device

Run one Relay behind HTTPS. Forward Authorization and WebSocket upgrades on `/ws/`. Keep the console, management API and metrics private.

1. Select **本地生成配置** in the console. Enter the gateway URL, device, internal HTTP MCP endpoint and tool names. The browser generates two editable YAML files locally with three fresh keys. Protect the downloads and merge changes manually for existing installations.
2. Mount `relay.yaml` read-only and deliver `agent.yaml` to the private device. Alternatively use `mcp-tunnel key` for each key and follow the [Relay](examples/relay.yaml) and [Agent](examples/agent.yaml) examples. Match the device name and token on both sides. Give each MCP client only its own token.
3. On the private device run the following commands.

```sh
./mcp-tunnel validate -mode agent -config agent.yaml
./mcp-tunnel agent -config agent.yaml
```

Manage devices, clients, grants and groups in the file. Both roles poll every three seconds and keep the previous configuration on failure. The console shows status and supports runtime service controls and manual reload. See [operations](docs/operations.md).

## Deployment and development

- [Compose](compose.yaml) · [K3s](deploy/k3s.yaml) · [Helm](deploy/chart) · [systemd](deploy/mcp-tunnel-agent.service) · [launchd](deploy/io.github.xzzpig.mcp-tunnel.agent.plist) · [Windows](deploy/agent.ps1)
- [Configuration schema](examples/config.schema.json) · [Operations and limitations](docs/operations.md) · [CI](.github/workflows/ci.yaml)
- `go vet ./...` · `go test -race ./...` · `go test -bench . -benchmem` · `./scripts/build.sh`

[CHANGELOG](CHANGELOG.md) · [CONTRIBUTING](CONTRIBUTING.md) · [SECURITY](SECURITY.md)

## Acknowledgements

[domdomegg/mcp-local-tunnel](https://github.com/domdomegg/mcp-local-tunnel) inspired the reverse tunnel design. MCP Tunnel is an independent Go implementation under the [MIT License](LICENSE).
