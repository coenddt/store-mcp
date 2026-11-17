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
 *
 * D4-4 零语义拆分：错误族下沉 ./errors.js、工具面构建下沉 ./tools.js、
 * Server 装配与 stdio 下沉 ./server.js、HTTP 出口下沉 ./http-server.js。
 * 本文件只做门面 re-export，导出面键名 / 键序逐字不变。
 */

const { errorOf } = require('./errors');
const { filterArchived, schemaProjection, buildSurface, exportTools } = require('./tools');
const { createServer, createStdioServer } = require('./server');
const { createHttpServer } = require('./http-server');

module.exports = { exportTools, createServer, createStdioServer, createHttpServer, filterArchived, schemaProjection, buildSurface, errorOf };
