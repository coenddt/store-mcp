'use strict';

/**
 * conformance / mcp.test 共用的 InMemory 装配辅助（http-server.test 只取 askOpts）：
 * 低层 Server + InMemoryTransport 双端连接、query 档探针前奏、ask 装配参数工厂。
 */

const index = require('../../src/index.js');
const { Client } = require('@modelcontextprotocol/sdk/client/index.js');
const { InMemoryTransport } = require('@modelcontextprotocol/sdk/inMemory.js');

/** InMemory 双端连接：createServer + SDK 客户端（clientName 仅连接标识，不参与断言） */
async function startInMemory(store, opts = {}, clientName = 'test-client') {
  // 缺省注入 mock 档位上下文（不测装配守卫的用例不该被它干扰；守卫用例直接调 createServer）
  if (opts.text2query === undefined) opts.text2query = async (fn) => fn();
  const { server } = await index.createServer(store, opts);
  const client = new Client({ name: clientName, version: '0.0.0' });
  const [ct, st] = InMemoryTransport.createLinkedPair();
  await Promise.all([server.connect(st), client.connect(ct)]);
  return { client, store };
}

/** query 档探针前奏：强制 text2query 装配，calledInProfile() 在断言处读探针 */
async function startWithProfile(store) {
  let inProfile = false;
  const { client } = await startInMemory(store, {
    text2query: async (fn) => { inProfile = true; return fn(); },
  });
  return { client, calledInProfile: () => inProfile };
}

/** ask 装配参数（llm + ctx + 纯桩 hostAsk）：工厂化保证每用例独立实例（与内联创建同语义） */
function askOpts() {
  return {
    llm: 'gpt',
    ctx: { userId: 'u1', roles: ['admin'] },
    hostAsk: async () => ({ data: [1], attempts: [{ rows: 1 }], events: [] }),
  };
}

module.exports = { startInMemory, startWithProfile, askOpts };
