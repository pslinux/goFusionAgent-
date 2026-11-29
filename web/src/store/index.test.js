import { describe, it, expect, beforeEach, vi } from 'vitest'

// 用可控假实现替换 API 层，避免测试依赖后端
vi.mock('../api', () => {
  const api = {
    tree: vi.fn(async () => ({ current: 'D:/proj', items: [] })),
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

import { api } from '../api'
import {
  state,
  boundFor,
  basename,
  agentById,
  agentIcon,
  init,
  persistTabs,
  loadSavedTabs,
  restoreTabs,
  newTabId,
  openTab,
  closeTab,
  renameTab,
  setTabStatus
} from './index'

const TAB_KEY = 'fusionagent.tabs.v1'

function resetState() {
  state.cwd = ''
  state.currentDir = ''
  state.tree = []
  state.config = { tree: [] }
  state.agents = []
  state.providers = []
  state.roots = []
  state.gatewayMode = 'unified'
  state.terminalTabs = []
  state.activeTab = null
  state.view = 'workbench'
  state.showAll = false
  state.error = ''
  localStorage.clear()
}

beforeEach(() => {
  resetState()
  vi.clearAllMocks()
})

describe('路径与绑定工具', () => {
  it('normalize 大小写与尾斜杠在 boundFor 中生效', () => {
    state.config.tree = [{ path: 'D:/Proj/', agentId: 'claude-code' }]
    expect(boundFor('d:\\proj\\sub').agentId).toBe('claude-code')
    expect(boundFor('D:/proj')).not.toBeNull()
  })

  it('boundFor 取最长前缀（子目录覆盖父目录）', () => {
    state.config.tree = [
      { path: 'D:/proj', agentId: 'parent' },
      { path: 'D:/proj/sub', agentId: 'child' },
      { path: 'D:/proj/sub/deep', agentId: 'deep' }
    ]
    expect(boundFor('D:/proj').agentId).toBe('parent')
    expect(boundFor('D:/proj/sub').agentId).toBe('child')
    expect(boundFor('D:/proj/sub/deep/file').agentId).toBe('deep')
  })

  it('boundFor 不误匹配兄弟前缀 proj2', () => {
    state.config.tree = [{ path: 'D:/proj', agentId: 'parent' }]
    expect(boundFor('D:/proj2')).toBeNull()
    expect(boundFor('D:/proj2/x')).toBeNull()
  })

  it('boundFor 空目录或无绑定返回 null', () => {
    expect(boundFor('')).toBeNull()
    expect(boundFor('D:/nothing')).toBeNull()
    state.config.tree = [{ path: '', agentId: 'x' }]
    expect(boundFor('D:/any')).toBeNull()
  })

  it('basename 兼容 Windows / POSIX 路径与空值', () => {
    expect(basename('D:\\coding\\融合Agent')).toBe('融合Agent')
    expect(basename('/home/u/proj/')).toBe('proj')
    expect(basename('')).toBe('')
    expect(basename('D:\\')).toBe('D:')
  })

  it('agentById / agentIcon 命中与兜底', () => {
    // v4.1.3：agentIcon 的语义从「返回 emoji」改成「返回 <Icon> 的图标名」。
    // 原因：emoji 会进 <option> 里（只能放纯文本），且无法跟随主题色。
    state.agents = [{ id: 'codex', name: 'Codex', icon: '🤖' }]
    expect(agentById('codex').name).toBe('Codex')
    expect(agentById('missing')).toBeNull()
    // 按 id 命中 → codex 的线性图标
    expect(agentIcon('codex')).toBe('file-code')
    // 按 name 也能命中（内部先查到 agent 再取 id）
    expect(agentIcon('Codex')).toBe('file-code')
    // 未知 Agent → 通用终端图标（不再返回 emoji，也不再给空串）
    expect(agentIcon('nope')).toBe('terminal')
    // 即使后端的 icon 字段是 emoji，也绝不返回 emoji
    expect(agentIcon('codex')).not.toMatch(/[\u{1F300}-\u{1FAFF}]/u)
  })
})

describe('Tab 持久化与恢复', () => {
  it('persistTabs 只保存必要字段并可读回', () => {
    state.terminalTabs = [
      { id: 't1', dir: 'D:/a', title: 'A', agentId: 'codex', agent: 'Codex', model: 'gpt-4o', provider: 'openai', status: 'running', exitCode: 0 }
    ]
    state.activeTab = 't1'
    persistTabs()
    const saved = loadSavedTabs()
    expect(saved.active).toBe('t1')
    expect(saved.tabs).toHaveLength(1)
    expect(saved.tabs[0].status).toBeUndefined()
    expect(saved.tabs[0].model).toBe('gpt-4o')
  })

  it('loadSavedTabs 兼容旧格式（纯数组）与损坏 JSON', () => {
    localStorage.setItem(TAB_KEY, JSON.stringify([{ id: 'old', dir: 'D:/old' }]))
    expect(loadSavedTabs().tabs[0].id).toBe('old')
    localStorage.setItem(TAB_KEY, '{bad json')
    expect(loadSavedTabs()).toEqual({ tabs: [], active: null })
    localStorage.removeItem(TAB_KEY)
    expect(loadSavedTabs()).toEqual({ tabs: [], active: null })
  })

  it('restoreTabs 以服务端会话为准，服务端为空则清空本地', async () => {
    localStorage.setItem(TAB_KEY, JSON.stringify({ tabs: [{ id: 't1', dir: 'D:/a', title: '本地标题' }], active: 't1' }))
    api.terminals.mockResolvedValueOnce({
      sessions: [
        { id: 't1', dir: 'D:/a', agentId: 'codex', agentName: 'Codex', model: 'gpt-4o', provider: 'openai', status: 'running', exitCode: 0 },
        { id: 't2', dir: 'D:/b', agentName: 'Claude Code', status: 'exited', exitCode: 1 }
      ]
    })
    await restoreTabs()
    expect(state.terminalTabs.map(t => t.id)).toEqual(['t1', 't2'])
    expect(state.terminalTabs[0].title).toBe('本地标题')
    expect(state.terminalTabs[1].title).toBe('b')
    expect(state.terminalTabs[1].exitCode).toBe(1)
    expect(state.activeTab).toBe('t1')
  })

  it('restoreTabs 在会话消失时清空并回写 localStorage', async () => {
    localStorage.setItem(TAB_KEY, JSON.stringify({ tabs: [{ id: 'gone', dir: 'D:/x' }], active: 'gone' }))
    api.terminals.mockResolvedValueOnce({ sessions: [] })
    await restoreTabs()
    expect(state.terminalTabs).toEqual([])
    expect(state.activeTab).toBeNull()
    expect(loadSavedTabs().tabs).toEqual([])
  })

  it('restoreTabs 在接口失败时不抛错并清空', async () => {
    api.terminals.mockRejectedValueOnce(new Error('boom'))
    await expect(restoreTabs()).resolves.toBeUndefined()
    expect(state.terminalTabs).toEqual([])
  })

  it('restoreTabs 激活项失效时回落到首个 Tab', async () => {
    state.activeTab = 'not-exist'
    api.terminals.mockResolvedValueOnce({ sessions: [{ id: 't9', dir: 'D:/z' }] })
    await restoreTabs()
    expect(state.activeTab).toBe('t9')
  })
})

describe('Tab 增删改', () => {
  it('newTabId 生成唯一前缀 t 的 ID', () => {
    const ids = new Set(Array.from({ length: 50 }, () => newTabId()))
    expect(ids.size).toBe(50)
    ids.forEach(id => expect(id.startsWith('t')).toBe(true))
  })

  it('openTab 使用当前目录兜底并激活新 Tab', () => {
    state.currentDir = 'D:/work'
    const tab = openTab({ agent: 'Shell' })
    expect(tab.dir).toBe('D:/work')
    expect(tab.title).toBe('work')
    expect(state.activeTab).toBe(tab.id)
    expect(state.terminalTabs).toHaveLength(1)
    expect(loadSavedTabs().tabs).toHaveLength(1)
  })

  it('closeTab 关闭当前 Tab 后激活左邻，并通知后端回收', async () => {
    const a = openTab({ dir: 'D:/a', title: 'A' })
    const b = openTab({ dir: 'D:/b', title: 'B' })
    await closeTab(b.id)
    expect(state.terminalTabs.map(t => t.id)).toEqual([a.id])
    expect(state.activeTab).toBe(a.id)
    expect(api.closeTerminal).toHaveBeenCalledWith(b.id)
  })

  it('closeTab 关闭非当前 Tab 不改激活项；未知 ID 无副作用', async () => {
    const a = openTab({ dir: 'D:/a', title: 'A' })
    const b = openTab({ dir: 'D:/b', title: 'B' })
    state.activeTab = b.id
    await closeTab(a.id)
    expect(state.activeTab).toBe(b.id)
    await closeTab('nope')
    expect(state.terminalTabs.map(t => t.id)).toEqual([b.id])
  })

  it('closeTab 忽略后端回收失败', async () => {
    const a = openTab({ dir: 'D:/a' })
    api.closeTerminal.mockRejectedValueOnce(new Error('already gone'))
    await expect(closeTab(a.id)).resolves.toBeUndefined()
    expect(state.terminalTabs).toEqual([])
  })

  it('renameTab 仅接受非空标题并持久化', () => {
    const a = openTab({ dir: 'D:/a', title: 'A' })
    renameTab(a.id, '  新名字  ')
    expect(a.title).toBe('新名字')
    renameTab(a.id, '   ')
    expect(a.title).toBe('新名字')
    renameTab('nope', 'x')
  })

  it('setTabStatus 更新运行状态与退出码', () => {
    const a = openTab({ dir: 'D:/a' })
    setTabStatus(a.id, 'exited', 2)
    expect(a.status).toBe('exited')
    expect(a.exitCode).toBe(2)
    setTabStatus(a.id, 'running')
    expect(a.exitCode).toBe(2)
    setTabStatus('nope', 'exited', 1)
  })
})

describe('init 初始化', () => {
  it('并发拉取树/Agent/网关/配置并恢复 Tab', async () => {
    api.tree.mockResolvedValueOnce({ current: 'D:/root', items: [{ name: 'a', path: 'D:/root/a' }] })
    api.agents.mockResolvedValueOnce([{ id: 'codex', name: 'Codex', icon: '🤖' }])
    api.providers.mockResolvedValueOnce({ providers: [{ id: 'p1' }], mode: 'per-agent' })
    api.config.mockResolvedValueOnce({ tree: [{ path: 'D:/root', agentId: 'codex' }] })
    api.terminals.mockResolvedValueOnce({ sessions: [{ id: 't1', dir: 'D:/root' }] })
    await init()
    expect(state.cwd).toBe('D:/root')
    expect(state.currentDir).toBe('D:/root')
    expect(state.tree).toHaveLength(1)
    expect(state.gatewayMode).toBe('per-agent')
    expect(state.providers).toHaveLength(1)
    expect(state.terminalTabs).toHaveLength(1)
    expect(state.activeTab).toBe('t1')
  })

  it('网关与配置接口失败时使用默认值，不影响初始化', async () => {
    api.providers.mockRejectedValueOnce(new Error('no gw'))
    api.config.mockRejectedValueOnce(new Error('no cfg'))
    await init()
    expect(state.gatewayMode).toBe('unified')
    expect(state.providers).toEqual([])
    expect(state.config).toEqual({ tree: [] })
  })
})