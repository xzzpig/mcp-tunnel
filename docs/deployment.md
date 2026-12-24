# Deployment · 部署

[English](../README.md) · [简体中文](../README.zh-CN.md) · [Configuration](configuration.md) · [配置参考](configuration.zh-CN.md) · [Operations](operations.md)

## Network and identity · 网络与认证

Use HTTPS and forward WebSocket upgrades on /ws/. Preserve Authorization, Mcp-Session-Id and MCP-Protocol-Version. Disable response buffering for SSE. Use a proxy idle timeout above the 20-second heartbeat. Limit requests at the ingress. Keep one replica. WebSocket frames are limited to 64 MiB including JSON and base64 overhead.

公网使用 HTTPS，透传认证头并允许 /ws/ 的 WebSocket 升级。禁止缓存流式响应。设备密钥丢失时请在两端更换。避免两个 Agent 同时使用同一设备名。修改权限会关闭已有客户端会话，请重新连接。

Before enabling path authentication, forward `/access` without rewriting the path and preserve `Mcp-Method`, `Mcp-Name`, `Mcp-Param-*` and `MCP-Protocol-Version`. Disable caching and redact or disable raw URL logging in access logs, error logs, tracing, CDN and Ingress. Relay cannot redact upstream logs. Use a dedicated client with minimal grants. If your proxy cannot keep URLs private, leave path authentication off.

启用路径认证前，请原样转发 `/access`，保留上述 MCP 请求头。关闭缓存，检查 Ingress、CDN、访问日志、错误日志和链路追踪，禁止记录原始 URL 或将令牌脱敏。Relay 无法清理代理侧日志。使用最小权限的独立客户端。若无法保护链接，请保持关闭。

## Test the dev image · 测试开发镜像

For a new deployment, use this command to open the configuration center at http://127.0.0.1:3000/ with a temporary admin key. Select **配置中心 → 网关设置 → 首次部署** on the login page and download the three files. Stop the temporary container with Ctrl+C.

首次使用可运行下面的临时容器，在登录页进入「配置中心 → 网关设置 → 首次部署」，下载三份文件后按 Ctrl+C 停止。正式部署使用生成文件中的管理密钥。

```sh
docker pull ghcr.io/xzzpig/mcp-tunnel:dev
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

## Builds

Choose one binary per host. CI artifacts and tagged releases include all 14 binaries and `SHA256SUMS`. Linux, macOS (`darwin`) and Windows each support amd64 and arm64. Windows filenames end in `.exe`.

每台主机按角色选择一个程序。CI 构建产物和正式或预发布版本均包含 14 个文件及 `SHA256SUMS`。各系统均提供 amd64 和 arm64 两种架构。Windows 文件名带 `.exe` 后缀。

| Build / 版本 | Filename / 文件名 | Platforms / 系统 | Includes / 内容 |
| --- | --- | --- | --- |
| Full / 完整版 | `mcp-tunnel-<os>-<arch>` | Linux, macOS, Windows | Relay, UI, Agent, init, demo |
| Agent | `mcp-tunnel-agent-<os>-<arch>` | Linux, macOS, Windows | Agent |
| Relay | `mcp-tunnel-relay-linux-<arch>` | Linux | Relay, UI |

Rename the standalone binary as shown below and make it executable. Both builds accept the matching role subcommand or start directly. They support `key`, `version` and `validate` with the role inferred. The full build retains its original CLI. Use the full build for `init` and for the stdio demo in [agent.yaml](../examples/agent.yaml). Docker and Helm continue to use the full build.

独立版按下方命令重命名并赋予执行权限。可直接启动，也可保留对应的 `agent` 或 `relay` 子命令。独立版支持 `key`、`version` 和 `validate`，校验默认使用本机角色。完整版命令不变。`init` 和 [agent.yaml](../examples/agent.yaml) 中调用的 stdio 示例 `demo` 需要完整版。Docker 和 Helm 仍使用完整版。

```sh
./mcp-tunnel-agent validate -config agent.yaml
./mcp-tunnel-agent -config agent.yaml

./mcp-tunnel-relay validate -config relay.yaml
./mcp-tunnel-relay -config relay.yaml
```

### From source · 源码构建

Agent requires only Go. Full and Relay builds also require Node.js 24 and npm at build time. Choose one build tag at most. Run the relevant commands from the repository root.

构建 Agent 只需要 Go。构建完整版和 Relay 还需 Node.js 24 和 npm。在仓库根目录选择对应命令，两个构建标签互斥。

```sh
# Agent
go build -tags agentonly -o mcp-tunnel-agent .

# Relay
go generate -tags relayonly ./...
go build -tags relayonly -o mcp-tunnel-relay .
```

On Linux, use `./scripts/build.sh` for the full build or pass `agent`, `relay` or `all`. Only the selected binaries are listed in `bin/SHA256SUMS`. Files from earlier runs remain in `bin/`.

Linux 跨平台构建默认执行 `./scripts/build.sh` 生成完整版。可加参数 `agent`、`relay` 或 `all`。`bin/SHA256SUMS` 只包含本次选择的程序，之前构建的其他文件仍保留在 `bin/`。

## Docker Compose · 本地构建

On Linux, install Go, Node.js 24 and npm. Run `./scripts/build.sh` to generate the frontend once with `go generate ./...` and compile six CGO-free binaries with checksums. The runtime image needs no Node.js. The script uses the host CA bundle for the container. Set SSL_CERT_FILE to a trusted public CA bundle if necessary. GitHub Actions builds artifacts on pushes. Successful pushes to `dev` refresh `ghcr.io/xzzpig/mcp-tunnel:dev`. A pushed `v*` tag publishes its own image and a GitHub Release. Tags such as `v1.0.0-rc.1` create a pre-release and never replace Latest. Only the Docker tag replaces `+` with `_`, so `v1.0.0+build-42` publishes `v1.0.0_build-42` and keeps the original GitHub Release tag. The development tag moves, so use a digest for reproducible deployments.

Linux 源码构建需要 Go、Node.js 24 和 npm。`./scripts/build.sh` 调用一次 `go generate ./...`，将同一份前端嵌入六个目标平台的二进制文件。运行镜像无需 Node.js。

镜像标签会将版本构建元数据分隔符 `+` 转换成 `_`。例如 Git 标签 `v1.0.0+build-42` 对应镜像标签 `v1.0.0_build-42`，GitHub Release 保留原始标签。

[Compose](../compose.yaml) binds to loopback and mounts `./config` read-only. Prepare `relay.yaml` as above. The default container and Kubernetes templates do not inject your shell variables. Use complete values in the mounted file or explicitly supply the referenced variables.

[Compose](../compose.yaml) 默认只监听本机，只读挂载 `./config`。先按上文准备 `relay.yaml`，再在 Linux 上构建并启动。带预发布标识的标签（如 `v1.0.0-rc.1`）会创建预发布版本，不更新 Latest。容器和 Kubernetes 模板不会自动传入当前终端的变量，请在挂载文件中填写实际值，或显式注入引用的变量。

```sh
./scripts/build.sh
docker compose up --build -d
```

## Kubernetes

### Helm

Choose one source. With `config`, Helm creates and maintains `<release>-relay`. Generate private values once, then reuse the same file for upgrades. See the [full example](../deploy/chart/values.example.yaml) and [Relay settings](configuration.md#relay).

配置来源二选一。使用 `config` 时，Helm 自动创建和维护 `<release>-relay`，无需预建配置 Secret。首次安装生成一次私有参数文件，后续升级沿用该文件。参见[完整示例](../deploy/chart/values.example.yaml)和 [Relay 参数](configuration.zh-CN.md#relay)。

```sh
umask 077
VALUES="$HOME/mcp-tunnel.values.yaml"
if [ ! -e "$VALUES" ]; then
  cat > "$VALUES" <<EOF
config:
  admin: "$(openssl rand -hex 32)"
  agents:
    home: "$(openssl rand -hex 32)"
  clients:
    assistant:
      token: "$(openssl rand -hex 32)"
      allow: ["home/demo/hello"]
EOF
fi

CHART=oci://ghcr.io/xzzpig/charts/mcp-tunnel
helm upgrade --install mcp-tunnel "$CHART" \
  --version '>=0.0.0-dev.0 <0.0.0-dev.z' --reset-values -f "$VALUES"
kubectl port-forward service/mcp-tunnel 3000:3000
```

Open `http://127.0.0.1:3000` with the admin key. Use the home key for the Agent and the assistant token for the MCP client. Keep values out of Git. Helm stores inline secrets in release history. For external management, replace the entire `config` block with the following line and run the same Helm command.

用管理密钥访问 `http://127.0.0.1:3000`。将 home 密钥交给 Agent，assistant 的 token 交给 MCP 客户端。请勿将私有参数文件提交到 Git。内联密钥会保存在 Helm 发布历史中。如需外部管理，将整个 `config` 段替换为下面这行，再执行相同的 Helm 命令。

```yaml
existingSecret: mcp-tunnel-config
```

The external Secret must contain the full Relay configuration under `existingSecretKey` (default `relay.yaml`) in the release namespace with `listen: "0.0.0.0:3000"`. Helm leaves it intact on uninstall. Both modes mount the directory read-only without `subPath`. For key changes, pin the installed chart version and keep the image and Pod settings unchanged. After Kubernetes projects the update, Relay checks every three seconds and keeps the last valid configuration on error.

外部 Secret 需在同一命名空间，在 `existingSecretKey`（默认 `relay.yaml`）下提供完整配置 并设置 `listen: "0.0.0.0:3000"`。卸载时保留该 Secret。两种模式均只读挂载整个目录，不使用 `subPath`。只更新密钥时，指定当前已安装的 Chart 版本，保持镜像和 Pod 参数不变即可避免重启。Kubernetes 同步挂载文件后，Relay 每三秒检查一次，配置无效时继续使用上一份有效配置。

The example selects the newest development build. Use Helm 3.17.3 or later. If GHCR requires authentication, run `helm registry login ghcr.io` with package read access. To install from a checkout, use `deploy/chart` and omit the version constraint.

上例选择最新开发版。建议使用 Helm 3.17.3 或更新版本。若 GHCR 要求认证，请用具备包读取权限的凭据执行 `helm registry login ghcr.io`。从源码安装时改用 `deploy/chart` 并去掉版本约束。

| Channel / 渠道 | Helm option / 版本参数 | Default Relay image tag / 默认镜像标签 |
| --- | --- | --- |
| Latest dev / 最新开发版 | `--version '>=0.0.0-dev.0 <0.0.0-dev.z'` | `dev-<12-char SHA>` |
| Specific dev / 指定开发版 | `--version 0.0.0-dev.123` | `dev-<12-char SHA>` |
| Release candidate / 候选版 | `--version 1.0.0-rc.1` | `v1.0.0-rc.1` |
| Stable / 正式版 | `--version 1.0.0` | `v1.0.0` |

Specific versions above are examples. Omit `--version` to select the latest stable release once one exists. `--devel` also includes stable and RC versions. Dev chart numbers use the GitHub Actions run number. The latest 30 dev charts are retained. Docker users can still pull the rolling `:dev` image.

表中的具体版本仅为示例。发布首个正式版后，省略 `--version` 可选择最新正式版。`--devel` 也会匹配正式版和 RC。开发版 Chart 使用 GitHub Actions 运行编号，保留最近 30 个开发版本。Docker 用户仍可使用滚动镜像 `:dev`。

### Helm values · Helm 参数

| Key | Default | Purpose · 用途 |
| --- | --- | --- |
| `nameOverride` / `fullnameOverride` | `""` | App name label / resource name (defaults to release name) · 应用名称标签 / 资源名称（默认发布名） |
| `podLabels` / `podAnnotations` | `{}` | Extra Pod metadata, selector is reserved · Pod 标签和注解，不能覆盖选择器 |
| `config` | `{}` | Relay settings including `admin`. Listen defaults to `0.0.0.0:3000` · 内联配置，必填管理密钥 |
| `existingSecret` | `""` | External Secret instead of `config` · 与内联配置互斥 |
| `image.repository` | `ghcr.io/xzzpig/mcp-tunnel` | Relay image · 镜像仓库 |
| `image.tag` | Source / 源码 `dev` | OCI package pins the tag above · OCI 包按上表固定标签 |
| `image.pullPolicy` / `imagePullSecrets` | `Always` / `[]` | Pull policy and registry credentials · 拉取策略和凭据引用 |
| `service.type` / `service.port` | `ClusterIP` / `3000` | Service forwards to Pod port 3000 · 服务转发至容器 3000 端口 |
| `service.labels` / `service.annotations` | `{}` | Extra Service metadata · Service 标签和注解 |
| `service.nodePort` / `service.externalTrafficPolicy` | `null` / `""` | NodePort or LoadBalancer only · 固定节点端口、外部流量策略（Cluster 或 Local） |
| `service.loadBalancerSourceRanges` | `[]` | LoadBalancer source CIDRs where supported · 负载均衡器允许的来源网段，需控制器支持 |
| `ingress.enabled` / `ingress.hosts` | `false` / `[]` | Each rule needs a host when enabled · 启用时至少填写一个域名 |
| `ingress.hosts[].paths` | `/` (Prefix) | Each path has a `path` and optional `pathType` (default `Prefix`) · 每个域名单独配置路径和匹配类型 |
| `ingress.className` | `""` | Ingress class · 控制器类名 |
| `ingress.annotations` / `ingress.labels` | `{}` / `{}` | Ingress metadata · 注解与标签 |
| `ingress.tls` | `[]` | Optional TLS entries with `hosts` and `secretName` · 可配置多组域名与证书 |
| `existingSecretKey` | `relay.yaml` | Only this key is mounted at `/config/relay.yaml` · 仅将外部 Secret 的指定键挂载为配置文件 |
| `serviceAccount.create` / `serviceAccount.name` | `false` / `""` | Create an account or reference one by name. Empty uses namespace default when not creating · 创建或引用服务账号，默认使用命名空间默认账号 |
| `serviceAccount.annotations` / `serviceAccount.automount` | `{}` / `false` | Annotations on created account / mount API token in Pod · 新建账号的注解 / 是否挂载 API 令牌 |
| `podSecurityContext` | UID / fsGroup 65532 | Non-root, RuntimeDefault seccomp · 非 root 运行，使用运行时默认 seccomp |
| `securityContext` | [values.yaml](../deploy/chart/values.yaml) | Read-only root, no privilege escalation, drop all capabilities · 只读根目录、禁止提权、移除全部特权能力 |
| `livenessProbe` / `readinessProbe` | `/healthz` / `/readyz` | HTTP on named port `http` (3000). Set a probe to `null` to disable · 可单独调整探针，设为 null 关闭 |
| `extraEnv` / `extraEnvFrom` | `[]` / `[]` | Kubernetes container env / envFrom · 注入环境变量或引用 Secret、ConfigMap |
| `resources` | `{}` | Container requests and limits · 容器资源请求和限制 |
| `nodeSelector` / `tolerations` / `affinity` | `{}` / `[]` / `{}` | Pod scheduling · 节点选择、容忍和亲和性 |

Direct NodePort or LoadBalancer access includes all management endpoints. Keep ClusterIP when using Ingress. Keep the release name and resource names stable on upgrades. Use the full values file with `--reset-values` and the `hosts` and `tls` lists shown below.

直接公开 NodePort 或 LoadBalancer 会同时公开管理接口。使用 Ingress 时建议保留 ClusterIP。升级时保持发布名和资源名称不变，使用完整参数文件和 `--reset-values`，域名与证书按下方 `hosts`、`tls` 列表填写。

With Ingress enabled, omitting `paths` now routes **all endpoints**, including the console, admin API, metrics and probes. The static K3s manifest also uses this default. Configure HTTPS before using credentials. With the example below, open `https://mcp.example.org/` and enter the Relay admin key. Use `https://mcp.example.org/mcp` for MCP clients.

启用 Ingress 后，省略 `paths` 会转发**全部接口**，包括管理台、管理 API、指标和健康检查。K3s 静态清单也使用这个默认值。请先配置 HTTPS。按下例部署后，用 Relay 管理密钥登录 `https://mcp.example.org/`，MCP 客户端连接 `https://mcp.example.org/mcp`。

```yaml
ingress:
  enabled: true
  hosts:
    - host: mcp.example.org
  tls:
    - secretName: mcp-tunnel-tls
      hosts:
        - mcp.example.org
```

**Before upgrading**, check every host. To keep management endpoints private, set the following explicit paths on that host. They replace the default. Use port forwarding for the console. With `tls: []`, arrange TLS termination upstream.

**升级前请检查每个域名**。若要保留原有的访问限制，请在对应域名下显式指定以下路径，管理台通过端口转发访问。反过来，若沿用旧示例且想开放管理台，请删除该域名的整个 `paths` 字段。使用 `tls: []` 时需在上层处理 HTTPS。

```yaml
ingress:
  enabled: true
  hosts:
    - host: mcp.example.org
      paths:
        - path: /mcp
        # - path: /access  # Optional path authentication · 可选路径认证
        - path: /ws
        - path: /.well-known
  tls:
    - secretName: mcp-tunnel-tls
      hosts: [mcp.example.org]
```

### Environment variables · 环境变量

To keep credentials out of Helm values, use a Secret in the same namespace. This minimal example configures only the administrator. Use separate keys for devices and clients. Relay expands the placeholder at startup. Changes to environment-backed credentials require a Pod restart. File-backed Secret updates support hot reload.

若希望密钥不进入 Helm 发布历史，可引用同命名空间已有的 Secret。下例只配置管理员，设备和客户端应分别使用独立密钥。Relay 在启动时展开占位符。更新环境变量来源后须重启 Pod，直接挂载的配置 Secret 支持热加载。

```yaml
config:
  admin: "${ADMIN_KEY}"
extraEnv:
  - name: ADMIN_KEY
    valueFrom:
      secretKeyRef:
        name: relay-credentials
        key: admin
```

Relay keeps sessions in memory. The chart uses one replica and Recreate. An upgrade that changes the Pod template briefly interrupts connections. After installation, `helm get notes mcp-tunnel` shows the port-forward command.

Relay 在内存中维护会话，固定使用单副本和 Recreate。改变 Pod 模板的升级会短暂中断连接。安装后可通过 `helm get notes mcp-tunnel` 查看端口转发命令。

### K3s

For the [standalone manifest](../deploy/k3s.yaml), edit the host and TLS Secret and provide the external configuration as above. Repeat the first command to update it.

使用 [K3s 静态清单](../deploy/k3s.yaml)时，先修改域名和 TLS Secret，按上述外部配置要求准备文件。更新配置时重复第一条命令。

```sh
kubectl create secret generic mcp-tunnel-config --from-file=relay.yaml=./config/relay.yaml --dry-run=client -o yaml | kubectl apply -f -
kubectl apply -f deploy/k3s.yaml
```

## Agent startup · Agent 自启动

Adjust the executable and configuration paths before installing a template. Ensure the service account can read the file and has the required environment variables.

安装前请修改程序和配置路径，检查运行账号的读取权限和环境变量。

[Linux systemd](../deploy/mcp-tunnel-agent.service) · [macOS LaunchAgent](../deploy/io.github.xzzpig.mcp-tunnel.agent.plist) · [Windows PowerShell](../deploy/agent.ps1)
