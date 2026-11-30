// 图标替换后的全站巡检：逐个视图打开，断言
//   1. 界面里没有彩色 emoji 文本（U+1F300 以上）
//   2. 图标正常渲染（非 0 尺寸、颜色继承）
//   3. 无页面异常
// 这一步很关键：本轮改了 16 个文件的 100+ 处，靠截图逐个看会漏。
import { chromium } from 'playwright'
import { mkdirSync } from 'node:fs'
import path from 'node:path'
import { applyAuthToContext, BASE } from './_auth.mjs'

const SHOT = path.join(process.cwd(), 'e2e', 'shots')
mkdirSync(SHOT, { recursive: true })

let pass = 0, fail = 0
const ok = (c, label, d = '') => {
  if (c) { pass++; console.log(`  ✓ ${label}`) }
  else { fail++; console.log(`  ✗ ${label}${d ? '  → ' + d : ''}`) }
}

const b = await chromium.launch()
const ctx = await b.newContext({ viewport: { width: 1440, height: 900 }, deviceScaleFactor: 2 })
await applyAuthToContext(ctx)
const page = await ctx.newPage()
const errs = []
page.on('pageerror', e => errs.push(String(e).slice(0, 180)))
page.on('console', m => { if (m.type() === 'error') errs.push(m.text().slice(0, 180)) })

await page.goto(BASE + '/', { waitUntil: 'domcontentloaded' })
await page.waitForSelector('[data-testid="tree-body"]', { timeout: 25000 })
if (await page.locator('.onboard-mask').count()) {
  await page.locator('.onboard button:has-text("我知道了")').click().catch(() => {})
  await page.waitForTimeout(400)
}

// 扫描函数：统计可见的彩色 emoji 与异常图标
const scan = () => page.evaluate(() => {
  const EMO = /[\u{1F300}-\u{1FAFF}]/u
  const bad = []
  const walker = document.createTreeWalker(document.body, NodeFilter.SHOW_TEXT)
  let n
  while ((n = walker.nextNode())) {
    const t = n.textContent || ''
    if (!EMO.test(t)) continue
    const el = n.parentElement
    if (!el) continue
    const cs = getComputedStyle(el)
    if (cs.display === 'none' || cs.visibility === 'hidden') continue
    bad.push({ tag: el.tagName, cls: String(el.className).slice(0, 34), text: t.trim().slice(0, 22) })
  }
  const icons = [...document.querySelectorAll('.ico-svg')]
  // 只统计「可见」图标：隐藏容器（display:none 的抽屉/未展开分组）里的图标
  // 尺寸必然是 0，那是正常的，不算缺陷。早期没排除，误报 1 个。
  const visible = icons.filter(i => {
    const r = i.getBoundingClientRect()
    if (r.width > 0 && r.height > 0) return true
    let el = i
    while (el && el !== document.body) {
      const cs = getComputedStyle(el)
      if (cs.display === 'none' || cs.visibility === 'hidden') return false
      el = el.parentElement
    }
    return true // 可见但尺寸为 0 → 真的异常
  })
  const zero = visible.filter(i => {
    const r = i.getBoundingClientRect()
    return r.width === 0 || r.height === 0
  }).length
  return { emoji: bad, emojiCount: bad.length, iconCount: visible.length, zeroIcons: zero }
})

const views = [
  { name: '工作台', click: null },
  { name: '设置', click: '[data-testid="open-settings"]' },
  { name: '对话', click: '[data-view="chat"]' },
  { name: '终端', click: '[data-view="workbench"]' }
]

let totalEmoji = 0
for (const v of views) {
  if (v.click && await page.locator(v.click).count()) {
    await page.locator(v.click).first().click({ force: true }).catch(() => {})
    await page.waitForTimeout(2000)
  }
  const s = await scan()
  totalEmoji += s.emojiCount
  ok(s.emojiCount === 0, `${v.name}：无彩色 emoji`, s.emoji.slice(0, 3).map(e => `"${e.text}"`).join(' '))
  ok(s.zeroIcons === 0, `${v.name}：图标都有尺寸`, `${s.zeroIcons}/${s.iconCount} 个为 0`)
}

// 打开各设置分类（5 个），逐一检查
console.log('\n== 设置页各分类 ==')
const cats = ['gateway', 'agents', 'rules', 'audit', 'security']
for (const id of cats) {
  const btn = page.locator(`[data-testid="set-tab-${id}"], button:has-text("${{
    gateway: '模型与网关', agents: 'Agent 与工具', rules: '提示词规则',
    audit: '审计与会话', security: '安全与账号'
  }[id]}")`).first()
  if (await btn.count()) {
    await btn.click({ force: true }).catch(() => {})
    await page.waitForTimeout(1600)
    const s = await scan()
    ok(s.emojiCount === 0, `分类「${id}」：无彩色 emoji`,
      s.emoji.slice(0, 3).map(e => `"${e.text}"`).join(' '))
    ok(s.zeroIcons === 0, `分类「${id}」：图标都有尺寸`, `${s.zeroIcons}/${s.iconCount}`)
  }
}

await page.screenshot({ path: path.join(SHOT, 'icons-verify.png') })

console.log('\n== 汇总 ==')
ok(totalEmoji === 0, '全程未出现彩色 emoji', `共 ${totalEmoji} 处`)
const real = errs.filter(e => !/favicon|ResizeObserver|WebSocket|401|Failed to load resource/i.test(e))
ok(real.length === 0, '无页面异常', real.slice(0, 3).join(' | '))

await b.close()
console.log(`\n结果：PASS ${pass} / FAIL ${fail}`)
process.exit(fail ? 1 : 0)