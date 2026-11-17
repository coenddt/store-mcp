'use strict';

/**
 * MCP Server 装配（D4-4 零语义拆分自 index.js）。
 *
 * SDK 承载加载、text2query 档位解析、ask 依赖注入、每请求上下文注入、
 * tools/call 处理器与 stdio 出口。传输无关，HTTP 出口见 ./http-server.js。
 */

const { SkinError, errorOf, contextErrorOf } = require('./errors');
const { buildSurface } = require('./tools');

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

module.exports = { createServer, createStdioServer };
