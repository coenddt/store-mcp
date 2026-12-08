# store-mcp-go

`store-mcp` 的 Go 适配层：schema 自动生成模型工具，另提供 `query`、`describe_schemas` 与可选 `ask`。传输为 JSON-RPC 2.0、streamable HTTP POST 与 newline-delimited stdio。

## 接入

```go
server, err := storemcp.NewServer(st, storemcp.Options{
    Text2Query: func(ctx context.Context, run func(context.Context) error) error {
        // 接入宿主的 text2query 档；未配置时 query 工具显式失败，不会裸跑。
        return run(ctx)
    },
    Describer: myDescriber, // 可选：实现 DescribeForAI(*gostore.Context)
    ContextProvider: func(ctx context.Context, meta map[string]any) (*gostore.Context, error) {
        return identityFromTrustedRequest(ctx)
    },
})
if err != nil { log.Fatal(err) }

httpServer, err := storemcp.ServeHTTP(server, storemcp.HTTPOptions{
    Host: "127.0.0.1", Port: 8635, Endpoint: "/mcp",
})
defer httpServer.Close(context.Background())
```

stdio：

```go
err := server.ServeStdio(ctx, os.Stdin, os.Stdout)
```

## 已实现契约

- 默认工具面与 `conformance/cases.json` 一致：每个可见模型 get/list/create/update/delete，加 `query`、`describe_schemas`；`x-mcp.hidden` 跳过，`XxxDeleted` 在主表存在时过滤。
- `get` 未找到返回 `isError:true`、`code=not_found`、`legacyCode=notFound`；body/set 非对象返回 `invalidBody`；空白 `gql`/question 返回 `invalidParam`。
- 宿主/core 的权限、无上下文、资源不存在与 `profile_blocked` 按 spec/03 映射，保留原始 message 与稳定前缀。
- 工具失败放在 MCP `content` + `isError` 中，不转成 JSON-RPC `-32603`；成功结果不含 error 字段。
- `ask` 只有同时配置 `EnableAsk`、`Asker`、`AskContext` 才注册；受信上下文不来自工具参数。

## 待接入的宿主能力（不伪造）

`go-store` 当前没有 `DescribeForAI`、`Ask` 与 text2query 档位 API，因此本库通过端口注入。未注入 `Describer` 时调用 `describe_schemas` 返回明确错误；未配置 `Text2Query` 时 `query` 拒绝执行；未配置 `Asker` 时工具不注册。这些缺口属于 go-store 后续宿主能力对齐项，不代表 Node/Python 对应能力已在 Go 宿主实现。

## 传输边界

HTTP 当前实现无状态单请求 JSON-RPC POST，支持 `initialize`、`tools/list`、`tools/call`、`ping`；未实现 SSE 流式响应、MCP session 管理与 GET/DELETE 会话语义。stdio 使用逐行 JSON 编码，不是 LSP `Content-Length` framing；接入要求标准 MCP stdio framing 的客户端前需按实测补充。上述差异已列入全量验收待核实项，不应宣称与 SDK 传输层完全等价。

## 测试

```powershell
cargo build -p rust-store-ffi
$env:RUST_STORE_FFI = "<绝对路径>\rust_store_ffi.dll"
go test ./... -count=1 -cover
```

共享 `conformance/cases.json` 用于工具清单、投影、归档过滤；真实 SQLite + HTTP 测试覆盖 CRUD 与删除后 not_found。覆盖率以命令实际输出为准。
