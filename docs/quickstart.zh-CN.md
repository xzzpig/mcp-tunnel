# 快速开始

[首页](../README.zh-CN.md) · [English](quickstart.md) · [完整配置](configuration.zh-CN.md)

```mermaid
flowchart LR
  Client -->|Streamable HTTP · HTTPS| Relay
  Agent -->|outbound WSS| Relay
  Agent -->|stdio| Process
  Agent -->|HTTP / SSE| Server
```

## 获取开发版

当前 `dev` 分支为 `1.0.0-rc.1` 开发版。在 [Actions](https://github.com/xzzpig/mcp-tunnel/actions/workflows/ci.yaml?query=branch%3Adev) 成功运行的记录中下载 `mcp-tunnel-binaries` 构建产物。本机演示选择完整版 `mcp-tunnel-<os>-<arch>`。按系统选择 linux、darwin（macOS）或 windows，按 CPU 选择 amd64（Intel/AMD）或 arm64（含 Apple Silicon）。将文件重命名为 `mcp-tunnel` 或 `mcp-tunnel.exe`，Unix 系统执行 `chmod +x ./mcp-tunnel`。

从源码构建完整版时，请使用 [go.mod](../go.mod) 指定的 Go 版本，并安装 Node.js 24 和 npm。首次构建或前端更新后先生成资源。预编译程序运行时无需 Node.js。Windows 用户请将输出文件名改为 `mcp-tunnel.exe`。

```sh
git clone --branch dev https://github.com/xzzpig/mcp-tunnel.git
cd mcp-tunnel
go generate ./...
go build -o mcp-tunnel .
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

在「工具目录」中按设备、服务逐级展开，点击工具查看完整路径和输入参数。搜索设备、服务、工具或别名时会自动展开匹配分支，清空搜索后恢复原来的展开状态。下图额外连接了 `office` 设备以展示别名，默认演示只有 `home`。

![工具定义与别名](images/tools.png)

## 路由与授权

| 入口 | 演示工具名 | 范围 |
| --- | --- | --- |
| `/mcp` | `home__demo__hello` | 所有已授权设备 |
| `/mcp/home` | `demo__hello` | 指定设备 |
| `/mcp/home/demo` | `hello` | 指定服务 |
| `/mcp/groups/desk` | `home__demo__hello` | 客户端与分组授权的交集 |

规则格式为 `设备/服务/原始工具名`，每一段可使用 `*`。最后一段的 `*` 只匹配工具。若需开放服务的全部资源或提示词，分别授权 `home/demo/@resources` 或 `home/demo/@prompts`。别名只改变对外名称。[示例 Relay](../examples/relay.yaml) 把 `hello` 改名为 `greet`，自动生成的演示配置保留 `hello`。

## 接入内网设备

单副本 Relay 放在 HTTPS 入口后，透传 Authorization 头和 `/ws/` 的 WebSocket 升级请求。如需限制管理台、管理 API 和指标的访问，请[显式配置 Ingress 路径](deployment.md#kubernetes)。

1. 在登录页点击「本地生成配置」或在管理台点击「初始化网关」。确认设备能访问预填的 Relay 地址。通过端口转发打开时，将回环地址换成设备能访问的 HTTPS 地址。填写设备、客户端和服务名，选 HTTP、SSE、stdio 或引用已有 `.mcp.json`。
2. 把 `relay.yaml` 以只读方式挂载给 Relay，将 `agent.yaml` 交给内网设备。也可用 `mcp-tunnel key` 分别生成密钥，参考 [Relay](../examples/relay.yaml) 与 [Agent](../examples/agent.yaml) 示例配置。两端设备名和设备密钥必须一致，MCP 客户端仅使用自己的 token。
3. 内网设备推荐下载[独立 Agent](deployment.md#builds)，重命名为 `mcp-tunnel-agent` 并赋予执行权限。以下命令适用于独立版。使用完整版时保留上文的 `agent` 子命令，并在校验时指定 `-mode agent`。

```sh
./mcp-tunnel-agent validate -config agent.yaml
./mcp-tunnel-agent -config agent.yaml
```

设备、客户端、权限和分组统一在文件中管理。两端每 3 秒检查配置，加载失败保留旧值。管理台支持查看状态、启停服务和手动重载。详见[部署](deployment.md)与[热重载](operations.md)。

已部署网关可在[配置中心](center.zh-CN.md)按在线工具目录分配权限、导入原始文件并导出变更。

### 配置多个服务

为每个服务分别选择工具、资源和提示词。HTTP 和 SSE 可填写请求头，stdio 可填写环境变量，均用字符串键值组成的 JSON 对象。点击「继续添加服务」保存当前项，填写下一项。只生成已添加项时，最后的服务名留空。

「使用已有密钥」可分别指定管理、设备和客户端密钥。留空的密钥在每次生成时随机创建，生成器不会自动使用登录密钥。所有操作只在浏览器本地完成，关闭生成器会清空内容。

点击「生成配置」后可复制或下载 `relay.yaml`、`agent.yaml` 和客户端 `.mcp.json`。客户端文件只含客户端凭据，可合并到支持 HTTP 及请求头的客户端配置。它与 Agent 引用的上游文件用途不同，请勿覆盖现有文件。手动编辑 YAML 不会同步修改另外两份文件。请妥善保管含明文密钥的下载文件。

![浏览器本地配置生成器](images/generator.png)

引用文件时，填写 Agent 主机上的路径和原始服务名。生成器会写入 `only` 列表，并自动为 Relay 授权加上服务前缀，不会上传文件。详见[配置参考](configuration.zh-CN.md#agent)。生成的 Relay 监听所有网卡，启动前请限制访问范围。
