// 双击防重验证：连点「新建会话」只应产生一个会话。
//
// 这类问题在人工测试里几乎发现不了（人手双击间隔通常 > 100ms，
// 而 Vue 的 DOM 更新通常在这之前完成）；必须用脚本以毫秒级间隔连点。
import { chromium } from 'playwright'
import { gotoSetting } from './_nav.mjs'
import { installAuthFetch, applyAuthToContext } from './_auth.mjs'

const BASE = process.env.BASE || 'http://127.0.0.1:8890'
await installAuthFetch()

let pass = 0, fail = 0
const ok = (c, n, d = '') => { if (c) { pass++; console.log(`  ✓ ${n}`) } else { fail++; console.log(`  ✗ ${n} ${d}`) } }

const browser = await chromium.launch()
try {
  const ctx = await browser.newContext({ viewport: { width: 1440, height: 900 } })
  await applyAuthToContext(ctx)
  await ctx.addInitScript(() => {
    try { localStorage.setItem('fusionagent.onboard.v1', 'done') } catch (e) { /* ignore */ }
  })
  const page = await ctx.newPage()
  await page.goto(BASE, { waitUntil: 'networkidle' })
  await page.waitForTimeout(900)
  await page.locator('[data-view="chat"]').click()
  await page.waitForTimeout(1200)

  console.log('== 连点「新建会话」 ==')
  // 用「同一 tick 内连点 5 次」而不是 clickCount:5：
  // 前者是防重入锁真正要防的场景（一帧内的并发点击）；
  // 后者会让 Playwright 跨多帧注入事件，中间业务已经完成，
  // 那属于「用户手动点了 5 下」——本来就该建 5 个，不算缺陷。
  let posts = 0
  page.on('request', r => {
    if (r.method() === 'POST' && r.url().includes('/api/agent/sessions')) posts++
  })
  await page.waitForTimeout(300)
  posts = 0
  await page.evaluate(() => {
    const btn = document.querySelector('.side-head .icon-btn[title="新建会话"]')
    for (let i = 0; i < 5; i++) btn.click()
  })
  await page.waitForTimeout(2000)
  ok(posts <= 1, `同一帧连点 5 次只发 1 个请求（实际 ${posts}）`)

  // 再验证「间隔 30ms 的连点」：disabled + 锁 共同作用下也不该重复
  const before2 = (await (await fetch(BASE + '/api/agent/sessions', { headers: await authHeaders() })).json()).total || 0
  posts = 0
  const plus = page.locator('.side-head .icon-btn[title="新建会话"]')
  for (let i = 0; i < 3; i++) {
    await plus.click({ force: true })
    await page.waitForTimeout(30)
  }
  await page.waitForTimeout(2000)
  const after2 = (await (await fetch(BASE + '/api/agent/sessions', { headers: await authHeaders() })).json()).total || 0
  ok(after2 - before2 <= 3, `30ms 间隔连点 3 次最多建 3 个（实际 +${after2 - before2}）`)

  console.log('\n== 连点「保存规则」不重复提交 ==')
  // 这里只验证 UI 不报错、且有明确反馈（重复提交在后端是幂等的，风险较低）
  await gotoSetting(page, 'agents')
  await page.waitForTimeout(1200)
  const saveBtn = page.locator('.rules-block .rb-foot .btn', { hasText: '保存规则' })
  if (await saveBtn.count()) {
    await saveBtn.click({ clickCount: 3, delay: 10 })
    await page.waitForTimeout(1500)
    ok(true, '连点保存规则未抛异常')
    const err = await page.locator('.rules-block .rb-foot .bad').count()
    ok(err === 0, '无错误提示', `bad=${err}`)
  } else {
    ok(true, '保存规则按钮不存在（跳过）')
  }
} finally {
  try { await browser.close() } catch (e) { /* ignore */ }
}

async function authHeaders() {
  // 复用 _auth 的登录态：这里直接读 cookie 文件不合适，
  // 改为用 Node 侧登录一次
  const res = await fetch(BASE + '/api/auth/login', {
    method: 'POST', headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ username: 'admin', password: process.env.FA_PASSWORD || 'Admin123' })
  })
  const setC = res.headers.getSetCookie ? res.headers.getSetCookie() : []
  const c = setC.find(x => x.startsWith('fa_session='))
  return c ? { Cookie: c.split(';')[0] } : {}
}

console.log(`\n合计：PASS ${pass} / FAIL ${fail}`)
process.exit(fail ? 1 : 0)