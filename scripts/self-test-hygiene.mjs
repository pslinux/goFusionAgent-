// 自检 check-doc-hygiene.mjs：注入四类缺陷，每一类都必须被抓到。
//
// 为什么必须有：一个永远输出「✓ 全部通过」的检查器比没有更糟 —— 它给的是错觉。
// 本轮（2026-11-24）就是靠人工逐条执行清单，才发现 docfp.ps1 那条命令自己跑不通，
// 而它的"失败"表现是报出一个空文本的指纹 FP-e3b0c4。
//
// 只在 scratch/hygiene-selftest/ 的副本上动手，绝不碰真文档。
//
// 用法：node scripts/self-test-hygiene.mjs
import { readFileSync, writeFileSync, mkdirSync, rmSync, existsSync } from 'node:fs'
import { join, dirname } from 'node:path'
import { fileURLToPath } from 'node:url'
import { execFileSync } from 'node:child_process'

const __dirname = dirname(fileURLToPath(import.meta.url))
const ROOT = join(__dirname, '..')
const TMP = join(ROOT, 'scratch', 'hygiene-selftest')

let pass = 0
let fail = 0
const add = (okFlag, name, detail = '') => {
  if (okFlag) { pass++; console.log(`  ✓ ${name}`) }
  else { fail++; console.log(`  ✗ ${name}${detail ? '  — ' + detail : ''}`) }
}

const BASE = `# 测试文档

## 1. 第一节

内容一

### 1.1 子节

内容二

## 2. 第二节

内容三
`

// 每个用例：名字 / 期望是否报错 / 文件内容（Buffer）
const CASES = [
  {
    name: '干净文档 → 通过',
    expectError: false,
    body: BASE
  },
  {
    name: '重复小节号 → 报错',
    expectError: true,
    body: BASE.replace('## 2. 第二节', '## 2. 第二节\n\n### 1.1 子节\n\n重复的子节')
  },
  {
    name: 'U+0007 控制字符 → 报错',
    expectError: true,
    body: BASE.replace('内容三', '内容\u0007三')
  },
  {
    name: 'CRLF / LF 混用 → 报错',
    expectError: true,
    // 前半 CRLF、后半 LF
    body: BASE.slice(0, BASE.indexOf('## 2.')).replace(/\n/g, '\r\n') + BASE.slice(BASE.indexOf('## 2.'))
  },
  {
    name: '带 UTF-8 BOM → 报错',
    expectError: true,
    body: Buffer.concat([Buffer.from([0xEF, 0xBB, 0xBF]), Buffer.from(BASE, 'utf8')])
  }
]

rmSync(TMP, { recursive: true, force: true })
mkdirSync(TMP, { recursive: true })

for (const c of CASES) {
  const f = join(TMP, c.name.includes('BOM') ? 'bom.md' : c.name.includes('CRLF') ? 'mixed.md' : c.name.includes('控制') ? 'ctrl.md' : c.name.includes('重复') ? 'dup.md' : 'clean.md')
  writeFileSync(f, c.body)
  let errored = false
  let out = ''
  try {
    out = execFileSync(process.execPath, ['scripts/check-doc-hygiene.mjs', '--check'], {
      cwd: ROOT,
      env: { ...process.env, HYGIENE_FILES: f },
      encoding: 'utf8'
    })
  } catch (e) {
    errored = true
    out = (e.stdout || '') + (e.stderr || '')
  }
  add(errored === c.expectError, c.name, errored ? '' : '检查器没报错')
}

// 收尾：真文档必须仍然通过（防止自检把真文档搞坏）
{
  let okReal = true
  let out = ''
  try {
    out = execFileSync(process.execPath, ['scripts/check-doc-hygiene.mjs', '--check'], { cwd: ROOT, encoding: 'utf8' })
  } catch (e) {
    okReal = false
    out = (e.stdout || '') + (e.stderr || '')
  }
  add(okReal, '真文档仍然通过', out.split('\n').filter((l) => l.includes('✗')).join(' '))
}

console.log(`\n合计：PASS ${pass} / FAIL ${fail}`)
rmSync(TMP, { recursive: true, force: true })
process.exit(fail ? 1 : 0)