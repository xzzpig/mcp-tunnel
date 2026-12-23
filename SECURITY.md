# Security

Keep the management console, API and metrics private. Use TLS outside loopback. Protect each Agent configuration as a credential and keep the Relay state directory writable only by its service account. See [operations](docs/operations.md).

If private reporting is enabled, use the repository’s [Security tab](https://github.com/xzzpig/mcp-tunnel/security). Otherwise, ask the maintainer for a private channel without posting sensitive details. Include the affected revision, platform and observed impact. Remove credentials and personal data from reports.

请将管理接口和指标限制在可信网络中，跨网络访问启用 TLS。优先通过仓库的 Security 页面私下报告问题。若未开启私密报告，请先联系维护者获取私密渠道。请勿在公开 Issue 中张贴敏感细节、凭据或用户数据。
