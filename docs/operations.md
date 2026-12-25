# Operations · 运维手册

[English](../README.md) · [简体中文](../README.zh-CN.md) · [Configuration](configuration.md) · [配置参考](configuration.zh-CN.md) · [Deployment](deployment.md)

## Console · 管理台

The console stores the admin key in the current tab’s `sessionStorage` after a successful login. Refreshing revalidates it. Logout and HTTP 401 clear it. If storage is blocked, refresh requires signing in again. Use a dedicated trusted origin and log out on shared machines. **重新加载配置** runs immediately and reports the result inline.

登录验证成功后，管理密钥保存在当前标签页的 `sessionStorage` 中，刷新时自动重新验证。退出登录或收到 HTTP 401 时清除。浏览器禁用存储时，刷新需重新登录。请为管理台使用独立、可信的域名，在共享设备上主动退出。「重新加载配置」立即执行，结果直接显示在页面内。

![Console sign-in · 管理台登录](images/login.png)

## Device name conflicts · 设备名称冲突

A Relay accepts one connection per device name. A valid key with a name already connecting or online gets HTTP 409 before the WebSocket upgrade. An invalid key gets HTTP 401. The original connection stays active. The rejected Agent logs the conflict and retries with the usual exponential backoff from 1 to 30 seconds. Stop the duplicate process or give it its own name and key. After a network outage the Relay must detect the disconnect before a retry can succeed.

每个 Relay 上同一设备名只允许一条连接。设备正在握手或已在线时，使用正确密钥的同名请求在 WebSocket 升级前收到 HTTP 409，密钥错误仍返回 HTTP 401。原连接保持在线。被拒绝的 Agent 会记录设备名冲突，并按原有机制从 1 秒开始指数退避重试，最长间隔 30 秒。请停止重复进程，或为另一台设备单独配置名称和密钥。异常断网后，需要等 Relay 检测到旧连接断开，下一次重试才能接入。

## Reload · 热重载

Both roles reopen the configured path every three seconds. Validate first and replace files atomically. Invalid updates keep the previous configuration. A valid Agent change restarts all its workers. For the same Relay URL and device name, the Agent carries pending subscription loss notifications across reloads, including for removed services. Clients with active subscriptions must reconnect and resubscribe. Ordinary client connections stay open, but upstream session state is reset. Relay also accepts SIGHUP on Unix or authenticated `POST /api/config/reload`. Device key changes disconnect those devices. Client credentials, grants and group changes invalidate affected sessions. Restart for listener or environment changes. The last 200 calls live in memory. Collect stderr externally for durable logs. Only the explicit `init` command creates demo files. Upstream programs can have their own storage needs.

两端每 3 秒重新打开配置路径，建议先校验再原子替换。错误配置保留旧值。Agent 配置变更会重启全部本机服务。Relay 地址和设备名不变时，Agent 会跨重载保留未确认的订阅失效通知，包括已删除服务的通知。有订阅的客户端需重连并重新订阅，普通客户端连接保留，但上游会话状态会重置。Relay 也支持 Unix SIGHUP 和管理台手动重载。设备密钥变动会断开对应设备，客户端密钥、授权或分组变动会使相关会话失效。监听地址或环境变量变更需重启。最近 200 条调用记录保存在内存中，持久日志请从 stderr 外部采集。仅显式运行 `init` 会创建演示文件。上游程序可能自行写入文件。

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
| POST | /api/agents/{id}/servers/{service}/{op} | Request start, stop, restart or refresh (cached catalog only), then check status |
| POST | /api/config/reload | Read and validate the Relay configuration |

Control requests return success once the Agent accepts the command into its queue. Check the service catalog for completion. Repeating `start` while connecting or online leaves existing calls and sessions intact. Use `restart` to force a new connection. A full queue or missing acknowledgement returns HTTP 502. A timeout can leave the outcome unknown. Check service state before retrying.

Agent 确认命令入队后管理接口返回成功，实际执行结果请查看服务状态。连接中或在线时重复执行 `start` 不会中断现有调用和会话。需要强制重连时使用 `restart`。队列满或未收到确认时返回 HTTP 502。超时后命令可能已执行，重试前请先检查状态。

Each connection starts with `syncing: true` until the Agent finishes replaying all service catalogs. Batch actions return HTTP 409 during sync. Older Agents without the completion marker cannot enable batch actions. Starting a command from either the catalog or the results panel invalidates previous retries for the affected services. The console disables overlapping commands until a response arrives or the 15-second browser timeout expires. Missing or inconsistent reports are marked `unknown` with no retry button.

每次连接后设备都会先进入 `syncing: true` 状态。Agent 发完所有服务清单并确认同步完成前，批量操作返回 HTTP 409。旧版 Agent 不发送完成标记，需同步升级才能使用批量操作。从目录或结果面板发出命令时，管理台会立即移除受影响服务的旧重试按钮，收到回执或浏览器等待 15 秒超时前禁用冲突命令。回执丢失或矛盾时显示结果未知，不提供重试按钮。

The JSON response includes `action`, `success` and a `results` map keyed by service. Commands run in service name order within a shared 10-second budget. Rejecting one command does not abort later commands. Retry only `rejected` or `not_sent` items. Keep Agent and Relay on matching builds. Agents predating acknowledgements can execute commands without reporting success.

控制接口按服务名顺序处理，共享 10 秒预算。响应包含 `action`、`success` 和按服务名索引的 `results`。单项拒绝后继续处理其余服务。请使用相同版本的 Agent 和 Relay，旧 Agent 可能已执行命令但没有返回确认。

| Status | Meaning · 含义 |
| --- | --- |
| `accepted` | Queued · 已入队，等待实际状态更新 |
| `rejected` | Agent declined · 明确拒绝，可单独重试 |
| `unknown` | Missing confirmation · 结果未知，核实后再操作 |
| `not_sent` | Never dispatched · 未发送，可单独重试 |

## Protocol negotiation · 协议协商

Relay uses the same protocol handling for static Bearer, OIDC and opt-in path authentication. The admin API shows only the `pathAuth` flag and grants for each static client. Audit entries use `path:<client>`, `key:<client>` or `oidc:<subject>`. Sessions are isolated by identity, authentication method and endpoint.

- `2025-11-25` uses `initialize`, a session ID and SSE for notifications.
- `2026-07-28` uses `server/discover` and request-scoped POSTs. Keep the `MCP-Protocol-Version` header on each request. Each `subscriptions/listen` stream lasts until cancellation or disconnect. Wait for acknowledgement before expecting events. Use the earlier version for tools that depend on state across calls.

静态 Bearer、OIDC 和可选的路径认证共用同一套协议处理。管理 API 仅返回静态客户端授权和 `pathAuth` 开关。审计以 `path:<客户端名>`、`key:<客户端名>` 或 `oidc:<主体>` 区分身份。不同身份、认证方式和入口之间隔离会话。

- `2025-11-25` 使用 `initialize`、会话 ID 和 SSE 通知。
- `2026-07-28` 使用 `server/discover`，每次 POST 都有独立会话，请保留每个请求的 `MCP-Protocol-Version` 头。`subscriptions/listen` 以流的形式持续到取消或断开，收到确认后再等待事件。需要跨调用保留状态的工具请使用前一版本。

## Sessions and recovery · 会话与恢复

**stdio discovery.** A `lazy` service starts as `pending`. An authorized list or direct request triggers discovery within its endpoint and policy scope. A gateway-wide list can start all matching services. Use a service URL to narrow the scope. Concurrent waiters share the scan. Each Agent limits initial stdio discovery to two at a time. The first request may take longer. The Agent caches tools, prompts, resources and templates in memory and closes the discovery process. Catalogs survive tunnel reconnects but are rebuilt after an Agent restart or effective configuration change. An older Relay without the discovery handshake triggers an initial scan on connection.

**stdio 发现。** 默认 `lazy` 模式下，管理台显示「待发现」，查看管理台不会启动服务。首次授权列举或直接请求触发发现。聚合目录可能涉及全部匹配服务，可用服务级地址缩小范围。相同服务的并发请求共享一次发现。每个 Agent 最多同时初始化两个 stdio 发现进程，首次请求可能较慢。工具、提示词、资源和模板仅在内存缓存，发现完成即关闭发现进程。重连会重放目录，重启 Agent 或有效配置变化后重新建立缓存。旧 Relay 或代理未返回发现协商头时，Agent 会在连接后主动发现一次。

**Refresh.** Use **发现目录** to warm the cache or **刷新目录** to rescan without restarting business sessions. A business session's list-change notification also requests a scan. For continuously changing catalogs, use `eager` to retain the original persistent discovery behavior. HTTP and SSE keep persistent discovery. A stopped service stays stopped until started or restarted. A `manual` service starts stopped on each Agent launch.

**更新目录。** 可用「发现目录」预热，用「刷新目录」重新扫描并保留业务会话。业务进程发出的目录变更通知也会触发刷新。需要持续感知变化时设 `eager` 保留原有常驻发现行为。HTTP 和 SSE 继续常驻发现。主动停止后需显式启动或重启。`manual` 在每次 Agent 启动时均为已停止。

 Calls use a separate upstream session per downstream MCP session and service. A server must allow multiple instances. Active upstream sessions have a limit of 64 per service. The Relay checks every 30 seconds for sessions idle for 15 minutes. A subscribed session with a connected SSE stream stays active without POST keepalives. Losing the last stream starts a fresh idle window. Unsubscribe or close the session to release subscriptions. Workers check at most 45 seconds apart for idle sessions (default timeout 20 minutes), even when discovery is failing. Sessions with active calls or subscriptions are exempt. On reconnect, the Agent checks all session bindings with the Relay and releases orphaned sessions. Periodic checks only cover subscribed sessions. If a template query times out during an online refresh, the Agent keeps the previous templates and publishes other catalog changes. A failed discovery refresh blocks new work and cancels queued calls, while admitted calls keep their own deadlines. Explicit stops and restarts cancel blocked discovery and running calls independently. Remote cancellation is best effort. Stateless clients cannot expect persistent state across requests.

Agent 的发现连接独立于业务会话。发现异常会拒绝新请求并取消排队，不中断已执行的调用。主动停止或重启时会分别取消阻塞的发现请求和已执行的调用。Relay 每 30 秒检查一次空闲超过 15 分钟的会话。有订阅且 SSE 连接正常时无需额外 POST 保活，最后一条 SSE 连接断开后重新计时。即使服务发现持续失败，Agent 也会定期检查并回收空闲业务会话（默认 20 分钟，检查间隔最长 45 秒），保留有进行中调用或订阅的会话。隧道重连时，Agent 向 Relay 核对全部业务会话的绑定，释放失效会话。定期核对仅覆盖有订阅的会话。stdio 服务需允许多实例，单实例桌面应用建议通过本地 HTTP MCP 接入并将并发设为 1。隧道掉线后按 1 至 30 秒退避重连，上游进程继续运行。断线中的调用可能已经执行，网关不自动重放。上游进程崩溃后原有内存状态不可恢复。常驻发现通过变更通知及 45 秒定期刷新更新，单一类型上限为每服务 10,000 条。在线刷新时若资源模板查询超时，Agent 会保留旧模板并发布其他目录变更。工具名最长 128 个 ASCII 字母、数字、下划线、点或短横线，超长可用别名或服务级路径。授权 @resources 将开放该服务的全部资源 URI，包括模板。

When an upstream session with active subscriptions ends unexpectedly or an administrator stops or restarts its service, the Agent notifies the Relay to close the affected downstream MCP session. Clients without subscriptions to that service keep their downstream sessions. The client must reconnect and resubscribe, including to other resources on that session. The Agent keeps the notification in memory until the Relay acknowledges it or confirms that the binding is gone. It resends unconfirmed notifications on tunnel reconnect. Pending notifications do not survive Agent restarts. Upgrade both components for explicit acknowledgements.

当有订阅的上游会话意外结束，或管理员停止、重启该服务时，Agent 会通知 Relay 关闭对应的下游 MCP 会话。未订阅该服务资源或已全部退订的客户端保留下游会话。客户端需重新连接并恢复该会话的全部订阅，包括同一会话中其他服务的订阅。Agent 会在内存中保留通知，直到 Relay 确认已处理或绑定已释放。隧道重连时会补发未确认的通知，Agent 重启后不保留这些记录。显式回执需同时更新 Agent 和 Relay。

## stdio memory sample · 内存实测

Linux amd64, ten services running the same `4b9fa0c` demo binary. Each value is the median of five samples from `/proc/<pid>/smaps_rollup`, summed over the Agent and its children, excluding the Relay. RSS counts shared pages multiple times. PSS apportions them. Actual savings depend on the upstream servers.

在 Linux amd64 上用相同配置挂载 10 个旧版 demo 服务。下表只统计 Agent 和它启动的子进程，不含 Relay。每个阶段取 5 次采样的中位数。RSS 会重复计算共享页，PSS 按比例分摊。实际节省量取决于上游服务。

| Stage · 阶段 | Child processes · 子进程 | RSS (MiB) | PSS (MiB) |
|---|---:|---:|---:|
| `4b9fa0c` startup · 启动后 | 10 | 134.04 | 39.96 |
| `lazy` startup · 启动后 | 0 | 12.71 | 7.70 |
| `4b9fa0c` after first list · 首次列举后 | 10 | 134.04 | 39.91 |
| `lazy` after first list · 首次列举后 | 0 | 14.21 | 8.84 |

In this loopback run the first aggregate `tools/list` took 24 ms before and 134 ms after the change. The cached request took 3 ms. 这次回环实测中，首次聚合列举从 24 毫秒增加到 134 毫秒，缓存命中后为 3 毫秒。这里只展示单次请求耗时。

## Troubleshooting · 排查问题

| Symptom · 现象 | Check · 检查项 |
| --- | --- |
| HTTP 401 | Use the client token for MCP and the admin key for management. 确认 Bearer 密钥与入口对应，代理保留 Authorization。 |
| HTTP 403 | Verify the requested device and service against client grants. 核对客户端授权的设备名及服务名。 |
| Empty tool list · 工具为空 | Check online status, original names and group intersection. 确认服务在线，授权使用工具原名，并检查分组交集。 |
| Agent offline · 设备离线 | Check TLS, WebSocket forwarding, device name and token. 检查证书、WebSocket 转发和设备凭据。 |
| Config unchanged · 配置未生效 | Validate with the same environment, then check stderr and the mounted path. 使用相同环境变量校验配置，检查错误日志、挂载目录和文件权限。 |
