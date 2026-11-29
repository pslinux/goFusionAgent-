// 验证目录树展开/折叠/搜索的实际状态
import { chromium } from 'playwright'
import { mkdirSync } from 'node:fs'
import { join } from 'node:path'

const BASE = 'http://127.0.0.1:8890'
const OUT = 'D:\\coding\\融合Agent\\scratch\\tree-shots'
mkdirSync(OUT, { recursive: true })

const b = await chromium.launch()
const p = await (await b.newContext({ viewport: { width: 1440, height: 900 } })).newPage()
const errs = []
p.on('pageerror', e => errs.push(e.message))
p.on('console', m => { if (m.type() === 'error') errs.push(m.text()) })

await p.goto(BASE, { waitUntil: 'domcontentloaded' })
await p.evaluate(() => { localStorage.clear(); localStorage.setItem('fusionagent.onboard.v1', 'done') })
await p.goto(BASE, { waitUntil: 'networkidle' })
await p.waitForTimeout(1500)

async function state(label) {
  const s = await p.evaluate(() => {
    const items = Array.from(document.querySelectorAll('.tree .tree-item')).map(el => {
      const nm = el.querySelector('.nm')?.textContent || ''
      const pad = el.style.paddingLeft || ''
      const chev = el.querySelector('.chev-btn')?.textContent || ''
      return { nm, pad, chev }
    })
    return {
      items,
      count: items.length,
      empty: document.querySelector('.tree .empty')?.textContent?.trim() || '',
      groups: Array.from(document.querySelectorAll('.group-head')).map(g => g.textContent.trim().replace(/\s+/g, ' '))
    }
  })
  console.log(`\n--- ${label} ---`)
  console.log('groups:', s.groups.join(' | '))
  console.log('items:', s.count)
  s.items.slice(0, 14).forEach(i => console.log(`   ${i.chev || ' '} pad=${i.pad} ${i.nm}`))
  if (s.empty) console.log('empty:', s.empty.slice(0, 60))
  return s
}

const s0 = await state('初始（根目录子项）')

// 逐个展开，看是否能拿到子层
let expanded = 0
const chevs = p.locator('.tree .chev-btn')
const n = await chevs.count()
console.log('\nchev-btn count:', n)
for (let i = 0; i < Math.min(n, 3); i++) {
  const before = await p.locator('.tree .tree-item').count()
  await p.locator('.tree .chev-btn').nth(i).click()
  await p.waitForTimeout(1800)
  const after = await p.locator('.tree .tree-item').count()
  console.log(`  展开第 ${i + 1} 个: ${before} → ${after} ${after > before ? 'OK' : '无新增'}`)
  if (after > before) expanded++
}
await p.screenshot({ path: join(OUT, '10-after-expand.png') })
const s1 = await state('展开后')

// 搜索已知存在的名字
const firstName = s1.items[1]?.nm || s0.items[0]?.nm || ''
console.log(`\n用名称搜索: ${firstName}`)
await p.locator('.search-row .filter').fill(firstName)
await p.waitForTimeout(800)
const s2 = await state('搜索结果')
await p.screenshot({ path: join(OUT, '11-search-hit.png') })

console.log('\n=== 汇总 ===')
console.log('展开成功数:', expanded)
console.log('搜索命中:', s2.count)
console.log('errors:', errs.length)
errs.slice(0, 5).forEach(e => console.log('  ! ' + e.slice(0, 120)))

await b.close()