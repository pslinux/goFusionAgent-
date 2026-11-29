// v2 UI E2E：登录页 / 审计页 / Agent 版本与修复按钮 / 终端导出弹窗
// 依赖：面板已在 BASE 上运行，且已构建 web/dist
import { chromium } from 'playwright'
import { gotoSetting } from './_nav.mjs'
import { installAuthFetch, applyAuthToContext } from './_auth.mjs'

const BASE = process.env.BASE || 'http://127.0.0.1:8890'
let pass = 0
let fail = 0
const fails = []

function ok(cond, name, detail = '') {
  if (cond) { pass++; console.log(`  ✓ ${name}`) } else { fail++; fails.push(name + (detail ? ' :: ' + detail : '')); console.log(`  ✗ ${name} ${detail}`) }
}

const browser = await chromium.launch()
const ctx = await browser.newContext({ viewport: { width: 1600, height: 950 } })
await installAuthFetch()
await applyAuthToContext(ctx)
// 预先标记首访引导为已读，避免弹窗遮挡后续操作
await ctx.addInitScript(() => {
  try { localStorage.setItem('fusionagent.onboard.v1', 'done') } catch (e) {}
})
const page = await ctx.newPage()
const errors = []
page.on('console', (m) => { if (m.type() === 'error') errors.push(m.text()) })
page.on('pageerror', (e) => errors.push('pageerror: ' + e.message))

try {
  console.log('== 加载首页 ==')
  await page.goto(BASE, { waitUntil: 'networkidle' })
  // 本机默认免登录：应直接进入面板
  const hasTopbar = await page.locator('.topbar').count()
  ok(hasTopbar > 0, '面板顶栏已渲染（免登录直入）')
  ok((await page.locator('.login-wrap').count()) === 0, '未误显示登录页')

  console.log('== 顶栏导航（v4.1.0：2 个主视图 + 1 个设置入口）==')
  const navs = await page.locator('[data-view]').allTextContents()
  ok(navs.length === 2, `一级导航 = 2（实际 ${navs.length}：${navs.join(' / ')}）`)
  ok(navs.some(t => t.includes('对话')), '导航含「对话」')
  ok(navs.some(t => t.includes('终端')), '导航含「终端」')
  ok((await page.locator('[data-testid="open-settings"]').count()) === 1, '有唯一设置入口')
  // 旧入口收进设置后，必须仍能到达 —— 这才是"没丢功能"的证明
  for (const [cat, label] of [['gateway', '模型网关'], ['agents', 'Agent 管理'], ['audit', '审计/会话'], ['security', '安全设置']]) {
    const el = await gotoSetting(page, cat)
    ok((await el.count()) === 1, `设置内可到达「${label}」`)
  }

  console.log('== Agent 管理：版本 / 修复 / 升级按钮 ==')
  await gotoSetting(page, 'agents')
  await page.waitForTimeout(1200)
  ok((await page.locator('.tbl-wrap table tbody tr').count()) >= 12, 'Agent 列表渲染 >= 12 行')

  const repairBtns = await page.locator('.repair-btn').count()
  ok(repairBtns >= 12, `每行都有修复按钮（${repairBtns}）`)
  const updBtns = await page.locator('.upd-btn').count()
  ok(updBtns >= 12, `每行都有升级按钮（${updBtns}）`)
  const cfgBtns = await page.locator('.cfg-btn').count()
  ok(cfgBtns >= 12, `每行都有配置按钮（${cfgBtns}）`)

  // 默认 Agent 标记
  const defaultTags = await page.locator('.default-tag').count()
  ok(defaultTags === 1, `恰好一个「默认」标记（实际 ${defaultTags}）`)

  // 版本号已探测（后端逐个跑 CLI --version，12 个工具约需 10-20 秒）
  await page.waitForSelector('.ver', { timeout: 60000 }).catch(() => null)
  const verCells = await page.locator('.ver').count()
  ok(verCells >= 1, `至少一个 Agent 显示版本号（${verCells}）`)

  console.log('== 诊断弹窗 ==')
  // 用 fusion（内置，诊断最快）
  const fusionRow = page.locator('tbody tr', { hasText: 'Fusion Agent' }).first()
  ok((await fusionRow.count()) > 0, '找到 Fusion Agent 行')
  await fusionRow.locator('button', { hasText: '诊断' }).click()
  await page.waitForSelector('.dlg.wide', { timeout: 20000 })
  ok(true, '诊断弹窗已打开')
  await page.waitForTimeout(2500)
  const checks = await page.locator('.dlg.wide .check').count()
  ok(checks >= 2, `诊断明细项 >= 2（实际 ${checks}）`)
  const verdict = await page.locator('.dlg.wide .verdict').first().textContent()
  ok(!!verdict, `诊断给出结论：${(verdict || '').trim()}`)
  // 已开的应用不应出现「需要登录」之类阻塞
  await page.locator('.dlg.wide .dlg-x').click()
  await page.waitForTimeout(300)

  console.log('== 审计 / 会话页 ==')
  await gotoSetting(page, 'audit')
  await page.waitForTimeout(1500)
  ok((await page.locator('.audit').count()) > 0, '审计页已渲染')
  const subTabs = await page.locator('.audit .tab').allTextContents()
  ok(subTabs.some(t => t.includes('审计日志')), '有审计日志 tab')
  ok(subTabs.some(t => t.includes('会话历史')), '有会话历史 tab')
  ok(subTabs.some(t => t.includes('系统状态')), '有系统状态 tab')
  ok((await page.locator('.audit table').count()) > 0, '审计表格已渲染')
  const rows = await page.locator('.audit tbody tr').count()
  ok(rows >= 1, `审计有记录（${rows} 行）`)

  await page.locator('.audit .tab', { hasText: '系统状态' }).click()
  await page.waitForTimeout(1200)
  const cards = await page.locator('.audit .card').count()
  ok(cards >= 4, `系统状态卡片 >= 4（实际 ${cards}）`)

  await page.locator('.audit .tab', { hasText: '会话历史' }).click()
  await page.waitForTimeout(1000)
  ok((await page.locator('.audit table').count()) > 0, '会话历史表格已渲染')

  console.log('== 终端导出 ==')
  await page.locator('[data-view="workbench"]').click()
  await page.waitForTimeout(800)

  // 开一个 shell 终端（最快，不依赖任何 Agent 安装）
  const opened = await page.evaluate(async () => {
    const r = await fetch('/api/terminals')
    return r.ok
  })
  ok(opened, '/api/terminals 可访问')

  // 直接点「＋」新建终端（会用默认 Agent）
  const plus = page.locator('.new-tab')
  if (await plus.count()) {
    await plus.click()
    await page.waitForTimeout(3000)
    const tabCount = await page.locator('.tab').count()
    ok(tabCount >= 1, `新建终端后 Tab 数 >= 1（实际 ${tabCount}）`)

    // 右键菜单 → 导出输出…
    await page.locator('.tab').first().click({ button: 'right' })
    await page.waitForTimeout(400)
    const menuItems = await page.locator('.ctx-item').allTextContents()
    ok(menuItems.some(t => t.includes('导出输出')), '右键菜单含「导出输出」')
    ok(menuItems.some(t => t.includes('导出全部')), '右键菜单含「导出全部终端」')

    await page.locator('.ctx-item', { hasText: '导出输出' }).click()
    await page.waitForSelector('.exp-dlg', { timeout: 8000 })
    ok(true, '导出弹窗已打开')
    const radios = await page.locator('.exp-dlg .rd').allTextContents()
    ok(radios.some(t => t.includes('Markdown')), '可选 Markdown 格式')
    ok(radios.some(t => t.includes('纯文本')), '可选纯文本格式')
    ok(radios.some(t => t.includes('JSON')), '可选 JSON 格式')

    // 执行导出（选 Markdown）
    await page.locator('.exp-dlg .rd', { hasText: 'Markdown' }).click()
    await page.locator('.exp-dlg .btn', { hasText: '导出到文件' }).click()
    await page.waitForTimeout(2500)
    const msg = await page.locator('.exp-msg').textContent().catch(() => '')
    ok(/已导出/.test(msg || ''), `导出成功提示：${(msg || '').trim().slice(0, 80)}`)

    await page.locator('.exp-dlg .btn', { hasText: '取消' }).click()
    await page.waitForTimeout(300)

    // 清理：关闭该 Tab
    const closeBtn = page.locator('.tab .close').first()
    if (await closeBtn.count()) {
      await closeBtn.click()
      await page.waitForTimeout(1200)
    }
  } else {
    ok(false, '找不到新建终端按钮')
  }

  console.log('== 运行时错误 ==')
  const realErrors = errors.filter(e => !/favicon|ResizeObserver|WebSocket.*failed/i.test(e))
  ok(realErrors.length === 0, `无控制台错误（${realErrors.length}）`, realErrors.slice(0, 3).join(' | '))
} catch (e) {
  fail++
  fails.push('脚本异常: ' + e.message)
  console.log('✗ 脚本异常：', e.message)
  try { await page.screenshot({ path: 'e2e-v2-failure.png', fullPage: true }) } catch (e2) {}
} finally {
  await browser.close()
}

console.log(`\n合计：PASS ${pass} / FAIL ${fail}`)
if (fail) {
  console.log('\n失败项：')
  fails.forEach(f => console.log('  ✗ ' + f))
  process.exit(1)
}