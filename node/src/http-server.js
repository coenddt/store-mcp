'use strict';

/**
 * streamable HTTP 出口（D4-4 零语义拆分自 index.js）。
 *
 * 每请求一个 StreamableHTTPServerTransport（SDK 无状态模式禁复用）、路径分流、
 * 连接登记/清理、监听与关闭。装配复用 ./server.js 的 createServer。
 */

const { createServer } = require('./server');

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

module.exports = { createHttpServer };
