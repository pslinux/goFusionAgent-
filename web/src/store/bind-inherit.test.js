// 覆盖 directBoundFor / inheritSource —— FR-2「UI 区分已绑定与继承自上级」的判定基础。
// 这两个函数是「解绑只能删本目录、但显示要体现继承」的关键，必须锁住语义（D-141）。
import { describe, it, expect, beforeEach, vi } from 'vitest'

vi.mock('../api', () => {
  const api = {
    tree: vi.fn(async () => ({ current: '', items: [] })),
    roots: vi.fn(async () => []),
    config: vi.fn(async () => ({ tree: [] })),
    saveTree: vi.fn(async () => null),
    saveConfigFull: vi.fn(async () => null),
    agents: vi.fn(async () => []),
    saveAgent: vi.fn(async () => null),
    updateAgent: vi.fn(async () => null),
    deleteAgent: vi.fn(async () => null),
    checkAgent: vi.fn(async () => ({ available: true })),
    providers: vi.fn(async () => ({ providers: [], mode: 'unified', default: '' })),
    terminals: vi.fn(async () => ({ sessions: [] })),
    closeTerminal: vi.fn(async () => null),
    health: vi.fn(async () => ({ ok: true }))
  }
  return { api }
})

import { state, boundFor, directBoundFor, inheritSource } from './index'

beforeEach(() => {
  state.config = { tree: [] }
  state.currentDir = ''
})

describe('directBoundFor 只认本目录自己的绑定', () => {
  it('本目录有直接绑定时返回它', () => {
    state.config.tree = [{ path: 'D:\\proj', agentId: 'codex' }]
    expect(directBoundFor('D:\\proj')?.agentId).toBe('codex')
  })

  it('子目录没有直接绑定时返回 null（即使能继承）', () => {
    state.config.tree = [{ path: 'D:\\proj', agentId: 'codex' }]
    expect(directBoundFor('D:\\proj\\sub')).toBeNull()
    // 但继承匹配是有的
    expect(boundFor('D:\\proj\\sub')?.agentId).toBe('codex')
  })

  it('分隔符/大小写/尾斜杠差异仍视为同一条', () => {
    state.config.tree = [{ path: 'D:/Proj/', agentId: 'codex' }]
    expect(directBoundFor('d:\\proj')?.agentId).toBe('codex')
  })

  it('空路径返回 null', () => {
    state.config.tree = [{ path: 'D:\\proj', agentId: 'codex' }]
    expect(directBoundFor('')).toBeNull()
    expect(directBoundFor(null)).toBeNull()
  })
})

describe('inheritSource 只在「没有直接绑定」时给出上级来源', () => {
  it('本目录有直接绑定 → 不算继承', () => {
    state.config.tree = [
      { path: 'D:\\proj', agentId: 'fusion' },
      { path: 'D:\\proj\\sub', agentId: 'codex' }
    ]
    expect(inheritSource('D:\\proj\\sub')).toBeNull()
    expect(directBoundFor('D:\\proj\\sub')?.agentId).toBe('codex')
  })

  it('本目录无直接绑定 → 返回继承来源（最近的上级）', () => {
    state.config.tree = [
      { path: 'D:\\proj', agentId: 'fusion' },
      { path: 'D:\\proj\\sub', agentId: 'codex' }
    ]
    const src = inheritSource('D:\\proj\\sub\\deep')
    expect(src?.agentId).toBe('codex') // 最长前缀：sub 比 proj 更近
  })

  it('完全没有绑定 → null', () => {
    state.config.tree = []
    expect(inheritSource('D:\\proj')).toBeNull()
  })
})

describe('解绑语义：删掉直接绑定后转为继承，而不是"什么都没变"', () => {
  it('删掉子目录的直接绑定后，仍可继承根目录绑定', () => {
    const norm = (p) => String(p || '').replace(/\\/g, '/').replace(/\/+$/, '').toLowerCase()
    state.config.tree = [
      { path: 'D:\\proj', agentId: 'fusion' },
      { path: 'D:\\proj\\sub', agentId: 'codex' }
    ]
    // 模拟解绑 sub（只删直接绑定）
    state.config.tree = state.config.tree.filter((n) => norm(n.path) !== norm('D:\\proj\\sub'))

    expect(directBoundFor('D:\\proj\\sub')).toBeNull()          // 直接绑定没了
    expect(boundFor('D:\\proj\\sub')?.agentId).toBe('fusion')   // 但继承仍在
    expect(inheritSource('D:\\proj\\sub')?.agentId).toBe('fusion')
  })
})