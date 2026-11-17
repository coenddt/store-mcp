'use strict';

/**
 * MCP 工具面构建（D4-4 零语义拆分自 index.js）。
 *
 * spec/01 归档过滤与 schema 投影、spec/01 单模型五工具 + 全局三工具（query / ask /
 * describe_schemas）、spec/02 映射表 handler。零 SDK 依赖，纯构建。
 */

const { SkinError, assertObject } = require('./errors');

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

/**
 * 纯构建工具清单（零 SDK 依赖，永远可用；对齐 store-grpc buildProto 先例）。
 */
function exportTools(store, opts = {}) {
  return { tools: buildSurface(store, opts).tools };
}

module.exports = { filterArchived, schemaProjection, buildSurface, exportTools };
