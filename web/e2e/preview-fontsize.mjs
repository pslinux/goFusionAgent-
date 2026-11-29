// 预览字体大小设置（v4.1.4）
//
// 这道用例的核心不是「按钮点了有反应」，而是：
//   1. **正文字号真的变了**（量 computedStyle，不是看有没有 class）；
//   2. **标题一起等比缩放**（最容易漏：只改 .pv-md 不改 h2/h3 会造成层级塌陷）；
//   3. **与「适应宽度」联动**（fitWidth 会覆盖 font-size，不同步关掉就是「点了没反应」）；
//   4. 偏好能持久化（刷新后还在），且双击数字能回默认。
import { chromium } from 'playwright'
import { mkdirSync } from 'node:fs'
import fs from 'node:fs/promises'
import path from 'node:path'
import { applyAuthToContext, BASE } from './_auth.mjs'

const SHOT = path.join(process.cwd(), 'e2e', 'shots')
mkdirSync(SHOT, { recursive: true })

let pass = 0, fail = 0
const ok = (c, label, detail = '') => {
  if (c) { pass++; console.log(`  ✓ ${label}`) }
  else { fail++; console.log(`  ✗ ${label}${detail ? '  → ' + detail : ''}`) }
}

// 造一个同时含 h2/h3/h4、代码块、表格的 markdown，覆盖所有层级
const dir = path.join(process.env.TEMP || '/tmp', 'fa-fontprobe-' + Date.now())
await fs.mkdir(dir, { recursive: true })
const md = [
  '# 一级标题',
  '',
  '正文段落，用来量基准字号。',
  '',
  '## 二级标题',
  '',
  '### 三级标题',
  '',
  '#### 四级标题',
  '',
  '```js',
  'const x = 1',
  '```',
  '',
  '| a | b |',
  '| --- | --- |',
  '| 1 | 2 |'
].join('\n')
await fs.writeFile(path.join(dir, 'doc.md'), md)

const b = await chromium.launch()
const ctx = await b.newContext({ viewport: { width: 1440, height: 900 } })
await applyAuthToContext(ctx)
const page = await ctx.newPage()
const errs = []
page.on('pageerror', e => errs.push(String(e).slice(0, 200)))
page.on('console', m => { if (m.type() === 'error') errs.push(m.text().slice(0, 200)) })

// 清掉以前存过的字号/适应宽度，保证从默认值开始。
// 注意：只在这个标记不存在时清一次——否则下面的 reload 会把被测的偏好也清掉，
// 「刷新后保持字号」那条就会假失败（第一次跑就是这么栽的）。
await page.addInitScript(() => {
  try {
    if (!sessionStorage.getItem('__fa_font_cleared')) {
      localStorage.removeItem('fusionagent.filepreview.fontSize')
      localStorage.removeItem('fusionagent.filepreview.fit')
      sessionStorage.setItem('__fa_font_cleared', '1')
    }
  } catch {}
})

await page.goto(BASE + '/', { waitUntil: 'domcontentloaded' })
await page.waitForSelector('[data-testid="tree-body"]', { timeout: 25000 })
if (await page.locator('.onboard-mask').count()) {
  await page.locator('.onboard button:has-text("我知道了")').click().catch(() => {})
}

// 用路径框跳到探针目录，再点 md 文件
await page.locator('.path-input').fill(dir)
await page.locator('.path-input').press('Enter')
await page.waitForTimeout(2500)
const fileRow = page.locator('[data-testid="tree-file"]', { hasText: 'doc.md' }).first()
ok(await fileRow.count() >= 1, '树里能看到 doc.md')
await fileRow.click({ force: true })
await page.waitForTimeout(1800)

// 确保预览面板开着
if (!(await page.locator('.pv-body').count())) {
  await page.locator('button:has-text("预览")').first().click({ force: true }).catch(() => {})
  await page.waitForTimeout(1200)
}
ok(await page.locator('.pv-body').count() >= 1, '预览面板已打开')

// ---------- 1. 默认值与控件 ----------
console.log('\n== 控件 ==')
const zoom = page.locator('[data-testid="pv-zoom"]')
ok(await zoom.count() === 1, '有字号控件')
const valText = await page.locator('[data-testid="pv-zoom-val"]').innerText()
ok(valText.trim() === '12.5', '默认字号 12.5', valText)

// 量「正文基准字号」与「各级标题字号」
const measure = async () => page.evaluate(() => {
  const body = document.querySelector('.pv-body')
  if (!body) return null
  const px = (el) => el ? parseFloat(getComputedStyle(el).fontSize) : null
  const md = body.querySelector('.pv-md')
  const h2 = body.querySelector('.pv-md h2')
  const h3 = body.querySelector('.pv-md h3')
  const h4 = body.querySelector('.pv-md h4')
  const code = body.querySelector('.pv-md pre.md-code code') || body.querySelector('.pv-md pre code')
  const cell = body.querySelector('.pv-md table th, .pv-md table td')
  return {
    base: px(md), h2: px(h2), h3: px(h3), h4: px(h4), code: px(code), cell: px(cell),
    cssVar: getComputedStyle(md || body).getPropertyValue('--pv-fs').trim()
  }
})
const before = await measure()
ok(before && before.base > 0, '读到正文基准字号', JSON.stringify(before))
ok(before.h2 > before.h3 && before.h3 >= before.h4, '默认标题层级递减',
  `h2=${before.h2} h3=${before.h3} h4=${before.h4}`)

// ---------- 2. 放大 3 档 ----------
console.log('\n== 放大 ==')
const zin = page.locator('[data-testid="pv-zoom-in"]')
for (let i = 0; i < 3; i++) { await zin.click(); await page.waitForTimeout(180) }
await page.waitForTimeout(400)
const afterUp = await measure()
ok(afterUp.base > before.base, '正文字号变大', `${before.base} → ${afterUp.base}`)
ok(Math.abs(afterUp.base - 15.5) < 0.6, '3 档后约 15.5px', String(afterUp.base))
// 关键：标题必须一起变。只改正文的话比例会被压平。
ok(afterUp.h2 > before.h2 && afterUp.h3 > before.h3 && afterUp.h4 > before.h4,
  '各级标题同步放大', `h2 ${before.h2}→${afterUp.h2} / h3 ${before.h3}→${afterUp.h3}`)
ok(afterUp.h2 > afterUp.h3 && afterUp.h3 >= afterUp.h4, '放大后层级关系保持',
  `${afterUp.h2} > ${afterUp.h3} >= ${afterUp.h4}`)
ok(afterUp.code > before.code, '代码块同步放大', `${before.code} → ${afterUp.code}`)
ok(afterUp.cell > before.cell, '表格同步放大', `${before.cell} → ${afterUp.cell}`)

const valAfterUp = (await page.locator('[data-testid="pv-zoom-val"]').innerText()).trim()
ok(valAfterUp === '15.5', '数值显示同步', valAfterUp)
await page.screenshot({ path: path.join(SHOT, 'font-large.png'), clip: { x: 660, y: 0, width: 780, height: 700 } })

// ---------- 3. 缩小 ----------
console.log('\n== 缩小 ==')
const zout = page.locator('[data-testid="pv-zoom-out"]')
for (let i = 0; i < 5; i++) { await zout.click(); await page.waitForTimeout(150) }
await page.waitForTimeout(400)
const afterDown = await measure()
ok(afterDown.base < afterUp.base, '正文字号变小', `${afterUp.base} → ${afterDown.base}`)
// 15.5 − 5×1 = 10.5（步进是 1px，不是按档算）
ok(Math.abs(afterDown.base - 10.5) < 0.6, '缩小 5 档后约 10.5px', String(afterDown.base))
ok(afterDown.h2 < afterUp.h2, '标题同步缩小', `${afterUp.h2} → ${afterDown.h2}`)

// ---------- 4. 边界 ----------
console.log('\n== 边界 ==')
for (let i = 0; i < 12; i++) { await zout.click({ force: true }).catch(() => {}); await page.waitForTimeout(80) }
await page.waitForTimeout(300)
const atMin = (await page.locator('[data-testid="pv-zoom-val"]').innerText()).trim()
ok(atMin === '10', '下限钳到 10', atMin)
ok(await zout.isDisabled(), '到下限时「－」被禁用')

for (let i = 0; i < 30; i++) { await zin.click({ force: true }).catch(() => {}); await page.waitForTimeout(60) }
await page.waitForTimeout(300)
const atMax = (await page.locator('[data-testid="pv-zoom-val"]').innerText()).trim()
ok(atMax === '24', '上限钳到 24', atMax)
ok(await zin.isDisabled(), '到上限时「＋」被禁用')

// ---------- 5. 双击回默认 ----------
console.log('\n== 恢复默认 ==')
await page.locator('[data-testid="pv-zoom-val"]').click()
await page.waitForTimeout(400)
const backToDefault = (await page.locator('[data-testid="pv-zoom-val"]').innerText()).trim()
ok(backToDefault === '12.5', '点数值恢复默认 12.5', backToDefault)

// ---------- 6. 持久化 ----------
console.log('\n== 持久化 ==')
await zin.click(); await zin.click()  // → 14.5
await page.waitForTimeout(500)
const beforeReload = (await page.locator('[data-testid="pv-zoom-val"]').innerText()).trim()
await page.reload({ waitUntil: 'domcontentloaded' })
await page.waitForSelector('[data-testid="tree-body"]', { timeout: 25000 })
await page.waitForTimeout(2200)
if (await page.locator('.path-input').count()) {
  await page.locator('.path-input').fill(dir)
  await page.locator('.path-input').press('Enter')
  await page.waitForTimeout(2200)
  await page.locator('[data-testid="tree-file"]', { hasText: 'doc.md' }).first().click({ force: true })
  await page.waitForTimeout(1800)
}
const afterReload = (await page.locator('[data-testid="pv-zoom-val"]').innerText().catch(() => '')).trim()
ok(afterReload === beforeReload, '刷新后字号保持', `${beforeReload} → ${afterReload}`)

// ---------- 7. 与「适应宽度」联动 ----------
console.log('\n== 与适应宽度联动 ==')
const fitBtn = page.locator('[data-testid="pv-fit"]')
ok(await fitBtn.count() === 1, '有「适应宽度」开关')
// 打开 fit（默认是开的），然后按 ＋：必须自动关掉 fit，否则字号被覆盖 → 点了没反应
const fitOn = await fitBtn.evaluate(el => el.classList.contains('on'))
if (!fitOn) { await fitBtn.click(); await page.waitForTimeout(300) }
const beforeFitTest = (await page.locator('[data-testid="pv-zoom-val"]').innerText()).trim()
await zin.click()
await page.waitForTimeout(500)
const fitAfterClick = await fitBtn.evaluate(el => el.classList.contains('on'))
ok(!fitAfterClick, '按 ＋ 自动关闭「适应宽度」（否则字号被覆盖）')
const valAfterFit = (await page.locator('[data-testid="pv-zoom-val"]').innerText()).trim()
ok(valAfterFit !== beforeFitTest, '关闭适应宽度后字号确实变了', `${beforeFitTest} → ${valAfterFit}`)
const m2 = await measure()
ok(m2 && Math.abs(m2.base - parseFloat(valAfterFit)) < 0.6, '手动字号在正文上真实生效',
  `期望 ${valAfterFit}，实测 ${m2?.base}`)

// ---------- 8. Ctrl+滚轮 ----------
console.log('\n== Ctrl+滚轮 ==')
const bodyBox = await page.locator('.pv-body').boundingBox()
if (bodyBox) {
  const v0 = (await page.locator('[data-testid="pv-zoom-val"]').innerText()).trim()
  await page.mouse.move(bodyBox.x + bodyBox.width / 2, bodyBox.y + bodyBox.height / 2)
  await page.keyboard.down('Control')
  await page.mouse.wheel(0, -120)   // 向上滚 = 放大
  await page.keyboard.up('Control')
  await page.waitForTimeout(500)
  const v1 = (await page.locator('[data-testid="pv-zoom-val"]').innerText()).trim()
  ok(v1 !== v0, 'Ctrl+滚轮能改字号', `${v0} → ${v1}`)

  // 不按 Ctrl 时不应改字号（否则正常滚动都被吃掉）
  await page.mouse.wheel(0, -120)
  await page.waitForTimeout(400)
  const v2 = (await page.locator('[data-testid="pv-zoom-val"]').innerText()).trim()
  ok(v2 === v1, '不按 Ctrl 时滚轮不改字号', `${v1} → ${v2}`)
}

// ---------- 9. 无页面异常 ----------
console.log('\n== 运行时 ==')
const real = errs.filter(e => !/favicon|ResizeObserver|WebSocket|401|Failed to load resource/i.test(e))
ok(real.length === 0, '无页面异常', real.slice(0, 2).join(' | '))

await fs.rm(dir, { recursive: true, force: true }).catch(() => {})
await b.close()
console.log(`\n结果：PASS ${pass} / FAIL ${fail}`)
process.exit(fail ? 1 : 0)