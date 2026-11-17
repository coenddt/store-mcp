/**
 * store-mcp-node 类型声明（手写，与 src/index.js 的 module.exports 一一对应）。
 *
 * 口径：工具描述（JSON Schema）与 MCP SDK 对象为动态结构，用 any / 最小接口承接；
 * 公开门面的返回形状按实现给出。
 */

/** 归档表过滤：剔除「有同名存续表」的 <名>Deleted */
export function filterArchived(names: string[]): string[]

/** schema 投影串：fields + computes 拼「 { a, b }」；无字段返回空串 */
export function schemaProjection(defn: any): string

/** 对外错误形状（spec/03）：主码 + 可选细分码 + 原 message */
export interface SurfaceError {
  code: string
  detailCode?: string
  message: string
}

/** 错误 → { code, detailCode?, message } 总入口 */
export function errorOf(e: any): SurfaceError

/** 装配工具面（模型五工具 + query / describe_schemas，可选 ask） */
export function buildSurface(store: any, opts?: any): { tools: any[]; handlers: Map<string, Function> }

/** 只导出工具描述（不建 server） */
export function exportTools(store: any, opts?: any): { tools: any[] }

/** 装配 MCP Server（未连接传输层） */
export function createServer(store: any, opts?: any): Promise<{ server: any; tools: any[] }>

/** 装配并连接 stdio 传输层 */
export function createStdioServer(store: any, opts?: any): Promise<{ server: any; tools: any[] }>

/** createHttpServer 返回句柄 */
export interface HttpHandle {
  server: import('node:http').Server
  transport: { create: () => object }
  endpoint: string
  close: () => Promise<void>
}

/** streamable HTTP 监听（每请求新建无状态 transport，端口占用不换端口） */
export function createHttpServer(store: any, opts?: any): Promise<HttpHandle>
