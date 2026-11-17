'use strict';

/**
 * store-mcp-node — 为 nodejs-store 已注册 schema 自动生成 MCP 工具面。
 *
 * 语义依据：../spec/*.md（双端 parity，改动先改 spec）。
 * 设计哲学：MCP 只是 GQL 的又一层 AI 客户端皮肤 —— 适配层零语义发明。
 * 三个出口：
 *   exportTools(store, opts)        → { tools }（纯构建，零 SDK 依赖，永远可用）
 *   createStdioServer(store, opts)  → stdio 阻塞运行（同一份工具清单做 tools/list，
 *                                     call 经 spec/02 映射表进 store 原生 API）
 *   createHttpServer(store, opts)   → streamable HTTP 监听（同一份工具清单，无状态传输）
 *
 * store 端口契约见 spec/00：list/get/query/queryOne/insert/update/remove/setContext；
 * 档位上下文 text2query（query 工具强制沙箱）取用顺序：opts.text2query → require('nodejs-store')。
 */

const ARCHIVE_SUFFIX = 'Deleted';

// ── spec/01：归档表过滤（与 store-api / store-graphql / store-grpc 逐字一致）──
/** 归档表过滤：剔除「有同名存续表」的 <名>Deleted（spec/01，四端逐字一致） */
function filterArchived(names) {
  const set = new Set(names);
  return names.filter((n) => !(n.endsWith(ARCHIVE_SUFFIX) && set.has(n.slice(0, -ARCHIVE_SUFFIX.length))));
}

// ── spec/01：schema 投影（fields + computes 均视为字段，与 store-graphql 对齐）──
/** schema 投影串：fields + computes 拼「 { a, b }」；无字段返回空串（spec/01） */
function schemaProjection(defn) {
  const fields = defn ? { ...(defn.fields || {}), ...(defn.computes || {}) } : null;
  const keys = fields ? Object.keys(fields) : [];
  return keys.length ? ` { ${keys.join(', ')} }` : '';
}

// ── spec/01：idField（缺省 _id，定位值原样透传）──
/** 取模型 idField（缺省 _id，定位值原样透传） */
function idFieldOf(defn) {
  return (defn && defn.idField) || '_id';
}

// ── 协议面错误（spec/03 判定链的皮肤侧子集）──
/** 协议面错误类（携带 code / detailCode，供 spec/03 判定链识别） */
class SkinError extends Error {
  constructor(code, message, detailCode) {
    super(message);
    this.name = 'SkinError';
    this.code = code;
    this.detailCode = detailCode;
  }
}

/** 入参必须为 JSON 对象（数组 / 标量拒绝，spec/02） */
function assertObject(value, field) {
  if (value === null || typeof value !== 'object' || Array.isArray(value)) {
    throw new SkinError('invalidBody', `${field} 必须为 JSON 对象（数组/标量拒绝，spec/02）`);
  }
}

// ── spec/03：错误判定链（name 判定跨包安全，不依赖宿主 instanceof）──

/**
 * spec/03 判定链第 1 层：宿主反馈事件 profile_blocked（core 未拦住 = 告警信号）。
 * 事件可能以异常对象携带 type/event_type 到达（宿主 sink 的 per-call 事件面），
 * conformance 的 profile_blocked_event_type 即消费此字段。
 * 主码保持旧值 planError；具体语义放 detailCode（不惊动按 planError 分支的调用方）。
 */
function profileBlockedOf(e) {
  const eventType = e && (e.event_type || e.type);
  if (eventType !== 'profile_blocked' && !(e && e.code === 'profile_blocked')) return null;
  return { code: 'planError', detailCode: 'profileBlocked', message: String(e.message) };
}

/** SkinError（皮肤自身错误）：A1 错误族 machine code 统一 snake_case，legacyCode 供既有调用方过渡 */
function skinErrorOf(e) {
  const out = { code: e.code, message: e.message };
  if (e.code === 'not_found') out.legacyCode = 'notFound';
  if (e.detailCode) out.detailCode = e.detailCode;
  return out;
}

/** 宿主错误类名 → 皮肤主码（NoContext 另接受 machine code `no_context`） */
const NAME_CODES = {
  AskExhausted: 'askExhausted',
  PermissionError: 'permissionDenied',
  NoContextError: 'noContext',
  ProfileViolation: 'profileBlocked',
};

/** 宿主错误类名 → 皮肤主码（NoContext 另接受 machine code no_context） */
function nameCodeOf(e) {
  if (!e) return null;
  if (NAME_CODES[e.name]) return NAME_CODES[e.name];
  if (e.code === 'no_context') return 'noContext';
  return null;
}

/** spec/03「core 稳定错误前缀」→ detailCode（主码仍回旧值 planError，老码原地不动） */
function prefixDetailCode(msg) {
  if (msg.startsWith('ERR_PERMISSION:')) return 'permissionDenied';
  if (msg.startsWith('ERR_NO_CONTEXT:')) return 'noContext';
  if (msg.startsWith('ERR_NOT_FOUND:') || msg.startsWith('ERR_RESOURCE_NOT_FOUND:')) return 'not_found';
  return null;
}

/** 字符串/机器码通道的旧码档（先判 machine code，再判 core 前缀；message 取用口径各自保持原样） */
function legacyErrorOf(e, msg) {
  if (e && (e.code === 'NOT_FOUND' || e.code === 'ERR_NOT_FOUND')) {
    return { code: 'planError', detailCode: 'not_found', message: String(e.message) };
  }
  const detailCode = prefixDetailCode(msg);
  if (!detailCode) return null;
  return { code: 'planError', detailCode, message: msg };
}

/** 错误 → { code, detailCode?, message } 总入口：profile_blocked / SkinError / 类名 / 旧码档 / 兜底 */
function errorOf(e) {
  const blocked = profileBlockedOf(e);
  if (blocked) return blocked;
  if (e && e.name === 'SkinError') return skinErrorOf(e);
  const byName = nameCodeOf(e);
  if (byName) return { code: byName, message: String(e.message) };
  const msg = e && typeof e.message === 'string' ? e.message : '';
  const legacy = legacyErrorOf(e, msg);
  if (legacy) return legacy;
  return { code: 'planError', message: String((e && e.message) || e) };
}

// ── spec/01：工具清单构建（工具对象 + 入参 JSON Schema 直出，无需 zod）──
/** 拼 JSON Schema object 节点（properties + required，零 zod 依赖） */
function obj(properties, required) {
  return { type: 'object', properties, required };
}

/** 单模型五工具（get / list / create / update / delete）+ 入参 JSON Schema 直出 */
function modelTools(name, defn, description) {
  const desc = description || `${name}（MCP 工具面，由 schema 自动生成）`;
  /** 工具描述前缀拼装（「模型说明 — 动作语义」） */
  const d = (s) => `${desc} — ${s}`;
  return [
    { name: `get_${name}`, description: d('按 id 查单条'), inputSchema: obj({ id: { type: 'string', description: '文档 id（原样透传）' } }, ['id']) },
    { name: `list_${name}`, description: d('列表查询：q 为自模型名始的 GQL 余部（与 REST ?q= 同源），空则按 schema 投影'), inputSchema: obj({ q: { type: 'string', description: 'GQL 余部，如 "($condition: @c0) -> { name }"' }, params: { type: 'object', description: 'GQL params（键 = 去掉 @ 的引用名）' } }, []) },
    { name: `create_${name}`, description: d('插入文档'), inputSchema: obj({ body: { type: 'object', description: '文档对象' } }, ['body']) },
    { name: `update_${name}`, description: d('按 id 定位后部分更新'), inputSchema: obj({ id: { type: 'string' }, set: { type: 'object', description: '待更新字段集' } }, ['id', 'set']) },
    { name: `delete_${name}`, description: d('按 id 定位删除'), inputSchema: obj({ id: { type: 'string' } }, ['id']) },
  ];
}

const QUERY_TOOL = {
  name: 'query',
  description: '全局 GQL 直查（只读沙箱：强制 text2query 档，core 硬限 1000 行 / 深度 3，禁 route_override）。gql 为自模型名始的完整 GQL 查询串，条件值一律参数化（@key 引用，值放 params）',
  inputSchema: obj({ gql: { type: 'string' }, params: { type: 'object' } }, ['gql']),
};

const ASK_TOOL = {
  name: 'ask',
  description: 'AI 问数（只读）：自然语言 → 宿主 ask() 编排（LLM 翻译 → text2query 档校验执行 → 失败结构化回喂重试）。成功返回 {data, attempts, events}；失败显式报错（不降级、不返回空结果）',
  inputSchema: obj({ question: { type: 'string', description: '自然语言问题' } }, ['question']),
};

const DESCRIBE_TOOL = {
  name: 'describe_schemas',
  description: '列出可用数据模型及其字段/关系/计算列（权限过滤后的紧凑 JSON）。翻译 GQL 前先调用本工具获取 schema；无权限上下文时仅返回模型名与字段名',
  inputSchema: obj({}, []),
};

/** 单模型的工具清单 + handler 注册（工具名冲突在装配期硬失败；模型级 hidden 跳过） */
function addModelTools(store, name, defn, tools, handlers) {
  const xm = (defn && defn['x-mcp']) || {};
  if (xm.hidden) return; // spec/01 注记：模型级 hidden
  const proj = schemaProjection(defn);
  const idField = idFieldOf(defn);
  for (const t of modelTools(name, defn, defn && defn.description)) {
    if (tools.some((x) => x.name === t.name)) {
      throw new Error(`ERR_NAME_CONFLICT:工具名 "${t.name}" 冲突（spec/01）`);
    }
    tools.push(t);
    handlers.set(t.name, modelHandler(store, t.name, name, proj, idField));
  }
}

/**
 * spec/01：ask 仅 opts.llm 提供时注册；配 llm 缺 ctx 装配期抛错（fail-secure）。
 * HTTP 传输下 ctx 随请求到达（ctxFromRequest），装配期无静态 ctx 属正常。
 * @returns {boolean} 是否注册 ask
 */
function askEnabled(opts) {
  if (opts.llm === undefined || opts.llm === null) return false;
  if ((opts.ctx === undefined || opts.ctx === null) && typeof opts.ctxFromRequest !== 'function') {
    throw new Error(
      'store-mcp: opts.llm 已提供但缺 opts.ctx —— ask 工具需要服务端用户上下文（如 {userId, roles}）；'
      + 'ctx 属受信参数，不进任何工具入参（D5）');
  }
  return true;
}

/**
 * 收集工具面（归档过滤 + x-mcp 注记 + ask 启用守卫）。
 * @returns {{tools: object[], handlers: Map<string, Function>}}
 */
function buildSurface(store, opts = {}) {
  const names = opts.resources || filterArchived(store.list());
  const tools = [];
  const handlers = new Map();

  for (const name of names) {
    const defn = typeof store.get === 'function' ? store.get(name) : null;
    addModelTools(store, name, defn, tools, handlers);
  }

  // spec/02：query 工具强制 text2query 档 —— 档位上下文取用顺序见文件头
  tools.push(QUERY_TOOL);
  handlers.set('query', queryHandler(store, opts));

  // spec/01：describe_schemas —— AI 自主翻译 GQL 前的 schema 出口（零入参；ctx 走 opts，不进 inputSchema）
  tools.push(DESCRIBE_TOOL);
  handlers.set('describe_schemas', describeHandler(store, opts));

  if (askEnabled(opts)) {
    tools.push(ASK_TOOL);
    handlers.set('ask', askHandler(opts));
  }

  return { tools, handlers };
}

// ── spec/02：映射表 handler ──

/** 模型工具 handler：按工具名前缀分派到 store 原生 API（get 缺失即 not_found） */
function modelHandler(store, toolName, name, proj, idField) {
  const verb = toolName.slice(0, toolName.indexOf('_'));
  return async (args) => {
    switch (verb) {
      case 'get': {
        const row = await store.queryOne(`${name}($condition: @c0)${proj}`, { c0: { [idField]: args.id } }, null);
        if (row === null || row === undefined) {
          throw new SkinError('not_found', `${name} ${args.id} not found`);
        }
        return row;
      }
      case 'list':
        return store.query(args.q ? `${name}${args.q}` : `${name}${proj}`, args.params, null);
      case 'create':
        assertObject(args.body, 'body');
        return store.insert(name, args.body);
      case 'update':
        assertObject(args.set, 'set');
        return store.update(name, { [idField]: args.id }, args.set);
      case 'delete':
        return store.remove(name, { [idField]: args.id });
      default:
        throw new SkinError('planError', `未知工具动词: ${verb}`);
    }
  };
}

/** 全局 query 工具 handler：强制 text2query 沙箱、routeOverride 恒 null */
function queryHandler(store, opts) {
  return async (args) => {
    if (typeof args.gql !== 'string' || !args.gql.trim()) {
      throw new SkinError('invalidParam', 'gql 必须为非空字符串（自模型名始，spec/02）');
    }
    const t2q = opts.text2query; // createStdioServer 装配期已解析；exportTools 不执行无此键
    /** 单次 GQL 直查闭包（routeOverride 恒 null，D5 / CWE-639） */
    const run = () => store.query(args.gql, args.params, null); // routeOverride 恒 null（D5/CWE-639）
    if (typeof t2q === 'function') return t2q(run);
    return run(); // 测试注入路径之外不可达：装配期已守卫
  };
}

/** describe 工具 handler：委托宿主 describeForAi（缺失即显式报错） */
function describeHandler(store, opts) {
  return async () => {
    if (typeof store.describeForAi !== 'function') {
      throw new SkinError('planError', 'store 未提供 describeForAi（需提供该门面的 nodejs-store 宿主）');
    }
    return store.describeForAi(opts.ctx === undefined ? null : opts.ctx);
  };
}

/** ask 工具 handler：委托宿主 ask，返回 data / attempts / events 全量 */
function askHandler(opts) {
  return async (args) => {
    if (typeof args.question !== 'string' || !args.question.trim()) {
      throw new SkinError('invalidParam', 'question 必须为非空自然语言字符串');
    }
    // 护栏零新增：档位/只读/回喂/硬限全在宿主 ask()；AskResult(data, attempts, events) 全量返回
    const r = await opts.hostAsk(args.question);
    return { data: r.data, attempts: r.attempts, events: r.events };
  };
}

// ── 双出口 ──

/**
 * 纯构建工具清单（零 SDK 依赖，永远可用；对齐 store-grpc buildProto 先例）。
 */
function exportTools(store, opts = {}) {
  return { tools: buildSurface(store, opts).tools };
}

/** 承载 SDK（可选依赖；缺装时给出安装指引） */
function loadSdk() {
  try {
    return {
      Server: require('@modelcontextprotocol/sdk/server/index.js').Server,
      Schemas: require('@modelcontextprotocol/sdk/types.js'),
    };
  } catch (e) {
    throw new Error(
      `store-mcp-node 缺承载依赖 @modelcontextprotocol/sdk（${e.message}）。`
      + '安装：npm i @modelcontextprotocol/sdk');
  }
}

/**
 * spec/02：query 工具强制 text2query 档 —— opts.text2query 优先，缺省从宿主取，两者皆无 ⇒ 拒绝装配。
 * @param {object} opts 装配参数（就地回填 opts.text2query）
 */
function resolveText2query(opts) {
  if (typeof opts.text2query === 'function') return;
  try {
    opts.text2query = require('nodejs-store').text2query;
  } catch { /* 宿主未装：下方守卫统一裁决 */ }
  if (typeof opts.text2query !== 'function') {
    throw new Error(
      'store-mcp: query 工具强制 text2query 档（spec/02），但未取得档位上下文。'
      + '安装 nodejs-store 或传 opts.text2query（签名 fn(async fn) -> Promise）');
  }
}

/** spec/01：ask 依赖装配（opts.llm 提供时）—— 缺 ctx 硬失败，hostAsk 缺省从宿主注入 */
function resolveAskDeps(opts) {
  if (opts.llm == null) return;
  if (opts.ctx == null && typeof opts.ctxFromRequest !== 'function') {
    throw new Error('store-mcp: opts.llm 已提供但缺 opts.ctx（fail-secure，spec/01）');
  }
  if (typeof opts.hostAsk === 'function') return;
  try {
    const host = require('nodejs-store');
    opts.hostAsk = (q) => host.ask(q, { llm: opts.llm, ctx: opts.ctx });
  } catch (e) {
    throw new Error(`store-mcp: ask 工具需要宿主 nodejs-store（${e.message}）。安装：npm i nodejs-store`);
  }
}

/**
 * spec/02：contextProvider 抛错分档 —— 主码仍回旧值 planError（不惊动下游分支），
 * 具体语义放 detailCode：PermissionError ⇒ permissionDenied，
 * 其余（含解析/网络失败）⇒ unauthenticated（禁静默兜底）。
 */
function contextErrorOf(e) {
  if (e && e.name === 'PermissionError') return new SkinError('permissionDenied', String(e.message));
  return new SkinError('planError', String(e && e.message !== undefined ? e.message : e), 'unauthenticated');
}

/** spec/02：装配并注入请求上下文（null/undefined 同样显式注入 ⇒ 清除语义落地） */
async function applyRequestContext(store, opts, req) {
  if (!opts.contextProvider) return;
  let ctx;
  try {
    ctx = await opts.contextProvider(req.params._meta);
  } catch (e) {
    throw contextErrorOf(e);
  }
  await store.setContext(ctx === undefined ? null : ctx);
}

/** tools/call 处理器：错误一律转结构化结果（成功响应不含任何 error 键，spec/03 正向断言） */
function makeCallTool(store, opts, handlers) {
  return async (req) => {
    const name = req.params.name;
    const args = req.params.arguments || {};
    const handler = handlers.get(name);
    try {
      if (!handler) throw new SkinError('invalidParam', `未知工具: ${name}`);
      await applyRequestContext(store, opts, req);
      const data = await handler(args);
      return { content: [{ type: 'text', text: JSON.stringify(data === undefined ? null : data) }] };
    } catch (e) {
      const err = errorOf(e);
      return { isError: true, content: [{ type: 'text', text: JSON.stringify(err) }] };
    }
  };
}

/**
 * 装配 MCP Server（全部守卫在此，不绑传输——测试经 InMemoryTransport、v1 HTTP 经此复用）。
 */
async function createServer(store, opts = {}) {
  const sdk = loadSdk();
  resolveText2query(opts);
  resolveAskDeps(opts);

  const { tools, handlers } = buildSurface(store, opts);
  const server = new sdk.Server(
    { name: opts.name || 'store-mcp', version: opts.version || '0.1.0' },
    { capabilities: { tools: {} } });

  server.setRequestHandler(sdk.Schemas.ListToolsRequestSchema, async () => ({ tools }));
  server.setRequestHandler(sdk.Schemas.CallToolRequestSchema, makeCallTool(store, opts, handlers));

  return { server, tools };
}

/**
 * stdio 阻塞运行：装配 + StdioServerTransport。
 */
async function createStdioServer(store, opts = {}) {
  const { StdioServerTransport } = require('@modelcontextprotocol/sdk/server/stdio.js');
  const r = await createServer(store, opts);
  await r.server.connect(new StdioServerTransport());
  return r;
}

/**
 * streamable HTTP 监听：装配 + 每请求一个 StreamableHTTPServerTransport。
 * opts: { port = 8635, host = '127.0.0.1', ctx = null, ctxFromRequest = null, endpoint = '/mcp' }
 * - SDK 无状态模式禁止复用 transport（webStandardStreamableHttp 硬约束：复用会串消息 ID），
 *   故每个请求新建 transport + MCP Server；每请求 ctx 因此天然隔离。
 * - ctxFromRequest: async (req) => ctxObj —— 每请求身份解码钩子，与静态 ctx 互斥（同给抛错）。
 * - GET/DELETE 交给 SDK 默认行为，不做自定义会话管理。
 * - 端口占用不换端口：listen 的原生错误原样抛出（禁静默漂移）。
 * @returns {Promise<{server: import('node:http').Server, transport: {create: () => object}, endpoint: string, close: () => Promise<void>}>}
 */
/** 上下文装配模式守卫：ctxFromRequest 必须为函数；静态 ctx 与每请求身份解码互斥 */
function assertCtxModes(opts, ctxFromRequest) {
  if (ctxFromRequest !== undefined && ctxFromRequest !== null && typeof ctxFromRequest !== 'function') {
    throw new Error('store-mcp: opts.ctxFromRequest 必须为 async (req) => ctx 函数');
  }
  if (opts.ctx !== undefined && opts.ctx !== null && typeof ctxFromRequest === 'function') {
    throw new Error(
      'store-mcp: opts.ctx 与 opts.ctxFromRequest 互斥 —— 静态上下文与每请求身份解码不可同时装配'
      + '（HTTP 下 ctx 由 ctxFromRequest 逐请求决定）');
  }
}

/** streamable HTTP 传输（SDK 版本不足时给出升级指引） */
function loadHttpTransport() {
  try {
    return require('@modelcontextprotocol/sdk/server/streamableHttp.js').StreamableHTTPServerTransport;
  } catch (e) {
    throw new Error(
      `store-mcp-node 的 @modelcontextprotocol/sdk 缺 streamableHttp 传输（${e.message}）。`
      + '升级：npm i @modelcontextprotocol/sdk');
  }
}

/** 建请求级 server + transport 并登记（无状态模式禁复用 transport：复用会串消息 ID） */
async function openConnection(wire, req) {
  const wireOpts = { ...wire.opts };
  if (typeof wire.ctxFromRequest === 'function') wireOpts.ctx = await wire.ctxFromRequest(req);
  const { server: mcpServer } = await createServer(wire.store, wireOpts);
  const transport = wire.createTransport();
  const conn = { transport, mcpServer };
  wire.active.add(conn);
  return conn;
}

/** 连接清理（关闭失败仅告警，不吞掉已发生的错误语义） */
function cleanupConnection(active, conn) {
  active.delete(conn);
  Promise.allSettled([conn.transport.close(), conn.mcpServer.close()]).then((rs) => {
    for (const r of rs) if (r.status === 'rejected') console.error('store-mcp: HTTP 连接清理失败', r.reason);
  });
}

/** 失败响应：未发出头 ⇒ 500 JSON；已开始（如 SSE）⇒ 断开连接以显式失败，禁静默截断 */
function failResponse(res, e) {
  if (res.headersSent) {
    res.destroy(e);
    return;
  }
  res.writeHead(500, { 'content-type': 'application/json; charset=utf-8' });
  res.end(JSON.stringify({ error: 'httpError', message: String((e && e.message) || e) }));
}

/** 单请求处理：路径分流 → 建连接 → 交给 SDK（内部按 req.method 分流 POST/GET/DELETE） */
function makeHttpHandler(wire) {
  const { endpoint } = wire;
  return async (req, res) => {
    try {
      const { pathname } = new URL(req.url || '/', `http://${req.headers.host || 'localhost'}`);
      if (pathname !== endpoint) {
        res.writeHead(404, { 'content-type': 'application/json; charset=utf-8' });
        res.end(JSON.stringify({ error: 'not_found', legacyError: 'notFound', message: `未知路径 ${pathname}（MCP endpoint 为 ${endpoint}）` }));
        return;
      }
      const conn = await openConnection(wire, req);
      res.on('close', () => cleanupConnection(wire.active, conn));
      await conn.mcpServer.connect(conn.transport);
      await conn.transport.handleRequest(req, res);
    } catch (e) {
      failResponse(res, e);
    }
  };
}

/** 监听一次，失败原样抛出（端口占用不换端口，禁静默漂移） */
function listenOnce(server, port, host) {
  return new Promise((resolve, reject) => {
    /** listen 成功回调：摘掉 error 监听并 resolve */
    const onListening = () => { server.off('error', onError); resolve(); };
    /** listen 失败回调：摘掉 listening 监听并 reject（不换端口，禁静默漂移） */
    const onError = (e) => { server.off('listening', onListening); reject(e); };
    server.once('error', onError);
    server.once('listening', onListening);
    server.listen(port, host);
  });
}

/** 关闭监听并清理全部活跃连接 */
async function closeServer(server, active) {
  const closed = new Promise((resolve, reject) => {
    server.close((err) => (err ? reject(err) : resolve()));
  });
  if (typeof server.closeAllConnections === 'function') server.closeAllConnections();
  await closed;
  const conns = [...active];
  active.clear();
  await Promise.all(conns.map((conn) => Promise.allSettled([conn.transport.close(), conn.mcpServer.close()])));
}

/**
 * streamable HTTP 监听：装配 + 每请求一个 StreamableHTTPServerTransport。
 * opts: { port = 8635, host = '127.0.0.1', ctx = null, ctxFromRequest = null, endpoint = '/mcp' }
 * - SDK 无状态模式禁止复用 transport（webStandardStreamableHttp 硬约束：复用会串消息 ID），
 *   故每个请求新建 transport + MCP Server；每请求 ctx 因此天然隔离。
 * - ctxFromRequest: async (req) => ctxObj —— 每请求身份解码钩子，与静态 ctx 互斥（同给抛错）。
 * - GET/DELETE 交给 SDK 默认行为，不做自定义会话管理。
 * @returns {Promise<{server: import('node:http').Server, transport: {create: () => object}, endpoint: string, close: () => Promise<void>}>}
 */
async function createHttpServer(store, opts = {}) {
  const http = require('node:http');

  const port = opts.port === undefined ? 8635 : opts.port;
  const host = opts.host || '127.0.0.1';
  const endpoint = opts.endpoint || '/mcp';
  const ctxFromRequest = opts.ctxFromRequest;

  assertCtxModes(opts, ctxFromRequest);

  const StreamableHTTPServerTransport = loadHttpTransport();

  // 装配期先过一遍守卫（text2query 档位 / ask 依赖）：失败立即抛，不等首个请求才 500
  await createServer(store, { ...opts });

  /** 每请求新建无状态 transport（SDK 禁止复用，防串消息 ID） */
  const createTransport = () => new StreamableHTTPServerTransport({ sessionIdGenerator: undefined });
  const active = new Set(); // 活跃请求的 { transport, mcpServer }
  const wire = { store, opts, ctxFromRequest, createTransport, active, endpoint };
  const server = http.createServer(makeHttpHandler(wire));

  await listenOnce(server, port, host);
  return { server, transport: { create: createTransport }, endpoint, close: () => closeServer(server, active) };
}

module.exports = { exportTools, createServer, createStdioServer, createHttpServer, filterArchived, schemaProjection, buildSurface, errorOf };
