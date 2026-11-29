import { describe, it, expect, beforeEach, vi } from 'vitest'
import { api } from './index'

function mockFetch(impl) {
  globalThis.fetch = vi.fn(impl)
}

beforeEach(() => {
  vi.restoreAllMocks()
})

describe('api.request 行为', () => {
  it('成功时返回解析后的 JSON，并带 Content-Type', async () => {
    mockFetch(async () => ({ ok: true, status: 200, json: async () => ({ ok: true }) }))
    const res = await api.health()
    expect(res).toEqual({ ok: true })
    const [url, opts] = globalThis.fetch.mock.calls[0]
    expect(url).toBe('/api/health')
    expect(opts.headers['Content-Type']).toBe('application/json')
  })

  it('204 返回 null（如删除终端）', async () => {
    mockFetch(async () => ({ ok: true, status: 204, json: async () => ({}) }))
    expect(await api.closeTerminal('t1')).toBeNull()
  })

  it('错误响应优先使用后端 error 字符串', async () => {
    mockFetch(async () => ({ ok: false, status: 400, json: async () => ({ error: '目录不存在' }) }))
    await expect(api.tree('D:/nope')).rejects.toThrow('目录不存在')
  })

  it('错误响应支持 error.message 对象形式', async () => {
    mockFetch(async () => ({ ok: false, status: 502, json: async () => ({ error: { message: 'upstream down' } }) }))
    await expect(api.providers()).rejects.toThrow('upstream down')
  })

  it('错误响应非 JSON 时回落 HTTP 状态码', async () => {
    mockFetch(async () => ({ ok: false, status: 500, json: async () => { throw new Error('not json') } }))
    await expect(api.agents()).rejects.toThrow('HTTP 500')
  })

  it('tree 对目录与 hiden 参数正确编码', async () => {
    mockFetch(async () => ({ ok: true, status: 200, json: async () => ({ current: '', items: [] }) }))
    await api.tree('D:\\编码 目录', true)
    expect(globalThis.fetch.mock.calls[0][0]).toBe('/api/tree?dir=D%3A%5C%E7%BC%96%E7%A0%81%20%E7%9B%AE%E5%BD%95&all=1')
  })

  it('写操作方法与路径正确', async () => {
    mockFetch(async () => ({ ok: true, status: 200, json: async () => ({}) }))
    await api.saveAgent({ id: 'x' })
    await api.updateAgent('a/b', { id: 'x' })
    await api.deleteAgent('a/b')
    await api.checkAgent('a/b')
    await api.saveTree([])
    await api.saveConfigFull({ gateway: {} })
    const calls = globalThis.fetch.mock.calls.map(c => [c[1].method || 'GET', c[0]])
    expect(calls).toEqual([
      ['POST', '/api/agents'],
      ['PUT', '/api/agents/a%2Fb'],
      ['DELETE', '/api/agents/a%2Fb'],
      ['GET', '/api/agents/a%2Fb/check'],
      ['POST', '/api/config'],
      ['POST', '/api/config/full']
    ])
  })

  it('会话保持：读取带查询参数，注入走 POST', async () => {
    mockFetch(async () => ({ ok: true, status: 200, json: async () => ({ enabled: true }) }))
    await api.keepAlive({ dir: 'D:/proj', agentId: 'codex' })
    await api.injectKeepAlive({ dir: 'D:/proj', agentId: 'codex' })

    const [getUrl, getOpts] = globalThis.fetch.mock.calls[0]
    expect(getUrl).toBe('/api/keepalive?dir=D%3A%2Fproj&agentId=codex')
    expect(getOpts.method).toBeUndefined()

    const [postUrl, postOpts] = globalThis.fetch.mock.calls[1]
    expect(postUrl).toBe('/api/keepalive')
    expect(postOpts.method).toBe('POST')
    expect(JSON.parse(postOpts.body)).toEqual({ dir: 'D:/proj', agentId: 'codex' })
  })
})