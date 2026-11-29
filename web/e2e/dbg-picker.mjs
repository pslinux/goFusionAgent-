// 调试选择器的上级按钮
import { chromium } from 'playwright'

const b = await chromium.launch()
const p = await (await b.newContext({ viewport: { width: 1440, height: 900 } })).newPage()
await p.goto('http://127.0.0.1:8890', { waitUntil: 'domcontentloaded' })
await p.evaluate(() => { localStorage.clear(); localStorage.setItem('fusionagent.onboard.v1', 'done') })
await p.goto('http://127.0.0.1:8890', { waitUntil: 'networkidle' })
await p.waitForTimeout(1500)

await p.locator('.ws-add').click()
await p.waitForTimeout(1500)

const snap = async (label) => {
  const s = await p.evaluate(() => ({
    sel: document.querySelector('.fd-sel-path')?.textContent?.trim(),
    crumbs: Array.from(document.querySelectorAll('.fd-crumb')).map(c => c.textContent.trim()),
    items: document.querySelectorAll('.fd-item').length,
    upDisabled: document.querySelector('.fd-tbtn[title="上级目录"]')?.disabled
  }))
  console.log(label, JSON.stringify(s))
  return s
}

await snap('初始       :')

await p.locator('.fd-item:not(.parent)').first().dblclick()
await p.waitForTimeout(1600)
await snap('双击进入后 :')

await p.locator('.fd-tbtn[title="上级目录"]').click()
await p.waitForTimeout(1800)
await snap('点上级后   :')

await p.locator('.fd-crumb').nth(1).click().catch(() => {})
await p.waitForTimeout(1200)
await snap('点面包屑后 :')

await b.close()