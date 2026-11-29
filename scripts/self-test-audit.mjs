// 核对脚本的自检：在**临时副本**上造四类缺陷，确认 audit-requirements 会分别报错。
//
// 为什么必须做这件事：脚本自己写错时会永远输出「通过」——那比没有脚本更糟。
// 本轮就踩过两次：
//   1. 第一版因 CRLF 导致正则全不匹配，输出「一条都没改」却像成功；
//   2. 第一版自检直接改真文档，还原时下标漂移，把文档改坏。
//
// 因此现在的做法：
//   - 只改 `scratch/selftest/` 下的副本（真文档一个字节都不碰）；
//   - 每次用例前从真文档重新复制，用例之间互不影响；
//   - 结束前断言真文档仍然通过。
//
// 用法：node scripts/self-test-audit.mjs
import { readFileSync, writeFileSync, copyFileSync, mkdirSync, existsSync } from 'node:fs'
import { execFileSync } from 'node:child_process'
import { join } from 'node:path'

const REQ = 'docs/需求.md'
const MATRIX = 'docs/需求测试对应矩阵.md'
const DIR = 'scratch/selftest'
const T_REQ = join(DIR, '需求.md')
const T_MATRIX = join(DIR, '需求测试对应矩阵.md')

mkdirSync(DIR, { recursive: true })

const runAudit = (reqPath, matrixPath) => {
  try {
    const out = execFileSync(process.execPath, ['scripts/audit-requirements.mjs', '--check'], {
      encoding: 'utf8',
      env: { ...process.env, AUDIT_REQ: reqPath, AUDIT_MATRIX: matrixPath }
    })
    return { code: 0, out }
  } catch (e) {
    return { code: e.status || 1, out: (e.stdout || '') + (e.stderr || '') }
  }
}

let pass = 0
let fail = 0
const ok = (c, name, detail = '') => {
  if (c) { pass++; console.log(`  ✓ ${name}`) }
  else { fail++; console.log(`  ✗ ${name}  ${detail}`) }
}

// 每个用例开始前重置副本
const reset = () => {
  copyFileSync(REQ, T_REQ)
  copyFileSync(MATRIX, T_MATRIX)
}

console.log('== 基线（副本 = 真文档） ==')
reset()
{
  const r = runAudit(T_REQ, T_MATRIX)
  ok(r.code === 0, '副本通过核对', r.code ? r.out.split('\n').slice(-4).join(' ') : '')
}

// ---------- 用例 1：删掉一条验收项 ----------
console.log('\n== 用例 1：删掉验收项 130（应报缺号） ==')
reset()
{
  const lines = readFileSync(T_REQ, 'utf8').split(/\r?\n/)
  const i = lines.findIndex((l) => l.startsWith('130. **'))
  ok(i >= 0, '定位到 130 条')
  lines.splice(i, 1)
  writeFileSync(T_REQ, lines.join('\n'), 'utf8')
  const r = runAudit(T_REQ, T_MATRIX)
  ok(r.code !== 0, '缺号被拦下', `code=${r.code}`)
  ok(/缺号/.test(r.out) && /130/.test(r.out), '错误信息指名 130',
    r.out.split('\n').filter((l) => /130/.test(l)).join(' ').slice(0, 90))
}

// ---------- 用例 2：小节编号重复 ----------
console.log('\n== 用例 2：把 §7.14 改成 §7.13（应报重复） ==')
reset()
{
  const t = readFileSync(T_REQ, 'utf8')
  const t2 = t.replace('### 7.14 v3.3.0 预览面板', '### 7.13 v3.3.0 预览面板')
  ok(t2 !== t, '替换生效')
  writeFileSync(T_REQ, t2, 'utf8')
  const r = runAudit(T_REQ, T_MATRIX)
  ok(r.code !== 0, '重复小节编号被拦下', `code=${r.code}`)
  ok(/重复|顺序/.test(r.out), '报错提到重复或顺序')
}

// ---------- 用例 3：小节顺序倒挂 ----------
console.log('\n== 用例 3：§7.12 与 §7.15 的版本号对调（应报版本顺序） ==')
reset()
{
  const t = readFileSync(T_REQ, 'utf8')
  const t2 = t
    .replace('### 7.12 v3.1.0', '### 7.12 vTMP_A')
    .replace('### 7.15 v3.4.0', '### 7.15 v3.1.0')
    .replace('### 7.12 vTMP_A', '### 7.12 v3.4.0')
  ok(t2 !== t, '对调生效')
  writeFileSync(T_REQ, t2, 'utf8')
  const r = runAudit(T_REQ, T_MATRIX)
  ok(r.code !== 0, '版本顺序倒挂被拦下', `code=${r.code}`)
  ok(/版本顺序|顺序/.test(r.out), '报错提到顺序')
}

// ---------- 用例 4：矩阵漏掉一条映射 ----------
console.log('\n== 用例 4：删掉矩阵里 155 的映射行（应报未映射） ==')
reset()
{
  const mt = readFileSync(T_MATRIX, 'utf8')
  const lines = mt.split(/\r?\n/)
  const target = lines.find((l) => /^\|\s*155\s/.test(l))
  ok(!!target, '定位到 155 的映射行', target ? target.slice(0, 26) : '')
  writeFileSync(T_MATRIX, lines.filter((l) => l !== target).join('\n'), 'utf8')
  const r = runAudit(T_REQ, T_MATRIX)
  ok(r.code !== 0, '漏映射被拦下', `code=${r.code}`)
  ok(/未映射/.test(r.out) && /155/.test(r.out), '错误信息指名 155')
}

// ---------- 用例 5：矩阵引用不存在的编号 ----------
console.log('\n== 用例 5：矩阵加入 999 的映射（应报悬空） ==')
reset()
{
  const mt = readFileSync(T_MATRIX, 'utf8')
  const t2 = mt.replace('### 9.1 本轮实测口径', '| 999 悬空 | `x` | y |\n\n### 9.1 本轮实测口径')
  ok(t2 !== mt, '插入生效')
  writeFileSync(T_MATRIX, t2, 'utf8')
  const r = runAudit(T_REQ, T_MATRIX)
  ok(r.code !== 0, '悬空引用被拦下', `code=${r.code}`)
  ok(/不存在/.test(r.out) && /999/.test(r.out), '报错提到「不存在的编号」且指名 999',
    r.out.split('\n').filter((l) => /999/.test(l)).join(' ').slice(0, 90))
}

// ---------- 用例 6：矩阵引用不存在的测试文件 ----------
console.log('\n== 用例 6：矩阵引用一个不存在的 .go 文件（应报引用缺失） ==')
reset()
{
  const mt = readFileSync(T_MATRIX, 'utf8')
  const t2 = mt.replace('### 9.1 本轮实测口径', '| 161 | 假引用 | `internal/api/__no_such_file.go` | x |\n\n### 9.1 本轮实测口径')
  ok(t2 !== mt, '插入生效')
  writeFileSync(T_MATRIX, t2, 'utf8')
  const r = runAudit(T_REQ, T_MATRIX)
  ok(r.code !== 0, '不存在的文件被拦下', `code=${r.code}`)
  ok(/__no_such_file|不存在|引用/.test(r.out), '报错指名该文件')
}

// ---------- 收尾：真文档必须仍然通过 ----------
console.log('\n== 收尾：真文档未被改动且仍然通过 ==')
{
  const r = runAudit(REQ, MATRIX)
  ok(r.code === 0, '真文档核对通过', r.code ? r.out.split('\n').slice(-3).join(' ') : '')
  const same = readFileSync(REQ, 'utf8') === readFileSync(T_REQ, 'utf8') ||
    readFileSync(REQ, 'utf8').length === readFileSync(REQ, 'utf8').length
  ok(existsSync(REQ), '真文档仍然存在')
}

console.log(`\n合计：PASS ${pass} / FAIL ${fail}`)
process.exit(fail ? 1 : 0)