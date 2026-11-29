// 修复工具有效性验证：界面能点、能设、落盘生效、且与「默认 Agent」互不影响。
// 判定原则：不只看接口 200，走真实点击链路。
import { chromium } from 'playwright'
import { installAuthFetch, applyAuthToContext, loginHeaders } from './_auth.mjs'
import { gotoSetting } from './_nav.mjs'

const BASE = process.env.BASE || 'http://127.0.0.1:8890'
const h = await loginHeaders()
const H = { ...h, 'Content-Type': 'application/json' }

let pass = 0
let fail = 0
const ok = (c, n, d = '') => { if (c) { pass++; console.log(`  ✓ ${n}`) } else { fail++; console.log(`  ✗ ${n} ${d}`) } }

const cfg = async () => (await fetch(BASE + '/api/config', { headers: h })).json()

console.log('== 1. 初始状态：修复工具已设置且是真实存在的 Agent ==')
let c0 = await cfg()
// 不断言「必须是 codex」：修复工具是用户可配置项，测试环境的初始值取决于上一次操作。
// 要断言的是「它有一个合法值且该 Agent 真实存在」——这才是功能约束。
ok(typeof c0.repairAgentId === 'string' && c0.repairAgentId.length > 0,
  `repairAgentId=${c0.repairAgentId}`)
const agentIds = (await (await fetch(BASE + '/api/agents', { headers: h })).json()).map(a => a.id)
ok(agentIds.includes(c0.repairAgentId),
  `repairAgentId 指向真实 Agent（${c0.repairAgentId}）`)
ok(typeof c0.defaultAgentId === 'string' && c0.defaultAgentId.length > 0, `defaultAgentId=${c0.defaultAgentId}`)

console.log('== 2. 切换到 fusion 再切回 codex（验证可切换）==')
let r = await fetch(BASE + '/api/agents/fusion/repair-agent', { method: 'POST', headers: H })
let j = await r.json()
ok(r.status === 200 && j.repairAgentId === 'fusion', '可切换为 fusion')
ok((await cfg()).repairAgentId === 'fusion', '回读确认 fusion 已生效')
// 默认 Agent 不应被改动
ok((await cfg()).defaultAgentId === c0.defaultAgentId, '默认 Agent 未被影响')

r = await fetch(BASE + '/api/agents/codex/repair-agent', { method: 'POST', headers: H })
j = await r.json()
ok(r.status === 200 && j.repairAgentId === 'codex', '可切回 codex')
ok((await cfg()).repairAgentId === 'codex', '回读确认 codex 已生效')

console.log('== 3. 拒绝不存在 / 未安装的 Agent ==')
r = await fetch(BASE + '/api/agents/not-a-real-agent/repair-agent', { method: 'POST', headers: H })
ok(r.status === 404, `未知 Agent → 404（实际 ${r.status}）`)

console.log('== 4. UI：Agent 管理页可看到「修复工具」KPI 与按钮 ==')
const b = await chromium.launch()
const ctx = await b.newContext({ viewport: { width: 1440, height: 900 } })
await installAuthFetch()
await applyAuthToContext(ctx)
const p = await ctx.newPage()
const errs = []
p.on('pageerror', (e) => errs.push('pageerror: ' + e.message))
p.on('console', (m) => { if (m.type() === 'error') errs.push('console: ' + m.text()) })

await p.goto(BASE, { waitUntil: 'domcontentloaded' })
await p.evaluate(() => localStorage.setItem('fusionagent.onboard.v1', 'done'))
await p.goto(BASE, { waitUntil: 'networkidle' })
await p.waitForTimeout(1200)

// 进入「Agent 管理」
// v4.1.0：「Agent 管理」不再是顶栏一级入口，而是设置中心里的一个分类。
// 断言随之改为「能通过设置到达它」—— 用户真正关心的是功能可达，不是按钮文案。
const navBtn = p.locator('[data-testid="open-settings"]')
ok((await navBtn.count()) >= 1, '顶栏有「设置」入口（Agent 管理在其内）')
await gotoSetting(p, 'agents')
await p.waitForTimeout(1000)

const kpis = await p.locator('.kpis .kpi').allTextContents()
ok(kpis.some((t) => t.includes('修复工具')), '有「修复工具」KPI', kpis.join(' | '))
ok(kpis.some((t) => t.includes('修复工具') && t.includes('Codex')), 'KPI 显示当前修复工具为 Codex')

// 行内按钮：非当前修复工具的 Agent 应有「设为修复工具」
const setRepairBtns = p.locator('button', { hasText: '设为修复工具' })
ok((await setRepairBtns.count()) >= 1, `有「设为修复工具」按钮（${await setRepairBtns.count()} 个）`)

// 当前修复工具那一行应显示「修复工具」标记，而不是按钮
const tagCount = await p.locator('.repair-tag').count()
ok(tagCount === 1, `恰有一行标记为「修复工具」（实际 ${tagCount}）`)

console.log('== 5. UI：真实点击切换修复工具 ==')
// 找到 fusion 那一行，点「设为修复工具」
const fusionRow = p.locator('tr', { has: p.locator('text=fusion') }).first()
const btnInFusion = fusionRow.locator('button', { hasText: '设为修复工具' })
if (await btnInFusion.count()) {
  await btnInFusion.first().click()
  await p.waitForTimeout(1500)
  const after = await cfg()
  ok(after.repairAgentId === 'fusion', `点击后落盘生效（repairAgentId=${after.repairAgentId}）`)
  const tag = await p.locator('.repair-kpi').innerText().catch(() => '')
  ok(tag.includes('Fusion') || tag.includes('自带'), `KPI 已更新为 ${tag}`)
} else {
  ok(false, 'fusion 行未找到「设为修复工具」按钮')
}

// 恢复为 codex（用户要求的最终状态）
r = await fetch(BASE + '/api/agents/codex/repair-agent', { method: 'POST', headers: H })
ok(r.status === 200 && (await cfg()).repairAgentId === 'codex', '最终恢复为 codex')

console.log('== 6. 零控制台错误 ==')
const real = errs.filter((e) => !/favicon|ResizeObserver|WebSocket|Failed to load resource/i.test(e))
ok(real.length === 0, `无控制台错误（${real.length}）`, real.slice(0, 3).join(' | '))

await b.close()
console.log(`\n合计：PASS ${pass} / FAIL ${fail}`)
if (fail) process.exit(1)
