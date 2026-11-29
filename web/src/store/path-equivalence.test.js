// 为 D-140 补一条回归：界面判断「已绑定」必须与解绑用的比较口径一致。
//
// 背景（真实缺陷）：unbindDir 用 `n.path !== state.currentDir` 比原始字符串，
// 而 boundFor 走 normalize（分隔符/大小写/尾斜杠都归一化）。
// 于是「界面显示已绑定」而「解绑删不掉」——两类路径写法必须被视为同一目录。
// 这里锁定「同一目录的正反斜杠写法在 boundFor 中等价」，
// 从而保证调用方只要复用同一归一化口径就不会再出现上述分裂。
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

import { state, boundFor } from './index'

beforeEach(() => {
  state.config = { tree: [] }
  state.currentDir = ''
})

describe('D-140 路径等价性（解绑必须与界面同一口径）', () => {
  it('存盘用反斜杠、当前目录用正斜杠 → 仍判定为已绑定', () => {
    state.config.tree = [{ path: 'D:\\coding\\proj', agentId: 'codex' }]
    expect(boundFor('D:/coding/proj')?.agentId).toBe('codex')
  })

  it('存盘用正斜杠、当前目录用反斜杠 → 仍判定为已绑定', () => {
    state.config.tree = [{ path: 'D:/coding/proj', agentId: 'codex' }]
    expect(boundFor('D:\\coding\\proj')?.agentId).toBe('codex')
  })

  it('大小写不同、带尾斜杠 → 仍判定为已绑定', () => {
    state.config.tree = [{ path: 'd:/CODING/Proj/', agentId: 'codex' }]
    expect(boundFor('D:\\coding\\proj')?.agentId).toBe('codex')
  })

  it('子目录继承父绑定（最长前缀）', () => {
    state.config.tree = [{ path: 'D:\\coding\\proj', agentId: 'codex' }]
    expect(boundFor('D:/coding/proj/sub/deep')?.agentId).toBe('codex')
  })

  it('proj 不误匹配 proj2（前缀必须按路径段）', () => {
    state.config.tree = [{ path: 'D:\\coding\\proj', agentId: 'codex' }]
    expect(boundFor('D:\\coding\\proj2')).toBeNull()
  })

  it('解绑后（tree 里删掉该条）不再判定为已绑定', () => {
    const dir = 'D:\\coding\\proj'
    state.config.tree = [{ path: dir, agentId: 'codex' }, { path: 'D:\\other', agentId: 'pi' }]
    // 模拟修复后的 unbindDir：用同一归一化口径过滤
    const norm = (p) => String(p || '').replace(/\\/g, '/').replace(/\/+$/, '').toLowerCase()
    state.config.tree = state.config.tree.filter((n) => norm(n.path) !== norm('D:/coding/proj'))
    expect(boundFor('D:/coding/proj')).toBeNull()
    expect(state.config.tree).toHaveLength(1)
  })
})