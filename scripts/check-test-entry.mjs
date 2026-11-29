// 校验一键测试入口的结构安全性 —— 这些问题**只有真的跑一遍 cmd 才会暴露**，
// 而跑一遍要十几分钟。本脚本用静态规则提前拦住同一类缺陷（D-121 / D-139）。
//
// 用法：node scripts/check-test-entry.mjs
//
// 检查项：
//   1. test.bat 纯 ASCII、无 BOM（936 代码页会吞掉引号与换行）
//   2. 括号深度从 0 出发、中途不为负、最终回到 0
//   3. 每行引号成对
//   4. echo 行内不得出现裸括号（真实踩过：文案里写了 "(gemini CLI via gateway)"，
//      在 if 块内提前闭合块 → "-- was unexpected at this time"）
//   5. test.sh 无 BOM（execve 不认带 BOM 的 shebang，`./test.sh` 直接无法执行）
//   6. 两个入口引用的 e2e 脚本都必须真实存在
import { readFileSync, existsSync, readdirSync } from 'node:fs'

let problems = 0
const bad = (m) => { console.log('  ✗ ' + m); problems++ }
const ok = (m) => console.log('  ✓ ' + m)

// ---------- test.bat ----------
{
  const f = 'test.bat'
  if (!existsSync(f)) { bad(`${f} 不存在`); }
  else {
    const buf = readFileSync(f)
    const text = buf.toString('utf8')
    const lines = text.split(/\r?\n/)

    if (buf[0] === 0xEF && buf[1] === 0xBB && buf[2] === 0xBF) bad('test.bat 带 BOM')
    else ok('test.bat 无 BOM')

    const nonAscii = [...buf].filter((b) => b > 127).length
    if (nonAscii) bad(`test.bat 含 ${nonAscii} 个非 ASCII 字节`)
    else ok('test.bat 纯 ASCII')

    let depth = 0
    let depthBad = false
    lines.forEach((raw, i) => {
      const n = i + 1
      const t = raw.trim()
      if (!t) return
      if (/^@?rem\b/i.test(t) || t.startsWith('::')) return

      if ((t.match(/"/g) || []).length % 2 !== 0) bad(`第 ${n} 行引号数为奇数: ${t}`)
      if (/^echo\b/i.test(t) && /[()]/.test(t)) bad(`第 ${n} 行 echo 含括号（会提前闭合 if 块）: ${t}`)

      const code = t.replace(/"[^"]*"/g, '""')
      const o = (code.match(/\(/g) || []).length
      const c = (code.match(/\)/g) || []).length
      if (o || c) {
        depth += o - c
        if (depth < 0 && !depthBad) { bad(`第 ${n} 行括号深度为负（块提前闭合）: ${t}`); depthBad = true }
      }
    })
    if (depth !== 0) bad(`test.bat 结束时括号深度 = ${depth}`)
    if (!depthBad && depth === 0) ok('test.bat 括号配对正确')

    // 引用的 e2e 脚本必须存在
    const refs = [...text.matchAll(/node e2e\\([\w.-]+\.mjs)/g)].map((m) => m[1])
    const missing = [...new Set(refs)].filter((r) => !existsSync('web/e2e/' + r))
    if (missing.length) bad(`test.bat 引用了不存在的脚本: ${missing.join(', ')}`)
    else ok(`test.bat 引用的 ${new Set(refs).size} 个 e2e 脚本都存在`)
  }
}

// ---------- test.sh ----------
{
  const f = 'test.sh'
  if (!existsSync(f)) { bad(`${f} 不存在`); }
  else {
    const buf = readFileSync(f)
    if (buf[0] === 0xEF && buf[1] === 0xBB && buf[2] === 0xBF) bad('test.sh 带 BOM（shebang 会失效，无法 ./test.sh）')
    else ok('test.sh 无 BOM')

    const text = buf.toString('utf8')
    if (!text.startsWith('#!/usr/bin/env bash')) bad('test.sh 首行不是 shebang')
    else ok('test.sh shebang 正确')

    const refs = [...text.matchAll(/node e2e\/([\w.-]+\.mjs)/g)].map((m) => m[1])
    const missing = [...new Set(refs)].filter((r) => !existsSync('web/e2e/' + r))
    if (missing.length) bad(`test.sh 引用了不存在的脚本: ${missing.join(', ')}`)
    else ok(`test.sh 引用的 ${new Set(refs).size} 个 e2e 脚本都存在`)
  }
}

// ---------- 两个入口的套件集合应一致 ----------
{
  const bat = readFileSync('test.bat', 'utf8')
  const sh = readFileSync('test.sh', 'utf8')
  const bset = new Set([...bat.matchAll(/node e2e\\([\w.-]+\.mjs)/g)].map((m) => m[1]))
  const sset = new Set([...sh.matchAll(/node e2e\/([\w.-]+\.mjs)/g)].map((m) => m[1]))
  const onlyBat = [...bset].filter((x) => !sset.has(x))
  const onlySh = [...sset].filter((x) => !bset.has(x))
  if (onlyBat.length || onlySh.length) {
    bad(`两个入口的套件不一致 — 仅 bat: [${onlyBat.join(', ')}] 仅 sh: [${onlySh.join(', ')}]`)
  } else {
    ok(`两个入口执行同一套 ${bset.size} 个套件`)
  }
}

// ---------- 源码 BOM 扫描 ----------
// 为什么放在这里：BOM 不是语法错误，Go/JS 大多能编译（Go 只在文件首行报错），
// 但它会污染 diff、让 grep/搜索把首行匹配成 `﻿package`，并且让 JSON 解析直接失败。
// 真实发生过两次：一次是 PowerShell 重写 .go 文件、一次是生成 e2e 脚本，
// 都是肉眼看不出来的。这条规则把「看不见的字节」变成可检查的项。
{
  const roots = ['internal', 'cmd', 'scripts', 'web/src', 'web/e2e']
  const exts = ['.go', '.mjs', '.js', '.jsx', '.ts', '.tsx', '.css', '.json']
  const offenders = []
  const walk = (dir) => {
    let entries
    try { entries = readdirSync(dir, { withFileTypes: true }) } catch { return }
    for (const e of entries) {
      const p = dir + '/' + e.name
      if (e.isDirectory()) {
        if (e.name === 'node_modules' || e.name === '.git') continue
        walk(p)
        continue
      }
      if (!exts.some((x) => e.name.endsWith(x))) continue
      const buf = readFileSync(p)
      if (buf[0] === 0xEF && buf[1] === 0xBB && buf[2] === 0xBF) offenders.push(p)
    }
  }
  roots.forEach(walk)
  if (offenders.length) bad(`源码含 BOM（${offenders.length} 个）：${offenders.slice(0, 5).join(', ')}`)
  else ok('源码无 BOM')
}

console.log(problems ? `\nFAILED: ${problems} 个问题` : '\nOK: 一键入口结构安全')
process.exit(problems ? 1 : 0)