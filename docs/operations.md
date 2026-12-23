# Operations · 运维手册

## Configuration · 配置

Both roles read YAML or JSON with lower-case field names. Unknown fields fail validation. Use `mcp-tunnel key` for each static key (at least 32 characters, unique across roles). The admin key, client keys and agent keys have separate purposes. Store credentials outside version control. Protect the configuration files with OS permissions.

两端支持小写字段的 YAML 和 JSON。用 `mcp-tunnel key` 为各角色生成不同的密钥，至少 32 个字符。管理密钥只用于控制台、管理接口与指标。服务账号只需读取配置，勿提交版本库。

| Field | Behavior |
| --- | --- |
| Relay `listen` | Default 127.0.0.1:3000. Changes require a process restart. |
| `agents`, `clients`, `groups`, `aliases` | [Static example](../examples/relay.yaml). File entries are read-only in the UI. Names use up to 48 ASCII letters, digits, dots or hyphens, starting with a letter or digit. Device ID `groups` is reserved. |
| Agent `relay`, `name`, `token` | HTTPS base URL, device ID, device key. Plain HTTP is accepted only for a loopback host. |
| `servers.*.command`, `dir`, `env` | Executable with arguments as an array, optional working directory and explicit environment. Only a small set of system variables is inherited. Use absolute paths for background services. |
| `servers.*.url`, `headers`, `sse` | Streamable HTTP by default. Set `sse: true` for a legacy SSE endpoint. Redirects are disabled. |
| `timeout`, `concurrency` per server | Default 2m and 8. Timeout includes waiting for a slot. Use 1 for desktop control. |
| `callbacks` per server | Default false. Enable only for trusted services and compatible clients that can handle sampling and elicitation. |
| `TUNNEL_LOG_LEVEL` | DEBUG, INFO, WARN or ERROR. Logs use JSON on stderr. |

Use `${VARIABLE}` in credentials, headers, command arguments, service environment, URLs, paths or listener settings. Missing or empty referenced values prevent startup. Validate with `mcp-tunnel validate -mode relay -config relay.yaml` or `-mode agent`. The [editor schema](../examples/config.schema.json) is a convenience. Runtime validation also checks IDs, rules and credentials.

### Reload · 热重载

Both roles reopen the configured path every three seconds. Validate first and replace files atomically. Invalid updates keep the previous configuration. A valid Agent change restarts its workers. Relay also accepts SIGHUP on Unix or authenticated `POST /api/config/reload`. Device key changes disconnect those devices. Client credentials, grants and group changes invalidate affected sessions. Restart for listener or environment changes. The last 200 calls live in memory. Collect stderr externally for durable logs. Only the explicit `init` command creates demo files. Upstream programs can have their own storage needs.

两端每 3 秒重新打开配置路径，建议先校验再原子替换。错误配置保留旧值。Agent 配置变更会重启全部本机服务。Relay 也支持 Unix SIGHUP 和管理台手动重载。设备密钥变动会断开对应设备，客户端密钥、授权或分组变动会使相关会话失效。监听地址或环境变量变更需重启。最近 200 条调用记录保存在内存中，持久日志请从 stderr 外部采集。仅显式运行 `init` 会创建演示文件。上游程序可能自行写入文件。

## Network and identity · 网络与认证

Expose only /mcp and its subpaths, /ws/ for WebSocket upgrades, and /.well-known/ for discovery over HTTPS. Preserve Authorization, Mcp-Session-Id and MCP-Protocol-Version. Disable response buffering for SSE. Use a proxy idle timeout above the 20-second heartbeat. Restrict /, /api and /metrics to your management network. Limit requests at the ingress. Keep one replica. WebSocket frames are limited to 64 MiB including JSON and base64 overhead.

公网仅开放上述 MCP、隧道与发现路径，管理端口走内网。禁止缓存流式响应。设备密钥丢失时请在两端更换。避免两个 Agent 同时使用同一设备名。修改权限会关闭已有客户端会话，请重新连接。

Optional external identity provider configuration for the Relay follows. Supply a signed JWT issued for the gateway's dedicated audience. The provider must expose OIDC discovery and keys. The Relay verifies issuer, audience, expiry and signature, and matches the subject to `users`. Configure the provider to issue tokens appropriate to this resource. The gateway does not issue OAuth tokens, broker browser login, register clients or introspect opaque tokens. Check compatibility with the actual provider and client before deployment.

```yaml
oidc:
  issuer: https://id.example.org
  public: https://mcp.example.org
  audience: mcp-tunnel-api
  users:
    user-123: ["home/demo/hello"]
```

可选 OIDC 接入要求客户端从外部身份服务获取面向网关的签名 JWT，按 sub 映射权限。请使用网关独立的 audience。旧版的浏览器登录代理、动态注册和令牌签发未移植。静态密钥模式无需身份服务。

## Management API · 管理 API

Use a Bearer admin key except for the probes. The dashboard omits credentials.

| Method | Path | Purpose |
| --- | --- | --- |
| GET | /healthz, /readyz | Process and HTTP readiness, independent of Agent connectivity |
| GET | /metrics | Prometheus counts and aggregate duration |
| GET | /api | Complete dashboard |
| GET | /api/agents, /api/agents/{id}, /api/servers, /api/tools | Devices, health and original tool definitions |
| GET | /api/clients, /api/users, /api/groups, /api/aliases, /api/logs | Policies, names and last 200 calls |
| POST | /api/agents/{id}/restart | Restart all services on a device |
| POST | /api/agents/{id}/servers/{service}/{op} | Request start, stop or restart, then check status |
| POST | /api/config/reload | Read and validate the Relay configuration |

## Sessions and recovery · 会话与恢复

An Agent maintains a discovery connection for each service. Calls use a separate upstream session per downstream MCP session and service. For stdio, this means one discovery process plus a process per active client session. A server must allow multiple instances. Active upstream sessions have a limit of 64 per service. The Relay expires idle sessions after 15 minutes. Workers reclaim abandoned sessions after 20 minutes. Stateless clients cannot expect persistent state across requests.

Agent 的发现连接独立于业务会话。stdio 服务需允许多实例，单实例桌面应用建议通过本地 HTTP MCP 接入并将并发设为 1。隧道掉线后按 1 至 30 秒退避重连，上游进程继续运行。断线中的调用可能已经执行，网关不自动重放。上游进程崩溃后原有内存状态不可恢复。目录通过变更通知及 45 秒定期刷新更新，单一类型上限为每服务 10,000 条。工具名最长 128 个 ASCII 字母、数字、下划线、点或短横线，超长可用别名或服务级路径。授权 @resources 将开放该服务的全部资源 URI，包括模板。

## Deployment · 部署

### Test the dev image · 测试开发镜像

For a new deployment, use this command to open the generator at http://127.0.0.1:3000/ with a temporary admin key. Select **本地生成配置** and download the files. Stop the temporary container with Ctrl+C.

首次使用可运行下面的临时容器，打开管理台点击「本地生成配置」，下载配置后按 Ctrl+C 停止。正式部署使用生成文件中的管理密钥。

```sh
docker run --rm --read-only -p 127.0.0.1:3000:3000 \
  -e ADMIN_KEY="$(openssl rand -hex 32)" ghcr.io/xzzpig/mcp-tunnel:dev
```

Place the complete Relay file at `./config/relay.yaml` with `listen: 0.0.0.0:3000`. Allow container UID 65532 to read it. Keep the Agent configuration on the private device. Mount the directory so that atomic replacements become visible.

将完整配置放在 `./config/relay.yaml`，监听 `0.0.0.0:3000`，确保容器 UID 65532 可读。仅挂载 Relay 配置目录，便于原子替换。Agent 配置留在内网设备。

```sh
docker run --rm --read-only -p 127.0.0.1:3000:3000 \
  -v "$PWD/config:/config:ro" ghcr.io/xzzpig/mcp-tunnel:dev \
  relay -config /config/relay.yaml
```

### Build locally · 本地构建

On Linux, run `./scripts/build.sh` to compile six CGO-free binaries with checksums. The script uses the host CA bundle for the container. Set SSL_CERT_FILE to a trusted public CA bundle if necessary. GitHub Actions builds artifacts on pushes. Successful pushes to `dev` refresh `ghcr.io/xzzpig/mcp-tunnel:dev`. A pushed `v*` tag publishes its own image and a GitHub Release. The development tag moves, so use a digest for reproducible deployments.

```sh
./scripts/build.sh
docker compose up --build -d
```

### Kubernetes

Create the Secret below for [K3s](../deploy/k3s.yaml) or [Helm](../deploy/chart). Adjust host and TLS Secret before installation. Mount the whole directory without `subPath` for Secret or ConfigMap updates. Kubernetes projection takes additional time. Keep plaintext keys out of ConfigMaps. Repeat the first command to update the Secret.

K3s 和 Helm 均使用包含完整 `relay.yaml` 的 Secret。先调整域名并创建 TLS 证书。更新时重新执行第一条命令，等待 Kubernetes 同步挂载目录。Secret 和 ConfigMap 均应挂载整个目录，避免使用 `subPath`。明文密钥请仅放入 Secret。

```sh
kubectl create secret generic mcp-tunnel-config --from-file=relay.yaml=./config/relay.yaml --dry-run=client -o yaml | kubectl apply -f -
helm upgrade --install mcp-tunnel deploy/chart --set host=mcp.example.org
kubectl port-forward service/mcp-tunnel 3000:3000
```

Compose 默认只监听本机，容器以 UID 65532 运行。K3s 安装前请准备可拉取的镜像、配置 Secret和 TLS 证书。通过端口转发访问控制台。Linux 的 [systemd](../deploy/mcp-tunnel-agent.service) 示例需要 mcp-tunnel 用户和可读的配置。macOS 的 [LaunchAgent](../deploy/io.github.xzzpig.mcp-tunnel.agent.plist) 放入用户 LaunchAgents 目录。Windows 的 [PowerShell 脚本](../deploy/agent.ps1) 接受 -Binary 和 -Config 两个路径，按当前用户登录会话启动。三种模板均应先调整路径并配置本机所需的环境变量。
