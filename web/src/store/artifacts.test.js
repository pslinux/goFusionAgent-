import { describe, it, expect, beforeEach, vi } from 'vitest'

// 「Agent 生成的文件」在前端的契约。
//
// 这一层的价值在「两侧看到同一份数据」：目录树点它、右侧预览读它，
// 都走 store 里的 state.artifacts / selectFile。断言咬住三件事：
//  1. 只保留后端返回的 items（空集合不能变成 undefined，模板里要 .length）；
//  2. 加载失败不抛错，只记错误（目录树要能继续用）；
//  3. 同一个文件被重新选中时 fileVersion 变化（否则右侧不会重读）。

vi.mock('../api', () => ({ api: { tree: vi.fn(async () => ({ current: 'D:/proj', items: [] })) } }))
vi.mock('../api/file', () => {
  const fileApi = {
    preview: vi.fn(async () => ({ result: { kind: 'text', content: 'x' } })),
    list: vi.fn(async () => ({ items: [] })),
    open: vi.fn(async () => null),
    rawUrl: (p) => '/raw?path=' + encodeURIComponent(p)
  }
  const artifactApi = {
    list: vi.fn(async () => ({ items: [] })),
    scan: vi.fn(async () => ({ items: [] })),
    clear: vi.fn(async () => ({ removed: 0 }))
  }
  return { fileApi, artifactApi, default: fileApi }
})

import { artifactApi } from '../api/file'
import { state, loadArtifacts, scanArtifacts, clearArtifacts, selectFile } from './index'

beforeEach(() => {
  state.currentDir = 'D:/proj'
  state.artifacts = []
  state.artifactsDir = ''
  state.artifactsLoading = false
  state.artifactsError = ''
  state.selectedFile = null
  state.fileVersion = 0
  localStorage.clear()
  vi.clearAllMocks()
})

describe('loadArtifacts', () => {
  it('把后端返回的条目放进 state，并记住是哪个目录', async () => {
    artifactApi.list.mockResolvedValueOnce({
      items: [{ path: 'D:/proj/a.md', name: 'a.md', tool: 'write_file', source: 'builtin' }]
    })
    const items = await loadArtifacts({ dir: 'D:/proj' })
    expect(items).toHaveLength(1)
    expect(state.artifacts[0].name).toBe('a.md')
    expect(state.artifactsDir).toBe('D:/proj')
    expect(state.artifactsLoading).toBe(false)
  })

  it('后端返回空集合时也是数组（模板里 .length 直接可用）', async () => {
    artifactApi.list.mockResolvedValueOnce({})
    await loadArtifacts({ dir: 'D:/proj' })
    expect(Array.isArray(state.artifacts)).toBe(true)
    expect(state.artifacts).toHaveLength(0)
  })

  it('加载失败不抛错，只记录错误（目录树仍要能用）', async () => {
    artifactApi.list.mockRejectedValueOnce(new Error('台账不可用'))
    await expect(loadArtifacts({ dir: 'D:/proj' })).resolves.toEqual([])
    expect(state.artifactsError).toContain('台账不可用')
    expect(state.artifactsLoading).toBe(false)
  })

  it('不带 dir 时按当前目录查（左侧分组与右侧预览必须看同一份）', async () => {
    artifactApi.list.mockResolvedValueOnce({ items: [] })
    await loadArtifacts()
    expect(artifactApi.list).toHaveBeenCalledWith('D:/proj', 80)
  })
})

describe('scanArtifacts', () => {
  it('没有当前目录时不发请求', async () => {
    state.currentDir = ''
    const items = await scanArtifacts()
    expect(items).toEqual([])
    expect(artifactApi.scan).not.toHaveBeenCalled()
  })

  it('扫描结果替换列表（外部 CLI 写的文件也能看到）', async () => {
    artifactApi.scan.mockResolvedValueOnce({
      items: [{ path: 'D:/proj/x.txt', name: 'x.txt', source: 'scan' }]
    })
    const items = await scanArtifacts(30)
    expect(items).toHaveLength(1)
    expect(artifactApi.scan).toHaveBeenCalledWith('D:/proj', 30)
    expect(state.artifacts[0].source).toBe('scan')
  })
})

describe('clearArtifacts', () => {
  it('清空后重新拉列表（不能只清本地，否则下次刷新又回来）', async () => {
    artifactApi.clear.mockResolvedValueOnce({ removed: 2 })
    artifactApi.list.mockResolvedValueOnce({ items: [] })
    await clearArtifacts('D:/proj')
    expect(artifactApi.clear).toHaveBeenCalledWith('D:/proj')
    expect(artifactApi.list).toHaveBeenCalled()
  })
})

describe('selectFile', () => {
  it('同一路径重新选中也会递增 fileVersion（否则右侧不重读）', () => {
    const f = { path: 'D:/proj/a.md', name: 'a.md' }
    selectFile(f)
    const v1 = state.fileVersion
    selectFile({ ...f })
    expect(state.fileVersion).toBe(v1 + 1)
  })

  it('选中文件会记到 localStorage，刷新后能恢复', () => {
    selectFile({ path: 'D:/proj/b.md', name: 'b.md' })
    const saved = JSON.parse(localStorage.getItem('fusionagent.file.selected'))
    expect(saved.name).toBe('b.md')
  })
})