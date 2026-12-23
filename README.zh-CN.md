<img src="docs/logo.svg" alt="MCP Tunnel" width="64">

# MCP Tunnel

[![CI](https://github.com/xzzpig/mcp-tunnel/actions/workflows/ci.yaml/badge.svg?branch=dev)](https://github.com/xzzpig/mcp-tunnel/actions/workflows/ci.yaml)
[![Version](https://img.shields.io/badge/version-1.0.0--rc.1-blue)](https://github.com/xzzpig/mcp-tunnel/releases)
[![MIT](https://img.shields.io/badge/license-MIT-087665)](LICENSE)

[English](README.md) · 简体中文 · [运维手册](docs/operations.md) · [本地实测](docs/measurements.md)

在自托管网关上按需开放内网 MCP 工具、提示词和资源。Relay、Agent 和演示服务共用一个原生可执行文件，管理台内嵌在 Relay 中。运行网关无需安装 Node.js、Go 或数据库。自行接入的上游程序仍可能依赖各自的运行环境。

```mermaid
flowchart LR
  Client -->|Streamable HTTP · HTTPS| Relay
  Agent -->|outbound WSS| Relay
  Agent -->|stdio| Process
  Agent -->|HTTP / SSE| Server
```

首次使用可直接运行内置演示。迁移已有部署请参阅[升级说明](docs/upgrade.md)。

## 获取开发版

当前 `dev` 分支为 `1.0.0-rc.1` 开发版。在 [Actions](https://github.com/xzzpig/mcp-tunnel/actions/workflows/ci.yaml?query=branch%3Adev) 成功运行的记录中下载 `mcp-tunnel-binaries` 构建产物。按系统选择 linux、darwin（macOS）或 windows，按 CPU 选择 amd64（Intel/AMD）或 arm64（含 Apple Silicon）。将文件重命名为 `mcp-tunnel` 或 `mcp-tunnel.exe`，Unix 系统执行 `chmod +x ./mcp-tunnel`。

从源码构建时，请使用 [go.mod](go.mod) 指定的 Go 版本。Windows 用户请将输出文件名改为 `mcp-tunnel.exe`。

```sh
git clone --branch dev https://github.com/xzzpig/mcp-tunnel.git
cd mcp-tunnel
go build -o mcp-tunnel .
```

## Docker 开发镜像

每次推送到 `dev` 并通过 CI 检查后，GitHub Actions 会更新 Linux amd64 和 arm64 镜像。测试前请重新拉取。启动 Relay 时请提供至少 32 个字符的 `ADMIN_KEY` 并持久化 `/data`，详见[部署说明](docs/operations.md)。

```sh
docker pull ghcr.io/xzzpig/mcp-tunnel:dev
```

## 本机快速体验

在第一个终端创建包含随机凭据的独立目录，随后启动 Relay。在 PowerShell 中请把 `./mcp-tunnel` 换成 `.\mcp-tunnel.exe`。

```sh
./mcp-tunnel init
./mcp-tunnel relay -config mcp-tunnel.local/relay.json
```

在同一工作目录打开第二个终端，启动 Agent。

```sh
./mcp-tunnel agent -config mcp-tunnel.local/agent.json
```

1. 打开[管理台](http://127.0.0.1:3000/)，输入 `mcp-tunnel.local/relay.json` 中的 `admin` 值。确认设备与服务页中的 `home/demo` 已上线。
2. 在 MCP 客户端选择 Streamable HTTP，地址填 `http://127.0.0.1:3000/mcp/home/demo`。请求头为 `Authorization: Bearer <key>`，将 `<key>` 换成同一文件中的 `clients.assistant.token`。不要给客户端分发管理密钥或设备密钥。
3. 用空参数 `{}` 调用 `hello`，应收到 `Hello from the private network`。在两个终端分别按 Ctrl+C 即可停止。演示配置记录了可执行文件的绝对路径，移动文件后需同步更新。

## 路由与授权

| 入口 | 演示工具名 | 范围 |
| --- | --- | --- |
| `/mcp` | `home__demo__hello` | 所有已授权设备 |
| `/mcp/home` | `demo__hello` | 指定设备 |
| `/mcp/home/demo` | `hello` | 指定服务 |
| `/mcp/groups/desk` | `home__demo__hello` | 客户端与分组授权的交集 |

规则格式为 `设备/服务/原始工具名`，每一段可使用 `*`。最后一段的 `*` 只匹配工具。若需开放服务的全部资源或提示词，分别授权 `home/demo/@resources` 或 `home/demo/@prompts`。别名只改变对外名称。[示例 Relay](examples/relay.yaml) 把 `hello` 改名为 `greet`，自动生成的演示配置保留 `hello`。

## 配对内网设备

在 HTTPS 入口后部署单副本 Relay，透传 Authorization 头和 `/ws/` 的 WebSocket 升级请求。管理台、管理 API 和指标仅对私网开放。在「设备与服务 → 配对设备」生成配对码，在内网设备上使用相同的设备名执行以下命令，五分钟内输入一次性配对码。

```sh
./mcp-tunnel pair -name office -relay https://mcp.example.com -config office.local.yaml
```

配对命令写入 YAML 兼容的 JSON，不会覆盖已有文件。参考 [Agent 示例](examples/agent.yaml)填写 `servers`，再校验并启动。在「客户端与权限」签发客户端密钥，只授权需要的工具。

```sh
./mcp-tunnel validate -mode agent -config office.local.yaml
./mcp-tunnel agent -config office.local.yaml
```

## 部署与开发

- [Compose](compose.yaml) · [K3s](deploy/k3s.yaml) · [Helm](deploy/chart) · [systemd](deploy/mcp-tunnel-agent.service) · [launchd](deploy/io.github.xzzpig.mcp-tunnel.agent.plist) · [Windows](deploy/agent.ps1)
- [配置 Schema](examples/config.schema.json) · [运维说明和已知限制](docs/operations.md) · [自动构建](.github/workflows/ci.yaml)
- `go vet ./...` · `go test -race ./...` · `go test -bench . -benchmem` · `./scripts/build.sh`

[CHANGELOG](CHANGELOG.md) · [CONTRIBUTING](CONTRIBUTING.md) · [SECURITY](SECURITY.md)

## 致谢

项目灵感来自 [domdomegg/mcp-local-tunnel](https://github.com/domdomegg/mcp-local-tunnel)。本项目使用 Go 独立实现，采用 [MIT 许可证](LICENSE)。
