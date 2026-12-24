# Contributing

Branch from `dev` and target `dev` in pull requests. Use the Go version in [go.mod](go.mod).

```sh
go mod verify
go generate ./...
gofmt -l *.go
go vet ./...
go test -race ./...
go build -o mcp-tunnel .
```

Add regression tests for changed behavior. Keep configuration examples, the editor schema and both READMEs in sync. Never commit generated credentials or local state. See [security reporting](SECURITY.md) for sensitive reports.

请基于 `dev` 开发并向该分支提交 PR。行为变更应有测试覆盖，配置变更请同步中英文文档、示例与 Schema。

### Configuration center / 配置中心

Install Node.js 24 with npm for full and Relay builds. Run `go generate ./...` from the repository root after checkout and whenever the frontend or lockfile changes. It installs locked dependencies with `npm ci`, checks TypeScript and builds the assets embedded by Go. Commit the sources and lockfile. Git ignores `web/node_modules/` and `web/dist/`.

完整版和 Relay 源码构建需要 Node.js 24 和 npm。首次检出、修改前端或更新锁文件后，在仓库根目录执行 `go generate ./...`。它按锁文件安装依赖，检查 TypeScript，再生成供 Go 嵌入的资源。只提交源码和锁文件，生成目录由 Git 忽略。

`go build`, `go test` and `go vet` do not run generators automatically. On Linux, `./scripts/build.sh` generates once for all six targets. CI passes `--skip-generate` to reuse the assets it already tested.

`go build`、`go test` 和 `go vet` 不会自动生成资源。Linux 跨平台脚本 `./scripts/build.sh` 只生成一次前端。CI 先生成并测试，再通过 `--skip-generate` 复用同一份资源。

### Build matrix / 构建矩阵

On Linux, verify the [build variants](docs/deployment.md#builds) and all four Relay/Agent pairings. Run the Agent checks before generating web assets on a fresh checkout.

在 Linux 上验证各构建版本和四种 Relay、Agent 组合。新检出的项目可先验证 Agent，再生成前端。

```sh
go test -race -tags agentonly ./...
./scripts/build.sh all
go test -race -tags relayonly ./...
MCP_TUNNEL_BIN_DIR=bin go test -count=1 -run '^TestBuildModes$' ./...
```

### Console tests / 管理台测试

After building, run these commands in a Python virtual environment with Chromium or Google Chrome installed. Set `CHROME_BIN` if the browser is outside your PATH. The test uses a local mock for batch actions and the compiled CLI to validate generated files.

构建后，在安装了 Chromium 或 Google Chrome 的环境中用 Python 虚拟环境运行以下命令。浏览器不在 PATH 时可设置 `CHROME_BIN`。测试在本地模拟批量操作，并使用编译出的 CLI 校验生成的配置。

```sh
python -m pip install playwright==1.56.0 PyYAML==6.0.2
python scripts/test_center.py ./mcp-tunnel
python scripts/test_console.py ./mcp-tunnel
```

### Subscription soak test / 资源订阅长时间测试

Run the following command to exercise both production idle limits over real HTTP and WebSocket connections. It takes about 21 minutes. Normal test runs use an accelerated Relay sweep.

以下测试用真实 HTTP 和 WebSocket 连接跨越 Relay 和 Agent 的默认空闲时限，耗时约 21 分钟。常规测试使用加速的 Relay 回收检查。

```sh
MCP_TEST_REAL_IDLE=1 go test -race -v -count=1 -timeout 25m -run '^TestSubscriptionAcrossIdleLimits$' .
```

### Connection lifecycle matrix / 连接生命周期测试矩阵

The regular race suite covers the following paths over local transports. Run the soak test above to exercise the production timeouts in real time.

常规竞态测试覆盖以下本地链路。验证生产环境的实际超时时长时，另行运行上面的长时间测试。

| Stage / 阶段 | Checks / 检查项 | Tests |
| --- | --- | --- |
| Handshake / 初始化 | Block POST or first SSE GET × stop, restart, generation cancellation, timeout / 阻塞 POST 或首次 GET，分别停止、重启、取消旧实例及超时 | `TestConnectionLifecycleMatrix` |
| Reload / 配置重载 | Blocked handshake, service removal and offline subscription loss / 握手挂起、删除服务及离线重载后的订阅失效通知 | `TestAgentReloadDuringSSEHandshake`, `TestAgentReloadSubscriptions` |
| Discovery and calls / 发现与调用 | Interrupted discovery, repeated start, in-flight calls and queued work / 发现失败、重复启动、调用继续、控制取消和队列回收 | `TestDiscoveryFailureDuringCall`, `TestStopCancelsQueue` |
| Catalog refresh / 目录刷新 | Retain templates on timeout and publish other changes / 模板查询超时时保留旧模板并发布其他变更 | `TestTemplateDiscoveryFailure`, `TestTemplateTimeoutPublishesOtherChanges` |
| Offline cleanup / 离线回收 | Advance virtual time through discovery failures and preserve calls and subscriptions / 用虚拟时钟验证发现持续失败时仅回收空闲会话 | `TestMaintenanceDuringDiscoveryFailure` |
| Subscription / 订阅 | Delivery, unsubscribe, isolation, upstream loss and resubscription / 更新送达、退订、隔离、上游会话丢失及重新订阅 | `TestSubscriptionAcrossIdleLimits`, `TestSubscriptionIsolation`, `TestUpstreamSubscriptionLoss` |
| Service control / 服务控制 | Stop or restart a subscribed service, reconnect and resubscribe, retain unsubscribed clients / 停止或重启服务、重连并重新订阅、保留已退订客户端的会话 | `TestControlSubscriptionLoss` |
| Stream loss / 断流 | Grace period, failed reconnects, orphan cleanup / 宽限期、失败重连及孤儿清理 | `TestSubscriptionStreamLoss`, `TestSubscriptionIdleAndReconciliation` |
| Loss acknowledgement / 失效通知回执 | Drop the tunnel before acknowledgement, replay on reconnect and verify legacy release / 回执前断线、重连补发和旧版释放确认 | `TestLossRetryAfterUnconfirmedWrite` |
| Tunnel reconnect / 隧道重连 | Session continuity, orphan cleanup after Relay restart and catalog replay / 会话保留、Relay 重启后清理失效会话及清单重放 | `TestGateway`, `TestRelayRestartReleasesOrdinarySession`, `TestReconnectPublicationOrder`, `TestBatchControlResults` |

### Configuration consistency / 配置一致性测试矩阵

[URL fixtures](testdata/urls.json) drive both `TestURLConfigurationMatrix` and `scripts/test_console.py`. Each input is checked as a Relay URL and as an HTTP and SSE upstream. The browser test validates each exported pair with the compiled CLI. It also checks stdio arguments and a prefixed `.mcp.json` import. Add new URL edge cases to the shared file so both suites run them in CI.

Go 和 Chromium 共用同一份 URL 样例，分别验证 Relay 地址和 HTTP、SSE 上游。`relay` 和 `upstream` 表示是否允许，`relayOutput` 可指定规范化后的输出。浏览器测试用编译出的 CLI 逐份校验导出的配置，并检查 stdio 参数和带前缀的 `.mcp.json` 引用。新增地址边界用例时请更新共享文件，CI 会运行两套测试。

### Browser and Go URL comparison / 浏览器与 Go URL 差异测试

Normal CI runs the fixed fixtures. Use `--url-parity` locally or enable `url_parity` in a manual workflow run to also run `check_url_parity`. GitHub enables manual runs once the workflow exists on the default branch. The comparison combines schemes, credentials, DNS and IP hosts, ports, paths, queries and fragments in a deterministic order. Chromium runs the configuration center's `httpAddress` function. The compiled CLI independently validates the original input in a temporary Agent config for each mode. A mismatch reports the mode, URL and both decisions. Use synthetic credentials only. Add a fixed fixture with an explicit expectation for each regression so a shared mistake cannot silently pass.

常规 CI 保留固定样例。需要扩展测试时，在本地加 `--url-parity`，或在手动运行工作流时勾选 `url_parity`。GitHub 手动入口需要默认分支已有该工作流。`check_url_parity` 按固定顺序组合协议、认证信息、域名与 IP、端口、路径、查询参数和片段。Chromium 执行配置中心的 `httpAddress`，编译出的 CLI 在三种模式下分别校验原始输入。结果不同时会列出模式、URL 和两侧判断，请只使用虚构凭据。修复差异后，另加带有明确预期的固定样例，避免两端同时出错而未被发现。

```sh
python scripts/test_console.py ./mcp-tunnel --url-parity
```

### K3s manifest / K3s 清单

Edit `deploy/chart`, then regenerate the standalone manifest with Helm v3.17.3. CI checks for drift. Deploying the generated file with `kubectl` does not require Helm.

请修改 `deploy/chart`，再用 Helm v3.17.3 生成独立清单。CI 会检查清单是否同步。直接用 `kubectl` 部署无需安装 Helm。

```sh
./scripts/render-k3s.sh > deploy/k3s.yaml
```
