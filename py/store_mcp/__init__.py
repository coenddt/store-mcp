"""store-mcp-py — 为 py-store 已注册 schema 自动生成 MCP 工具面。

语义依据：../spec/*.md（双端 parity，改动先改 spec）。
设计哲学：MCP 只是 GQL 的又一层 AI 客户端皮肤 —— 适配层零语义发明。
三个出口：
    export_tools(store, opts)   → list[dict]（纯构建，零 SDK 依赖，永远可用）
    create_server(store, opts)  → 低层 Server（装配全部守卫，不绑传输）
    run_stdio(store, opts)      → stdio 阻塞运行（create_server + stdio_server）
    run_http(store, opts)       → streamable HTTP 阻塞运行（每请求新建 transport + Server）

store 端口契约见 spec/00：query / query_one / insert / update / remove / set_context；
元数据（list / get）走 opts.schema_module → duck(store.list/store.get) → py_store.schema；
档位上下文 text2query（query 工具强制沙箱）取用顺序：opts["text2query"] → py_store.schema。
"""

from __future__ import annotations

import contextvars
import json
from typing import Any

__all__ = [
    "build_surface",
    "create_server",
    "error_of",
    "export_tools",
    "filter_archived",
    "run_http",
    "run_stdio",
    "schema_projection",
]

ARCHIVE_SUFFIX = "Deleted"


# ── spec/01：归档表过滤（与 store-api / store-graphql / store-grpc 逐字一致）──


def filter_archived(names: list[str]) -> list[str]:
    """spec/01 归档表过滤：剔除后缀 Deleted 且存在同名存续表的归档名（三端逐字一致）。"""
    names_set = set(names)
    return [
        n
        for n in names
        if not (n.endswith(ARCHIVE_SUFFIX) and n[: -len(ARCHIVE_SUFFIX)] in names_set)
    ]


# ── spec/01：schema 投影（fields + computes 均视为字段，与 store-graphql 对齐）──


def schema_projection(defn: dict | None) -> str:
    """schema 定义 → GQL 投影串 ` { f1, f2 } `（fields+computes 均视为字段）；无字段返回空串。"""
    if not defn:
        return ""
    keys = list({**(defn.get("fields") or {}), **(defn.get("computes") or {})})
    return f" {{ {', '.join(keys)} }}" if keys else ""


def id_field_of(defn: dict | None) -> str:
    """取 defn 的 idField，缺省 `_id`。"""
    return (defn or {}).get("idField") or "_id"


# ── 协议面错误（spec/03 判定链的皮肤侧子集）──


class SkinError(Exception):
    """皮肤协议面错误（spec/03 判定链的皮肤侧）：主码 + 提示文本 + 可选 detailCode。"""

    def __init__(self, code: str, message: str, detail_code: str | None = None):
        """皮肤协议错误：code 为主码，message 为提示文本，detail_code 承载具体语义（detailCode）。"""
        super().__init__(message)
        self.code = code
        self.detail_code = detail_code


def _assert_object(value: Any, field: str) -> None:
    """校验 value 为 JSON 对象，否则抛 SkinError("invalidBody")（spec/02，数组/标量拒绝）。"""
    if not isinstance(value, dict):
        raise SkinError(
            "invalidBody", f"{field} 必须为 JSON 对象（数组/标量拒绝，spec/02）"
        )


# ── spec/03：错误判定链（类名判定跨包安全，不依赖宿主 isinstance）──


def error_of(e: BaseException) -> dict:
    """spec/03 判定链的皮肤侧子集：按类名 / code / 稳定前缀把异常映射为 {code, message, ...}（主码兼容层）。"""
    name = getattr(e, "name", None) or e.__class__.__name__
    # spec/03 判定链第 1 层：宿主反馈事件 profile_blocked（core 未拦住 = 告警信号）。
    # 事件可能以异常对象携带 type/event_type 到达（宿主 sink 的 per-call 事件面），
    # conformance 的 profile_blocked_event_type 即消费此字段。
    event_type = getattr(e, "event_type", None) or getattr(e, "type", None)
    if event_type == "profile_blocked" or getattr(e, "code", None) == "profile_blocked":
        # 主码保持旧值 planError；具体语义放 detailCode（不惊动按 planError 分支的调用方）
        return {"code": "planError", "detailCode": "profileBlocked", "message": str(e)}
    if name == "SkinError":
        out = {"code": e.code, "message": str(e)}  # type: ignore[attr-defined]
        # A1 错误族：machine code 统一 snake_case；legacyCode 供既有调用方过渡（本轮兼容层）
        if e.code == "not_found":  # type: ignore[attr-defined]
            out["legacyCode"] = "notFound"
        if getattr(e, "detail_code", None):
            out["detailCode"] = e.detail_code  # type: ignore[attr-defined]
        return out
    if name == "AskExhausted":
        return {"code": "askExhausted", "message": str(e)}
    if name == "PermissionError":
        return {"code": "permissionDenied", "message": str(e)}
    if name == "NoContextError" or getattr(e, "code", None) == "no_context":
        return {"code": "noContext", "message": str(e)}
    if name == "ProfileViolation":
        return {"code": "profileBlocked", "message": str(e)}
    # spec/03「core 稳定错误前缀：原样透传」——宿主/core 以字符串前缀到达时按前缀映射到
    # 判定链同一枚举（否则权限/无上下文/未找到会被兜成 planError，跨语义丢失）。
    msg = str(e)
    # 前缀映射：主码仍回旧值 planError，具体语义放 detailCode（老码原地不动）
    if getattr(e, "code", None) in ("NOT_FOUND", "ERR_NOT_FOUND"):
        return {"code": "planError", "detailCode": "not_found", "message": msg}
    if msg.startswith("ERR_PERMISSION:"):
        return {"code": "planError", "detailCode": "permissionDenied", "message": msg}
    if msg.startswith("ERR_NO_CONTEXT:"):
        return {"code": "planError", "detailCode": "noContext", "message": msg}
    if msg.startswith("ERR_NOT_FOUND:") or msg.startswith("ERR_RESOURCE_NOT_FOUND:"):
        return {"code": "planError", "detailCode": "not_found", "message": msg}
    return {"code": "planError", "message": str(e)}


# ── spec/02 4.2：HTTP 每请求上下文隔离 ──
#
# py SDK 2.x 需连接级复用 Server + Transport（initialize 门禁），因此不能再靠
# 「每请求复制 opts」隔离 ctx。改用 ContextVar：asgi 每请求 set 本请求 ctx，
# handler 经 _current_ctx() 读取——并发请求各持独立 contextvars 副本，
# 不会读到别的请求覆写的 ctx（与 node「每请求新 Server + 新 opts」等价）。
_UNSET = object()
_request_ctx: contextvars.ContextVar = contextvars.ContextVar(
    "store_mcp_request_ctx", default=_UNSET
)


def _current_ctx(opts: dict):
    """请求级 ctx 优先；无（stdio / 非 HTTP）回落装配期 opts['ctx']。"""
    v = _request_ctx.get()
    return opts.get("ctx") if v is _UNSET else v


# ── 元数据 provider（spec/00：opts.schema_module → duck → py_store.schema）──


def _meta_provider(store: Any, opts: dict):
    """按 spec/00 取用顺序解析元数据源：opts.schema_module → duck(store.list/get) → py_store.schema。"""
    module = opts.get("schema_module")
    if module is not None:
        return module
    if hasattr(store, "list") and hasattr(store, "get"):
        return store
    try:
        from py_store import schema

        return schema
    except ImportError as e:
        raise RuntimeError(
            "store-mcp: 取不到 schema 元数据（store 无 list/get，且未安装 py_store）。"
            '传 opts["schema_module"] 或安装 py-store'
        ) from e


# ── spec/01：工具清单构建（纯 JSON Schema 直出）──


def _obj(properties: dict, required: list[str]) -> dict:
    """构造 JSON Schema 的 object 节点（properties + required 直出）。"""
    return {"type": "object", "properties": properties, "required": required}


def model_tools(name: str, defn: dict | None, description: str | None) -> list[dict]:
    """为模型生成 get/list/create/update/delete 五件 MCP 工具定义（纯 JSON Schema 直出，spec/01）。"""
    desc = description or f"{name}（MCP 工具面，由 schema 自动生成）"
    d = lambda s: f"{desc} — {s}"  # noqa: E731
    return [
        {
            "name": f"get_{name}",
            "description": d("按 id 查单条"),
            "inputSchema": _obj(
                {"id": {"type": "string", "description": "文档 id（原样透传）"}}, ["id"]
            ),
        },
        {
            "name": f"list_{name}",
            "description": d(
                "列表查询：q 为自模型名始的 GQL 余部（与 REST ?q= 同源），空则按 schema 投影"
            ),
            "inputSchema": _obj(
                {
                    "q": {
                        "type": "string",
                        "description": 'GQL 余部，如 "($condition: @c0) -> { name }"',
                    },
                    "params": {
                        "type": "object",
                        "description": "GQL params（键 = 去掉 @ 的引用名）",
                    },
                },
                [],
            ),
        },
        {
            "name": f"create_{name}",
            "description": d("插入文档"),
            "inputSchema": _obj(
                {"body": {"type": "object", "description": "文档对象"}}, ["body"]
            ),
        },
        {
            "name": f"update_{name}",
            "description": d("按 id 定位后部分更新"),
            "inputSchema": _obj(
                {
                    "id": {"type": "string"},
                    "set": {"type": "object", "description": "待更新字段集"},
                },
                ["id", "set"],
            ),
        },
        {
            "name": f"delete_{name}",
            "description": d("按 id 定位删除"),
            "inputSchema": _obj({"id": {"type": "string"}}, ["id"]),
        },
    ]


QUERY_TOOL = {
    "name": "query",
    "description": (
        "全局 GQL 直查（只读沙箱：强制 text2query 档，core 硬限 1000 行 / 深度 3，"
        "禁 route_override）。gql 为自模型名始的完整 GQL 查询串，条件值一律参数化（@key 引用，值放 params）"
    ),
    "inputSchema": _obj(
        {"gql": {"type": "string"}, "params": {"type": "object"}}, ["gql"]
    ),
}

DESCRIBE_TOOL = {
    "name": "describe_schemas",
    "description": (
        "列出可用数据模型及其字段/关系/计算列（权限过滤后的紧凑 JSON）。"
        "翻译 GQL 前先调用本工具获取 schema；无权限上下文时仅返回模型名与字段名"
    ),
    "inputSchema": _obj({}, []),
}

ASK_TOOL = {
    "name": "ask",
    "description": (
        "AI 问数（只读）：自然语言 → 宿主 ask() 编排（LLM 翻译 → text2query 档校验执行 → "
        "失败结构化回喂重试）。成功返回 {data, attempts, events}；失败显式报错（不降级、不返回空结果）"
    ),
    "inputSchema": _obj(
        {"question": {"type": "string", "description": "自然语言问题"}}, ["question"]
    ),
}


def build_surface(store: Any, opts: dict):
    """收集工具面（归档过滤 + x-mcp 注记 + ask 启用守卫）。返回 (tools, handlers)。"""
    meta = _meta_provider(store, opts)
    names = opts.get("resources") or filter_archived(list(meta.list()))
    tools: list[dict] = []
    handlers: dict[str, Any] = {}

    for name in names:
        defn = meta.get(name) if hasattr(meta, "get") else None
        xm = (defn or {}).get("x-mcp") or {}
        if xm.get("hidden"):
            continue  # spec/01 注记：模型级 hidden
        proj = schema_projection(defn)
        id_field = id_field_of(defn)
        description = defn.get("description") if defn else None
        for tool in model_tools(name, defn, description):
            if tool["name"] in handlers:
                raise RuntimeError(
                    f'ERR_NAME_CONFLICT:工具名 "{tool["name"]}" 冲突（spec/01）'
                )
            tools.append(tool)
            handlers[tool["name"]] = _model_handler_curry(
                store, tool["name"], name, proj, id_field
            )

    # spec/02：query 工具强制 text2query 档 —— 档位上下文取用顺序见模块头
    tools.append(dict(QUERY_TOOL))
    handlers["query"] = _query_handler(store, opts)

    # spec/01：describe_schemas —— AI 自主翻译 GQL 前的 schema 出口（零入参；ctx 走 opts，不进 inputSchema）
    tools.append(dict(DESCRIBE_TOOL))
    handlers["describe_schemas"] = _describe_handler(store, opts)

    # spec/01：ask 仅 opts.llm 提供时注册；配 llm 缺 ctx 装配期抛错（fail-secure）
    if opts.get("llm") is not None:
        # HTTP 传输下 ctx 随请求到达（ctx_from_request），装配期无静态 ctx 属正常
        if opts.get("ctx") is None and not callable(opts.get("ctx_from_request")):
            raise RuntimeError(
                'store-mcp: opts["llm"] 已提供但缺 opts["ctx"] —— ask 工具需要服务端用户上下文'
                '（如 {"userId": ..., "roles": [...]}）；ctx 属受信参数，不进任何工具入参（D5）'
            )
        tools.append(dict(ASK_TOOL))
        handlers["ask"] = _ask_handler(opts)

    return tools, handlers


# ── spec/02：映射表 handler ──


async def _model_handler(store, tool_name, name, proj, id_field, args):
    """按工具名前缀动词分发到 store 端口（get/list/create/update/delete）；get 未命中显式抛 not_found。"""
    verb = tool_name[: tool_name.index("_")]
    if verb == "get":
        row = await store.query_one(
            f"{name}($condition: @c0){proj}", {"c0": {id_field: args["id"]}}, None
        )
        if row is None:
            raise SkinError("not_found", f"{name} {args['id']} not found")
        return row
    if verb == "list":
        q = args.get("q")
        return await store.query(
            f"{name}{q}" if q else f"{name}{proj}", args.get("params"), None
        )
    if verb == "create":
        _assert_object(args.get("body"), "body")
        return await store.insert(name, args["body"])
    if verb == "update":
        _assert_object(args.get("set"), "set")
        return await store.update(name, {id_field: args["id"]}, args["set"])
    if verb == "delete":
        return await store.remove(name, {id_field: args["id"]})
    raise SkinError("planError", f"未知工具动词: {verb}")


def _model_handler_curry(store, tool_name, name, proj, id_field):
    """固化模型参数，返回仅收 args 的 handler。"""

    async def handler(args):
        """以固化的模型参数调 _model_handler。"""
        return await _model_handler(store, tool_name, name, proj, id_field, args)

    return handler


def _query_handler(store, opts):
    """生成 query 工具 handler：gql 校验后强制 text2query 档沙箱执行（spec/02）。"""

    async def handler(args):
        """校验 gql 为非空字符串后，在 text2query 档上下文内直查 store.query。"""
        gql = args.get("gql")
        if not isinstance(gql, str) or not gql.strip():
            raise SkinError(
                "invalidParam", "gql 必须为非空字符串（自模型名始，spec/02）"
            )
        t2q = opts.get("text2query")

        async def run():
            """执行 store.query 直查（routeOverride 恒 None，防越权，D5/CWE-639）。"""
            # routeOverride 恒 None（D5/CWE-639）
            return await store.query(gql, args.get("params"), None)

        # 形态契约（spec/00）：与宿主逐字同形的 sync contextmanager 工厂——
        # py_store.schema.text2query 即 `@contextmanager def text2query(): ...`
        # （实为 `with t2q(): await run()`；回调/awaitable 形态一律不收，守卫按 callable 放行后
        #  在此处以 with 进入——非 contextmanager 形态会在此 TypeError 显式暴露，禁静默降级）
        if callable(t2q):
            with t2q():
                return await run()
        return await run()  # 测试注入路径之外不可达：装配期已守卫

    return handler


def _describe_handler(store, opts):
    """生成 describe_schemas handler：委托 store.describe_for_ai，传入当前请求级 ctx。"""

    async def handler(args):
        """调 store.describe_for_ai(_current_ctx) 返回紧凑 schema；门面缺失抛 SkinError。"""
        fn = getattr(store, "describe_for_ai", None)
        if not callable(fn):
            raise SkinError(
                "planError",
                "store 未提供 describe_for_ai（需提供该门面的 py-store 宿主）",
            )
        return fn(_current_ctx(opts))

    return handler


def _ask_handler(opts):
    """生成 ask 工具 handler：校验 question 后委托宿主 host_ask 编排，全量返回 AskResult 三元。"""

    async def handler(args):
        """校验 question 非空后调 host_ask，返回 {data, attempts, events}（护栏全在宿主 ask()）。"""
        question = args.get("question")
        if not isinstance(question, str) or not question.strip():
            raise SkinError("invalidParam", "question 必须为非空自然语言字符串")
        # 护栏零新增：档位/只读/回喂/硬限全在宿主 ask()；AskResult(data, attempts, events) 全量返回
        r = await opts["host_ask"](question)
        return {"data": r.data, "attempts": r.attempts, "events": r.events}

    return handler


def _default_host_ask(opts: dict):
    """默认 ask 绑定：ctx 每次调用时经 _current_ctx(opts) 读取（禁绑定期固化，决策 M1）。"""

    async def _ask(question):
        """委托 py_store.ask；llm 与 ctx 每次调用时从 opts 现取（禁绑定期固化，决策 M1）。"""
        from py_store import ask as host_ask

        return await host_ask(question, llm=opts.get("llm"), ctx=_current_ctx(opts))

    return _ask


# ── 双出口 ──


def export_tools(store: Any, opts: dict | None = None) -> list[dict]:
    """纯构建工具清单（零 SDK 依赖，永远可用；对齐 store-grpc export_proto 先例）。"""
    return build_surface(store, opts or {})[0]


def create_server(store: Any, opts: dict | None = None):
    """装配 MCP Server（全部守卫在此，不绑传输——测试经 memory 流直连）。"""
    # 保留调用方字典引用：HTTP 传输每请求覆写 opts['ctx']，handler 必须读同一份（4.2）
    opts = opts if opts is not None else {}
    try:
        import mcp.types as types
        from mcp.server.lowlevel import Server
    except ImportError as e:
        raise RuntimeError(
            f'store-mcp-py 缺承载依赖 mcp（{e}）。安装：pip install "mcp>=2.2,<3"'
        ) from e

    # spec/02：query 工具强制 text2query 档 —— opts["text2query"] 优先，缺省从宿主取，两者皆无 ⇒ 拒绝装配
    if not callable(opts.get("text2query")):
        try:
            from py_store.schema import text2query

            opts["text2query"] = text2query
        except ImportError:
            pass
        if not callable(opts.get("text2query")):
            raise RuntimeError(
                "store-mcp: query 工具强制 text2query 档（spec/02），但未取得档位上下文。"
                '安装 py-store 或传 opts["text2query"]（async 上下文管理器/装饰器，py_store.schema 导出）'
            )

    if opts.get("llm") is not None:
        if opts.get("ctx") is None and not callable(opts.get("ctx_from_request")):
            raise RuntimeError(
                'store-mcp: opts["llm"] 已提供但缺 opts["ctx"]（fail-secure，spec/01）'
            )
        if not callable(opts.get("host_ask")):
            try:
                import py_store  # noqa: F401 —— 仅验证宿主依赖存在；实际绑定见 _default_host_ask

                opts["host_ask"] = _default_host_ask(opts)
            except ImportError as e:
                raise RuntimeError(
                    f"store-mcp: ask 工具需要宿主 py_store（{e}）。安装：pip install py-store"
                ) from e

    tools, handlers = build_surface(store, opts)
    app = Server(opts.get("name") or "store-mcp")

    async def list_tools(ctx, params):
        """tools/list：返回装配期构建的静态工具清单（ListToolsResult）。"""
        return types.ListToolsResult(
            tools=[
                types.Tool(
                    name=t["name"],
                    description=t["description"],
                    inputSchema=t["inputSchema"],
                )
                for t in tools
            ]
        )

    async def call_tool(ctx, params):
        """tools/call：context_provider 解析 ctx 并以 ContextVar 做请求隔离 → 调 handler → 成功回 JSON 文本 / 失败回 error_of 映射（isError）。"""
        name = params.name
        args = params.arguments or {}
        try:
            handler = handlers.get(name)
            if handler is None:
                raise SkinError("invalidParam", f"未知工具: {name}")
            provider = opts.get("context_provider")
            ctx_token = None
            if provider is not None:
                try:
                    ctx = await provider(getattr(params, "meta", None))
                except Exception as e:
                    if (
                        getattr(e, "name", None) or e.__class__.__name__
                    ) == "PermissionError":
                        raise SkinError("permissionDenied", str(e)) from e
                    # 主码仍回旧值 planError，具体语义放 detailCode（老码原地不动）
                    raise SkinError(
                        "planError", str(e), detail_code="unauthenticated"
                    ) from e
                # 本调用内 ctx 以 ContextVar 覆盖（请求隔离），退出恢复
                ctx_token = _request_ctx.set(ctx if ctx is not None else None)
                await store.set_context(ctx or None)  # 显式清除语义，spec/02
            try:
                data = await handler(args)
            finally:
                if ctx_token is not None:
                    _request_ctx.reset(ctx_token)
            # 成功响应不含任何 error 键（spec/03 正向断言）
            return types.CallToolResult(
                content=[
                    types.TextContent(
                        type="text",
                        text=json.dumps(
                            data if data is not None else None, ensure_ascii=False
                        ),
                    )
                ]
            )
        except Exception as e:
            err = error_of(e)
            return types.CallToolResult(
                isError=True,
                content=[
                    types.TextContent(
                        type="text", text=json.dumps(err, ensure_ascii=False)
                    )
                ],
            )

    app.add_request_handler("tools/list", types.PaginatedRequestParams, list_tools)
    app.add_request_handler("tools/call", types.CallToolRequestParams, call_tool)
    return {"server": app, "tools": tools}


def run_stdio(store: Any, opts: dict | None = None) -> None:
    """stdio 阻塞运行：create_server + stdio_server（对齐 node createStdioServer）。"""
    import anyio
    from mcp.server.stdio import stdio_server

    app = create_server(store, opts)["server"]

    async def _main():
        """在 stdio 流上运行 Server，阻塞直至退出。"""
        async with stdio_server() as (read_stream, write_stream):
            await app.run(
                read_stream, write_stream, app.create_initialization_options()
            )

    anyio.run(_main)


async def _send_json(send, status: int, payload: dict) -> None:
    """ASGI 裸响应（仅用于 endpoint 之外的 404 与身份解码失败的 500）。"""
    body = json.dumps(payload, ensure_ascii=False).encode("utf-8")
    await send(
        {
            "type": "http.response.start",
            "status": status,
            "headers": [(b"content-type", b"application/json; charset=utf-8")],
        }
    )
    await send({"type": "http.response.body", "body": body})


async def run_http(store: Any, opts: dict | None = None) -> None:
    """streamable HTTP 阻塞运行：uvicorn 承载 ASGI（单 transport + 单 Server）。

    opts: {port=8635, host='127.0.0.1', ctx=None, ctx_from_request=None, endpoint='/mcp'}
    - py SDK 2.x 在连接级维护 initialize 门禁（runner.py：未握手连接拒非豁免方法），
      故 transport + Server 全生命周期复用；每请求 ctx 写入 ContextVar（本请求私有副本），
      不再覆写共享 opts['ctx']——并发 A/B 各自只读自己的 ctx（决策 M1，与 node 每请求独立等价）。
    - ctx_from_request: async (request) => ctx —— 每请求身份解码钩子，与静态 ctx 互斥（同给抛 ValueError）。
    - GET/DELETE 交给 SDK 默认行为（无会话 ID 时 DELETE 返回 405），不做自定义会话管理。
    - 阻塞运行直到取消（uvicorn.Server.serve）。
    """
    opts = dict(opts or {})
    try:
        import importlib.util

        import uvicorn
        from mcp.server.streamable_http_manager import StreamableHTTPSessionManager
        from starlette.requests import Request
    except ImportError as e:
        raise RuntimeError(
            f'store-mcp-py 缺 streamable HTTP 承载依赖（{e}）。安装：pip install "mcp>=2.2,<3"'
        ) from e
    if importlib.util.find_spec("anyio") is None:
        raise RuntimeError(
            "store-mcp-py 缺 streamable HTTP 承载依赖（No module named 'anyio'）。"
            '安装：pip install "mcp>=2.2,<3"'
        )

    port = opts.pop("port", 8635)
    host = opts.pop("host", None) or "127.0.0.1"
    endpoint = opts.pop("endpoint", None) or "/mcp"
    hook = opts.pop("ctx_from_request", None)
    log_level = opts.pop("log_level", None) or "warning"

    if hook is not None and not callable(hook):
        raise ValueError(
            'store-mcp: opts["ctx_from_request"] 必须为 async (request) => ctx 函数'
        )
    if opts.get("ctx") is not None and callable(hook):
        raise ValueError(
            'store-mcp: opts["ctx"] 与 opts["ctx_from_request"] 互斥 —— '
            "静态上下文与每请求身份解码不可同时装配（HTTP 下 ctx 由 ctx_from_request 逐请求决定）"
        )

    # 装配期先过一遍守卫（text2query 档位 / ask 依赖）：失败立即抛，不等首个请求才 500
    create_server(store, dict(opts))

    wire = dict(
        opts
    )  # 装配期静态 opts（ctx_from_request 时不含 ctx；每请求 ctx 走 ContextVar）
    app = create_server(store, wire)["server"]
    # stateless：每请求新建 transport + 连接（SDK 官方并发安全用法）。旧实现共享单 transport
    # 在并发客户端下会互相阻塞（第二轮实测：两个客户端并发 initialize 挂起，串行正常）。
    manager = StreamableHTTPSessionManager(app, stateless=True)

    async def asgi(scope, receive, send):
        """HTTP ASGI 入口：非 endpoint 路径回 404 → ctx_from_request 解码并写入 ContextVar（请求隔离）→ 交给 session manager。"""
        if scope["type"] != "http":
            return
        if scope.get("path") != endpoint:
            await _send_json(
                send,
                404,
                {
                    "error": "not_found",
                    "legacyError": "notFound",
                    "message": f"未知路径 {scope.get('path')}（MCP endpoint 为 {endpoint}）",
                },
            )
            return
        token = None
        if callable(hook):
            try:
                ctx = await hook(Request(scope, receive))
            except Exception as e:
                await _send_json(send, 500, {"error": "httpError", "message": str(e)})
                return
            # 请求隔离：ctx 只写入本请求的 contextvars 副本，禁再覆写共享 wire['ctx']。
            # manager 在本 task 内派生每请求子 task，contextvars 按 task 快照继承。
            token = _request_ctx.set(ctx)
        try:
            await manager.handle_request(scope, receive, send)
        finally:
            if token is not None:
                _request_ctx.reset(token)

    async with manager.run():
        config = uvicorn.Config(
            asgi, host=host, port=port, log_level=log_level, lifespan="off"
        )
        await uvicorn.Server(config).serve()
