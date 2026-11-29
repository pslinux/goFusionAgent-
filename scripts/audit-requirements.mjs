// 需求文档的结构核对（章节顺序、编号连续性、作废区间、矩阵覆盖）。
//
// 为什么需要它：文档编号没有编译期检查。2026-11-22 那一轮就用「全局字符串替换」
// 把 127~137 十一条验收项整段吞掉，而 Markdown 照样渲染、测试照样全绿。
// 这类错误只能靠机器检查编号空间。
//
// 检查项：
//   1. §7 小节编号连续、无重复、与版本顺序一致
//   2. 验收项编号在 1~N 内无缺号（已用 ~~删除线~~ 作废的区间除外）
//   3. 每个验收项都归属于某个小节
//   4. 矩阵引用的验收编号都在需求文档里存在
//
// 用法：
//   node scripts/audit-requirements.mjs          # 报告
//   node scripts/audit-requirements.mjs --check  # 有缺陷则退出码 1（供 test.bat）
import { readFileSync, existsSync, readdirSync } from 'node:fs'

// 路径可用环境变量覆盖：自检脚本（scripts/self-test-audit.mjs）在临时副本上跑，
// 避免「测核对脚本」时把真文档改坏（第一版就这样干过）。
const REQ = process.env.AUDIT_REQ || 'docs/需求.md'
const MATRIX = process.env.AUDIT_MATRIX || 'docs/需求测试对应矩阵.md'
const check = process.argv.includes('--check')

let problems = 0
const bad = (msg) => { console.log('  ✗ ' + msg); problems++ }
const ok = (msg) => console.log('  ✓ ' + msg)

if (!existsSync(REQ)) {
  console.error(`${REQ} 不存在`)
  process.exit(1)
}

const lines = readFileSync(REQ, 'utf8').replace(/\r\n/g, '\n').split('\n')

// ---------- 1. 小节 ----------
const sections = []
lines.forEach((l, i) => {
  const m = l.match(/^###\s+(7\.\d+)\s+(.+)$/)
  if (m) sections.push({ line: i + 1, num: m[1], title: m[2] })
})

console.log('== §7 小节 ==')
console.log(`  共 ${sections.length} 节`)

const seenNum = new Set()
for (const s of sections) {
  if (seenNum.has(s.num)) bad(`小节编号重复：${s.num}（L${s.line}）`)
  seenNum.add(s.num)
}

// 顺序必须单调递增（7.9 < 7.10 < 7.11 …）
for (let i = 1; i < sections.length; i++) {
  const a = sections[i - 1].num.split('.').map(Number)
  const b = sections[i].num.split('.').map(Number)
  const increasing = a[0] < b[0] || (a[0] === b[0] && a[1] < b[1])
  if (!increasing) bad(`小节顺序错乱：${sections[i - 1].num} → ${sections[i].num}（L${sections[i].line}）`)
}

// 版本号也要随小节递增（防止「v3.4 的节排在 v3.1 前面」）
const verOf = (title) => {
  const m = title.match(/v(\d+)\.(\d+)\.(\d+)/)
  return m ? [Number(m[1]), Number(m[2]), Number(m[3])] : null
}
let lastVer = null
for (const s of sections) {
  const v = verOf(s.title)
  if (!v) continue
  if (lastVer) {
    const less = lastVer[0] < v[0] || (lastVer[0] === v[0] && (lastVer[1] < v[1] || (lastVer[1] === v[1] && lastVer[2] < v[2])))
    if (!less) bad(`版本顺序错乱：v${lastVer.join('.')} → v${v.join('.')}（L${s.line} ${s.num}）`)
  }
  lastVer = v
}
if (problems === 0) ok('小节编号连续、顺序与版本一致')

// ---------- 2. 验收项 ----------
const idx7 = lines.findIndex((l) => /^##\s*7\.\s*验收标准/.test(l))
if (idx7 < 0) bad('找不到「## 7. 验收标准」')

const items = []
// 先用「## 7. 验收标准」的位置与每个 §7 小节的起始行，切出每个验收项真正所属的小节。
const secStarts = sections.map((s, i) => ({
  from: s.line,                       // 1-based
  to: i + 1 < sections.length ? sections[i + 1].line - 1 : lines.length,
  num: s.num
}))
lines.forEach((l, i) => {
  const lineNo = i + 1
  if (lineNo <= idx7) return             // §7 之前的问题清单/用户故事不算验收项
  const sec = secStarts.find((s) => lineNo >= s.from && lineNo <= s.to)
  if (!sec) return
  const m = l.match(/^(\d{1,3})\.\s+(.*)$/)
  if (!m) return
  items.push({ line: lineNo, num: Number(m[1]), section: sec.num, retired: /~~/.test(m[2]) })
})

const active = items.filter((it) => !it.retired)
console.log(`\n== 验收项 ==`)
console.log(`  共 ${items.length} 条（有效 ${active.length} / 作废 ${items.length - active.length}）`)

// 作废区间（85~88、114~117 这种连续段）：只允许成段作废，
// 单独一条被 ~~ ~~ 包住多半是误删。
const retiredNums = items.filter((it) => it.retired).map((it) => it.num).sort((a, b) => a - b)
const ranges = []
for (const n of retiredNums) {
  const last = ranges[ranges.length - 1]
  if (last && n === last.to + 1) last.to = n
  else ranges.push({ from: n, to: n })
}
const inRetired = (n) => ranges.some((r) => n >= r.from && n <= r.to)

const nums = active.map((it) => it.num)
const dupItems = nums.filter((n, i) => nums.indexOf(n) !== i)
if (dupItems.length) bad(`验收项编号重复：${[...new Set(dupItems)].join(', ')}`)

const min = Math.min(...nums)
const max = Math.max(...nums)
const missing = []
for (let n = min; n <= max; n++) if (!nums.includes(n) && !inRetired(n)) missing.push(n)
if (missing.length) bad(`验收项缺号：${missing.join(', ')}`)
else ok(`编号 ${min}~${max} 无缺号（作废区间：${ranges.map((r) => (r.from === r.to ? r.from : `${r.from}~${r.to}`)).join(', ') || '无'}）`)

const orphan = items.filter((it) => !it.section)
if (orphan.length) bad(`验收项无小节归属：${orphan.map((o) => o.num).join(', ')}`)
else ok('每条验收项都归属于某个 §7 小节')

// ---------- 3. 矩阵覆盖 ----------
console.log(`\n== 矩阵覆盖 ==`)
if (!existsSync(MATRIX)) {
  bad(`${MATRIX} 不存在`)
} else {
  const mt = readFileSync(MATRIX, 'utf8')
  const mapped = new Set()
  for (const l of mt.split(/\r?\n/)) {
    // 矩阵里既有 `| 1 |`（v1.x 那几节）也有 `| 127 五个档位 |`（带标题的写法），两种都要认。
    const m = l.match(/^\|\s*(\d{1,3})\s*(?:\||\s+[^|]*\|)/)
    if (m) mapped.add(Number(m[1]))
  }
  const uncovered = active.map((it) => it.num).filter((n) => !mapped.has(n))
  if (uncovered.length) bad(`矩阵未映射的验收项：${uncovered.join(', ')}`)
  else ok(`${active.length} 条有效验收项全部有映射`)

  // 反向：矩阵引用但需求里不存在（且非作废）的编号。
  //
  // 注意范围不能只看 [min, max]：悬空编号可能大于 max（如 999），
  // 第一版就是用区间过滤，导致「矩阵里凭空多一条 999」检不出来（自检用例 5 抓到）。
  const dangling = [...mapped].filter((n) => !nums.includes(n) && !inRetired(n) && n >= 1)
  if (dangling.length) bad(`矩阵引用了需求里不存在的编号：${dangling.join(', ')}`)
  else ok('矩阵没有悬空引用')

  // ---------- 3b. 矩阵引用的文件与测试函数是否真实存在 ----------
  //
  // 这条是「反向核对」的核心：文档说「有测试」，就必须能在源码里找到。
  // 第一版脚本只查了编号，没查引用——自检用例 6 抓到。
  const missingFiles = new Map()
  const goRefs = new Map()
  // 这些是「说明文字里的示例」，不是真引用：跳过含这些标记的行。
  // （例：第 173 行写「引用的 `.go/.mjs/.vue` 与 `TestFoo*` 必须存在」，
  //  那是规则描述本身，不是要核对的对象。）
  const isMetaRow = (l) => /必须真实存在|支持通配|测试函数|在源码里可匹配|文件存在/.test(l)
  const fileRe = /`([\w./\-]+\.(?:go|mjs|vue|js|ps1|sh))`/g
  for (const l of mt.split(/\r?\n/)) {
    if (isMetaRow(l)) continue
    const rowNum = (l.match(/^\|\s*(\d{1,3})\s/) || [])[1]
    if (!rowNum) continue
    // 作废引用（~~`path`~~）不检查：那是「这个文件已删除」的显式标注
    let m
    fileRe.lastIndex = 0
    while ((m = fileRe.exec(l))) {
      const f = m[1]
      if (!f.includes('/')) continue
      const before = l.slice(Math.max(0, m.index - 4), m.index)
      if (before.includes('~~')) continue
      const cands = [f, `internal/${f}`, `web/e2e/${f}`, `web/src/${f}`, `scripts/${f}`]
      if (!cands.some((c) => existsSync(c))) {
        if (!missingFiles.has(f)) missingFiles.set(f, [])
        missingFiles.get(f).push(rowNum)
      }
    }
    for (const g of l.matchAll(/(Test[A-Z]\w*\*?)/g)) {
      if (!goRefs.has(g[1])) goRefs.set(g[1], [])
      goRefs.get(g[1]).push(rowNum)
    }
  }
  if (missingFiles.size) {
    for (const [f, rows] of missingFiles) bad(`矩阵引用了不存在的文件：${f}（行 ${rows.slice(0, 5).join(',')}）`)
  } else ok('矩阵引用的文件都存在')

  // Go 测试函数：递归扫 internal/ 与 cmd/，支持 TestFoo* 通配
  const goSrc = []
  const walkGo = (dir) => {
    if (!existsSync(dir)) return
    for (const e of readdirSync(dir, { withFileTypes: true })) {
      const p = `${dir}/${e.name}`
      if (e.isDirectory()) walkGo(p)
      else if (e.name.endsWith('_test.go')) goSrc.push(readFileSync(p, 'utf8'))
    }
  }
  walkGo('internal')
  walkGo('cmd')
  const allGo = goSrc.join('\n')
  const deadFns = []
  for (const [fn, rows] of goRefs) {
    if (fn === 'TestFoo') continue   // 规则说明里的通配示例
    const base = fn.replace(/\*$/, '')
    if (!new RegExp(`func\\s+${base}\\w*\\s*\\(`).test(allGo)) deadFns.push(`${fn}（行 ${rows.slice(0, 4).join(',')}）`)
  }
  if (deadFns.length) bad(`矩阵引用了不存在的测试函数：${deadFns.join('；')}`)
  else ok(`矩阵引用的 ${goRefs.size} 个测试函数都能在源码里找到`)
}

console.log(problems === 0 ? '\n✓ 需求文档结构核对通过' : `\n发现 ${problems} 处问题`)
process.exit(check && problems > 0 ? 1 : 0)