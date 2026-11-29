import { describe, it, expect } from 'vitest'
import {
  sortEntries, normalizeSortKey, fmtBytes, fmtListTime, fmtFullTime, ctimeIsReal
} from './fileSort'

const now = new Date('2026-11-29T12:00:00')

const mk = (name, extra = {}) => ({
  name,
  path: 'D:/proj/' + name,
  isDir: false,
  ...extra
})

describe('normalizeSortKey', () => {
  it('认识全部合法字段', () => {
    for (const k of ['name', 'mtime', 'ctime', 'size', 'type']) {
      expect(normalizeSortKey(k)).toBe(k)
    }
  })
  it('未知值回落 name（坏 localStorage 不该让列表乱序）', () => {
    expect(normalizeSortKey('bogus')).toBe('name')
    expect(normalizeSortKey(undefined)).toBe('name')
    expect(normalizeSortKey(null)).toBe('name')
  })
})

describe('sortEntries', () => {
  const dirA = mk('alpha', { isDir: true, dirMtime: '2026-11-01T00:00:00Z' })
  const dirB = mk('zeta', { isDir: true, dirMtime: '2026-11-20T00:00:00Z' })
  const fileBig = mk('big.log', { size: 5000, mtime: '2026-11-10T00:00:00Z', ext: '.log' })
  const fileSmall = mk('small.md', { size: 10, mtime: '2026-11-28T00:00:00Z', ext: '.md' })
  const list = [fileBig, dirB, fileSmall, dirA]

  it('目录恒在文件之前，即使按大小排序', () => {
    const out = sortEntries(list, { key: 'size', dir: 'asc' })
    expect(out.slice(0, 2).every(x => x.isDir)).toBe(true)
    expect(out.slice(2).every(x => !x.isDir)).toBe(true)
  })

  it('目录组内也参与排序', () => {
    const asc = sortEntries(list, { key: 'name', dir: 'asc' }).filter(x => x.isDir)
    const desc = sortEntries(list, { key: 'name', dir: 'desc' }).filter(x => x.isDir)
    expect(asc.map(x => x.name)).toEqual(['alpha', 'zeta'])
    expect(desc.map(x => x.name)).toEqual(['zeta', 'alpha'])
  })

  it('按大小降序：文件组内从大到小', () => {
    const out = sortEntries(list, { key: 'size', dir: 'desc' }).filter(x => !x.isDir)
    expect(out.map(x => x.name)).toEqual(['big.log', 'small.md'])
  })

  it('按修改时间降序：最近的在前', () => {
    const out = sortEntries(list, { key: 'mtime', dir: 'desc' }).filter(x => !x.isDir)
    expect(out.map(x => x.name)).toEqual(['small.md', 'big.log'])
  })

  it('目录用 dirMtime 参与时间排序', () => {
    const out = sortEntries(list, { key: 'mtime', dir: 'desc' }).filter(x => x.isDir)
    expect(out.map(x => x.name)).toEqual(['zeta', 'alpha'])
  })

  it('时间缺失的排在最后（不是被当成 0 排第一）', () => {
    const noTime = mk('notime.txt', { size: 1 })
    const withTime = mk('has.txt', { size: 1, mtime: '2026-11-01T00:00:00Z' })
    const out = sortEntries([noTime, withTime], { key: 'mtime', dir: 'asc' })
    expect(out.map(x => x.name)).toEqual(['has.txt', 'notime.txt'])
  })

  it('按名称排序用数字感知（file2 在 file10 之前）', () => {
    const a = mk('file2.txt')
    const b = mk('file10.txt')
    const out = sortEntries([b, a], { key: 'name', dir: 'asc' })
    expect(out.map(x => x.name)).toEqual(['file2.txt', 'file10.txt'])
  })

  it('中文名按拼音排序', () => {
    const a = mk('并.txt')
    const b = mk('安.txt')
    const out = sortEntries([a, b], { key: 'name', dir: 'asc' })
    expect(out.map(x => x.name)).toEqual(['安.txt', '并.txt'])
  })

  it('不就地修改入参', () => {
    const input = [fileBig, dirB, fileSmall, dirA]
    const copy = input.slice()
    sortEntries(input, { key: 'size', dir: 'desc' })
    expect(input).toEqual(copy)
  })

  it('同名不同路径时顺序稳定（两次结果一致）', () => {
    const x = { name: 'dup.txt', path: 'a/dup.txt', isDir: false, size: 1 }
    const y = { name: 'dup.txt', path: 'b/dup.txt', isDir: false, size: 1 }
    const r1 = sortEntries([x, y], { key: 'name', dir: 'asc' }).map(i => i.path)
    const r2 = sortEntries([y, x], { key: 'name', dir: 'asc' }).map(i => i.path)
    expect(r1).toEqual(r2)
  })

  it('空输入与坏输入不抛错', () => {
    expect(sortEntries([], { key: 'size', dir: 'asc' })).toEqual([])
    expect(sortEntries(null, { key: 'size', dir: 'asc' })).toEqual([])
    expect(sortEntries([mk('a')], null).length).toBe(1)
  })

  it('按类型排序：无扩展名排在同组最后', () => {
    const withExt = mk('a.md', { ext: '.md' })
    const noExt = mk('LICENSE', { ext: '' })
    const out = sortEntries([noExt, withExt], { key: 'type', dir: 'asc' })
    expect(out.map(x => x.name)).toEqual(['a.md', 'LICENSE'])
  })
})

describe('fmtBytes', () => {
  it('目录显示破折号而不是 0 B', () => {
    expect(fmtBytes(0, true)).toBe('—')
    expect(fmtBytes(12345, true)).toBe('—')
  })
  it('各量级', () => {
    expect(fmtBytes(0)).toBe('0 B')
    expect(fmtBytes(512)).toBe('512 B')
    expect(fmtBytes(2048)).toBe('2 KB')
    expect(fmtBytes(1024 * 1024 * 3)).toBe('3.0 MB')
    expect(fmtBytes(1024 * 1024 * 1024 * 2)).toBe('2.00 GB')
  })
  it('非法值给破折号', () => {
    expect(fmtBytes(null)).toBe('0 B')
    expect(fmtBytes(-5)).toBe('—')
    expect(fmtBytes('abc')).toBe('—')
  })
})

describe('fmtListTime', () => {
  it('今天只给时分', () => {
    expect(fmtListTime('2026-11-29T09:05:00', now)).toBe('09:05')
  })
  it('今年给月日', () => {
    expect(fmtListTime('2026-03-08T09:05:00', now)).toBe('03-08')
  })
  it('更早给年月日', () => {
    expect(fmtListTime('2024-03-08T09:05:00', now)).toBe('2024-03-08')
  })
  it('空值与坏值给空串', () => {
    expect(fmtListTime('')).toBe('')
    expect(fmtListTime('not-a-date')).toBe('')
    expect(fmtListTime(null)).toBe('')
  })
})

describe('fmtFullTime', () => {
  it('完整到秒', () => {
    expect(fmtFullTime('2026-11-29T09:05:07')).toBe('2026-11-29 09:05:07')
  })
  it('坏值给空串', () => {
    expect(fmtFullTime('x')).toBe('')
  })
})

describe('ctimeIsReal', () => {
  it('两者相同视为「退回值」，不算真创建时间', () => {
    expect(ctimeIsReal({ ctime: '2026-11-01T00:00:00Z', mtime: '2026-11-01T00:00:00Z' })).toBe(false)
  })
  it('不同则是真值', () => {
    expect(ctimeIsReal({ ctime: '2026-11-01T00:00:00Z', mtime: '2026-10-01T00:00:00Z' })).toBe(true)
  })
  it('没有 ctime 时不算', () => {
    expect(ctimeIsReal({ mtime: '2026-11-01T00:00:00Z' })).toBe(false)
    expect(ctimeIsReal(null)).toBe(false)
  })
  it('目录用 dirMtime 比较', () => {
    expect(ctimeIsReal({ ctime: '2026-11-01T00:00:00Z', dirMtime: '2026-11-01T00:00:00Z' })).toBe(false)
  })
})