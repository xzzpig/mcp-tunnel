# Configuration center

[Home](../README.md) · [简体中文](center.zh-CN.md) · [Configuration](configuration.md) · [Deployment](deployment.md)

Open **配置中心** in the console sidebar. Signed-in users start with the current catalog, grants, groups and aliases. Use **同步目录** to refresh. On the login page, **配置中心** opens local mode. Without imported files, **网关设置** defaults to **首次部署**. Configure a device, a client and at least one service to export matching `relay.yaml`, `agent.yaml` and `.mcp.json` files. See [first deployment](quickstart.md#connect-a-private-device). To prepare a partial change instead, select **编辑网关配置片段**. Signing in or importing a file hides first deployment.

The center only reads Relay state. Imported files and new credentials stay in the page. Switching tasks keeps the forms, but each task exports its own change. Leaving, refreshing, importing or clearing an import resets drafts. For successive edits, export the updated file and import it as the next baseline.

## Client configuration

The access selector and online preview each group tools by device and service. Services start collapsed. Select a service to see its tools, or expand or collapse the whole tree. Each search opens matching branches independently. Clearing the search restores the previous view. Filtering leaves permissions unchanged.

1. Open **客户端配置** and create or select a client. Copying another client's permissions copies only rules. Editing keeps the existing token unless you choose rotation.
2. Search devices, services, names, aliases or descriptions. Expand **详情** for the input schema. Checking tools individually or selecting all visible matches creates exact grants on original names.
3. Choose **全部及未来工具** only to grant future tools too. Select resources and prompts separately. Removing an exact rule cannot cancel a wildcard. Add rules manually for offline devices.
4. Review additions, removals and effective online tools. Deploy the Relay changes before sharing the client file. Rotation invalidates the old token.

For clients that accept a URL only, select **启用路径认证**. When creating a client or rotating its token with an HTTPS gateway, the center also exports `mcp-url.txt`. The URL contains the same token used for Bearer authentication. Keep it out of logs and rotate the token if the link leaks.

![Client configuration](images/policies.png)

**虚拟分组** uses the same controls. Choose a client to preview the intersection of grants and group filters. The group URL is `/mcp/groups/<name>`. Groups do not extend client permissions. The preview reflects currently available tools only.

## ChatGPT

1. In **客户端配置**, create a dedicated client, enter the public HTTPS base URL and select only required tools. Check **启用路径认证**.
2. Deploy the complete Relay configuration. For `relay.patch.yaml`, merge just the supplied client fields and preserve omitted ones. Helm uses `config.clients`. Allow `/access/` and suppress or redact raw URL logs at the proxy.
3. Paste the contents of `mcp-url.txt` into ChatGPT's custom MCP server URL and select **No authentication**. Keep the link out of chat and screenshots. For a scoped URL, enter the existing client token manually in **连接配置 → ChatGPT**. Relay never returns it.
4. **连接配置** selects path authentication for ChatGPT. Other formats default to Bearer and can switch to a URL without an Authorization header. Unchecking the client option exports `pathAuth: false` for an enabled client. Rotate the shared token if the URL leaks, then redeploy and update both forms of access.

## Devices and services

1. **接入新设备** creates a device key and Agent file. Enter a unique device name and an HTTPS address reachable from that device. Replace a forwarded loopback URL. Add services now or later.
2. **添加服务** targets an existing device. Configure HTTP or SSE headers, stdio commands, arguments, environment and working directory. Tune timeouts, concurrency and callbacks. Enable callbacks only for trusted services. For stdio, choose lazy, eager or manual startup. Enter `5m` for a shorter idle timeout than the default `20m`.
3. Import or paste a trusted `.mcp.json`. Select services to reference via `include.only` using the path on the Agent host, or copy definitions into `mcpServers`.
4. Deploy the Relay changes, validate and start the Agent. Optional connection checks run every five seconds until you leave the task. To grant individual tools before first use, click **发现目录** in **设备与服务** (**启动** for manual services), then open client configuration.

![Device setup](images/devices.png)

## Update and export

- **网关设置** edits aliases, listener, OIDC settings, user rules and credentials. Listener changes need a restart. Removing entries requires the original file and leaves related rules intact.
- Relay does not return original credentials or Agent commands and environment. Without the original file, edits to an existing deployment produce `relay.patch.yaml` or `agent.patch.yaml`. Merge map entries, replace edited grant lists and append include entries. **Never deploy a patch as a complete file.**
- Import the original Relay or Agent YAML / JSON to export a merged file. Check for differences from the running deployment first. Serialization drops comments. Protect files and clipboard contents as plaintext credentials.
- Merge Relay values under Helm's `config`, or use the Relay file directly under `existingSecretKey` in an external Secret. Import only the original Relay file, not a Helm values file or Kubernetes manifest.
- **连接配置** selects the root, device, service or group route. Claude Code, Cursor and generic HTTP JSON use `mcpServers`. VS Code uses `servers`. Codex gets a TOML snippet. Enter an existing token or set `MCP_TUNNEL_TOKEN`. Check variable syntax and file locations for your client. Merge into any existing client configuration.

The browser checks common formats. Validate **complete** files with the actual environment and referenced files before deployment.

The connection check shows standalone Agent commands first. Expand the full, Windows or Docker instructions as needed. Both versions use the same configuration. See [builds](deployment.md#builds).

```sh
# Standalone / 独立版
./mcp-tunnel-relay validate -config relay.yaml
./mcp-tunnel-agent validate -config agent.yaml

# Full / 完整版
mcp-tunnel validate -mode relay -config relay.yaml
mcp-tunnel validate -mode agent -config agent.yaml
```
