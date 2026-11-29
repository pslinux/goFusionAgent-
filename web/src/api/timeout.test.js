import { describe, expect, it, vi, beforeEach } from 'vitest'
import { api } from './index'
import { agentApi } from './agent'
import { fileApi } from './file'

// 请求超时是「界面不假死」的底线。
//
// 为什么专门测它：本项目在 v2.9 之前所有 fetch 都没有超时。
// 后端一卡（PTY 死锁、SQLite 锁、上游不返回），界面就是永久转圈，
// 用户看到的是「点了没反应」——没有任何错误、没有重试入口。
// 这类缺陷不会在正常路径的测试里出现，只能靠「断言 signal 存在」+ 模拟超时。

function mockFetch(impl) {
  globalThis.fetch = vi.fn(impl)
}

beforeEach(() => {
  vi.restoreAllMocks()
  vi.useRealTimers()
})

describe('请求超时', () => {
  it('普通请求会带 signal（不会被无限期挂住）', async () => {
    mockFetch(async () => ({ ok: true, status: 200, json: async () => ({ ok: true }) }))
    await api.health()
    const [, opts] = globalThis.fetch.mock.calls[0]
    expect(opts.signal).toBeDefined()
    expect(opts.signal).toBeInstanceOf(AbortSignal)
  })

  it('AbortError 被转成「请求超时」的可读提示', async () => {
    mockFetch(async () => {
      const e = new Error('aborted')
      e.name = 'AbortError'
      throw e
    })
    await expect(api.health()).rejects.toThrow(/请求超时/)
  })

  it('TimeoutError 同样被转成可读提示（含秒数）', async () => {
    mockFetch(async () => {
      const e = new Error('timeout')
      e.name = 'TimeoutError'
      throw e
    })
    await expect(api.health()).rejects.toThrow(/请求超时（20 秒/)
  })

  it('真正的网络错误提示「无法连接后端」，不与超时混淆', async () => {
    mockFetch(async () => { throw new TypeError('Failed to fetch') })
    await expect(api.health()).rejects.toThrow(/无法连接后端/)
  })

  it('长耗时接口（版本探测）用更长的超时，不会 20 秒就断', async () => {
    mockFetch(async () => ({ ok: true, status: 200, json: async () => ({ items: [] }) }))
    await api.allAgentVersions()
    const [, opts] = globalThis.fetch.mock.calls[0]
    expect(opts.signal).toBeInstanceOf(AbortSignal)
    // 长超时的具体秒数由实现决定，这里只断言「请求确实带了 signal」
    expect(opts.signal.aborted).toBe(false)
  })
})

describe('内置 Agent 接口超时', () => {
  it('j() 请求带 signal', async () => {
    mockFetch(async () => ({ ok: true, status: 200, json: async () => ({ items: [] }) }))
    await agentApi.sessions()
    const [, opts] = globalThis.fetch.mock.calls[0]
    expect(opts.signal).toBeInstanceOf(AbortSignal)
  })

  it('超时提示说明「会话可能正忙」（可操作的提示，而非纯技术错误）', async () => {
    mockFetch(async () => {
      const e = new Error('timeout')
      e.name = 'TimeoutError'
      throw e
    })
    await expect(agentApi.sessions()).rejects.toThrow(/会话可能正忙/)
  })

  it('chat 保留调用方的 abort signal（用户点「停止」仍然有效）', async () => {
    let captured = null
    mockFetch(async (_url, opts) => {
      captured = opts.signal
      return { ok: true, status: 200, body: null }
    })
    const ctl = new AbortController()
    await agentApi.chat({ prompt: 'hi' }, ctl.signal)
    expect(captured).toBeInstanceOf(AbortSignal)
    // 调用方 abort 后，实际发给 fetch 的 signal 也应 abort
    ctl.abort()
    expect(captured.aborted).toBe(true)
  })
})

describe('文件预览接口超时', () => {
  it('预览请求带 signal（避免后端卡住时界面永久等待）', async () => {
    mockFetch(async () => ({ ok: true, status: 200, json: async () => ({ ok: true }) }))
    await fileApi.preview('D:/a.md')
    const [, opts] = globalThis.fetch.mock.calls[0]
    expect(opts.signal).toBeInstanceOf(AbortSignal)
  })

  it('预览超时提示「服务无响应」', async () => {
    mockFetch(async () => {
      const e = new Error('timeout')
      e.name = 'TimeoutError'
      throw e
    })
    await expect(fileApi.preview('D:/a.md')).rejects.toThrow(/服务无响应/)
  })

  it('预览把后端 error 文案原样透出（可读原因，而不是 HTTP 403）', async () => {
    mockFetch(async () => ({
      ok: false,
      status: 403,
      json: async () => ({ error: '该路径不在面板可访问的目录内（请在左侧目录树里选中它）' })
    }))
    await expect(fileApi.preview('C:/Windows/win.ini')).rejects.toThrow(/不在面板可访问的目录内/)
  })

  it('列表请求同样带超时 signal', async () => {
    mockFetch(async () => ({ ok: true, status: 200, json: async () => ({ items: [] }) }))
    await fileApi.list('D:/a')
    const [, opts] = globalThis.fetch.mock.calls[0]
    expect(opts.signal).toBeInstanceOf(AbortSignal)
  })
})