# Quick start

[Home](../README.md) · [简体中文](quickstart.zh-CN.md) · [Configuration](configuration.md)

```mermaid
flowchart LR
  Client -->|Streamable HTTP · HTTPS| Relay
  Agent -->|outbound WSS| Relay
  Agent -->|stdio| Process
  Agent -->|HTTP / SSE| Server
```

## Get the development build

The `dev` branch tracks `1.0.0-rc.1`. Get the matching binary from the `mcp-tunnel-binaries` artifact of a successful [Actions run](https://github.com/xzzpig/mcp-tunnel/actions/workflows/ci.yaml?query=branch%3Adev). For the demo, select the full binary `mcp-tunnel-<os>-<arch>`. Choose linux, darwin (macOS) or windows and amd64 (Intel/AMD) or arm64 (including Apple Silicon). Rename it to `mcp-tunnel` or `mcp-tunnel.exe`. On Unix, run `chmod +x ./mcp-tunnel`.

To build the full version from source, install the Go version in [go.mod](../go.mod), Node.js 24 and npm. Generate assets before the first build and after frontend changes. Prebuilt binaries run without Node.js. On Windows use `mcp-tunnel.exe` as the output filename.

```sh
git clone --branch dev https://github.com/xzzpig/mcp-tunnel.git
cd mcp-tunnel
go generate ./...
go build -o mcp-tunnel .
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

1. Open [the console](http://127.0.0.1:3000/) and enter the `admin` value from `mcp-tunnel.local/relay.json`. Check that `home` is online. The default `demo` service shows **待发现** until the first list or call. Click **发现目录** to load it early. The console currently uses Simplified Chinese.
2. Set your MCP client to Streamable HTTP, URL `http://127.0.0.1:3000/mcp/home/demo`. Send `Authorization: Bearer <key>`, replacing `<key>` with `clients.assistant.token` from the same file. Keep the admin and device keys private.
3. Call `hello` with `{}`. Expect `Hello from the private network`. Stop each terminal with Ctrl+C. The demo records the current executable path, so update the command if you move the binary.

In **工具目录**, expand a device and service, then select a tool to see its full path and input schema. Search opens matching branches automatically. Clear the search to restore the previous tree. The screenshot includes a second device, `office`, to illustrate an alias. The local demo starts only `home`.

![Tool schema and alias](images/tools.png)

## Route and authorize

| URL | Demo tool | Scope |
| --- | --- | --- |
| `/mcp` | `home__demo__hello` | All authorized devices |
| `/mcp/home` | `demo__hello` | One device |
| `/mcp/home/demo` | `hello` | One service |
| `/mcp/groups/desk` | `home__demo__hello` | Client grants intersected with group rules |

Rules use `device/service/originalTool`. A single `*` matches a whole segment. The last `*` covers tools only. Grant `home/demo/@resources` or `home/demo/@prompts` explicitly for all resources or prompts of a service. Aliases change display names only. The [example Relay](../examples/relay.yaml) renames `hello` to `greet`. The generated demo keeps `hello`.

## Connect a private device

Run one Relay behind HTTPS. Forward Authorization and WebSocket upgrades on `/ws/`. To keep the console, management API and metrics private, set [explicit Ingress paths](deployment.md#kubernetes).

1. From the login page select **配置中心 → 网关设置 → 首次部署**. Check that the device can reach the suggested Relay address. Replace any forwarded loopback address with the public HTTPS URL. Enter the device, client and service names. Choose HTTP, SSE, stdio or an existing `.mcp.json` reference.
2. Mount `relay.yaml` read-only and deliver `agent.yaml` to the private device. Alternatively use `mcp-tunnel key` for each key and follow the [Relay](../examples/relay.yaml) and [Agent](../examples/agent.yaml) examples. Match the device name and token on both sides. Give each MCP client only its own token.
3. Download the [standalone Agent](deployment.md#builds), rename it to `mcp-tunnel-agent` and make it executable. With the full binary, keep the `agent` subcommand as above and use `validate -mode agent`.

```sh
./mcp-tunnel-agent validate -config agent.yaml
./mcp-tunnel-agent -config agent.yaml
```

Manage devices, clients, grants and groups in the file. Both roles poll every three seconds and keep the previous configuration on failure. The console shows status and supports runtime service controls and manual reload. See [deployment](deployment.md) and [reload behavior](operations.md).

For existing deployments, use the [configuration center](center.md) to select live tools and merge changes into original files.

### Configure multiple services

Use **＋ 添加服务** to add more services. Enter HTTP or SSE headers as name/value pairs. For stdio, enter arguments, environment variables and a working directory. For **引用 .mcp.json**, enter the file path on the Agent host, the original service name and an optional prefix. Each reference selects just that service and uses the prefixed name in grants. See the [configuration reference](configuration.md#agent).

Enter original tool names separated by commas. Use `*` to grant all current and future tools on a service. Check resources and prompts separately. Grant at least one permission per service.

Expand **管理、设备和客户端密钥** to replace the three randomly generated credentials. Keys stay stable within a draft. The preview hides plaintext by default. Leaving the center clears drafts. Restrict access before starting the Relay, which listens on `0.0.0.0:3000`.

Copy or download all three files from the preview. The client `.mcp.json` contains only the client token. Browsers may save it as `mcp.json`. Rename or merge it as your client requires. Keep it separate from upstream files referenced by the Agent. Protect downloads as plaintext secrets.

![First deployment in the configuration center](images/first-deploy.png)
