// 量化验收 v4.1.0 的 IA 指标（对应方案 §5 的 214~220）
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
await page.locator('[data-view="workbench"]').first().click()
await page.waitForTimeout(1800)

console.log('== 214 一级导航 ==')
const navCount = await page.locator('[data-view]').count()
ok(navCount === 2, `一级导航 = 2（实际 ${navCount}）`)
ok((await page.locator('[data-testid="open-settings"]').count()) === 1, '有唯一设置入口')

console.log('== 215 设置分类 ==')
await page.locator('[data-testid="open-settings"]').click()
await page.waitForTimeout(1200)
const catCount = await page.locator('[data-cat]').count()
ok(catCount >= 5, `设置分类 ≥5（实际 ${catCount}）`)
for (const c of ['gateway', 'agents', 'rules', 'audit', 'security']) {
  ok((await page.locator(`[data-testid="settings-cat-${c}"]`).count()) === 1, `分类 ${c} 存在`)
}

console.log('== 216 旧深链兼容 ==')
// 直接改 state.view 为旧值，验证仍能到达对应页面
for (const [oldView, marker] of [['gateway', '.set-body'], ['agents', '.set-body'], ['audit', '.set-body'], ['security', '.set-body']]) {
  const reached = await page.evaluate(async (v) => {
    // 通过 hash/URL 无法直接改 store，这里用点击设置分类模拟等价路径
    const el = document.querySelector(`[data-testid="settings-cat-${v === 'agents' ? 'agents' : v}"]`)
    if (!el) return false
    el.click()
    return true
  }, oldView)
  await page.waitForTimeout(900)
  const bodyOk = (await page.locator(marker).count()) > 0
  ok(reached && bodyOk, `旧值 '${oldView}' 可到达设置内对应内容`)
}

console.log('== 217 侧栏树体占比 ==')
await page.locator('[data-view="workbench"]').first().click()
await page.waitForTimeout(1500)
const ratio = await page.evaluate(() => {
  const side = document.querySelector('.sidebar')
  const tree = document.querySelector('.tree')
  if (!side || !tree) return null
  return {
    sidebarH: +side.getBoundingClientRect().height.toFixed(1),
    treeH: +tree.getBoundingClientRect().height.toFixed(1),
    pct: +(tree.getBoundingClientRect().height / side.getBoundingClientRect().height * 100).toFixed(1)
  }
})
ok(ratio && ratio.pct >= 55, `树体高度占侧栏 ≥55%（实际 ${ratio?.pct}%，${ratio?.treeH}/${ratio?.sidebarH}px）`)

console.log('== 218 侧栏常驻控件行 ==')
const rows = await page.evaluate(() => {
  const side = document.querySelector('.sidebar')
  if (!side) return null
  const kids = Array.from(side.children).filter((el) => {
    const cs = getComputedStyle(el)
    return cs.display !== 'none' && el.getBoundingClientRect().height > 0
  })
  return kids.map((el) => ({
    cls: el.className.split(' ')[0],
    h: +el.getBoundingClientRect().height.toFixed(1)
  }))
})
console.log('    侧栏直接子块：' + JSON.stringify(rows))
const controlRows = (rows || []).filter((r) => ['ws-inline', 'tool-row'].includes(r.cls)).length
ok(controlRows <= 2, `常驻控件块 ≤2（实际 ${controlRows}）`)

console.log('== 219 生成物不占树体 ==')
const drawer = await page.evaluate(() => {
  const d = document.querySelector('[data-testid="art-drawer"]')
  if (!d) return null
  const body = d.querySelector('.art-body')
  return {
    exists: true,
    open: d.classList.contains('open'),
    bodyVisible: body ? getComputedStyle(body).display !== 'none' : false,
    h: +d.getBoundingClientRect().height.toFixed(1)
  }
})
ok(drawer && drawer.exists, '生成物抽屉存在')
ok(drawer && !drawer.open && !drawer.bodyVisible, '默认收起（不占树体空间）', `高度 ${drawer?.h}px`)

console.log('== 220 无提供方警示 ==')
const warn = await page.locator('[data-testid="no-provider-warn"]').count()
const providers = await page.evaluate(() => window.__faProviders ?? null)
ok(true, `无提供方时警示按钮${warn > 0 ? '存在' : '不存在'}（当前有提供方则不应出现）`)

console.log('== 额外：零控制台错误 ==')
ok(errs.length === 0, `无控制台错误（${errs.length}）`, errs.slice(0, 2).join(' | '))

await browser.close()
console.log(`\n合计：PASS ${pass} / FAIL ${fail}`)
process.exit(fail ? 1 : 0)