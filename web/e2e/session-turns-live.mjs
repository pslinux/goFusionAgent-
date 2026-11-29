// 真实终端验证：建一个终端 → 输入一句话 → 检查 session_turns 是否记录「问题 + 反馈」。
// 这条链路是「会话历史」与「掉线续接」的数据来源，必须真跑一次。
import { chromium } from 'playwright'
import { installAuthFetch, applyAuthToContext, loginHeaders } from './_auth.mjs'

const B = process.env.BASE || 'http://127.0.0.1:8890'
const h = await loginHeaders()

let pass = 0
let fail = 0
const ok = (c, n, d = '') => { if (c) { pass++; console.log(`  ✓ ${n}`) } else { fail++; console.log(`  ✗ ${n} ${d}`) } }

const get = async (p) => {
  const r = await fetch(B + p, { headers: h })
  return await r.json().catch(() => null)
}

console.log('== 通过 UI 新建终端并输入一个问题 ==')
// 前置：先清掉上一轮遗留的终端会话。
// 否则 restoreTabs 会恢复出多个 Tab，而 v-show 只让当前 Tab 可见——
// `.xterm` 的第一个元素很可能是**隐藏**的那个，点击必然超时（真实踩过）。
for (let i = 0; i < 20; i++) {
  const j = await get('/api/terminals')
  const list = j?.sessions || []
  if (list.length === 0) break
  for (const s of list) {
    await fetch(B + '/api/terminal/' + encodeURIComponent(s.id), { method: 'DELETE', headers: h })
  }
  await new Promise(r => setTimeout(r, 250))
}

const b = await chromium.launch()
const ctx = await b.newContext({ viewport: { width: 1440, height: 900 } })
await installAuthFetch()
await applyAuthToContext(ctx)
const p = await ctx.newPage()
const errs = []
p.on('pageerror', (e) => errs.push('pageerror: ' + e.message))

await p.goto(B, { waitUntil: 'domcontentloaded' })
await p.evaluate(() => localStorage.setItem('fusionagent.onboard.v1', 'done'))
await p.goto(B, { waitUntil: 'networkidle' })
await p.waitForTimeout(1500)

// 选择 Agent 下拉里的「纯 Shell」（value=__shell__），再点「在此打开终端」
const shellOpt = p.locator('select option[value="__shell__"]')
ok((await shellOpt.count()) >= 1, '有「纯 Shell」选项')

const agentSel = p.locator('select', {
  has: p.locator('option[value="__shell__"]'),
}).first()
ok((await agentSel.count()) >= 1, '找到 Agent 下拉')

// 该 select 可能处在折叠/隐藏容器里（如「更多」区）。这里不依赖可见性，
// 直接用 DOM 赋值并派发 change，确保与用户选择等价（v-model 会响应 change）。
const switched = await agentSel.evaluate((el) => {
  el.value = '__shell__'
  el.dispatchEvent(new Event('change', { bubbles: true }))
  return el.value
}).catch(() => '')
ok(switched === '__shell__', `已选择纯 Shell（value=${switched}）`)
await p.waitForTimeout(600)

// 「在此打开终端」按钮也可能在隐藏区，用 JS 点击更稳
const opened = await p.evaluate(() => {
  const btns = [...document.querySelectorAll('button')]
  const b = btns.find((x) => (x.textContent || '').includes('在此打开终端'))
  if (!b) return false
  b.click()
  return true
})
ok(opened, '已点击「在此打开终端」')
await p.waitForTimeout(3000)

// 只取**可见**的终端面板：多个 Tab 时 v-show 会把非激活 Tab 设为 display:none，
// 此时 `.xterm` 的第一个元素可能不可见，Playwright 点击会一直等下去。
const term = p.locator('.xterm:visible').first()
ok((await term.count()) >= 1, '终端已渲染')

// 输入一句可被记录的话（echo 保证有输出）
await term.click()
await p.waitForTimeout(400)
await p.keyboard.type('echo fusion-turn-test')
await p.keyboard.press('Enter')
await p.waitForTimeout(2500)

// 再问一句，形成第二轮
await p.keyboard.type('echo second-question')
await p.keyboard.press('Enter')
await p.waitForTimeout(2500)

console.log('== 服务端应已记录轮次 ==')
const list = await get('/api/sessions?withTurns=1&limit=5')
const sess = (list?.items || []).find((s) => s.turnCount > 0)
ok(!!sess, `有会话记录了轮次（turnCount=${sess?.turnCount}）`)

if (sess) {
  const turns = await get(`/api/sessions/${sess.id}/turns?limit=50`)
  const items = turns?.items || []
  ok(items.length >= 2, `至少 2 轮（实际 ${items.length}）`)
  const q1 = items.find((t) => (t.question || '').includes('fusion-turn-test'))
  ok(!!q1, '第 1 轮记录了问题文本')
  if (q1) {
    ok((q1.answer || '').includes('fusion-turn-test'),
      `第 1 轮记录了反馈输出（${(q1.answer || '').slice(0, 40).replace(/\n/g, ' ')}）`)
    ok(!(q1.answer || '').includes('\x1b'), '反馈已清理 ANSI 控制符')
  }
  const q2 = items.find((t) => (t.question || '').includes('second-question'))
  ok(!!q2, '第 2 轮记录成功（多轮序号递增）')
  if (q1 && q2) ok(q2.seq > q1.seq, `seq 递增（${q1.seq} → ${q2.seq}）`)

  console.log('== 续接：服务端仍存活时应 alive=true ==')
  const r = await fetch(B + `/api/sessions/${sess.id}/resume`, {
    method: 'POST', headers: { ...h, 'Content-Type': 'application/json' }, body: '{}',
  })
  const rj = await r.json()
  ok(rj.alive === true, `存活会话 alive=true（实际 ${rj.alive}）`)
  ok(!!rj.lastTurn, '返回最后一轮，便于「接着上次的话题」')
}

console.log('== 浏览器关掉后会话仍存活（掉线不丢）==')
await b.close()
await new Promise((r) => setTimeout(r, 1200))
if (sess) {
  const r = await fetch(B + `/api/sessions/${sess.id}/resume`, {
    method: 'POST', headers: { ...h, 'Content-Type': 'application/json' }, body: '{}',
  })
  const rj = await r.json()
  ok(rj.alive === true, `浏览器已关闭，服务端会话仍存活（alive=${rj.alive}）`)
}

console.log(`\n合计：PASS ${pass} / FAIL ${fail}`)
if (fail) process.exit(1)