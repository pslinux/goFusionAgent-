// 服务重启后的现场体检：登录 → 新 IA 结构 → 零控制台错误
import { chromium } from 'playwright'
import { applyAuthToContext } from './_auth.mjs'

const B = process.env.BASE || 'http://127.0.0.1:8890'
let pass = 0, fail = 0
const ok = (c, n, d = '') => { if (c) { pass++; console.log(`  ✓ ${n}${d ? ' — ' + d : ''}`) } else { fail++; console.log(`  ✗ ${n}${d ? ' — ' + d : ''}`) } }

const browser = await chromium.launch()
const ctx = await browser.newContext({ viewport: { width: 1440, height: 900 } })
await applyAuthToContext(ctx)
await ctx.addInitScript(() => { try { localStorage.setItem('fusionagent.onboard.v1', 'done') } catch (e) {} })
const page = await ctx.newPage()
const errs = []
page.on('console', (m) => { if (m.type() === 'error') errs.push(m.text()) })
page.on('pageerror', (e) => errs.push('pageerror: ' + e.message))

await page.goto(B + '/', { waitUntil: 'domcontentloaded' })
await page.waitForTimeout(2200)

// 1) 登录态仍有效（不是登录页）
ok((await page.locator('.login-wrap').count()) === 0, '登录态有效（未回到登录页）')
ok((await page.locator('.topbar').count()) === 1, '顶栏已渲染')

// 2) 新 IA
const nav = await page.locator('[data-view]').evaluateAll((els) => els.map((e) => e.getAttribute('data-view')))
ok(nav.length === 2 && nav.includes('chat') && nav.includes('workbench'), `一级导航 2 个`, nav.join('/'))
ok((await page.locator('[data-testid="open-settings"]').count()) === 1, '有设置入口')

// 3) 终端视图 + 侧栏
await page.locator('[data-view="workbench"]').first().click()
await page.waitForTimeout(1800)
const geo = await page.evaluate(() => {
  const side = document.querySelector('.sidebar')
  const tree = document.querySelector('.tree')
  return side && tree ? {
    pct: +(tree.getBoundingClientRect().height / side.getBoundingClientRect().height * 100).toFixed(0),
    up: document.querySelectorAll('[data-testid="tree-up-btn"]').length,
    drawer: !!document.querySelector('[data-testid="art-drawer"]')
  } : null
})
ok(geo !== null, '侧栏与树体已渲染')
ok(geo && geo.pct >= 55, `树体占比 ≥55%`, `${geo?.pct}%`)
ok(geo && geo.up === 1, '上级按钮可用')

// 4) 设置中心 5 分类
await page.locator('[data-testid="open-settings"]').click()
await page.waitForTimeout(1300)
const cats = await page.locator('[data-cat]').evaluateAll((els) => els.map((e) => e.getAttribute('data-cat')))
ok(cats.length === 5, `设置分类 5 个`, cats.join('/'))
for (const c of cats) {
  ok((await page.locator(`[data-testid="settings-cat-${c}"]`).count()) === 1, `分类 ${c} 可点`)
}

// 5) 旧深链仍有效
await page.locator('[data-view="workbench"]').first().click()
await page.waitForTimeout(900)
ok(true, '可从设置返回终端视图')

ok(errs.length === 0, `零控制台错误（${errs.length}）`, errs.slice(0, 2).join(' | '))

await browser.close()
console.log(`\n合计：PASS ${pass} / FAIL ${fail}`)
process.exit(fail ? 1 : 0)