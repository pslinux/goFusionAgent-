// 验证「打开页面首先看到登录页」，并用默认账号真实登录进面板
import { chromium } from 'playwright'

const B = process.env.BASE || 'http://127.0.0.1:8890'
const USER = process.env.FA_USER || 'admin'
const PASS = process.env.FA_PASS || 'Admin123'

let pass = 0, fail = 0
const ok = (c, n, d = '') => { if (c) { pass++; console.log(`  ✓ ${n}`) } else { fail++; console.log(`  ✗ ${n} ${d}`) } }

const browser = await chromium.launch()
// 干净上下文：不注入任何 cookie，模拟「用户第一次打开页面」
const ctx = await browser.newContext({ viewport: { width: 1440, height: 900 } })
// 标记首访引导已读：本脚本聚焦登录流程，引导弹窗会遮挡点击
await ctx.addInitScript(() => {
  try { localStorage.setItem('fusionagent.onboard.v1', 'done') } catch (e) {}
})
const page = await ctx.newPage()
const errors = []
page.on('console', m => { if (m.type() === 'error') errors.push(m.text()) })
page.on('pageerror', e => errors.push('pageerror: ' + e.message))

try {
  console.log('== 1. 打开页面即显示登录页 ==')
  await page.goto(B, { waitUntil: 'networkidle' })
  await page.waitForTimeout(1200)

  ok((await page.locator('.login-wrap').count()) === 1, '渲染登录页')
  ok((await page.locator('.topbar').count()) === 0, '未登录时不渲染面板顶栏')
  ok((await page.locator('.term-area').count()) === 0, '未登录时不渲染终端区')

  const labels = await page.locator('.login-card .field > span').allTextContents()
  ok(labels.some(t => t.includes('用户名')), '有「用户名」输入框')
  ok(labels.some(t => t.includes('密码')), '有「密码」输入框')

  // 动态码是「可选」的：未绑定时不应出现，或出现也标注可选
  const totpFields = await page.locator('.login-card .field > span', { hasText: '动态码' }).count()
  ok(totpFields === 0, '未绑定动态码时不强制显示动态码输入（可选）')
  ok((await page.locator('.tip').textContent()).includes('动态码'), '页脚说明动态码为可选增强')

  ok((await page.locator('.foot-links .link', { hasText: '忘记密码' }).count()) === 1, '有「忘记密码」入口')
  ok((await page.locator('.submit').count()) === 1, '有「登录」按钮')

  console.log('== 2. 直接访问受保护接口被拒（前端未登录不该拿到数据）==')
  const apiProbe = await page.evaluate(async () => {
    const r = await fetch('/api/agents')
    return r.status
  })
  ok(apiProbe === 401, `页面内 fetch /api/agents 返回 401（实际 ${apiProbe}）`)

  console.log('== 3. 错误密码给出明确提示 ==')
  await page.locator('.login-card input').first().fill(USER)
  await page.locator('input[type="password"]').fill('wrong-password-xyz')
  await page.locator('.submit').click()
  await page.waitForTimeout(1200)
  const err = await page.locator('.login-card .err').textContent().catch(() => '')
  ok(!!err, `错误密码有提示：${(err || '').trim().slice(0, 40)}`)
  ok((await page.locator('.login-wrap').count()) === 1, '仍在登录页')

  console.log('== 4. 用默认账号登录进面板 ==')
  await page.locator('.login-card input').first().fill(USER)
  await page.locator('input[type="password"]').fill(PASS)
  await page.locator('.submit').click()
  await page.waitForTimeout(2500)

  ok((await page.locator('.login-wrap').count()) === 0, '登录后离开登录页')
  ok((await page.locator('.topbar').count()) === 1, '登录后渲染面板顶栏')
  const navs = await page.locator('[data-view]').allTextContents()
  // v4.1.0：一级导航只剩「对话 / 终端」，其余收进设置中心。
  // 断言改为检查「主视图 + 设置入口」都在 —— 与产品结构一致。
  ok(navs.some(t => t.includes('终端')), `有终端入口（${navs.join(' / ')}）`)
  ok((await page.locator('[data-testid="open-settings"]').count()) === 1, '有设置入口（安全设置在其内）')

  const userPill = await page.locator('.user-pill').textContent().catch(() => '')
  ok(!!userPill, `顶栏显示当前用户：${(userPill || '').trim()}`)

  console.log('== 5. 刷新后保持登录 ==')
  await page.reload({ waitUntil: 'networkidle' })
  await page.waitForTimeout(1500)
  ok((await page.locator('.login-wrap').count()) === 0, '刷新后仍保持登录')
  ok((await page.locator('.topbar').count()) === 1, '面板正常渲染')

  console.log('== 6. 退出后回到登录页 ==')
  // 先关掉可能出现的首次引导弹窗（它在登录后才渲染，会遮挡顶栏）
  const onboard = page.locator('.onboard-mask')
  if (await onboard.count()) {
    await page.locator('.onboard-actions .btn.ghost', { hasText: '我知道了' }).click().catch(() => {})
    await page.waitForTimeout(400)
  }
  const logoutBtn = page.locator('.user-pill .link-x')
  if (await logoutBtn.count()) {
    await logoutBtn.click()
    await page.waitForTimeout(1500)
  }
  ok((await page.locator('.login-wrap').count()) === 1, '退出后回到登录页')

  // 再登回去，避免影响后续测试
  await page.locator('.login-card input').first().fill(USER)
  await page.locator('input[type="password"]').fill(PASS)
  await page.locator('.submit').click()
  await page.waitForTimeout(2200)
  ok((await page.locator('.topbar').count()) === 1, '可再次登录（环境可复用）')

  // 关键：不改密码、不改认证开关，只验证登录/登出/刷新，
  // 保证其他测试套件仍能用默认凭据登录（避免跨套件状态污染）。

  console.log('== 7. 零控制台错误 ==')
  const real = errors.filter(e => !/favicon|ResizeObserver|WebSocket|401|Failed to load resource/i.test(e))
  ok(real.length === 0, `无控制台错误（${real.length}）`, real.slice(0, 3).join(' | '))
} catch (e) {
  fail++
  console.log('✗ 脚本异常：', e.message)
  try { await page.screenshot({ path: 'login-ui-failure.png', fullPage: true }) } catch {}
} finally {
  await browser.close()
}

console.log(`\n合计：PASS ${pass} / FAIL ${fail}`)
if (fail) process.exit(1)