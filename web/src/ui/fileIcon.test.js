import { describe, it, expect } from 'vitest'
import { iconFor, kindLabel, typeSortKey } from './fileIcon'

const f = (o) => ({ isDir: false, ...o })

describe('iconFor', () => {
  it('目录永远用 folder', () => {
    expect(iconFor({ isDir: true })).toBe('folder')
    expect(iconFor({ isDir: true, kind: 'code', ext: '.go' })).toBe('folder')
  })

  it('按后端 kind 映射', () => {
    expect(iconFor(f({ kind: 'markdown' }))).toBe('file-text')
    expect(iconFor(f({ kind: 'text' }))).toBe('file-text')
    expect(iconFor(f({ kind: 'code' }))).toBe('file-code')
    expect(iconFor(f({ kind: 'csv' }))).toBe('file-table')
    expect(iconFor(f({ kind: 'sheet' }))).toBe('file-table')
    expect(iconFor(f({ kind: 'doc' }))).toBe('file-text')
    expect(iconFor(f({ kind: 'image' }))).toBe('file-image')
    expect(iconFor(f({ kind: 'binary' }))).toBe('file-archive')
    expect(iconFor(f({ kind: 'legacy' }))).toBe('file')
  })

  it('kind 缺失时按扩展名推', () => {
    expect(iconFor(f({ ext: '.go', name: 'a.go' }))).toBe('file-code')
    expect(iconFor(f({ ext: '.md', name: 'a.md' }))).toBe('file-text')
    expect(iconFor(f({ ext: '.xlsx', name: 'a.xlsx' }))).toBe('file-table')
    expect(iconFor(f({ ext: '.png', name: 'a.png' }))).toBe('file-image')
    expect(iconFor(f({ ext: '.zip', name: 'a.zip' }))).toBe('file-archive')
  })

  it('扩展名不带点也能识别', () => {
    expect(iconFor(f({ ext: 'ts', name: 'a.ts' }))).toBe('file-code')
  })

  it('ext 缺失时从 name 里抠', () => {
    expect(iconFor(f({ name: 'main.go' }))).toBe('file-code')
    expect(iconFor(f({ name: 'README.md' }))).toBe('file-text')
  })

  it('无扩展名的常见文本文件', () => {
    expect(iconFor(f({ name: 'LICENSE' }))).toBe('file-text')
    expect(iconFor(f({ name: 'Makefile' }))).toBe('file-text')
    expect(iconFor(f({ name: 'Dockerfile' }))).toBe('file-text')
    expect(iconFor(f({ name: '.gitignore' }))).toBe('file-text')
  })

  it('完全未知 → 通用文件图标（不猜）', () => {
    expect(iconFor(f({ name: 'weird.qqq' }))).toBe('file')
    expect(iconFor(f({}))).toBe('file')
    expect(iconFor(null)).toBe('file')
  })

  it('大小写不敏感', () => {
    expect(iconFor(f({ ext: '.GO', name: 'a.GO' }))).toBe('file-code')
    expect(iconFor(f({ kind: 'MARKDOWN' }))).toBe('file-text')
  })

  it('后端 kind 优先于扩展名（kind 更权威）', () => {
    // 后端说这是 image，即使扩展名像代码也听后端的
    expect(iconFor(f({ kind: 'image', ext: '.go' }))).toBe('file-image')
  })
})

describe('kindLabel', () => {
  it('目录给「文件夹」', () => {
    expect(kindLabel({ isDir: true })).toBe('文件夹')
  })
  it('已知 kind 给中文名', () => {
    expect(kindLabel(f({ kind: 'markdown' }))).toBe('Markdown')
    expect(kindLabel(f({ kind: 'code' }))).toBe('代码')
    expect(kindLabel(f({ kind: 'sheet' }))).toBe('表格')
  })
  it('未知 kind 退回大写扩展名', () => {
    expect(kindLabel(f({ ext: '.qqq' }))).toBe('QQQ')
  })
  it('啥都没有给「文件」', () => {
    expect(kindLabel(f({}))).toBe('文件')
    expect(kindLabel(null)).toBe('')
  })
})

describe('typeSortKey', () => {
  it('目录不参与类型排序', () => {
    expect(typeSortKey({ isDir: true })).toBe('')
  })
  it('同 kind 聚在一起，再按扩展名细分', () => {
    const a = typeSortKey(f({ kind: 'code', ext: '.go' }))
    const b = typeSortKey(f({ kind: 'code', ext: '.ts' }))
    expect(a.split('/')[0]).toBe(b.split('/')[0])
    expect(a < b).toBe(true)
  })
  it('未知 kind 落到最后（zz 前缀）', () => {
    const known = typeSortKey(f({ kind: 'code', ext: '.go' }))
    const unknown = typeSortKey(f({ ext: '.qqq' }))
    expect(unknown > known).toBe(true)
  })
})