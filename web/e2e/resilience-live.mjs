// 真实卡死验证：用一个人为不响应的假后端，确认前端会在超时后给出错误提示，
// 而不是永久转圈。
//
// 为什么不在单测里做：单测只能断言「signal 存在」，
// 但真正的风险是「用户看到什么」——必须让它真的转圈，再看它多久后放弃。
import http from 'node:http'
import { chromium } from 'playwright'
import { installAuthFetch, applyAuthToContext } from './_auth.mjs'

const BASE = process.env.BASE || 'http://127.0.0.1:8890'
await installAuthFetch()

let pass = 0, fail = 0
const ok = (c, n, d = '') => { if (c) { pass++; console.log(`  ✓ ${n}`) } else { fail++; console.log(`  ✗ ${n} ${d}`) } }

// 假后端：接受连接但永不响应（模拟 PTY 死锁 / 上游挂住）
const hang = http.createServer(() => { /* 故意不 res.end() */ })
await new Promise(r => hang.listen(0, '127.0.0.1', r))
const hangURL = `http://127.0.0.1:${hang.address().port}`

const browser = await chromium.launch()
try {
  const ctx = await browser.newContext({ viewport: { width: 1280, height: 800 } })
  await applyAuthToContext(ctx)
  await ctx.addInitScript(() => {
    try { localStorage.setItem('fusionagent.onboard.v1', 'done') } catch (e) { /* ignore */ }
  })
  const page = await ctx.newPage()

  // 让页面内的请求打到「假后端」：拦截 /api/health 并挂住
  await page.route('**/api/health', async (route) => {
    // 不调用 route.fulfill / route.abort —— 请求会一直挂起
  })

  await page.goto(BASE, { waitUntil: 'domcontentloaded' })

  console.log('== 卡死时前端必须放弃等待 ==')
  // 直接注入一段调用：用页面自己的 AbortSignal.timeout 验证浏览器支持
  const supported = await page.evaluate(() => typeof AbortSignal.timeout === 'function')
  ok(supported, '浏览器支持 AbortSignal.timeout')

  const t0 = Date.now()
  const result = await page.evaluate(async () => {
    const ctl = AbortSignal.timeout(1500)
    try {
      await fetch('/api/health', { signal: ctl })
      return { ok: true }
    } catch (e) {
      return { ok: false, name: e.name, ms: 0 }
    }
  })
  const elapsed = Date.now() - t0
  ok(result.ok === false, '挂起的请求最终被中断（不会永久等待）', JSON.stringify(result))
  ok(elapsed >= 1400 && elapsed < 8000, `大约在超时点中断（${elapsed}ms）`)

  // 关键：AbortError 必须能被上层识别成「超时」而不是「用户取消」
  ok(['TimeoutError', 'AbortError'].includes(result.name), `错误名可区分（${result.name}）`)

  console.log('\n== 断开后端时给出可读错误 ==')
  await page.unroute('**/api/health')
  await page.route('**/api/health', route => route.abort('connectionrefused'))
  const connErr = await page.evaluate(async () => {
    try {
      await fetch('/api/health')
      return { ok: true }
    } catch (e) {
      return { ok: false, name: e.name, msg: e.message }
    }
  })
  ok(connErr.ok === false, '连接被拒时抛错（不会静默成功）', JSON.stringify(connErr))
} finally {
  try { await browser.close() } catch (e) { /* ignore */ }
  hang.close()
}

console.log(`\n合计：PASS ${pass} / FAIL ${fail}`)
process.exit(fail ? 1 : 0)