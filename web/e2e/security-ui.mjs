// 安全设置 UI E2E：验证 P0 缺口已补（界面可达、二维码渲染、绑定向导、改密、设备、账号管理）
// 用真实浏览器点击，断言「用户能不能点到」——这正是上轮漏掉的口径。
import { chromium } from 'playwright'
import { installAuthFetch, applyAuthToContext, loginHeaders } from './_auth.mjs'
import { gotoSetting } from './_nav.mjs'

const BASE = process.env.BASE || 'http://127.0.0.1:8890'
let pass = 0, fail = 0
const fails = []
const ok = (c, n, d = '') => {
  if (c) { pass++; console.log(`  ✓ ${n}`) } else { fail++; fails.push(n + (d ? ' :: ' + d : '')); console.log(`  ✗ ${n} ${d}`) }
}

const browser = await chromium.launch()
const ctx = await browser.newContext({ viewport: { width: 1500, height: 940 } })
await installAuthFetch()
await applyAuthToContext(ctx)
await ctx.addInitScript(() => {
  try { localStorage.setItem('fusionagent.onboard.v1', 'done') } catch {}
})
const page = await ctx.newPage()
const errors = []
page.on('console', m => { if (m.type() === 'error') errors.push(m.text()) })
page.on('pageerror', e => errors.push('pageerror: ' + e.message))

// 兜底恢复：无论测试怎么失败，都要把配置恢复成**产品默认值**
// （v2.2 起默认要求登录：enabled=true / localBypass=false）。
// 早期版本这里写的是「恢复免登录」，等于每跑一次测试就把用户明确要求的
// 「打开页面必须登录」破坏一次（D-080 明确禁止）。
const DEFAULT_AUTH = { enabled: true, localBypass: false }

async function restoreAuthDefaults() {
  const tries = [
    async () => page.evaluate(async (d) => {
      await fetch('/api/auth/settings', {
        method: 'POST', headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(d)
      })
    }, DEFAULT_AUTH),
    async () => {
      // 页面已不可用时，用 Node 直接打接口（带会话）
      const h = await loginHeaders()
      await fetch(BASE + '/api/auth/settings', {
        method: 'POST', headers: h,
        body: JSON.stringify(DEFAULT_AUTH)
      })
    }
  ]
  for (const t of tries) {
    try { await t(); return true } catch (e) { /* 试下一种 */ }
  }
  return false
}

// 校验是否真的生效（不能只信接口返回 200）
async function authDefaultsApplied() {
  try {
    const h = await loginHeaders()
    const r = await fetch(BASE + '/api/auth/me', { headers: h })
    const j = await r.json()
    return j.authEnabled === true && j.localBypass === false
  } catch (e) {
    return false
  }
}

try {
  console.log('== 安全设置入口可达 ==')
  await page.goto(BASE, { waitUntil: 'networkidle' })
  const secBtn = page.locator('[data-testid="open-settings"]')
  ok((await secBtn.count()) >= 1, '顶栏有「设置」入口（安全设置在其内）')
  await gotoSetting(page, 'security')
  await page.waitForTimeout(900)
  ok((await page.locator('.sec').count()) > 0, '安全设置页已渲染')

  const tabs = await page.locator('.sec .tab').allTextContents()
  ok(tabs.some(t => t.includes('登录与验证')), '有「登录与验证」页签')
  ok(tabs.some(t => t.includes('动态码')), '有「动态码」页签')
  ok(tabs.some(t => t.includes('修改密码')), '有「修改密码」页签')
  ok(tabs.some(t => t.includes('登录设备')), '有「登录设备」页签')
  ok(tabs.some(t => t.includes('账号管理')), '有「账号管理」页签')

  console.log('== 登录与验证：开关可点 ==')
  const switches = await page.locator('.sec .switch input').count()
  ok(switches >= 3, `三个认证开关存在（${switches}）`)
  ok((await page.locator('.sec .field-row .num').count()) >= 1, '会话时长输入框存在')
  ok((await page.locator('.sec .tip-card').count()) > 0, '开启登录前的风险提示卡片存在')

  console.log('== 动态码：二维码渲染 ==')
  await page.locator('.sec .tab', { hasText: '动态码' }).click()
  await page.waitForTimeout(2000)
  const canvas = page.locator('.sec canvas.qr')
  ok((await canvas.count()) > 0, 'canvas 二维码元素存在')
  if (await canvas.count()) {
    // 检查 canvas 真的画了东西（非全空白）
    const painted = await canvas.evaluate((el) => {
      const c = el
      if (!c || !c.width) return false
      const g = c.getContext('2d')
      if (!g) return false
      const d = g.getImageData(0, 0, c.width, c.height).data
      let dark = 0
      for (let i = 0; i < d.length; i += 4) {
        if (d[i] < 128) dark++
      }
      return dark > 100
    }).catch(() => false)
    ok(painted, '二维码已实际绘制（非空白）')
  }
  const secretBox = page.locator('.sec .secret-box code')
  ok((await secretBox.count()) > 0, '手动密钥可选（备用输入方式）')
  const secretText = await secretBox.textContent().catch(() => '')
  ok((secretText || '').replace(/\s/g, '').length >= 16, `密钥长度合理（${(secretText || '').length} 含空格）`)
  ok((await page.locator('.sec .step-pill').count()) === 3, '三步向导指示器存在')
  ok((await page.locator('.sec .link-sm').count()) >= 1, 'otpauth 链接可点')

  console.log('== 绑定向导：进入验证码步骤 ==')
  await page.locator('.sec .btn', { hasText: '下一步：输入验证码' }).click()
  await page.waitForTimeout(500)
  ok((await page.locator('.sec .code-input').count()) === 1, '验证码输入框出现')
  const cd = await page.locator('.sec .countdown').textContent().catch(() => '')
  ok(/剩\s*\d+s/.test(cd || ''), `倒计时显示（${(cd || '').trim()}）`)
  // 错误码应报错
  await page.locator('.sec .code-input').fill('000000')
  await page.locator('.sec .btn', { hasText: '完成绑定' }).click()
  await page.waitForTimeout(1200)
  const errMsg = await page.locator('.sec .msg.bad').textContent().catch(() => '')
  ok(!!errMsg, `错误验证码有明确报错：${(errMsg || '').trim().slice(0, 40)}`)

  console.log('== 修改密码：强度提示与生成器 ==')
  await page.locator('.sec .tab', { hasText: '修改密码' }).click()
  await page.waitForTimeout(600)
  ok((await page.locator('.sec .strength .bar').count()) === 4, '密码强度四段条存在')
  await page.locator('.sec .strength .btn', { hasText: '随机生成' }).click()
  await page.waitForTimeout(400)
  const genVal = await page.locator('.sec input[type="password"]').nth(1).inputValue()
  ok((genVal || '').length >= 12, `随机密码已填入（长度 ${(genVal || '').length}）`)
  const strengthTxt = await page.locator('.sec .strength .dim').textContent().catch(() => '')
  ok(/很强|较强/.test(strengthTxt || ''), `强度评级更新（${(strengthTxt || '').trim()}）`)

  console.log('== 登录设备 ==')
  await page.locator('.sec .tab', { hasText: '登录设备' }).click()
  await page.waitForTimeout(900)
  ok((await page.locator('.sec table').count()) > 0, '登录设备表格已渲染')
  ok((await page.locator('.sec .btn', { hasText: '下线其它所有设备' }).count()) === 1, '批量下线按钮存在')

  console.log('== 账号管理 ==')
  await page.locator('.sec .tab', { hasText: '账号管理' }).click()
  await page.waitForTimeout(900)
  const rows = await page.locator('.sec tbody tr').count()
  ok(rows >= 1, `账号列表有数据（${rows} 行）`)
  ok((await page.locator('.sec .btn', { hasText: '＋ 新建账号' }).count()) === 1, '新建账号按钮存在')

  // 打开新建弹窗
  await page.locator('.sec .btn', { hasText: '＋ 新建账号' }).click()
  await page.waitForTimeout(400)
  ok((await page.locator('.sec .dlg').count()) > 0, '新建账号弹窗打开')
  const chk = await page.locator('.sec .chk input').isChecked().catch(() => false)
  ok(chk === true, '默认勾选「首次登录强制修改密码」')
  await page.locator('.sec .dlg-foot .btn', { hasText: '取消' }).click()
  await page.waitForTimeout(300)

  console.log('== 登录页：忘记密码入口 + 已绑定即展开 ==')
  // 新开无痕上下文模拟未登录
  const ctx2 = await browser.newContext({ viewport: { width: 1280, height: 900 } })
  const p2 = await ctx2.newPage()
  // 强制要求登录（临时开启），验证登录页入口
  await page.evaluate(async () => {
    await fetch('/api/auth/settings', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ enabled: true, localBypass: false })
    })
  })
  await p2.goto(BASE, { waitUntil: 'networkidle' })
  await p2.waitForTimeout(900)
  const isLogin = (await p2.locator('.login-wrap').count()) > 0
  ok(isLogin, '关闭本机免登录后出现登录页')
  if (isLogin) {
    ok((await p2.locator('.foot-links .link', { hasText: '忘记密码' }).count()) === 1, '登录页有「忘记密码」入口')
    await p2.locator('.foot-links .link', { hasText: '忘记密码' }).click()
    await p2.waitForTimeout(400)
    const labels = await p2.locator('.login-card .field > span').allTextContents()
    ok(labels.some(t => t.includes('恢复码')), '忘记密码表单含「恢复码」')
    ok(labels.some(t => t.includes('新密码')), '忘记密码表单含「新密码」')
  }
  // 恢复产品默认值（要求登录），并把验证做扎实：接口 200 不算，要重读 /api/auth/me
  const restored = await restoreAuthDefaults()
  const applied = restored && await authDefaultsApplied()
  ok(applied, '测试结束后已恢复默认认证配置（enabled=true / localBypass=false）')
  await ctx2.close()

  console.log('== 零控制台错误 ==')
  const real = errors.filter(e => !/favicon|ResizeObserver|WebSocket|Failed to load resource/i.test(e))
  ok(real.length === 0, `无控制台错误（${real.length}）`, real.slice(0, 3).join(' | '))
} catch (e) {
  fail++
  fails.push('脚本异常: ' + e.message)
  console.log('✗ 脚本异常：', e.message)
  try { await page.screenshot({ path: 'e2e-security-failure.png', fullPage: true }) } catch {}
} finally {
  // 兜底恢复默认认证配置：测试失败时也必须恢复，否则环境会停在「免登录」不安全态
  const restored = await restoreAuthDefaults()
  const applied = restored && await authDefaultsApplied()
  if (!applied) {
    console.log('  ! 无法自动恢复默认认证配置，请执行 fusionagent reset-password 或手动改 config.auth')
  }
  await browser.close()
}

console.log(`\n合计：PASS ${pass} / FAIL ${fail}`)
if (fail) {
  console.log('\n失败项：')
  fails.forEach(f => console.log('  ✗ ' + f))
  process.exit(1)
}
