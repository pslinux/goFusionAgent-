// 内置 Fusion Agent 的前端 API（对齐 Antigravity CLI 的 Remote Control 视图能力）
import { authFetch } from './_fetch'

const BASE = '/api/agent'

// 与 api/index.js 一致：请求必须有超时，否则后端卡住时界面永久转圈。
// 内置 Agent 的某些接口本来就会慢（压缩大上下文、slash 里跑命令），因此给 60 秒。
const TIMEOUT_MS = 60000

async function j(path, options = {}) {
  const { timeoutMs, ...rest } = options
  const ms = timeoutMs || TIMEOUT_MS
  const signal = rest.signal || AbortSignal.timeout(ms)
  let res
  try {
    res = await authFetch(BASE + path, {
      headers: { 'Content-Type': 'application/json' },
      ...rest,
      signal
    })
  } catch (e) {
    if (e.name === 'TimeoutError' || e.name === 'AbortError') {
      throw new Error(`请求超时（${Math.round(ms / 1000)} 秒未响应）：会话可能正忙，请稍后重试`)
    }
    throw new Error('无法连接后端：' + (e.message || '网络错误'))
  }
  if (!res.ok) {
    let msg = 'HTTP ' + res.status
    try {
      const body = await res.json()
      if (body.error) msg = String(body.error)
    } catch (e) { /* 非 JSON */ }
    throw new Error(msg)
  }
  if (res.status === 204) return null
  return res.json()
}

export const agentApi = {
  // 会话
  sessions: () => j('/sessions'),
  createSession: (body) => j('/sessions', { method: 'POST', body: JSON.stringify(body || {}) }),
  session: (id) => j('/sessions/' + encodeURIComponent(id)),
  resume: (id, body) => j('/sessions/' + encodeURIComponent(id) + '/resume', { method: 'POST', body: JSON.stringify(body || {}) }),
  fork: (id) => j('/sessions/' + encodeURIComponent(id) + '/fork', { method: 'POST', body: '{}' }),
  compact: (id, keep) => j('/sessions/' + encodeURIComponent(id) + '/compact', { method: 'POST', body: JSON.stringify({ keep: keep || 0 }) }),
  checkpoint: (id, label) => j('/sessions/' + encodeURIComponent(id) + '/checkpoint', { method: 'POST', body: JSON.stringify({ label }) }),
  rewind: (id, index) => j('/sessions/' + encodeURIComponent(id) + '/rewind', { method: 'POST', body: JSON.stringify({ index }) }),
  rename: (id, title) => j('/sessions/' + encodeURIComponent(id) + '/rename', { method: 'POST', body: JSON.stringify({ title }) }),
  removeSession: (id) => j('/sessions/' + encodeURIComponent(id), { method: 'DELETE' }),
  // 批量删除：一次请求删多条（侧栏多选后用）
  removeSessions: (ids) => j('/sessions', { method: 'DELETE', body: JSON.stringify({ ids: ids || [] }) }),
  exportSession: (id, format) => j('/sessions/' + encodeURIComponent(id) + '/export?format=' + encodeURIComponent(format || 'md')),

  // 状态 / 工具 / 设置
  state: (q) => j('/state?' + new URLSearchParams(q || {}).toString()),
  tools: (q) => j('/tools?' + new URLSearchParams(q || {}).toString()),
  settings: (q) => j('/settings?' + new URLSearchParams(q || {}).toString()),
  saveSettings: (body) => j('/settings', { method: 'POST', body: JSON.stringify(body || {}) }),

  // 斜杠命令
  slash: (body) => j('/slash', { method: 'POST', body: JSON.stringify(body || {}) }),

  // 权限确认
  approve: (body) => j('/approve', { method: 'POST', body: JSON.stringify(body || {}) }),

  // 会话级「全部同意」（与全局 /api/permissions 的持久策略不是一回事）
  permission: (sessionId, dir) =>
    j('/permissions?' + new URLSearchParams({ sessionId: sessionId || '', dir: dir || '' }).toString()),
  savePermission: (body) => j('/permissions', { method: 'POST', body: JSON.stringify(body || {}) }),

  // 对话：返回原始 Response，由调用方逐块解析 SSE
  //
  // 这里不能用「整体超时」：一次回答可能很久（思考 + 多轮工具）。
  // 但也不能完全不管——如果上游一声不响地卡住，用户只能看着转圈。
  // 折中：给「建立连接」加超时（30 秒拿不到响应头就判失败），
  // 连接建立后的静默由后端的心跳（15 秒一条 SSE 注释）兜住。
  chat: (body, signal) => {
    const ctl = new AbortController()
    const onAbort = () => ctl.abort()
    if (signal) signal.addEventListener('abort', onAbort, { once: true })
    const timer = setTimeout(() => ctl.abort(), 30000)
    return authFetch(BASE + '/chat', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(body || {}),
      signal: ctl.signal
    }).finally(() => clearTimeout(timer))
  }
}

// parseSSE 把聊天响应流解析为事件回调。
// 手写解析而不是用 EventSource：需要 POST + 自定义头，且浏览器 EventSource 不支持。
export async function parseSSE(res, onEvent) {
  if (!res.ok) {
    let msg = 'HTTP ' + res.status
    try {
      const j = await res.json()
      if (j.error) msg = j.error
    } catch (e) { /* ignore */ }
    throw new Error(msg)
  }
  if (!res.body) throw new Error('当前浏览器不支持流式响应')
  const reader = res.body.getReader()
  const decoder = new TextDecoder()
  let buf = ''
  while (true) {
    const { done, value } = await reader.read()
    if (done) break
    buf += decoder.decode(value, { stream: true })
    // SSE 事件以空行分隔
    let idx
    while ((idx = buf.indexOf('\n\n')) >= 0) {
      const chunk = buf.slice(0, idx)
      buf = buf.slice(idx + 2)
      for (const line of chunk.split('\n')) {
        const trimmed = line.trim()
        if (!trimmed || trimmed.startsWith(':')) continue
        if (!trimmed.startsWith('data:')) continue
        const data = trimmed.slice(5).trim()
        if (!data) continue
        try {
          onEvent(JSON.parse(data))
        } catch (e) { /* 忽略坏帧，避免整段流中断 */ }
      }
    }
  }
}