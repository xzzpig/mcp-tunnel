# Operations · 运维手册

## Configuration · 配置

Both roles read YAML or JSON with lower-case field names. Unknown fields fail validation. Use `mcp-tunnel key` for each static key (at least 32 characters, unique across roles). The admin key, client keys and agent keys have separate purposes. Store credentials outside version control. Protect the configuration and state directory with OS permissions.

两端支持小写字段的 YAML 和 JSON。用 `mcp-tunnel key` 为各角色生成不同的密钥，至少 32 个字符。管理密钥只用于控制台、管理接口与指标。配置和状态文件仅允许服务账号读写，勿提交版本库。

| Field | Behavior |
| --- | --- |
| Relay `listen`, `state` | Default 127.0.0.1:3000 and the configuration filename with .state.json appended. Changes require a process restart. |
| `agents`, `clients`, `groups`, `aliases` | [Static example](../examples/relay.yaml). File entries are read-only in the UI. Names use up to 48 ASCII letters, digits, dots or hyphens, starting with a letter or digit. Device ID `groups` is reserved. |
| Agent `relay`, `name`, `token` | HTTPS base URL, device ID, device key. Plain HTTP is accepted only for a loopback host. |
| `servers.*.command`, `dir`, `env` | Executable with arguments as an array, optional working directory and explicit environment. Only a small set of system variables is inherited. Use absolute paths for background services. |
| `servers.*.url`, `headers`, `sse` | Streamable HTTP by default. Set `sse: true` for a legacy SSE endpoint. Redirects are disabled. |
| `timeout`, `concurrency` per server | Default 2m and 8. Timeout includes waiting for a slot. Use 1 for desktop control. |
| `callbacks` per server | Default false. Enable only for trusted services and compatible clients that can handle sampling and elicitation. |
| `TUNNEL_LOG_LEVEL` | DEBUG, INFO, WARN or ERROR. Logs use JSON on stderr. |

Use `${VARIABLE}` in credentials, headers, command arguments, service environment, URLs, paths or listener settings. Missing or empty referenced values prevent startup. Validate with `mcp-tunnel validate -mode relay -config relay.yaml` or `-mode agent`. The [editor schema](../examples/config.schema.json) is a convenience. Runtime validation also checks IDs, rules and credentials.

Agent 每三秒检查配置，合法变更会重启本机全部服务并重连，错误配置保留旧值。Relay 使用控制台「重新加载配置」或 POST /api/config/reload。重载成功后设备重连，旧会话和未兑换配对码失效。修改进程环境变量需要重启进程。管理台修改的设备、客户端、分组写入状态文件，凭据只存摘要。备份时同时保留静态配置与状态文件。

The Agent polls its file every three seconds and restarts its workers on valid changes. Relay reload is explicit and disconnects devices, invalidates sessions and clears pending codes. Invalid changes retain the current configuration. Restart to change process environment variables. Back up the static config and the state file. The latter stores hashes of issued credentials and the editable policies.

## Network and identity · 网络与认证

Expose only /mcp and its subpaths, /ws/ for WebSocket upgrades, /pair for enrollment and /.well-known/ for discovery over HTTPS. Preserve Authorization, Mcp-Session-Id and MCP-Protocol-Version. Disable response buffering for SSE. Use a proxy idle timeout above the 20-second heartbeat. Restrict /, /api and /metrics to your management network. Limit requests at the ingress. Keep one replica and a persistent, writable state directory. WebSocket frames are limited to 64 MiB including JSON and base64 overhead.

公网仅开放上述 MCP、隧道、配对与发现路径，管理端口走内网。禁止缓存流式响应。配对码绑定设备名，五分钟内可使用一次。设备配置含明文设备密钥，丢失后请撤销旧设备再配对。避免两个 Agent 同时使用同一设备名。修改权限会关闭已有客户端会话，请重新连接。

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

Use a Bearer admin key except for the probes and one-time pairing exchange. The keys shown upon issuance cannot be retrieved again.

| Method | Path | Purpose |
| --- | --- | --- |
| GET | /healthz, /readyz | Process and HTTP readiness, independent of Agent connectivity |
| GET | /metrics | Prometheus counts and aggregate duration |
| GET | /api | Complete dashboard |
| GET | /api/agents, /api/agents/{id}, /api/servers, /api/tools | Devices, health and original tool definitions |
| GET | /api/clients, /api/groups, /api/aliases, /api/logs | Policies, names and last 200 calls |
| POST | /api/agents/{id}/restart | Restart all services on a device |
| POST | /api/agents/{id}/servers/{service}/{op} | Request start, stop or restart, then check status |
| POST | /api/config/reload | Read and validate the Relay configuration |
| POST | /api | JSON with action, name and optional allow or service |

Supported actions include `pair`, `remove-agent`, `issue`, `rotate`, `policy`, `remove-client`, `group`, `remove-group`, `start`, `stop` and `restart`. For example, send the following JSON to POST /api to issue a restricted key.

```json
{"action":"issue","name":"viewer","allow":["home/demo/hello"]}
```

## Sessions and recovery · 会话与恢复

An Agent maintains a discovery connection for each service. Calls use a separate upstream session per downstream MCP session and service. For stdio, this means one discovery process plus a process per active client session. A server must allow multiple instances. Active upstream sessions have a limit of 64 per service. The Relay expires idle sessions after 15 minutes. Workers reclaim abandoned sessions after 20 minutes. Stateless clients cannot expect persistent state across requests.

Agent 的发现连接独立于业务会话。stdio 服务需允许多实例，单实例桌面应用建议通过本地 HTTP MCP 接入并将并发设为 1。隧道掉线后按 1 至 30 秒退避重连，上游进程继续运行。断线中的调用可能已经执行，网关不自动重放。上游进程崩溃后原有内存状态不可恢复。目录通过变更通知及 45 秒定期刷新更新，单一类型上限为每服务 10,000 条。工具名最长 128 个 ASCII 字母、数字、下划线、点或短横线，超长可用别名或服务级路径。授权 @resources 将开放该服务的全部资源 URI，包括模板。

## Deployment · 部署

### Test the dev image · 测试开发镜像

Set and retain a random `ADMIN_KEY` of at least 32 characters in the host environment. If the package is private, authenticate to GHCR before pulling. The following command binds the console to loopback and preserves state in a named volume.

请先在环境中设置并妥善保存至少 32 位的随机管理密钥 `ADMIN_KEY`。私有包需要先登录 GHCR。每次更新镜像后需重新创建容器，复用原来的密钥和数据卷。

```sh
docker run -d --pull=always --name mcp-tunnel-dev \
  -e ADMIN_KEY -p 127.0.0.1:3000:3000 \
  -v mcp-tunnel-dev-data:/data ghcr.io/xzzpig/mcp-tunnel:dev
```

### Build locally · 本地构建

On Linux, run `./scripts/build.sh` to compile six CGO-free binaries with checksums. The script uses the host CA bundle for the container. Set SSL_CERT_FILE to a trusted public CA bundle if necessary. GitHub Actions builds artifacts on pushes. Successful pushes to `dev` refresh `ghcr.io/xzzpig/mcp-tunnel:dev`. A pushed `v*` tag publishes its own image and a GitHub Release. The development tag moves, so use a digest for reproducible deployments.

```sh
./scripts/build.sh
export ADMIN_KEY="$(./bin/mcp-tunnel-linux-amd64 key)"
docker compose up --build -d
```

Persist ADMIN_KEY in your secret manager before replacing the container. Compose binds loopback and uses a named volume at /data. For K3s, create a Secret called mcp-tunnel-admin with key ADMIN_KEY. Provide a TLS Secret called mcp-tunnel-tls and use an image your cluster can pull. Override image and host before applying the [static manifest](../deploy/k3s.yaml) or install the [Helm chart](../deploy/chart).

```sh
helm upgrade --install mcp-tunnel deploy/chart --set host=mcp.example.org --set image="$TUNNEL_IMAGE"
kubectl port-forward service/mcp-tunnel 3000:3000
```

Compose 默认只监听本机，容器以 UID 65532 运行。K3s 安装前请准备可拉取的镜像、持久卷存储类、管理密钥和 TLS 证书。通过端口转发访问控制台。Linux 的 [systemd](../deploy/mcp-tunnel-agent.service) 示例需要 mcp-tunnel 用户和可读的配置。macOS 的 [LaunchAgent](../deploy/io.github.xzzpig.mcp-tunnel.agent.plist) 放入用户 LaunchAgents 目录。Windows 的 [PowerShell 脚本](../deploy/agent.ps1) 接受 -Binary 和 -Config 两个路径，按当前用户登录会话启动。三种模板均应先调整路径并配置本机所需的环境变量。
