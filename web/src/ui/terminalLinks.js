// 终端输出里「可点击的文件路径」（v4.1.3）。
//
// 需求：终端里打印出的路径（`internal/api/x.go:42:3`、`D:\a\b.md`、`web/dist`）
// 能直接点，点开在右侧预览；并能选打开方式（侧栏 / 浮窗 / 外部应用）。
//
// 三个必须解决的问题（不解决就是「看起来能用、实际很烦」）：
//   1. **不能每行每次悬停都发请求**：xterm 的 provideLinks 在鼠标移动时会对
//      不同行反复调用，一屏 40 行滚一遍就是 40 个请求。
//      → 本地先用正则粗筛（零 IO），只有像路径的行才去问后端；
//        结果按「行文本」缓存，同一行只问一次。
//   2. **相对路径的基准是终端的 cwd**，不是浏览器，也不是面板进程的 cwd。
//      → 后端解析（见 internal/api/pathlink.go），这里把 tab.dir 传过去。
//   3. **不存在的路径不该画下划线**：点了 404 会让人以为功能坏了。
//      → 后端返回 items（已确认存在）才建 link；不存在的只在 title 里说明。
//
// 为什么用 registerLinkProvider 而不是自己监听鼠标：
//   xterm 已经处理了滚动、折行、宽字符（CJK 双宽）的坐标换算。
//   自己算 mouse→buffer 坐标在折行 + 中文场景下必错。

import { fileApi } from '../api/file'

// 本地粗筛：只有含分隔符或「名字.扩展名」的行才值得问后端。
// 与后端的正则保持「前端更宽松」：前端只用来省请求，判定权在后端。
const LIKELY_PATH = /(?:[A-Za-z]:[\\/]|(?:[\w.-]+[\\/])+[\w.-]+|[\w-]+\.[A-Za-z]{1,9}\b)/

// 缓存：行文本 → links 或 null（null = 这行没有可点路径）
// 上限 500 行：一屏约 40 行，500 足够覆盖常见滚动范围，又不会无限涨。
const CACHE_MAX = 500
const cache = new Map()
// pending 单独记：请求在飞的时候不能把这一行判为「无链接」。
// 踩过的坑：早期用 cache.set(text, null) 占位，于是鼠标一动（xterm 会对同一行
// 反复调 provideLinks）就命中 null → 立刻返回「无链接」，
// 等请求回来时才补上。表现为「第一次悬停没下划线，动一下鼠标才有」。
const pending = new Set()

function cacheGet(k) {
  if (!cache.has(k)) return undefined
  const v = cache.get(k)
  cache.delete(k) // LRU：命中后移到末尾
  cache.set(k, v)
  return v
}
function cacheSet(k, v) {
  if (cache.size >= CACHE_MAX) {
    const first = cache.keys().next().value
    cache.delete(first)
  }
  cache.set(k, v)
}

/**
 * 在 xterm 实例上注册路径链接。
 * @param {import('@xterm/xterm').Terminal} term
 * @param {{getDir: () => string, onOpen: (item, event) => void}} opts
 * @returns {{dispose: () => void}}
 */
export function attachPathLinks(term, opts) {
  const getDir = opts.getDir || (() => '')
  const onOpen = opts.onOpen || (() => {})

  const provider = {
    provideLinks(bufferLineNumber, callback) {
      let line
      try {
        line = term.buffer.active.getLine(bufferLineNumber - 1)
      } catch {
        callback(undefined)
        return
      }
      const text = line ? line.translateToString(true) : ''
      if (!text || text.length > 2000 || !LIKELY_PATH.test(text)) {
        callback(undefined)
        return
      }

      const cached = cacheGet(text)
      if (cached !== undefined) {
        callback(cached === null ? undefined : cached)
        return
      }
      // 已经在请求这一行了：这次先不返回，等请求回来时 xterm 会因
      // 装饰变化重新询问（pointerCursor 的 hover 会触发）。
      // 关键是不能返回「无链接」，否则第一次悬停必然看不到下划线。
      if (pending.has(text)) {
        callback(undefined)
        return
      }
      pending.add(text)

      fileApi.resolvePath(text, getDir())
        .then(res => {
          const items = (res && res.items) || []
          if (!items.length) {
            cacheSet(text, null)
            callback(undefined)
            return
          }
          // xterm 需要 1-based 列号；用 raw 在行内 indexOf 定位
          // （后端给的是清洗后的 path，可能与屏幕写法差一个 ./，优先匹配 raw）
          let from = 0
          const links = []
          for (const it of items) {
            const needle = it.raw || it.path
            let idx = text.indexOf(needle, from)
            if (idx < 0) idx = text.indexOf(it.path, from)
            if (idx < 0) continue
            from = idx + needle.length
            links.push({
              range: {
                start: { x: idx + 1, y: bufferLineNumber },
                end: { x: idx + needle.length, y: bufferLineNumber }
              },
              text: needle,
              activate: (event) => onOpen({ ...it, raw: needle }, event),
              // pointerCursor + underline 是 xterm 官方支持的装饰项，
              // 不写这两项就既没下划线也没手型光标——用户完全看不出能点。
              decorations: { pointerCursor: true, underline: true }
            })
          }
          const result = links.length ? links : null
          cacheSet(text, result)
          callback(result || undefined)
        })
        .catch(() => {
          cacheSet(text, null)
          callback(undefined)
        })
        .finally(() => { pending.delete(text) })
    }
  }

  const disposable = term.registerLinkProvider(provider)
  return {
    dispose() {
      try { disposable.dispose() } catch { /* 已销毁 */ }
    },
    /** 清空缓存（切目录后旧结果可能失效） */
    clear() { cache.clear() }
  }
}

/** 供测试：清空模块级缓存 */
export function __clearPathLinkCache() { cache.clear() }