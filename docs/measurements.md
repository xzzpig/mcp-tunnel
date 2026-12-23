# Local comparison · 本机对比

These measurements predate the standalone project and compare its Go predecessor with an earlier TypeScript implementation. They are historical data, not a benchmark of this release candidate.

以下数据来自独立建仓前的对比测试，供参考。

One Linux amd64 development host, loopback HTTP and WebSocket, no TLS or proxy. A TypeScript MCP SDK 1.32.0 client called the same Go stdio demo tool over the per-service endpoint in both versions. Each run started a fresh Relay and Agent, made 30 warm-up calls, timed 300 sequential calls with an empty argument object and checked the returned greeting. RSS was read from /proc after the calls. The client and child processes are excluded.

| Run order | Relay + Agent | p50 ms | p95 ms | Relay RSS KiB | Agent RSS KiB |
| --- | --- | ---: | ---: | ---: | ---: |
| 1 | TypeScript | 3.21 | 6.13 | 101000 | 83024 |
| 2 | Go | 2.18 | 5.67 | 18040 | 16240 |
| 3 | Go | 2.26 | 5.63 | 17700 | 16176 |
| 4 | TypeScript | 3.60 | 6.73 | 101368 | 83472 |

两组使用相同客户端、同一个 stdio 测试程序和本机回环网络。每轮预热 30 次后串行测量 300 次。RSS 为调用结束时两个网关进程的驻留内存，未计客户端和上游子进程。Go 版会按会话启动额外的 stdio 实例。小请求数据不能推断多用户总内存、图片传输吞吐量或公网实际延迟。仓库中的 `go test -bench BenchmarkToolRoute -benchmem` 仅衡量已缓存的千工具目录查找，不包含网络和上游执行。
