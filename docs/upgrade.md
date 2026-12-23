# Upgrade to MCP Tunnel · 迁移说明

## Existing Go installations

1. **Back up the old configuration, state file and PVC before upgrading. Helm may delete the old PVC.** The new Relay ignores old files and rejects the `state` field. Remove that field. Recreate devices, clients, grants and groups in `relay.yaml`. Use original plaintext credentials from secure storage or generate replacements and update both ends. Stored hashes cannot serve as the original tokens. Remove the public pairing route. Create the full configuration Secret described in [operations](operations.md) before switching workloads.
2. Stop the old services. Install the matching Relay and Agent builds from the same revision of `dev`. Update service definitions, working directories and any stdio commands referencing the old executable. The default configuration filename is now `mcp-tunnel.yaml`. The new demo directory is `mcp-tunnel.local`.
3. Run the checks below with the actual file paths and environment variables. Start one Relay, reconnect one Agent, and verify the tool list using an existing client. Roll out the remaining Agents once the expected permissions are confirmed.
4. Retain the old credentials, binaries and backup until the checks pass. To roll back, stop both new processes and restore both versions and the backed-up state together.

```sh
./mcp-tunnel validate -mode relay -config relay.yaml
./mcp-tunnel validate -mode agent -config agent.yaml
```

## 已在运行 Go 版

1. **升级前备份两端配置、旧状态文件和 PVC。Helm 升级可能删除旧 PVC。** 删除配置中的 `state` 字段，将已配对设备、客户端、授权和分组手动迁入 `relay.yaml`。旧状态文件中的摘要不能直接用作原密钥。请从安全存储取回原始密钥，或生成新密钥并同步更新两端。关闭公网配对入口，按[运维手册](operations.md)创建包含完整配置的 Secret。
2. 停止原服务，使用 `dev` 同一提交构建的 Relay 和 Agent。更新自启动配置、工作目录和 stdio 命令中的旧程序路径。新程序默认读取 `mcp-tunnel.yaml`，演示目录为 `mcp-tunnel.local`。
3. 运行上面的配置校验，先启动单副本 Relay 和一台 Agent，用现有客户端检查工具和权限。验证后再迁移其他设备。回滚时一并恢复原二进制、配置和状态文件。

## Earlier TypeScript deployments · 早期 TypeScript 部署

Start with fresh credentials and the [new examples](../examples). Recreate grants against the original tool names. Use external JWT validation or client keys. The former browser OAuth proxy and session-bound launcher are not part of this project.

请参考[新配置示例](../examples)重新生成凭据，按工具原名重建权限。改用外部 JWT 验证或客户端密钥。旧的浏览器登录代理和会话启动方式不适用。
