<img src="docs/logo.svg" alt="MCP Tunnel" width="64">

# MCP Tunnel

[![CI](https://github.com/xzzpig/mcp-tunnel/actions/workflows/ci.yaml/badge.svg?branch=dev)](https://github.com/xzzpig/mcp-tunnel/actions/workflows/ci.yaml)
[![Version](https://img.shields.io/badge/version-1.0.0--rc.1-blue)](https://github.com/xzzpig/mcp-tunnel/releases)
[![MIT](https://img.shields.io/badge/license-MIT-087665)](LICENSE)

[English](README.md) · 简体中文

让外网 MCP 客户端访问内网的工具、资源和提示词。内网 Agent 主动建立到自托管 Relay 的 WebSocket 连接，客户端通过 HTTPS 使用标准 Streamable HTTP。内网无需开放入站端口。

完整版可运行任一角色。内网设备可使用[独立 Agent](docs/deployment.md#builds)，无需附带 Relay 和前端。Relay 支持只读文件系统，无需数据库。Agent 可以接入 stdio、Streamable HTTP 和旧版 SSE 服务。 可直接配置 `mcpServers`，也可[从现有 `.mcp.json` 选择服务](docs/configuration.zh-CN.md#agent)。

stdio 默认按需启动，目录仅缓存在内存中。可为每个服务单独配置启动方式和空闲回收时间。

[快速开始](docs/quickstart.zh-CN.md) · [配置中心](docs/center.zh-CN.md) · [完整配置](docs/configuration.zh-CN.md) · [部署指南](docs/deployment.md) · [Helm 安装（OCI）](docs/deployment.md#kubernetes) · [运维与 API](docs/operations.md)

[Helm 参数示例](deploy/chart/values.example.yaml) · 填写 `config` 即可由 Helm 创建 Relay 配置 Secret，也可用 `existingSecret` 引用已有 Secret。

启用 Ingress、配置 TLS 并省略 `paths` 后，用管理密钥登录 `https://<域名>/`，MCP 地址为 `https://<域名>/mcp`。此配置同时转发管理 API 和指标。

![管理台显示两台在线设备和各自的服务](docs/images/overview.png)

使用 [ChatGPT 网页版](docs/center.zh-CN.md#chatgpt) 时，可为专用客户端设置 `pathAuth: true`，用现有客户端令牌生成接入链接。请先配置 HTTPS 和代理日志脱敏。

## 本机体验

项目处于开发阶段。从成功的 [dev 构建](https://github.com/xzzpig/mcp-tunnel/actions/workflows/ci.yaml?query=branch%3Adev) 下载 `mcp-tunnel-binaries`，选择对应平台的完整版 `mcp-tunnel-<os>-<arch>`，重命名为 `mcp-tunnel` 并赋予执行权限。

```sh
# 终端 1
./mcp-tunnel init
./mcp-tunnel relay -config mcp-tunnel.local/relay.json

# 终端 2，使用同一目录
./mcp-tunnel agent -config mcp-tunnel.local/agent.json
```

使用 `mcp-tunnel.local/relay.json` 中的 `admin` 登录[管理台](http://127.0.0.1:3000/)。接下来可以[调用第一个工具](docs/quickstart.zh-CN.md)，或[部署 dev 镜像](docs/deployment.md)。

## 从源码构建

在仓库根目录使用 [go.mod](go.mod) 指定的 Go 版本、Node.js 24 和 npm。前端资源嵌入单个二进制文件，部署时无需 Node.js。

```sh
go generate ./...
go build -o mcp-tunnel .
```

[本地实测](docs/measurements.md) · [参与开发](CONTRIBUTING.md) · [安全](SECURITY.md) · [更新记录](CHANGELOG.md)

## 致谢

项目灵感来自 [domdomegg/mcp-local-tunnel](https://github.com/domdomegg/mcp-local-tunnel)。本项目使用 Go 独立实现，采用 [MIT 许可证](LICENSE)。
