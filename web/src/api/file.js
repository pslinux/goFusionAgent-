// 文件预览 API（与终端/巡检分开，避免 api/index.js 继续膨胀）。
//
// 与 api/index.js 的差别：这里没有超时上限之外的共享逻辑——
//   - 预览是「用户点一下就看」的同步请求，必须有超时（否则等于界面假死）；
//   - raw 走浏览器原生 <img>，不进这里。
import { authFetch } from './_fetch'

// 预览要读文件并做 office 解包，比普通接口慢，但仍必须有上限。
const PREVIEW_TIMEOUT_MS = 15000

async function j(path, options = {}) {
  const { timeoutMs, ...rest } = options
  const ms = timeoutMs || PREVIEW_TIMEOUT_MS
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

export const fileApi = {
  // 解析后的预览内容（文本 / 表格 / 文档 / 图片元信息）
  preview: (path) => j('/api/file/preview?path=' + encodeURIComponent(path)),
  // 目录下的文件列表（目录树用它显示文件行）
  list: (dir, all) =>
    j('/api/file/list?dir=' + encodeURIComponent(dir || '') + (all ? '&all=1' : '')),
  // 这个文件可以用哪些程序打开（不含命令，只有候选 id 与可用性）
  openWith: (path) => j('/api/file/open-with?path=' + encodeURIComponent(path)),
  // 用系统默认应用（不传 appId）或指定应用打开
  open: (path, appId) => j('/api/file/open', {
    method: 'POST',
    body: JSON.stringify(appId ? { path, appId } : { path })
  }),
  // 在系统文件管理器里定位到该文件（选中它）
  reveal: (path) => j('/api/file/reveal', { method: 'POST', body: JSON.stringify({ path }) }),
  // 预览面板里的一层目录（目录 + 文件），用于「所在目录」文件树
  tree: (dir, all) =>
    j('/api/file/tree?dir=' + encodeURIComponent(dir || '') + (all ? '&all=1' : '')),
  // 另存为：直接给 <a download> 用的地址（同源 cookie 会一并带上）
  downloadUrl: (path) => '/api/file/download?path=' + encodeURIComponent(path || ''),
  // 图片等需要浏览器自己解码的内容：直接给 <img> 用的地址
  rawUrl: (path) => '/api/file/raw?path=' + encodeURIComponent(path || ''),
  // 终端输出里的路径 → 真实绝对路径（v4.1.3）。
  // dir 传该终端的 cwd：相对路径必须相对它解析，前端不知道这件事。
  resolvePath: (text, dir) =>
    j('/api/file/resolve-path?text=' + encodeURIComponent(text || '') +
      '&dir=' + encodeURIComponent(dir || ''))
}

// 资产（Agent 生成的文件）台账。
//
// 与 fileApi 分开的好处：这一组接口有「扫描会慢一点」的语义，
// 用更长的超时，不和普通预览抢同一份超时预算。
export const artifactApi = {
  // 列出「Agent 生成的文件」；dir 为空表示全部目录
  list: (dir, limit) =>
    j('/api/artifacts?dir=' + encodeURIComponent(dir || '') +
      (limit ? '&limit=' + encodeURIComponent(limit) : '')),
  // 按修改时间扫描某个目录（外部 CLI 在终端里写的文件，面板看不到工具调用）
  scan: (dir, minutes) =>
    j('/api/artifacts/scan?dir=' + encodeURIComponent(dir || '') +
      (minutes ? '&minutes=' + encodeURIComponent(minutes) : ''),
    { timeoutMs: 30000 }),
  // 清空台账（只清列表，不删磁盘文件）
  clear: (dir) => j('/api/artifacts/clear', {
    method: 'POST',
    body: JSON.stringify({ dir: dir || '' })
  })
}

export default fileApi