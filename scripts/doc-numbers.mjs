// 文档数字一致性检查：把「文档里写的数字」与「代码里的真实数字」逐项比对。
//
// 为什么需要它：本项目已出现多次数字漂移（goal-audit 73 vs 实际 90、
// Agent 14 vs 实际 13）。人工核对要翻 8 份文档，必漏。
//
// 用法：
//   node scripts/doc-numbers.mjs          # 只报告
//   node scripts/doc-numbers.mjs --check  # 有漂移则退出码 1（供 CI / test.bat 调用）
import { readFileSync, readdirSync, existsSync, mkdirSync, writeFileSync, rmSync } from 'node:fs'
import { join, dirname } from 'node:path'
import { fileURLToPath } from 'node:url'
import { execFileSync } from 'node:child_process'

const __dirname = dirname(fileURLToPath(import.meta.url))
const ROOT = join(__dirname, '..')

// ---------- 1. 从 Go 代码取真实数字 ----------
// 跑一个临时小程序而不是手写常量：常量会过期，代码不会。
function goNumbers() {
  const prog = `package main

import (
	"encoding/json"
	"fmt"

	"fusionagent/internal/agentcore"
	"fusionagent/internal/config"
)

func main() {
	out := map[string]int{}
	out["agents"] = len(config.Default().Agents)
	out["modes"] = len(agentcore.ModeList())
	out["slashCommands"] = len(agentcore.SlashCommands())
	out["tools"] = agentcore.BuiltinToolCount()
	out["inspectorInterval"] = config.Default().Inspector.IntervalMinutes
	out["configVersion"] = config.CurrentVersion
	b, _ := json.Marshal(out)
	fmt.Print(string(b))
}
`
  const dir = join(ROOT, 'scripts', '.tmp-docnumbers')
  mkdirSync(dir, { recursive: true })
  const f = join(dir, 'main.go')
  writeFileSync(f, prog, 'utf8')
  try {
    const out = execFileSync('go', ['run', f], { cwd: ROOT, encoding: 'utf8' })
    return JSON.parse(out.trim())
  } finally {
    try { rmSync(dir, { recursive: true, force: true }) } catch (e) { /* ignore */ }
  }
}

// ---------- 2. 静态统计 ----------
function countMatches(file, re) {
  if (!existsSync(file)) return 0
  const m = readFileSync(file, 'utf8').match(re)
  return m ? m.length : 0
}

function goTestCount() {
  let n = 0
  const walk = (dir) => {
    if (!existsSync(dir)) return
    for (const e of readdirSync(dir, { withFileTypes: true })) {
      const p = join(dir, e.name)
      if (e.isDirectory()) walk(p)
      else if (e.name.endsWith('_test.go')) n += countMatches(p, /^func Test/gm)
    }
  }
  walk(join(ROOT, 'internal'))
  walk(join(ROOT, 'cmd'))
  return n
}

// e2eSuiteCount 数「真正会被跑的套件」，不是「目录里有多少 .mjs 文件」。
//
// 为什么必须改（v3.6.0 实测踩到）：旧实现数文件数，得到 53；
// 而 `node scripts/run-all-e2e.mjs` 实际跑 42 个、全部通过。
// 差的 11 个是探针与辅助脚本（`probe-*` / `dbg-*` / `visual-snap` / `tree-verify` /
// `reset-admin-password` / `apply-agent-config` 等），它们**不该被算成套件**。
//
// 数字必须与「跑出来的东西」同源，否则文档写着 53、汇总写着 42，
// 读者只能怀疑其中一个是假的。这里直接以 run-all-e2e 的清单为准。
function e2eSuiteCount() {
  const p = join(ROOT, 'scripts', 'run-all-e2e.mjs')
  if (existsSync(p)) {
    const src = readFileSync(p, 'utf8')
    // 只取 SUITES 数组里的 'xxx.mjs' 字面量
    const m = src.match(/const SUITES = \[([\s\S]*?)\]/)
    if (m) {
      const list = m[1].match(/'[^']+\.mjs'/g) || []
      if (list.length) return list.length
    }
  }
  // 退路：目录文件数（清单读不到时的近似值）
  const dir = join(ROOT, 'web', 'e2e')
  if (!existsSync(dir)) return 0
  return readdirSync(dir).filter(f => f.endsWith('.mjs') && !f.startsWith('_')).length
}

// readLastRun 读取 E2E 自己落下的实测摘要（跑过才有）。
function readLastRun(suite) {
  const p = join(ROOT, 'web', 'e2e', 'last-run.json')
  if (!existsSync(p)) return null
  try {
    const j = JSON.parse(readFileSync(p, 'utf8'))
    return j.suite === suite ? j.total : null
  } catch (e) { return null }
}

// ---------- 3. 比对 ----------
const DOCS = [
  'docs/需求.md', 'docs/过程.md', 'docs/部署.md', 'docs/测试.md',
  'docs/审计.md', 'docs/总结.md', 'docs/需求测试对应矩阵.md', 'README.md'
]

// 只在「当前事实」语境下检查；历史版本 / 变更说明 / 缺陷记录允许保留旧数字。
//
// 关键判断：审计与过程文档大量记录「当时」的状态（如 D-066 描述修复前只有 1 个 Agent），
// 把那些也判成漂移会让检查失去意义（必须人工逐条豁免，最后没人看）。
// 因此这里按「行内是否带历史语境词」排除，而不是按文件排除。
const SKIP = [
  /变更说明/,
  /历史口径|旧口径|曾|此前|上一版|原为|当时/,
  /VER-1\.[0-2]|v1\.[0-9]|v2\.[0-7]/,
  /D-0\d\d|D-1\d\d/,          // 决策记录里的历史事实
  /缺陷|修复前|最初|早期|第一版/,
  /压测|实测算|专项/          // 一次性实测记录（数字属于当次实验）
]

function main() {
  const check = process.argv.includes('--check')
  const actual = goNumbers()
  actual.goTests = goTestCount()
  actual.e2eSuites = e2eSuiteCount()
  // 优先读 E2E 自己写下的实测值（rec() 在循环里，静态计数会少算）
  actual.goalAudit = readLastRun('goal-audit') ?? countMatches(join(ROOT, 'web/e2e/goal-audit.mjs'), /^\s*rec\(/gm)

  const rules = [
    // 只匹配「当前事实」的表述：内置 N 个/款 Agent。
    // 不匹配「覆盖 6 个 Agent」这类历史缺陷描述——那是在陈述当时的 bug，
    // 把它判成漂移会逼人逐条豁免，最终没人看这个检查。
    {
      label: '内置 Agent 数', actual: actual.agents,
      re: /内置\s*(\d+)\s*(?:个|款)\s*Agent|(\d+)\s*(?:个|款)\s*内置\s*Agent/g
    },
    { label: 'goal-audit 断言数', actual: actual.goalAudit, re: /goal-audit[^\n]{0,40}?(?:共\s*)?(\d+)\s*项/g },
    { label: '工具类数', actual: actual.tools, re: /(\d+)\s*类工具/g },
    // 配置结构版本：包内脱敏样例写小了会让 keepAlive/inspector 每次启动被强制打开，
    // 表现成「设置了总是变回去」—— 而冒烟测试全绿，极难发现（v4.0.0 实修）。
    // 只认「配置结构版本」这一列的写法，避免误伤正文里的其它数字。
    {
      label: '配置结构版本', actual: actual.configVersion,
      re: /\|\s*version\s*\|\s*配置结构版本\s*\|\s*(\d+)\s*\|/g
    },
    { label: '巡检周期默认值', actual: actual.inspectorInterval, re: /默认\s*(\d+)\s*分钟巡检|巡检(?:周期)?默认\s*(\d+)\s*分钟/g },
    // E2E 套件数：必须等于 run-all-e2e 实际跑的个数。
    //
    // 为什么必须和 run-all-e2e 同源：旧实现数目录文件数（53），
    // 而 `node scripts/run-all-e2e.mjs` 实际跑 42 —— 差的是探针与辅助脚本。
    // 文档写 53、汇总写 42，读者只能怀疑其中一个是假的。
    //
    // 历史行豁免：`>` 开头的「变更说明」块里记的是**当轮**实测值
    // （v3.4.0 就是 52 套件），改它就是篡改历史。
    // 判据用「整块跳过」而不是「本行含旧版本号」——版本号往往写在上一行，
    // 逐行匹配根本看不到它（第一版就是这么漏的）。
    {
      label: 'E2E 套件数',
      actual: actual.e2eSuites,
      re: /E2E\s*(?:全套\s*)?\*{0,2}(\d+)\*{0,2}\s*(?:个|套件)/g,
      blockSkip: (lines, i) => {
        const l = lines[i]
        // ① 变更说明块：从文件头到第一个非 `>` 行为止
        if (l.startsWith('>')) return true
        // ② 行内自带旧版本号（如「- **v3.5.0 实测**…E2E 52 套件」）
        if (/v(?:1\.\d|2\.\d|3\.[0-5])(?!\d)/.test(l)) return true
        // ③ 历史口径 / 当时 等自述
        if (/历史|旧口径|当时|此前|上一版/.test(l)) return true
        // ④ 版本号在**上一两行**（变更说明常写成「- **v3.3.0 实测**：…」+
        //    续行「**E2E 51 套件**」）。逐行匹配看不见它，是第一版漏判的主因。
        for (let k = Math.max(0, i - 2); k < i; k++) {
          const p = lines[k]
          if (/v(?:1\.\d|2\.\d|3\.[0-5])(?!\d)/.test(p)) return true
        }
        // ⑤ 一次性验收快照表（`[5/7]` 这类步骤编号）里的数字属于当次运行
        if (/`\[\d\/7\]`/.test(l)) return true
        return false
      }
    }
  ]

  let bad = 0
  for (const d of DOCS) {
    const p = join(ROOT, d)
    if (!existsSync(p)) continue
    const lines = readFileSync(p, 'utf8').split(/\r?\n/)
    lines.forEach((line, i) => {
      if (SKIP.some(re => re.test(line))) return
      for (const r of rules) {
        // 规则自带的历史块豁免：只对这条规则生效（历史行的旧数字不算漂移）
        if (r.blockSkip && r.blockSkip(lines, i)) continue
        r.re.lastIndex = 0
        let m
        while ((m = r.re.exec(line)) !== null) {
          // 两个捕获组任选其一（正则里用了「A|B」两种语序）
          const raw = m[1] ?? m[2]
          const got = Number(raw)
          if (!Number.isFinite(got)) continue
          if (got !== r.actual) {
            bad++
            console.log(`✗ ${d}:${i + 1}  ${r.label}写 ${got}，实际 ${r.actual}`)
            console.log(`      ${line.trim().slice(0, 130)}`)
          }
        }
      }
    })
  }

  console.log('\n实测值：')
  for (const [k, v] of Object.entries(actual)) console.log(`  ${k.padEnd(14)} ${v}`)
  console.log(bad === 0 ? '\n✓ 文档硬断言数字与实现一致' : `\n发现 ${bad} 处数字漂移`)
  process.exit(check && bad > 0 ? 1 : 0)
}

main()