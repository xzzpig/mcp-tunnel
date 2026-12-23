# Contributing

Branch from `dev` and target `dev` in pull requests. Use the Go version in [go.mod](go.mod).

```sh
go mod verify
gofmt -l *.go
go vet ./...
go test -race ./...
go build -o mcp-tunnel .
```

Add regression tests for changed behavior. Keep configuration examples, the editor schema and both READMEs in sync. Never commit generated credentials or local state. See [security reporting](SECURITY.md) for sensitive reports.

请基于 `dev` 开发并向该分支提交 PR。行为变更应有测试覆盖，配置变更请同步中英文文档、示例与 Schema。

### Console tests / 管理台测试

After building, run these commands in a Python virtual environment with Chromium or Google Chrome installed. Set `CHROME_BIN` if the browser is outside your PATH. The test uses a local mock for batch actions and the compiled CLI to validate generated files.

构建后，在安装了 Chromium 或 Google Chrome 的环境中用 Python 虚拟环境运行以下命令。浏览器不在 PATH 时可设置 `CHROME_BIN`。测试在本地模拟批量操作，并使用编译出的 CLI 校验生成的配置。

```sh
python -m pip install playwright==1.56.0
python scripts/test_console.py ./mcp-tunnel
```

### Subscription soak test / 资源订阅长时间测试

Run the following command to exercise both production idle limits over real HTTP and WebSocket connections. It takes about 21 minutes. Normal test runs use an accelerated Relay sweep.

以下测试用真实 HTTP 和 WebSocket 连接跨越 Relay 和 Agent 的默认空闲时限，耗时约 21 分钟。常规测试使用加速的 Relay 回收检查。

```sh
MCP_TEST_REAL_IDLE=1 go test -race -v -count=1 -timeout 25m -run '^TestSubscriptionAcrossIdleLimits$' .
```
