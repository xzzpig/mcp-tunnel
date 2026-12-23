# Upgrade to MCP Tunnel · 迁移说明

## Existing Go installations

1. Back up both configuration files and the Relay state file. If the configuration omits `state`, its default is the config path plus `.state.json`. Set an explicit path before renaming the config so paired devices and managed policies remain available.
2. Stop the old services. Install the matching Relay and Agent builds from the same revision of `dev`. Update service definitions, working directories and any stdio commands referencing the old executable. The default configuration filename is now `mcp-tunnel.yaml`. The new demo directory is `mcp-tunnel.local`.
3. Run the checks below with the actual file paths and environment variables. Start one Relay, reconnect one Agent, and verify the tool list using an existing client. Roll out the remaining Agents once the expected permissions are confirmed.
4. Retain the old credentials, binaries and backup until the checks pass. To roll back, stop both new processes and restore both versions and the backed-up state together.

```sh
./mcp-tunnel validate -mode relay -config relay.yaml
./mcp-tunnel validate -mode agent -config agent.yaml
```

## 已在运行 Go 版

1. 备份两端配置和 Relay 状态文件。默认状态文件名是配置路径加 `.state.json`。重命名配置前请显式指定原来的 `state` 路径，避免丢失已有配对和权限。
2. 停止原服务，使用 `dev` 同一提交构建的 Relay 和 Agent。更新自启动配置、工作目录和 stdio 命令中的旧程序路径。新程序默认读取 `mcp-tunnel.yaml`，演示目录为 `mcp-tunnel.local`。
3. 运行上面的配置校验，先启动单副本 Relay 和一台 Agent，用现有客户端检查工具和权限。验证后再迁移其他设备。回滚时一并恢复原二进制、配置和状态文件。

## Earlier TypeScript deployments · 早期 TypeScript 部署

Start with fresh credentials and the [new examples](../examples). Recreate grants against the original tool names. Use external JWT validation or client keys. The former browser OAuth proxy and session-bound launcher are not part of this project.

请参考[新配置示例](../examples)重新生成凭据，按工具原名重建权限。改用外部 JWT 验证或客户端密钥。旧的浏览器登录代理和会话启动方式不适用。
