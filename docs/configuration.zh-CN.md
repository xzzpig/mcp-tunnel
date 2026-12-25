# 配置参考

[首页](../README.zh-CN.md) · [English](configuration.md) · [部署](deployment.md) · [运维](operations.md)

[Relay](#relay) · [权限与路由](#权限与路由) · [OIDC](#oidc) · [Agent](#agent) · [CLI](#cli)

## 文件格式与密钥

每个进程使用一份配置。文件为单个 YAML 文档或 JSON 对象，字段名区分大小写。未知字段、重复的 YAML 键和多文档会导致校验失败。[JSON Schema](../examples/config.schema.json) 用于编辑器提示，部署前请用实际程序校验。

每把密钥单独运行一次 `./mcp-tunnel key`，输出 64 位随机十六进制字符串。Relay 的管理、设备和客户端密钥各自至少 32 字节，不能重复。配置文件和配置中心下载内容均需保密。

```sh
export ADMIN_KEY="$(./mcp-tunnel key)"
export DEVICE_KEY="$(./mcp-tunnel key)"
export CLIENT_KEY="$(./mcp-tunnel key)"
./mcp-tunnel validate -mode relay -config examples/relay.yaml
./mcp-tunnel validate -mode agent -config examples/agent.yaml
```

以上命令用于本机试用，正式部署时请分别给进程注入所需变量。`${NAME}` 可以嵌入字符串，从进程环境中展开一次。变量名须匹配 `[A-Za-z_][A-Za-z0-9_]*`。变量未定义或为空会导致校验失败，程序不会自动读取 `.env`。

支持展开的字段包括各类密钥、`listen`、`relay`、OIDC 的 issuer、audience 和 public，以及服务 URL、命令及参数、工作目录、请求头值和环境变量值。设备名等标识符、授权规则、别名、映射键、时长、数字和布尔值不展开。

## Relay

[下载示例](../examples/relay.yaml)。以下配置允许一个客户端使用演示服务，并通过 `desk` 分组单独开放一个工具。

```yaml
listen: 127.0.0.1:3000
admin: ${ADMIN_KEY}
agents:
  home: ${DEVICE_KEY}
clients:
  assistant:
    token: ${CLIENT_KEY}
    allow:
      - home/demo/hello
      - home/demo/@resources
      - home/demo/@prompts
groups:
  desk:
    - home/demo/hello
aliases:
  home/demo/hello: greet
```

| 字段 | 类型 | 必填条件与行为 |
| --- | --- | --- |
| `listen` | 字符串 | 默认 `127.0.0.1:3000`。容器经可信代理对外时可用 `0.0.0.0:3000`。修改需重启。 |
| `admin` | 字符串 | 必填。用于管理台、管理 API 和指标的 Bearer 密钥。 |
| `agents.<device>` | 字符串 | 设备密钥，须与 Agent 的 `token` 一致。未配置时不接受设备连接。 |
| `clients.<id>.token` | 字符串 | 每个静态客户端必填。调用 MCP 时发送 `Authorization: Bearer <token>`。 |
| `clients.<id>.pathAuth` | 布尔值 | 默认 `false`。开启后也接受 URL 中的客户端令牌，环境变量展开后的令牌须符合 `^[A-Za-z0-9_-]{32,128}$`。 |
| `clients.<id>.allow` | 字符串数组 | 允许访问的项目。建议显式设置，空数组或省略时均无权限。 |
| `groups.<id>` | 字符串数组 | 可选。仅用于对应分组入口的附加过滤条件。 |
| `aliases.<device/service/tool>` | 字符串 | 可选。使用精确路径，在添加命名空间前替换原始工具名。 |
| `oidc` | 对象 | 可选。外部 JWT 验证见 [OIDC](#oidc)。 |

设备、客户端、分组和服务 ID 区分大小写，长度 1 至 48，仅支持 ASCII 字母、数字、点和短横线，首字符必须为字母或数字。服务 ID 从第二个字符起也可用下划线。设备名 `groups` 已保留。同一设备名只运行一个 Agent。

## 权限与路由

规则固定为 `设备/服务/原始名称` 三段，命中任意一条即允许。每段均可单独写成 `*`，不支持部分通配符和拒绝规则。设置别名后仍使用原名授权。

| 规则 | 授权范围 |
| --- | --- |
| `home/demo/hello` | 仅一个工具 |
| `home/*/*` | home 设备上的所有工具，包括后续新增服务 |
| `*/demo/@resources` | 所有名为 demo 的服务的全部资源和模板 |
| `home/demo/@prompts` | 一个服务的全部提示词 |

末段的 `*` 只匹配工具。资源和提示词必须分别授权。YAML 中以 `*` 开头的规则要加引号。分组取调用方权限与分组规则的交集，无法提升权限。分组不会限制其他入口，需要强制执行的限制请直接写入调用方的授权。

| 入口 | 上述 YAML 中的工具名 | 范围 |
| --- | --- | --- |
| `/mcp` | `home__demo__greet` | 全部授权 |
| `/mcp/home` | `demo__greet` | 一台设备 |
| `/mcp/home/demo` | `greet` | 单个服务 |
| `/mcp/groups/desk` | `home__demo__greet` | 仅 `hello`，不含资源或提示词 |

`init` 演示没有别名，工具名为 `hello`。工具原名和别名仅支持 1 至 128 个 ASCII 字母、数字、下划线、点或短横线。原名无效或最终名称超过 128 个字符时工具会被跳过。对外名称冲突会报错。

## ChatGPT

在专用客户端必填的 `token` 旁设置 `pathAuth: true`。Helm 对应 `config.clients.<id>.pathAuth`。需要新令牌时可运行 `./mcp-tunnel key`。将 `https://mcp.example.org/access/<token>/mcp` 中的占位符换成实际令牌，填入 ChatGPT 服务器 URL，选择「无需身份验证」。Relay 会验证路径中的令牌。与 Bearer 入口一样，可追加 `/home`、`/home/demo` 或 `/groups/desk`。同时发送 Authorization 头会返回 400。

**链接包含 Bearer 令牌。** 持有链接的人可修改后缀或直接使用 Bearer，行使该客户端的全部权限。请按最小权限授权，并配置[代理日志脱敏](deployment.md)。无效或关闭的路径认证返回 404。设置 `pathAuth: false` 并重载后，已有 Bearer 会话继续有效。链接泄露时请轮换 `token`，使两种方式的旧凭据同时失效，并更新所有使用方。已发出的请求可能继续执行。详见[配置中心](center.zh-CN.md#chatgpt)。

## OIDC

将以下片段合并到 Relay 文件，可同时接受签名 JWT 和静态密钥。身份提供方需支持自动发现并发布签名公钥。客户端自行从外部获取令牌。Relay 校验签名、签发方、有效期和受众，不提供浏览器登录、令牌签发或不透明令牌检查。

```yaml
oidc:
  issuer: https://id.example.org
  public: https://mcp.example.org
  audience: mcp-tunnel-api
  users:
    user-123: ["home/demo/hello"]
```

| 字段 | 启用时的取值 |
| --- | --- |
| `oidc.issuer` | 身份提供方的签发地址。为空时关闭 OIDC。 |
| `oidc.public` | Relay 公网根地址，不含 `/mcp`。用于生成 `/.well-known/oauth-protected-resource` 元数据。 |
| `oidc.audience` | 网关专用受众，非空且须与令牌的 `aud` 匹配。 |
| `oidc.users.<sub>` | 以令牌的 `sub` 精确值为键，值为规则数组。未列出的主体不能登录。 |

## Agent

Relay 和上游 URL 均须包含主机名，百分号转义必须有效，显式端口范围为 1–65535。IPv4 使用四段十进制，IPv6 使用方括号。为避免浏览器和 Agent 解析到不同地址，拒绝缩写、八进制和十六进制 IPv4。

支持中文等国际化域名。若经 IDNA 映射后主机名表示数字地址，必须使用规范的 ASCII IPv4。HTTP 和 SSE 上游的用户名和密码中，非 ASCII 字符和保留分隔符应使用百分号编码，例如将 `p[ass]` 写成 `p%5Bass%5D`。查询参数会原样保留。

指定 IPv6 上游的网络接口时，可填写 `http://[fe80::1%25eth0]:8080/mcp`。`%25` 后是 Agent 所在机器上的接口名或接口编号，不能为空，支持英文字母、数字、`.`、`_`、`~` 和 `-`。Relay 和 OIDC 根地址不接受接口标识。 接口名中的百分号转义只解码一次再校验，例如 `eth%30` 表示 `eth0`。URL 中不允许未编码的 ASCII 控制字符和 DEL。

[下载演示配置](../examples/agent.yaml)。以下示例展示三种传输方式，请替换示例地址和程序路径。上面的 Relay 示例只授权了 `demo` 服务。

```yaml
name: home
relay: https://mcp.example.org
token: ${DEVICE_KEY}
mcpServers:
  demo:
    type: stdio
    command: "./mcp-tunnel"
    args: ["demo"]
    cwd: "."
    env:
      LANG: "C.UTF-8"
    tunnel:
      startup: lazy
      idleTimeout: 5m
      timeout: 30s
      concurrency: 2
  desktop:
    type: http
    url: http://127.0.0.1:8000/mcp
    headers:
      Authorization: "Bearer ${UPSTREAM_TOKEN}"
    tunnel:
      concurrency: 1
      callbacks: false
  legacy:
    type: sse
    url: http://127.0.0.1:9000/sse
```

| 字段 | 类型 | 必填条件与行为 |
| --- | --- | --- |
| `name` | 字符串 | 必填，对应 Relay 的 `agents` 中的设备 ID。每个同时运行的 Agent 使用不同名称。先连接的设备保留连接，同名重复接入返回 HTTP 409。 |
| `relay` | 字符串 | 必填，网关根地址不带 `/ws` 或 `/mcp`。Agent 自动追加 `/ws/<name>`。 使用完整 HTTPS 地址，仅 `localhost`、`127.0.0.1`、`[::1]` 支持 HTTP。不允许凭据、查询参数或片段。路径中的空格、`?`、`#` 分别写为 `%20`、`%3F`、`%23`。 |
| `token` | 字符串 | 必填，设备密钥至少 32 字节。 |
| `mcpServers` | 映射 | 内联服务定义。空目录写 `{}`。 |
| `include` | 数组 | 外部配置引用。与 `mcpServers` 至少提供一项，也可同时使用。 |

Relay 和 OIDC 地址要求 HTTPS，仅 `localhost`、`127.0.0.1` 和 `[::1]` 可以使用 HTTP。地址不能内嵌账号密码，根地址不得带查询参数或片段。

### `mcpServers.<id>` 服务字段

每个服务必须在 `command` 和 `url` 中二选一。

| 字段 | 类型 | 默认值与限制 |
| --- | --- | --- |
| `type` | 字符串 | `stdio`、`http` 或 `sse`。省略时有命令推断为 stdio，有 URL 推断为 Streamable HTTP。 |
| `command` | 字符串 | 只写可执行文件，建议使用绝对路径。 |
| `args` | 字符串数组 | 参数逐项填写，默认 `[]`，不自动调用 shell。 |
| `cwd` | 字符串 | stdio 工作目录，默认继承 Agent 的工作目录。 |
| `env` | 字符串映射 | stdio 子进程附加环境变量，默认空。 |
| `url` | 字符串 | 上游 HTTP(S) 完整地址，允许查询参数，不跟随重定向。 |
| `headers` | 字符串映射 | HTTP/SSE 上游附加请求头，默认空。名称和变量展开后的值须符合 HTTP 请求头格式。建议使用单行或 YAML 的 `|-` 避免末尾换行。 |
| `tunnel.startup` | 字符串 | 仅 stdio。默认 `lazy`，首次授权访问时加载目录。`eager` 常驻发现并每 45 秒刷新。`manual` 等待管理员启动，再按需创建业务进程。 |
| `tunnel.idleTimeout` | 时长 | 仅 stdio。业务会话空闲多久后回收，如 `5m`。默认或零值为 `20m`，不允许负值。进行中的调用和订阅不回收。 |
| `tunnel.timeout` | 时长 | 默认 `2m`，含排队时间。使用 Go 时长格式，如 `500ms`、`30s`、`1m30s`，不允许负值。 |
| `tunnel.concurrency` | 整数 | 每个服务默认 `8`，可设 1 至 4096。需要串行时设为 `1`。 |
| `tunnel.callbacks` | 布尔值 | 默认 `false`，仅为可信服务和支持采样、交互询问的客户端启用。 |

运行时超时时长或并发为零会使用默认值，建议直接省略。Agent 只继承非空的 `PATH`、`HOME`、`USERPROFILE`、`SystemRoot`、`TEMP`、`TMP` 和 `LANG`，再应用 `env`。每个活跃客户端会话独立使用一个 stdio 业务进程。回收后再次调用会创建新进程，原进程的内存状态会丢失。并发设为 1 也不会限制进程数量。

### 引用已有 .mcp.json

将 [agent-include.yaml](../examples/agent-include.yaml) 和 [示例 .mcp.json](../examples/.mcp.json) 放在同一目录。示例命令使用相对路径，请从程序所在目录启动 Agent。只选中了 `demo`，无需配置 `UPSTREAM_TOKEN`。下面是完整的 Agent 配置。

```yaml
name: home
relay: http://127.0.0.1:3000
token: ${DEVICE_KEY}
include:
  - path: ./.mcp.json
    only: ["demo"]
```

| 引用字段 | 行为 |
| --- | --- |
| `path` | 必填。支持绝对路径、相对 Agent 配置目录的路径、`~/` 和 `${VAR}`。 |
| `only` | 必填且非空，按原始服务名选择。指定的服务不存在时校验失败。显式写 `["*"]` 也会引入未来新增的服务。 |
| `exclude` | 可选，选择后按原名精确排除。 |
| `prefix` | 可选，最后直接拼接前缀。例如 `work-` 和 `demo` 对应授权 `home/work-demo/hello`，入口为 `/mcp/home/work-demo`。 |

引用多个文件时重复添加对象。最终服务 ID 重名会拒绝加载。文件必须是顶层包含 `mcpServers` 的 JSON。只校验选中的服务，选中项包含不支持的客户端专有字段时会报错。引用不会递归展开。相对命令和 `cwd` 以 Agent 进程工作目录为基准。

**只引用可信文件。** 选中的 stdio 服务可以使用 Agent 账号执行命令，Relay 授权只控制客户端访问。Agent 每 3 秒检查全部文件，有效配置变化后重启本机服务。文件缺失或无效时继续使用上次有效配置。下线服务请主动调整选择列表和授权。

## CLI

| 命令或设置 | 用途 |
| --- | --- |
| `init [-dir mcp-tunnel.local]` | 创建新目录并生成演示配置，目录已存在时失败。 |
| `key` / `version` | 输出新密钥或程序版本。 |
| `relay -config relay.yaml` | 使用只读配置启动网关。 |
| `agent -config agent.yaml` | 启动内网 Agent 及其服务。 |
| `demo` | 通过 stdio 运行内置示例服务。 |
| `validate -mode agent -config agent.yaml` | 校验本地配置，默认模式为 `relay`，不测试连通性和 OIDC 发现。 |
| `TUNNEL_LOG_LEVEL` | 进程环境变量，可选 `DEBUG`、`INFO`（默认）、`WARN`、`ERROR`。JSON 日志输出到 stderr。 |

`-config` 默认读取进程工作目录下的 `mcp-tunnel.yaml`。两端每 3 秒检查一次，配置错误时保留上次有效值。环境变量和监听地址变更需重启。详见[热重载和会话行为](operations.md)与[容器挂载](deployment.md)。
