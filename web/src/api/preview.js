// 预览与巡检的 API 封装（与 api/index.js 分开，避免那个文件继续膨胀）。
//
// 为什么单独一个文件：巡检是低频配置型调用，混在 api/index.js 里会让
// 「哪些接口会被频繁请求」看不出来。
//
// 注意（v3.0.0）：终端输出的「右侧预览」已移除——用户要的是「右侧看左侧文件」，
// 不是「右侧实时看终端」。文件预览见 api/file.js。
import { authFetch } from './_fetch'

// 与 api/index.js 一致：必须有超时，否则后端卡住时界面永久转圈。
const TIMEOUT_MS = 15000

async function j(path, options = {}) {
  const { timeoutMs, ...rest } = options
  const ms = timeoutMs || TIMEOUT_MS
  const signal = rest.signal || AbortSignal.timeout(ms)
  let res
  try {
    res = await authFetch(path, {
      headers: { 'Content-Type': 'application/json' },
      ...rest,
      signal
    })
  } catch (e) {
    if (e.name === 'TimeoutError' || e.name === 'AbortError') {
      throw new Error(`请求超时（${Math.round(ms / 1000)} 秒）：服务无响应`)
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

export const inspectorApi = {
  status: () => j('/api/inspector'),
  run: () => j('/api/inspector/run', { method: 'POST', body: '{}' }),
  save: (body) => j('/api/inspector/settings', { method: 'POST', body: JSON.stringify(body || {}) })
}

export default inspectorApi