import { describe, expect, it, vi } from 'vitest'
import { once, isBusy } from './feedback'

// 防重入锁：同一 key 在 fn 完成前不允许第二次进入。
//
// 为什么需要：按钮 disabled 依赖 Vue 的异步 DOM 更新，
// 「同一帧内连点两次」两次都会通过 disabled 检查，
// 于是发出两个请求——用户会看到重复的会话 / 重复导入。
describe('once 防重入', () => {
  it('同一 key 并发调用只执行一次', async () => {
    let runs = 0
    const slow = () => new Promise(r => setTimeout(() => { runs++; r('done') }, 20))

    const [a, b] = await Promise.all([
      once('k1', slow),
      once('k1', slow)
    ])
    expect(runs).toBe(1)
    // 第一次拿到结果，第二次拿到 undefined（被丢弃，不排队）
    expect(a).toBe('done')
    expect(b).toBeUndefined()
  })

  it('不同 key 互不阻塞', async () => {
    let runs = 0
    const job = () => new Promise(r => setTimeout(() => { runs++; r(1) }, 10))
    await Promise.all([once('a', job), once('b', job)])
    expect(runs).toBe(2)
  })

  it('执行完成后可以再次进入（锁会释放）', async () => {
    let runs = 0
    const job = async () => { runs++ }
    await once('k2', job)
    await once('k2', job)
    expect(runs).toBe(2)
  })

  it('fn 抛错时锁也必须释放（否则该操作永久卡死）', async () => {
    await expect(once('k3', async () => { throw new Error('boom') })).rejects.toThrow('boom')
    expect(isBusy('k3')).toBe(false)
    // 还能再进来
    const r = await once('k3', async () => 'ok')
    expect(r).toBe('ok')
  })

  it('isBusy 反映当前状态', async () => {
    let release
    const p = once('k4', () => new Promise(r => { release = r }))
    expect(isBusy('k4')).toBe(true)
    release()
    await p
    expect(isBusy('k4')).toBe(false)
  })

  it('返回值原样透传（包括 undefined 与 falsy）', async () => {
    expect(await once('k5', async () => 0)).toBe(0)
    expect(await once('k6', async () => '')).toBe('')
    expect(await once('k7', async () => null)).toBeNull()
  })
})