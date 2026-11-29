// 目录树新布局视觉与功能快照
import { chromium } from 'playwright'
import { mkdirSync } from 'node:fs'
import { join } from 'node:path'

const BASE = 'http://127.0.0.1:8890'
const OUT = 'D:\\coding\\融合Agent\\scratch\\tree-shots'
mkdirSync(OUT, { recursive: true })

const b = await chromium.launch()
const ctx = await b.newContext({ viewport: { width: 1440, height: 900 } })
const p = await ctx.newPage()
const errs = []
p.on('pageerror', e => errs.push('pageerror: ' + e.message))
p.on('console', m => { if (m.type() === 'error') errs.push('console: ' + m.text()) })

await p.goto(BASE, { waitUntil: 'domcontentloaded' })
await p.evaluate(() => {
  localStorage.clear()
  localStorage.setItem('fusionagent.onboard.v1', 'done')
})
await p.goto(BASE, { waitUntil: 'networkidle' })
await p.waitForTimeout(1600)
await p.screenshot({ path: join(OUT, '01-expanded.png') })

// 展开第一层子目录
const firstChev = p.locator('.tree-btn, .chev-btn').first()
if (await firstChev.count()) {
  await firstChev.click()
  await p.waitForTimeout(1500)
  await p.screenshot({ path: join(OUT, '02-expanded-child.png') })
}

// 搜索
await p.locator('.search-row .filter').fill('src')
await p.waitForTimeout(700)
await p.screenshot({ path: join(OUT, '03-search.png') })
const hitCount = await p.locator('.tree-item .hit-path').count()
console.log('search hits:', hitCount)
await p.locator('.search-row .filter').fill('')
await p.waitForTimeout(500)

// 收起
await p.locator('.side-head .icon-btn').click()
await p.waitForTimeout(700)
await p.screenshot({ path: join(OUT, '04-collapsed.png') })
const railVisible = await p.locator('.rail').count()
console.log('rail visible:', railVisible)

// 展开回来
await p.locator('.rail-btn').first().click()
await p.waitForTimeout(700)
await p.screenshot({ path: join(OUT, '05-back.png') })

// 底部绑定条
await p.locator('.bind-summary').click()
await p.waitForTimeout(600)
await p.screenshot({ path: join(OUT, '06-bind-panel.png') })

// 右键菜单
const firstItem = p.locator('.tree-item').first()
await firstItem.click({ button: 'right' })
await p.waitForTimeout(500)
await p.screenshot({ path: join(OUT, '07-ctx-menu.png') })
const ctxItems = await p.locator('.ctx-item').count()
console.log('ctx items:', ctxItems)
await p.locator('.ctx-mask').click({ position: { x: 5, y: 5 } }).catch(() => {})
await p.waitForTimeout(400)

// 窄屏
await p.setViewportSize({ width: 1024, height: 720 })
await p.waitForTimeout(700)
await p.screenshot({ path: join(OUT, '08-narrow.png') })
const noOverflow = await p.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth + 2)
console.log('no overflow @1024:', noOverflow)

await b.close()
console.log('errors:', errs.length)
errs.slice(0, 6).forEach(e => console.log('  ! ' + e.slice(0, 150)))