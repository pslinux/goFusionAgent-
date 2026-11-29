// 前端单测环境补丁（Vitest）
//
// 背景（真实踩坑）：
// Node 22+ 在 globalThis 上定义了 `localStorage` 访问器；若未带
// `--localstorage-file` 启动，该访问器返回 undefined 并打印
// 「localStorage is not available because --localstorage-file was not provided」。
// jsdom 环境本身会提供可用的 localStorage，但 Vitest 往 globalThis 拷贝 jsdom 全局时
// 被 Node 自带的同名访问器遮蔽/覆盖，最终 `localStorage` 为 undefined——
// 于是所有 `localStorage.clear()/setItem()` 的用例直接抛
// TypeError: Cannot read properties of undefined (reading 'clear')。
//
// 结论：不能依赖环境自带的 localStorage，这里显式装一个内存实现。
// 只影响单元测试进程，不进入生产构建。

class MemoryStorage {
  #map = new Map()

  get length() {
    return this.#map.size
  }

  key(i) {
    const keys = [...this.#map.keys()]
    return i >= 0 && i < keys.length ? keys[i] : null
  }

  getItem(k) {
    const key = String(k)
    return this.#map.has(key) ? this.#map.get(key) : null
  }

  setItem(k, v) {
    this.#map.set(String(k), String(v))
  }

  removeItem(k) {
    this.#map.delete(String(k))
  }

  clear() {
    this.#map.clear()
  }
}

function install(target) {
  if (!target) return
  let usable = false
  try {
    usable = !!target.localStorage && typeof target.localStorage.getItem === 'function'
  } catch {
    usable = false
  }
  if (usable) return
  Object.defineProperty(target, 'localStorage', {
    value: new MemoryStorage(),
    writable: true,
    configurable: true
  })
}

install(globalThis)
if (typeof window !== 'undefined' && window !== globalThis) install(window)