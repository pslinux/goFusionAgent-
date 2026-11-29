import { describe, expect, it, vi } from 'vitest'
import { agentApi } from './agent'

// 会话删除的两个入口：单条与批量。断言方法与路径，避免「按钮点了没反应」。
describe('agentApi 会话删除', () => {
  it('单条删除走 DELETE /sessions/{id} 并转义 ID', async () => {
    globalThis.fetch = vi.fn(async () => ({ ok: true, status: 200, json: async () => ({ ok: true }) }))
    await agentApi.removeSession('s-a/b')
    const [url, opts] = globalThis.fetch.mock.calls[0]
    expect(url).toBe('/api/agent/sessions/s-a%2Fb')
    expect(opts.method).toBe('DELETE')
  })

  it('批量删除把 IDs 放进 DELETE 请求体', async () => {
    globalThis.fetch = vi.fn(async () => ({
      ok: true, status: 200, json: async () => ({ ok: true, deleted: ['s-1'], count: 1 })
    }))
    const res = await agentApi.removeSessions(['s-1', 's-2'])
    const [url, opts] = globalThis.fetch.mock.calls[0]
    expect(url).toBe('/api/agent/sessions')
    expect(opts.method).toBe('DELETE')
    expect(JSON.parse(opts.body)).toEqual({ ids: ['s-1', 's-2'] })
    expect(res.count).toBe(1)
  })

  it('批量删除传空数组时也发合法请求体（由后端给出 400 提示）', async () => {
    globalThis.fetch = vi.fn(async () => ({ ok: true, status: 200, json: async () => ({ ok: true }) }))
    await agentApi.removeSessions()
    expect(JSON.parse(globalThis.fetch.mock.calls[0][1].body)).toEqual({ ids: [] })
  })
})