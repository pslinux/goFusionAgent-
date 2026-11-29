// 统一 toast + confirm，替代原生 alert/confirm/prompt（原生弹窗在深色面板里突兀且不可样式化）
import { reactive } from 'vue'

export const ui = reactive({
  toasts: [],
  confirm: null
})

let seq = 0

// toast('已保存') / toast('保存失败', 'error') / toast('提示', 'info', 4000)
export function toast(message, type = 'ok', ms = 2600) {
  const id = ++seq
  ui.toasts.push({ id, message, type })
  setTimeout(() => dismiss(id), ms)
  return id
}

export function dismiss(id) {
  const i = ui.toasts.findIndex(t => t.id === id)
  if (i >= 0) ui.toasts.splice(i, 1)
}

// confirmBox({title, message, confirmText, danger}) → Promise<boolean>
export function confirmBox(opts) {
  return new Promise((resolve) => {
    ui.confirm = {
      title: opts.title || '确认操作',
      message: opts.message || '',
      confirmText: opts.confirmText || '确定',
      cancelText: opts.cancelText || '取消',
      danger: !!opts.danger,
      resolve
    }
  })
}

export function settleConfirm(ok) {
  const c = ui.confirm
  ui.confirm = null
  if (c && c.resolve) c.resolve(ok)
}

// ---------- 防重入 ----------
//
// 为什么需要：多数提交按钮在请求期间会 disabled，但「快速双击」的两次点击
// 可能在 disabled 生效前就已经发出了两个请求（Vue 的 DOM 更新是异步的）。
// 后果是真实的：重复新建会话、重复导入技能、重复保存配置。
//
// 这里的做法是「按 key 加锁」：同一个 key 在 fn 完成前不允许第二次进入。
// 与 disabled 互补——disabled 防的是「看得见的重复点击」，
// 这把锁防的是「同一帧内的并发」，两者都需要。
const inflight = new Map()

export function isBusy(key) { return inflight.has(key) }

// tryLock(key) 同步占位：返回 true 表示「本次拿到了锁」。
//
// 必须与 unlock 配对，且**判断与占位是同一步**。
// 不能用 `await once(...)` 包业务：await 会让出微任务，
// 连点场景下多个调用会在「还没占位」的窗口里全部通过检查（真实踩过）。
export function tryLock(key) {
  if (inflight.has(key)) return false
  inflight.set(key, true)
  return true
}

export function unlock(key) {
  inflight.delete(key)
}

// once(key, fn) 是「异步版本」的便捷封装，适合调用点已经在 await 之后、
// 且不需要与同步事件竞争的场景。按钮连点请用 tryLock/unlock。
//
// 不排队是刻意的：用户连点两下「删除」，第二下应该被丢弃，
// 而不是等第一下完成后再删一次。
export async function once(key, fn) {
  if (inflight.has(key)) return undefined
  inflight.set(key, true)
  try {
    return await fn()
  } finally {
    inflight.delete(key)
  }
}