import { describe, expect, it } from 'vitest'
import { agentApi, parseSSE } from './agent'

// 用最小的假 Response 模拟流式读取（jsdom 没有 ReadableStream 便利构造）
function streamOf(chunks) {
  const enc = new TextEncoder()
  let i = 0
  return {
    ok: true,
    body: {
      getReader() {
        return {
          async read() {
            if (i >= chunks.length) return { done: true, value: undefined }
            return { done: false, value: enc.encode(chunks[i++]) }
          }
        }
      }
    }
  }
}

async function collect(chunks) {
  const events = []
  await parseSSE(streamOf(chunks), (e) => events.push(e))
  return events
}

describe('parseSSE', () => {
  it('解析多个 data 帧', async () => {
    const events = await collect([
      'data: {"type":"text","text":"你"}\n\n',
      'data: {"type":"text","text":"好"}\n\n'
    ])
    expect(events).toHaveLength(2)
    expect(events.map((e) => e.text).join('')).toBe('你好')
  })

  it('跨 chunk 边界的事件能被拼回来', async () => {
    const events = await collect([
      'data: {"type":"te',
      'xt","text":"跨块"}\n\n'
    ])
    expect(events).toHaveLength(1)
    expect(events[0].text).toBe('跨块')
  })

  it('心跳注释与坏帧被忽略，不中断整段流', async () => {
    const events = await collect([
      ': keepalive\n\n',
      'data: 这不是JSON\n\n',
      'data: {"type":"end","text":"{}"}\n\n'
    ])
    expect(events).toHaveLength(1)
    expect(events[0].type).toBe('end')
  })

  it('HTTP 错误时抛出后端给的错误信息', async () => {
    const res = {
      ok: false,
      status: 409,
      json: async () => ({ error: '该会话正在回复中' })
    }
    await expect(parseSSE(res, () => {})).rejects.toThrow('该会话正在回复中')
  })

  it('没有 body 时给出明确错误（而不是静默成功）', async () => {
    await expect(parseSSE({ ok: true, status: 200, body: null }, () => {})).rejects.toThrow('不支持流式')
  })
})