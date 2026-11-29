// 目录 / 文件列表的排序与格式化（供左侧目录树、搜索结果、整树视图共用）。
//
// 为什么要单独成文件而不是写在 DirectoryTree.vue 里：
//   1. 目录树、搜索命中、整树 flatRows 三处必须**同一套规则**，否则
//      「按大小排序后，搜索结果还按名字排」看起来就像排序没生效；
//   2. 这些是纯函数，能直接单测；Vue 单文件组件里写这些只能靠 E2E 反推。
//
// 参照 DeepSeek Harness 桌面端的文件列表：目录恒在前，可在同组内按
// 名称 / 修改时间 / 创建时间 / 大小 / 类型 排序，且方向可翻转。

/** 排序字段 */
export const SORT_FIELDS = [
  { key: 'name', label: '文件名' },
  { key: 'mtime', label: '修改时间' },
  { key: 'ctime', label: '创建时间' },
  { key: 'size', label: '大小' },
  { key: 'type', label: '类型' }
]

const SORT_KEYS = new Set(SORT_FIELDS.map(f => f.key))

/** 某个字段是否可排序；未知值一律回落 name，避免坏 localStorage 让列表乱序 */
export function normalizeSortKey(key) {
  return SORT_KEYS.has(key) ? key : 'name'
}

/**
 * 取某个条目的排序值。
 * 目录没有 size：用 -1 让它在「大小」排序里整组排在文件之前（配合目录前置）。
 * 目录没有 mtime 时有 dirMtime 兜底（见后端 DirItem）。
 *
 * 返回 null 表示「该字段无值」（例如时间解析失败）。null 由 sortEntries
 * 统一放到末尾——不能靠 -Infinity：升序时它会跑到最前面，
 * 这正是「没时间的文件排第一」那个观感的来源（单测抓到过）。
 */
function sortValue(it, key) {
  switch (key) {
    case 'mtime': {
      const s = it.mtime || it.dirMtime
      if (!s) return null
      const t = Date.parse(s)
      return Number.isNaN(t) ? null : t
    }
    case 'ctime': {
      if (!it.ctime) return null
      const t = Date.parse(it.ctime)
      return Number.isNaN(t) ? null : t
    }
    case 'size':
      return it.isDir ? -1 : Number(it.size || 0)
    case 'type': {
      // 类型 = 扩展名；目录排在前（同组由 isDir 保证，这里给个稳定的空串）
      if (it.isDir) return ''
      return String(it.ext || '').toLowerCase() || '~' // 无扩展名排在同类最后
    }
    default:
      return String(it.name || '').toLowerCase()
  }
}

/**
 * 排序条目。
 * @param {Array} list 原始条目（不会被就地修改）
 * @param {{key:string, dir:'asc'|'desc'}} sort 排序配置
 * @returns {Array} 新数组
 *
 * 三条硬规则：
 *   1. 目录恒在文件之前（与文件管理器一致，不受 sort.dir 影响）；
 *   2. 同名时用路径兜底，保证顺序稳定（否则 Vue 复用时行会跳）；
 *   3. sort.dir 只作用于数值/字符串比较，不影响「目录在前」。
 */
export function sortEntries(list, sort) {
  const key = normalizeSortKey(sort && sort.key)
  const desc = (sort && sort.dir) === 'desc'
  const arr = Array.isArray(list) ? list.slice() : []
  arr.sort((a, b) => {
    if (!!a.isDir !== !!b.isDir) return a.isDir ? -1 : 1

    const va = sortValue(a, key)
    const vb = sortValue(b, key)

    // 无值恒排末尾，**与方向无关**：反转方向不该把「没时间的」顶到第一位。
    if (va === null && vb === null) return stableTie(a, b)
    if (va === null) return 1
    if (vb === null) return -1

    let cmp
    if (typeof va === 'number' && typeof vb === 'number') {
      cmp = va - vb
    } else {
      cmp = String(va).localeCompare(String(vb), 'zh-Hans-CN', { numeric: true })
    }
    if (cmp !== 0) return desc ? -cmp : cmp

    // 稳定兜底：同名/同值时按路径，避免两次渲染顺序不同
    return stableTie(a, b)
  })
  return arr
}

function stableTie(a, b) {
  return String(a.path || '').localeCompare(String(b.path || ''))
}

/** 人类可读大小。目录统一给 "—"，不给 "0 B"（0 B 会被误读成空文件） */
export function fmtBytes(n, isDir) {
  if (isDir) return '—'
  const v = Number(n || 0)
  if (!Number.isFinite(v) || v < 0) return '—'
  if (v < 1024) return v + ' B'
  if (v < 1024 * 1024) return (v / 1024).toFixed(0) + ' KB'
  if (v < 1024 * 1024 * 1024) return (v / 1024 / 1024).toFixed(1) + ' MB'
  return (v / 1024 / 1024 / 1024).toFixed(2) + ' GB'
}

/**
 * 时间格式化。列表列宽有限，所以：
 *   - 今天：HH:MM
 *   - 今年：MM-DD
 *   - 更早：YYYY-MM-DD
 * 完整时间放进 title 提示，不占列宽。
 */
export function fmtListTime(s, now = new Date()) {
  if (!s) return ''
  const d = new Date(s)
  if (Number.isNaN(d.getTime())) return ''
  const p = (x) => String(x).padStart(2, '0')
  const sameDay =
    d.getFullYear() === now.getFullYear() &&
    d.getMonth() === now.getMonth() &&
    d.getDate() === now.getDate()
  if (sameDay) return `${p(d.getHours())}:${p(d.getMinutes())}`
  if (d.getFullYear() === now.getFullYear()) return `${p(d.getMonth() + 1)}-${p(d.getDate())}`
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())}`
}

/** 完整时间，给 title 用 */
export function fmtFullTime(s) {
  if (!s) return ''
  const d = new Date(s)
  if (Number.isNaN(d.getTime())) return ''
  const p = (x) => String(x).padStart(2, '0')
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())} ${p(d.getHours())}:${p(d.getMinutes())}:${p(d.getSeconds())}`
}

/**
 * 创建时间是否可信。
 * 非 Windows/macOS 上后端退回 mtime（见 ctime_unix.go），
 * 此时两列会完全一样——界面上要标注「与修改时间相同」，不能让用户以为两次都读到了真值。
 */
export function ctimeIsReal(it) {
  if (!it || !it.ctime) return false
  const c = Date.parse(it.ctime)
  const m = Date.parse(it.mtime || it.dirMtime || '')
  if (Number.isNaN(c)) return false
  if (Number.isNaN(m)) return true
  return c !== m
}