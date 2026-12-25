# Configuration reference

[Home](../README.md) · [简体中文](configuration.zh-CN.md) · [Deployment](deployment.md) · [Operations](operations.md)

[Relay](#relay) · [Permissions](#permissions) · [OIDC](#oidc) · [Agent](#agent) · [CLI](#cli)

## File format and secrets

Use a separate file for each process. Supply one YAML document or JSON object with case-sensitive field names. Unknown fields, duplicate YAML keys and extra documents fail validation. The [JSON Schema](../examples/config.schema.json) helps editors. Always validate with the binary before deployment.

Run `./mcp-tunnel key` separately for each credential. It prints 64 random hexadecimal characters. The Relay requires distinct admin, device and client keys of at least 32 bytes each. Treat all configuration files and configuration center downloads as secrets.

```sh
export ADMIN_KEY="$(./mcp-tunnel key)"
export DEVICE_KEY="$(./mcp-tunnel key)"
export CLIENT_KEY="$(./mcp-tunnel key)"
./mcp-tunnel validate -mode relay -config examples/relay.yaml
./mcp-tunnel validate -mode agent -config examples/agent.yaml
```

These exports are for a local trial. In production, supply only the variables each process needs. `${NAME}` expands once from the process environment, including inside strings. Names match `[A-Za-z_][A-Za-z0-9_]*`. Missing or empty referenced values fail validation. There is no automatic `.env` loading.

Expansion applies to credentials, `listen`, `relay`, OIDC issuer, audience and public URL, service URLs, command arguments, working directories, header and environment values. IDs, rule lists, aliases, map keys, durations, numbers and booleans are literal.

## Relay

[Download the example](../examples/relay.yaml). This setup gives one client access to the demo and exposes one tool through the `desk` group.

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

| Field | Type | Requirement and behavior |
| --- | --- | --- |
| `listen` | string | Default `127.0.0.1:3000`. Use `0.0.0.0:3000` in containers behind a trusted proxy. Restart to change. |
| `admin` | string | Required. Console, management API and metrics Bearer key. |
| `agents.<device>` | string | Device token matching Agent `token`. Empty map accepts no devices. |
| `clients.<id>.token` | string | Required per static client. Send as `Authorization: Bearer <token>` to MCP. |
| `clients.<id>.pathAuth` | boolean | Default `false`. Also accept the client token in the URL. When enabled, the resolved token must match `^[A-Za-z0-9_-]{32,128}$`. |
| `clients.<id>.allow` | string[] | Allowed items. Use `[]` to deny all. Omitted grants also give no access. |
| `groups.<id>` | string[] | Optional additional filter for a group endpoint. |
| `aliases.<device/service/tool>` | string | Optional replacement for the original tool name before prefixing. Use exact paths. |
| `oidc` | object | Optional external JWT verification. See [OIDC](#oidc). |

Device, client, group and service IDs are case sensitive. Use 1–48 ASCII letters, digits, dots or hyphens and start with a letter or digit. Device ID `groups` is reserved. Service IDs also accept underscores after the first character. Use one active Agent per device ID.

## Permissions

Each rule has exactly three segments, `device/service/originalName`. Any matching rule grants access. A whole segment may be `*`. Partial globs and deny rules are unsupported. Permissions use the original name even when an alias exists.

| Rule | Access |
| --- | --- |
| `home/demo/hello` | One tool |
| `home/*/*` | All tools on home, including future services |
| `*/demo/@resources` | All resources and templates for every demo service |
| `home/demo/@prompts` | All prompts for one service |

The last `*` matches tools only. Use separate rules for resources and prompts. Quote rules starting with `*` in YAML. A group intersects the caller's grants and cannot expand them. A group does not restrict other endpoints. Enforce any mandatory restriction in the caller's own grants.

| Endpoint | Tool in the YAML above | Scope |
| --- | --- | --- |
| `/mcp` | `home__demo__greet` | All grants |
| `/mcp/home` | `demo__greet` | One device |
| `/mcp/home/demo` | `greet` | One service |
| `/mcp/groups/desk` | `home__demo__greet` | Only `hello`, no resources or prompts |

The `init` demo has no alias and exposes `hello`. Original tool names and aliases allow 1–128 ASCII letters, digits, underscores, dots and hyphens. Invalid originals and final names over 128 characters are omitted. Duplicate exposed tool names cause an error.

## ChatGPT

Set `pathAuth: true` next to the required `token` on a dedicated client. In Helm use `config.clients.<id>.pathAuth`. Generate a token with `./mcp-tunnel key` if needed. In ChatGPT, paste `https://mcp.example.org/access/<token>/mcp` with the actual token and select **No authentication**. Relay authenticates the URL. You can append `/home`, `/home/demo` or `/groups/desk` just as on the Bearer endpoint. Sending an Authorization header with this URL returns 400.

**The URL contains the Bearer token.** Anyone with the link can change the suffix or use Bearer to exercise all client grants. Disable or redact [proxy URL logs](deployment.md) and limit grants. Invalid or disabled path credentials return 404. Setting `pathAuth: false` and reloading disables URL access while preserving Bearer sessions. If a link leaks, rotate `token` to revoke both methods and update all clients. In-flight calls may finish. See the [configuration center](center.md#chatgpt).

## OIDC

Add this block to the Relay file to accept signed JWTs alongside static keys. The provider must support discovery and publish signing keys. The client obtains its own token externally. The Relay checks signature, issuer, expiry and audience. It does not handle browser login, token issuance or opaque token introspection.

```yaml
oidc:
  issuer: https://id.example.org
  public: https://mcp.example.org
  audience: mcp-tunnel-api
  users:
    user-123: ["home/demo/hello"]
```

| Field | Value when enabled |
| --- | --- |
| `oidc.issuer` | Provider issuer URL. An empty issuer disables verification. |
| `oidc.public` | External Relay base URL without `/mcp`. Used for `/.well-known/oauth-protected-resource`. |
| `oidc.audience` | Nonempty gateway audience matching `aud`. |
| `oidc.users.<sub>` | Rule array keyed by the exact subject. Unlisted subjects are rejected. |

## Agent

Relay and upstream URLs require a host, valid percent escapes and a port in 1–65535 when present. Use four decimal octets for IPv4 or brackets for IPv6. Short, octal and hexadecimal IPv4 forms are rejected so the browser and Agent agree on the target.

Unicode domain names are supported. Hostnames that map to numeric addresses under IDNA must use canonical ASCII IPv4. For HTTP and SSE upstreams, percent-encode non-ASCII characters and reserved delimiters in usernames and passwords. For example, write `p[ass]` as `p%5Bass%5D`. Query strings are preserved.

For a scoped IPv6 upstream, write `http://[fe80::1%25eth0]:8080/mcp`. The `%25` separates the IPv6 address from a nonempty interface name or index on the Agent host. Use ASCII letters, digits, `.`, `_`, `~` or `-`. Relay and OIDC base URLs do not accept zone identifiers. Percent escapes in the interface name are decoded once for validation. For example, `eth%30` represents `eth0`. Raw ASCII control characters and DEL are rejected in URLs.

[Download the demo](../examples/agent.yaml). The following file shows three transport options. Replace the example addresses and executable path. Only `demo` has grants in the Relay example.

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

| Field | Type | Requirement and behavior |
| --- | --- | --- |
| `name` | string | Required device ID from `agents`. Use a unique ID per running Agent. The first connection keeps the name and duplicates receive HTTP 409. |
| `relay` | string | Required base URL without `/ws` or `/mcp`. The Agent appends `/ws/<name>`. Use HTTPS. HTTP is allowed only on `localhost`, `127.0.0.1` or `[::1]`. Use a full URL without credentials, query or fragment. Encode path spaces as `%20` and literal `?` and `#` as `%3F` and `%23`. |
| `token` | string | Required device credential, at least 32 bytes. |
| `mcpServers` | map | Inline service definitions. Use `{}` for an empty catalog. |
| `include` | array | External files. Supply `mcpServers`, `include` or both. |

Relay and OIDC base URLs require HTTPS except for HTTP on `localhost`, `127.0.0.1` or `[::1]`. Embedded credentials are rejected. Base URLs must not include a query or fragment.

### Service fields under `mcpServers.<id>`

Choose exactly one of `command` and `url` per service.

| Field | Type | Default and constraints |
| --- | --- | --- |
| `type` | string | `stdio`, `http` or `sse`. If omitted, a command implies stdio and a URL implies Streamable HTTP. |
| `command` | string | Executable only. Prefer an absolute path. |
| `args` | string[] | Individual arguments, default `[]`. No implicit shell. |
| `cwd` | string | stdio working directory. Defaults to Agent working directory. |
| `env` | map of strings | Extra stdio environment. Empty by default. |
| `url` | string | Full HTTP(S) upstream endpoint. Query parameters are allowed. Redirects disabled. |
| `headers` | map of strings | Extra HTTP/SSE request headers, empty by default. Names and expanded values must be valid HTTP headers. Use a single line or YAML `|-` to avoid a trailing newline. |
| `tunnel.startup` | string | stdio only. Default `lazy` discovers on first authorized use. `eager` keeps discovery connected and refreshes every 45 seconds. `manual` waits for administrator activation before allowing on-demand calls. |
| `tunnel.idleTimeout` | duration | stdio only. Reclaim idle business sessions after e.g. `5m`. Omitted or zero means `20m`. Negative values are invalid. Calls and subscriptions prevent eviction. |
| `tunnel.timeout` | duration | Default `2m` including queue time. Use Go durations such as `500ms`, `30s` or `1m30s`. Negative values fail. |
| `tunnel.concurrency` | integer | Default `8`, range 1–4096 per service. Use `1` for serial execution. |
| `tunnel.callbacks` | boolean | Default `false`. Enable sampling and elicitation only for trusted services and compatible clients. |

At runtime zero timeout or concurrency selects the default. Omit these fields to use defaults. The Agent passes through only nonempty `PATH`, `HOME`, `USERPROFILE`, `SystemRoot`, `TEMP`, `TMP` and `LANG` before applying `env`. Each active client session uses a separate stdio business process. A call after eviction starts a fresh process without the old in-memory state. Concurrency 1 does not limit process count.

### Reference an existing .mcp.json

Use [agent-include.yaml](../examples/agent-include.yaml) alongside [the sample .mcp.json](../examples/.mcp.json). Run the Agent from the directory containing the executable for the relative demo command. Only `demo` is selected, so `UPSTREAM_TOKEN` is unnecessary. The following complete Agent file assumes the JSON file is beside it.

```yaml
name: home
relay: http://127.0.0.1:3000
token: ${DEVICE_KEY}
include:
  - path: ./.mcp.json
    only: ["demo"]
```

| Include field | Behavior |
| --- | --- |
| `path` | Required. Absolute, relative to the Agent config directory, or starting with `~/`. Supports `${VAR}`. |
| `only` | Required nonempty list of original names. A missing named entry fails validation. Explicit `["*"]` includes future services too. |
| `exclude` | Optional exact original names to skip after selection. |
| `prefix` | Optional literal prefix added last. For `work-` and `demo`, authorize `home/work-demo/hello` and connect at `/mcp/home/work-demo`. |

Repeat the object for more files. Duplicate final IDs fail validation. The file must be JSON with a top-level `mcpServers` object. Only selected entries are validated against the fields above. Unsupported client-specific fields on selected entries fail validation. Imports are not recursive. Relative commands and `cwd` use the Agent process working directory.

**Only reference trusted files.** A selected stdio entry can run commands as the Agent user. Relay permissions control client access, not process startup. The Agent polls all files every three seconds. Effective changes restart its services. An invalid or missing file keeps the last working configuration active. To remove a service, update the selection and grants explicitly.

## CLI

| Command or setting | Behavior |
| --- | --- |
| `init [-dir mcp-tunnel.local]` | Create a new directory with demo files. Existing directories are rejected. |
| `key` / `version` | Print a new key or the binary version. |
| `relay -config relay.yaml` | Start the gateway with a read-only file. |
| `agent -config agent.yaml` | Start the outbound Agent and configured services. |
| `demo` | Serve the built-in MCP example over stdio. |
| `validate -mode agent -config agent.yaml` | Check local configuration. Default mode is `relay`. No connectivity or discovery tests. |
| `TUNNEL_LOG_LEVEL` | Process environment setting. `DEBUG`, `INFO` (default), `WARN` or `ERROR`. JSON logs go to stderr. |

The default `-config` path is `mcp-tunnel.yaml` relative to the process working directory. Both roles poll every three seconds and retain the last valid configuration. Restart for environment or listener changes. See [reload and session behavior](operations.md) and [container mounts](deployment.md).
