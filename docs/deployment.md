# Deployment · 部署

[English](../README.md) · [简体中文](../README.zh-CN.md) · [Configuration](configuration.md) · [配置参考](configuration.zh-CN.md) · [Operations](operations.md)

## Network and identity · 网络与认证

Expose only /mcp and its subpaths, /ws/ for WebSocket upgrades, and /.well-known/ for discovery over HTTPS. Preserve Authorization, Mcp-Session-Id and MCP-Protocol-Version. Disable response buffering for SSE. Use a proxy idle timeout above the 20-second heartbeat. Restrict /, /api and /metrics to your management network. Limit requests at the ingress. Keep one replica. WebSocket frames are limited to 64 MiB including JSON and base64 overhead.

公网仅开放上述 MCP、隧道与发现路径，管理端口走内网。禁止缓存流式响应。设备密钥丢失时请在两端更换。避免两个 Agent 同时使用同一设备名。修改权限会关闭已有客户端会话，请重新连接。

## Test the dev image · 测试开发镜像

For a new deployment, use this command to open the generator at http://127.0.0.1:3000/ with a temporary admin key. Select **本地生成配置** and download the files. Stop the temporary container with Ctrl+C.

首次使用可运行下面的临时容器，打开管理台点击「本地生成配置」，下载配置后按 Ctrl+C 停止。正式部署使用生成文件中的管理密钥。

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

## Docker Compose · 本地构建

On Linux, run `./scripts/build.sh` to compile six CGO-free binaries with checksums. The script uses the host CA bundle for the container. Set SSL_CERT_FILE to a trusted public CA bundle if necessary. GitHub Actions builds artifacts on pushes. Successful pushes to `dev` refresh `ghcr.io/xzzpig/mcp-tunnel:dev`. A pushed `v*` tag publishes its own image and a GitHub Release. Tags such as `v1.0.0-rc.1` create a pre-release and never replace Latest. Only the Docker tag replaces `+` with `_`, so `v1.0.0+build-42` publishes `v1.0.0_build-42` and keeps the original GitHub Release tag. The development tag moves, so use a digest for reproducible deployments.

镜像标签会将版本构建元数据分隔符 `+` 转换成 `_`。例如 Git 标签 `v1.0.0+build-42` 对应镜像标签 `v1.0.0_build-42`，GitHub Release 保留原始标签。

[Compose](../compose.yaml) binds to loopback and mounts `./config` read-only. Prepare `relay.yaml` as above. The default container and Kubernetes templates do not inject your shell variables. Use complete values in the mounted file or explicitly supply the referenced variables.

[Compose](../compose.yaml) 默认只监听本机，只读挂载 `./config`。先按上文准备 `relay.yaml`，再在 Linux 上构建并启动。带预发布标识的标签（如 `v1.0.0-rc.1`）会创建预发布版本，不更新 Latest。容器和 Kubernetes 模板不会自动传入当前终端的变量，请在挂载文件中填写实际值，或显式注入引用的变量。

```sh
./scripts/build.sh
docker compose up --build -d
```

## Kubernetes

Create the Secret below for [K3s](../deploy/k3s.yaml) or [Helm](../deploy/chart). Adjust host and TLS Secret before installation. Mount the whole directory without `subPath` for Secret or ConfigMap updates. Kubernetes projection takes additional time. Keep plaintext keys out of ConfigMaps. Repeat the first command to update the Secret.

K3s 和 Helm 均使用包含完整 `relay.yaml` 的 Secret。先调整域名并创建 TLS 证书。更新时重新执行第一条命令，等待 Kubernetes 同步挂载目录。Secret 和 ConfigMap 均应挂载整个目录，避免使用 `subPath`。明文密钥请仅放入 Secret。

```sh
kubectl create secret generic mcp-tunnel-config --from-file=relay.yaml=./config/relay.yaml --dry-run=client -o yaml | kubectl apply -f -
CHART=oci://ghcr.io/xzzpig/charts/mcp-tunnel
helm upgrade --install mcp-tunnel "$CHART" \
  --version '>=0.0.0-dev.0 <0.0.0-dev.z' --set host=mcp.example.org
kubectl port-forward service/mcp-tunnel 3000:3000
```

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

For the static K3s manifest, replace the Helm command above with `kubectl apply -f deploy/k3s.yaml` after editing the host and TLS Secret. Use port forwarding to reach the private console.

使用 K3s 静态清单时，先修改域名和 TLS Secret，再用 `kubectl apply -f deploy/k3s.yaml` 替换上面的 Helm 命令。通过端口转发访问内网管理台。

## Helm values · Helm 参数

| Key | Default | Purpose · 用途 |
| --- | --- | --- |
| `image` | Source / 源码 `ghcr.io/xzzpig/mcp-tunnel:dev` · OCI version as above / OCI 见上表 | Relay image, pulled on start · 启动时拉取的镜像 |
| `secret` | `mcp-tunnel-config` | Existing Secret containing `relay.yaml` · 预创建的配置 Secret |
| `host` | `""` | Empty disables Ingress · 留空不创建 Ingress |
| `tlsSecret` | `mcp-tunnel-tls` | TLS certificate for the host · 域名证书 Secret |

## Agent startup · Agent 自启动

Adjust the executable and configuration paths before installing a template. Ensure the service account can read the file and has the required environment variables.

安装前请修改程序和配置路径，检查运行账号的读取权限和环境变量。

[Linux systemd](../deploy/mcp-tunnel-agent.service) · [macOS LaunchAgent](../deploy/io.github.xzzpig.mcp-tunnel.agent.plist) · [Windows PowerShell](../deploy/agent.ps1)
