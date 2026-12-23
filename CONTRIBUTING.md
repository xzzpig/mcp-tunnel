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
