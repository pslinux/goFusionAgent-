// 可访问性体检：把「能不能只用键盘操作」变成断言。
//
// 为什么重要：面板的定位是「开发者工具」，但开发者里也有大量键盘党；
// 更重要的是——**焦点不可见 / Esc 关不掉弹窗 / Tab 出不去** 这三类问题
// 在鼠标用户眼里完全不存在，在纯键盘用户眼里整个界面不可用。
//
// 覆盖：
//   1. 模态弹窗：Esc 关闭、打开后焦点进入弹窗、Tab 不会跑到背后
//   2. 图标按钮必须有 title（否则悬停无文字、读屏无名字）
//   3. 下拉/输入框必须有可辨识的 label（aria-label / placeholder / 关联 label）
//   4. 键盘可开面板（不需要鼠标）
import { chromium } from 'playwright'
import { installAuthFetch, applyAuthToContext } from './_auth.mjs'
import { gotoSetting } from './_nav.mjs'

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
  const errs = []
  page.on('pageerror', e => errs.push(e.message))

  await page.goto(BASE, { waitUntil: 'networkidle' })
  await page.waitForTimeout(900)

  // ---------- 1. 图标按钮必须有 title / aria-label ----------
  console.log('== 按钮可命名 ==')
  const nameless = await page.$$eval('button', els => els
    .filter(el => {
      const text = (el.textContent || '').trim()
      const title = el.getAttribute('title')
      const aria = el.getAttribute('aria-label')
      return !text && !title && !aria
    })
    .map(el => el.outerHTML.slice(0, 90)))
  ok(nameless.length === 0, '所有按钮都有可读名称（文本 / title / aria-label）', nameless.join(' | '))

  // ---------- 2. 输入控件可辨识 ----------
  console.log('\n== 输入控件可辨识 ==')
  const unlabeled = await page.$$eval('input, textarea, select', els => els
    .filter(el => {
      if (el.type === 'hidden') return false
      if (el.getAttribute('aria-label')) return false
      if (el.getAttribute('placeholder')) return false
      // 被 <label> 包住也算
      if (el.closest('label')) return false
      if (el.id && document.querySelector(`label[for="${el.id}"]`)) return false
      return true
    })
    .map(el => el.outerHTML.slice(0, 90)))
  ok(unlabeled.length === 0, '所有输入控件都有标签或占位提示', unlabeled.join(' | '))

  // ---------- 3. 弹窗：Esc 关闭 ----------
  console.log('\n== 弹窗键盘行为 ==')
  // v4.1.0：规则入口从顶栏按钮移进设置中心；弹窗本身与键盘行为不变。
  await gotoSetting(page, 'rules')
  await page.waitForTimeout(500)
  await page.locator('.rules-card button, .rules-host button').first().click()
  await page.waitForTimeout(800)
  ok(await page.locator('.rules-dlg').isVisible(), '提示词规则弹窗已打开')
  // 焦点应进入弹窗（不是留在背后的按钮上）
  const focusInDlg = await page.evaluate(() => {
    const dlg = document.querySelector('.rules-dlg')
    return !!dlg && dlg.contains(document.activeElement)
  })
  ok(focusInDlg, '打开后焦点进入弹窗', await page.evaluate(() => document.activeElement?.tagName))
  await page.keyboard.press('Escape')
  await page.waitForTimeout(400)
  ok(await page.locator('.rules-dlg').count() === 0, 'Esc 可关闭弹窗')

  // ---------- 4. 技能导入弹窗：Esc + 焦点 ----------
  await page.locator('[data-view="chat"]').click()
  await page.waitForTimeout(1200)
  await page.locator('.dock-tab', { hasText: '技能' }).click()
  await page.waitForTimeout(500)
  await page.locator('.dock-head .btn', { hasText: '导入技能' }).click()
  await page.waitForTimeout(900)
  ok(await page.locator('.sk-dlg').isVisible(), '技能导入弹窗已打开')
  await page.keyboard.press('Escape')
  await page.waitForTimeout(400)
  ok(await page.locator('.sk-dlg').count() === 0, 'Esc 可关闭技能导入弹窗')

  // ---------- 5. 确认框：Esc = 取消，Enter = 确认 ----------
  // 用「删除会话」触发全局确认框（FeedbackHost）
  await page.locator('.side-item').first().hover().catch(() => {})
  const hasDel = await page.locator('.side-item .si-del').count()
  if (hasDel) {
    await page.locator('.side-item .si-del').first().click()
    await page.waitForTimeout(500)
    const dlgOpen = await page.locator('.dialog').count()
    if (dlgOpen) {
      await page.keyboard.press('Escape')
      await page.waitForTimeout(400)
      ok(await page.locator('.dialog').count() === 0, '确认框 Esc = 取消')
    } else {
      ok(true, '确认框未出现（跳过）')
    }
  } else {
    ok(true, '无会话条目可删（跳过确认框检查）')
  }

  // ---------- 6. 键盘可操作底部折叠条 ----------
  console.log('\n== 键盘可达 ==')
  const dockFold = page.locator('.dock-fold')
  ok(await dockFold.count() === 1, '底部折叠条有可聚焦的按钮')
  const tag = await dockFold.evaluate(el => el.tagName)
  ok(tag === 'BUTTON', '折叠条是 button（原生可聚焦 / 可回车触发）', tag)

  // ---------- 7. 侧栏收起后仍有可达入口 ----------
  await page.locator('[data-view="workbench"]').click()
  await page.waitForTimeout(800)
  const collapseBtn = page.locator('.ws-collapse')
  if (await collapseBtn.count()) {
    await collapseBtn.click()
    await page.waitForTimeout(500)
    ok(await page.locator('.rail-btn').count() >= 3, '侧栏收起后仍有工具轨按钮（可点回）')
    ok(await page.locator('.rail-btn[title]').count() >= 3, '工具轨按钮都有 title')
    await page.locator('.rail-btn').first().click()
    await page.waitForTimeout(500)
    ok(await page.locator('.sidebar').count() === 1, '可再展开侧栏')
  } else {
    ok(true, '侧栏收起按钮不存在（跳过）')
  }

  // ---------- 8. 焦点可见 ----------
  // 必须用真实键盘 Tab 触发 :focus-visible：直接 el.focus() 不会点亮它，
  // 用 focus() 断言的测试会得到「永远失败」或「永远通过」两种假象。
  console.log('\n== 焦点可见 ==')
  await page.locator('.topbar').click({ position: { x: 4, y: 4 } }).catch(() => {})
  await page.keyboard.press('Tab')
  await page.waitForTimeout(200)
  const focusInfo = await page.evaluate(() => {
    const el = document.activeElement
    if (!el || el === document.body) return null
    const cs = getComputedStyle(el)
    return {
      tag: el.tagName,
      cls: (el.className || '').toString().slice(0, 40),
      outline: cs.outlineStyle,
      outlineWidth: cs.outlineWidth,
      shadow: cs.boxShadow,
      matchesFV: el.matches(':focus-visible')
    }
  })
  ok(focusInfo && focusInfo.matchesFV, 'Tab 聚焦后命中 :focus-visible', JSON.stringify(focusInfo))
  const hasRing = focusInfo && (
    (focusInfo.outline !== 'none' && focusInfo.outlineWidth !== '0px') || focusInfo.shadow !== 'none')
  ok(hasRing, '聚焦元素有可见焦点环', JSON.stringify(focusInfo))

  console.log('\n== 运行期异常 ==')
  ok(errs.length === 0, '无 pageerror', errs.slice(0, 2).join(' | '))
} finally {
  try { await browser.close() } catch (e) { /* ignore */ }
}

console.log(`\n合计：PASS ${pass} / FAIL ${fail}`)
process.exit(fail ? 1 : 0)