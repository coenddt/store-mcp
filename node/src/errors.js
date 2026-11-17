'use strict';

/**
 * 协议面错误族（D4-4 零语义拆分自 index.js）。
 *
 * spec/03 判定链的皮肤侧子集：SkinError 错误类、入参对象守卫、profile_blocked / 类名 /
 * core 前缀 / 旧码档逐层判定，以及 contextProvider 抛错分档。纯函数，判定顺序逐字不变。
 */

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

/**
 * spec/02：contextProvider 抛错分档 —— 主码仍回旧值 planError（不惊动下游分支），
 * 具体语义放 detailCode：PermissionError ⇒ permissionDenied，
 * 其余（含解析/网络失败）⇒ unauthenticated（禁静默兜底）。
 */
function contextErrorOf(e) {
  if (e && e.name === 'PermissionError') return new SkinError('permissionDenied', String(e.message));
  return new SkinError('planError', String(e && e.message !== undefined ? e.message : e), 'unauthenticated');
}

module.exports = { SkinError, assertObject, errorOf, contextErrorOf };
