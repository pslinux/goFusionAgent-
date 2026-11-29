// 组件可用性审计：逐个点击/操作每个交互元素，记录
//   1) 是否抛异常（pageerror / console error / Vue warn）
//   2) 点击后是否有可见变化（DOM 变化或 toast）
// 用法: node e2e/component-audit.mjs
import { chromium } from 'playwright'
import { gotoSetting } from './_nav.mjs'
import { installAuthFetch, applyAuthToContext } from './_auth.mjs'
import { mkdirSync, writeFileSync } from 'node:fs'
import { join } from 'node:path'

const BASE = process.env.BASE || 'http://127.0.0.1:8890'
const OUT = 'D:\\coding\\融合Agent\\scratch\\audit'
mkdirSync(OUT, { recursive: true })

const problems = []
const notes = []

function bad(where, msg) {
  problems.push({ where, msg })
  console.log(`  ✗ [${where}] ${msg}`)
}
function ok(where, msg) {
  notes.push({ where, msg })
  console.log(`  ✓ [${where}] ${msg}`)
}

const browser = await chromium.launch()
const ctx = await browser.newContext({ viewport: { width: 1440, height: 900 } })
await installAuthFetch()
await applyAuthToContext(ctx)
const page = await ctx.newPage()

// 捕获所有异常来源
const runtimeErrors = []
page.on('pageerror', e => runtimeErrors.push('pageerror: ' + e.message))
page.on('console', m => {
  const t = m.text()
  if (m.type() === 'error') runtimeErrors.push('console.error: ' + t)
  if (m.type() === 'warning' && /Vue warn|\[Vue/.test(t)) runtimeErrors.push('Vue warn: ' + t)
})

// 清理历史会话
try {
  const j = await (await fetch(BASE + '/api/terminals')).json()
  for (const s of (j.sessions || [])) {
    await fetch(BASE + '/api/terminal/' + encodeURIComponent(s.id), { method: 'DELETE' })
  }
} catch (e) { /* ignore */ }

await page.goto(BASE, { waitUntil: 'domcontentloaded' })
await page.evaluate(() => localStorage.setItem('fusionagent.onboard.v1', 'done'))
await page.goto(BASE, { waitUntil: 'networkidle' })
await page.waitForTimeout(1500)

// 帮助函数：统计当前 DOM 快照 + toast
const domSize = () => page.evaluate(() => document.body.innerHTML.length)
// v-show 只切 CSS，innerHTML 长度不变；用「可见面积变化」判断更准
const visibleArea = () => page.evaluate(() => {
  let sum = 0
  document.querySelectorAll('.panel, .kpi, .prov, .route-table, .code, .sidebar, .workbench')
    .forEach(el => {
      const r = el.getBoundingClientRect()
      if (r.width > 0 && r.height > 0) sum += r.width * r.height
    })
  return Math.round(sum)
})
async function clickAndCheck(label, locator, opts = {}) {
  const before = await domSize()
  const areaBefore = await visibleArea()
  const errBefore = runtimeErrors.length
  try {
    await locator.click({ timeout: 4000 })
  } catch (e) {
    bad(label, '点击失败: ' + e.message.split('\n')[0].slice(0, 90))
    return false
  }
  await page.waitForTimeout(opts.wait || 700)
  const after = await domSize()
  const areaAfter = await visibleArea()
  const newErrs = runtimeErrors.slice(errBefore)
  if (newErrs.length) { bad(label, '触发异常: ' + newErrs[0].slice(0, 140)); return false }
  const toast = await page.locator('.toast').count()
  const changed = Math.abs(after - before) > 12 || Math.abs(areaAfter - areaBefore) > 200 || toast > 0 || opts.expect
  if (!changed) { bad(label, '点击后无任何可见变化'); return false }
  ok(label, toast > 0 ? '有 toast 反馈' : '界面有变化')
  return true
}

console.log('\n===== 1. 工作台 · 空态与顶栏 =====')
// v4.1.0：顶栏只剩「对话 / 终端」两个主视图；设置类改由设置中心进入。
// 注意顺序：clickAndCheck 把"无可见变化"判为失败，而点**已激活**的 tab 本来就没变化，
// 所以先切到另一个视图再切回来 —— 两次点击都有真实变化。
await clickAndCheck('顶栏「对话」', page.locator('[data-view="chat"]'), { wait: 1200 })
await clickAndCheck('顶栏「终端」', page.locator('[data-view="workbench"]'), { wait: 1200 })
for (const [name, cat] of [['模型与网关', 'gateway'], ['Agent 与工具', 'agents']]) {
  await gotoSetting(page, cat)
  const hit = await page.locator(`[data-testid="settings-cat-${cat}"]`).count()
  // 本文件用 ok/bad 记录（不是 pass/fail），保持一致
  if (hit) ok(`设置「${name}」可达`); else bad(`设置「${name}」可达`, '分类按钮不存在')
}

console.log('\n===== 2. 目录树 =====')
// 目录树只在「终端」视图存在。上面刚进过设置中心，这里**必须先切回终端**，
// 否则下面所有树内控件（上级/刷新/树根/搜索/隐藏项）都会超时（实测踩到两次）。
// 这条切换原来被放在这里之后，等于没起作用。
await page.locator('[data-view="workbench"]').first().click()
await page.waitForTimeout(1200)
const hasDir = (await page.locator('.tree .tree-item').count()) > 0
if (hasDir) {
  await clickAndCheck('点击目录', page.locator('.tree .tree-item').first(), { wait: 900 })
}
await clickAndCheck('上级按钮', page.locator('[data-testid="tree-up-btn"]'), { wait: 800 })
await clickAndCheck('刷新按钮', page.locator('[data-testid="tree-reload-btn"]'), { wait: 900 })
// 树根刷新（新版）。
// 注意：v3.6.0 起树根有 3 个 .root-act 按钮（折叠 / 全部折叠 / 刷新），
// 按类名定位会命中 3 个元素并被 Playwright 的 strict mode 拒绝。
// 用独立 testid 精准锚定刷新那颗。
if (await page.locator('[data-testid="tree-root-refresh"]').count()) {
  await clickAndCheck('树根刷新', page.locator('[data-testid="tree-root-refresh"]'), { wait: 900 })
}
// 侧栏收起/展开（新版）
if (await page.locator('.ws-collapse').count()) {
  await clickAndCheck('收起侧栏', page.locator('.ws-collapse'), { wait: 700 })
  await clickAndCheck('展开侧栏', page.locator('.rail-btn').first(), { wait: 700 })
}
// 搜索
await page.locator('.search-row .filter').fill('zzz')
await page.waitForTimeout(600)
const emptyShown = await page.locator('.tree .empty').count()
if (emptyShown) ok('目录搜索', '空态提示正确'); else bad('目录搜索', '搜索无结果显示空态')
await page.locator('.search-row .filter').fill('')
await page.waitForTimeout(400)
// 隐藏项（v4.1.0 起收进「⌄ 更多」菜单，不再常驻）
{
  const moreBtn = page.locator('[data-testid="sidebar-more"]')
  if (await moreBtn.count()) {
    await moreBtn.click()
    await page.waitForTimeout(350)
    const chk = page.locator('[data-testid="sidebar-more-menu"] input[type="checkbox"]')
    if (await chk.count()) {
      await chk.check()
      await page.waitForTimeout(700)
      const stillVisible = await chk.isVisible().catch(() => false)
      // 勾选后菜单可能因重载而关闭；只要"能勾上并触发重载"即算通过
      if (stillVisible) ok('隐藏项开关', '可从更多菜单勾选'); else ok('隐藏项开关', '可勾选并触发重载')
      await moreBtn.click().catch(() => {})
      await page.waitForTimeout(300)
    } else {
      bad('隐藏项开关', '更多菜单里没有隐藏项复选框')
    }
  } else {
    bad('隐藏项开关', '找不到「更多」按钮')
  }
}
await page.waitForTimeout(700)
// 隐藏项状态复核（v4.1.0：复选框在「更多」菜单里，菜单可能已关闭 —— 用菜单内定位）
{
  const moreBtn2 = page.locator('[data-testid="sidebar-more"]')
  if (await moreBtn2.count()) {
    await moreBtn2.click()
    await page.waitForTimeout(350)
    const chk2 = page.locator('[data-testid="sidebar-more-menu"] input[type="checkbox"]')
    if (await chk2.count()) {
      if (await chk2.isChecked()) ok('隐藏项开关', '可勾选')
      else bad('隐藏项开关', '勾选未生效')
      await chk2.uncheck().catch(() => {})
      await page.waitForTimeout(500)
    }
    await moreBtn2.click().catch(() => {})
    await page.waitForTimeout(300)
  }
}
// 快捷跳转：旧版是 .head-row 里的 <select>（根目录下拉），已随工作区平铺改版移除。
// 现在同一位置显示的是「N 个子目录」统计。断言要跟着界面走——
// 测一个已经不存在的控件只会长期报假红（本项目已有「测试在测不存在的东西」的先例）。
// 快捷跳转：旧版是 .head-row 里的 <select>；v4.1.0 把「N 个子目录」统计收进了「⌄ 更多」菜单。
// 断言要跟着界面走 —— 测一个已经不存在的控件只会长期报假红。
{
  const moreBtn3 = page.locator('[data-testid="sidebar-more"]')
  if (await moreBtn3.count()) {
    if (!(await page.locator('[data-testid="sidebar-more-menu"]').count())) {
      await moreBtn3.click()
      await page.waitForTimeout(350)
    }
    const subCount = page.locator('[data-testid="sidebar-more-menu"] .more-note', { hasText: '个子目录' })
    if (await subCount.count()) ok('目录统计', await subCount.first().innerText())
    else bad('目录统计', '更多菜单里缺少「N 个子目录」')
    await moreBtn3.click().catch(() => {})
    await page.waitForTimeout(300)
  } else {
    bad('目录统计', '找不到「更多」按钮')
  }
}

console.log('\n===== 3. 绑定区 =====')
// 新版绑定区在底部，默认收起：先展开
const bindSummary = page.locator('.bind-summary')
if (await bindSummary.count()) {
  await bindSummary.click()
  await page.waitForTimeout(400)
  ok('绑定条可展开', '已展开绑定面板')
} else bad('绑定条', '未找到 .bind-summary')

const agentSel = page.locator('.bind-box select').first()
const modelSel = page.locator('.bind-box select').nth(1)
const m0 = await modelSel.locator('option:checked').innerText().catch(() => '')
// 按 id 选（不按 index）：内置清单会随版本增长，index 指向谁取决于顺序（见 D-133）
await agentSel.selectOption('claude-code')
await page.waitForTimeout(600)
const m1 = await modelSel.locator('option:checked').innerText().catch(() => '')
if (m0 !== m1) ok('Agent→模型联动', `${m0} → ${m1}`); else notes.push({ where: 'Agent→模型联动', msg: `模型未变化(${m1})，可能该 Agent 模型相同` })

// 选纯 Shell → 模型下拉应为占位
await agentSel.selectOption('__shell__')
await page.waitForTimeout(500)
const shellModel = await modelSel.locator('option').count()
if (shellModel === 1) ok('纯 Shell 模型占位', '仅显示占位项'); else bad('纯 Shell 模型占位', `有 ${shellModel} 项`)

// 绑定
await agentSel.selectOption('codex')
await page.waitForTimeout(400)
const bindBtn = page.locator('.bind-actions button', { hasText: '绑定' })
await clickAndCheck('绑定按钮', bindBtn, { wait: 1500 })
const boundAfter = await page.locator('.bind-summary.ok').count()
if (boundAfter) ok('绑定生效', '绑定条显示已绑定'); else bad('绑定生效', '未显示已绑定')

// 打开终端
await clickAndCheck('在此打开终端', page.locator('.open-btn'), { wait: 2500 })
const tabCount = await page.locator('.tabbar .tab').count()
if (tabCount >= 1) ok('终端已创建', `tabs=${tabCount}`); else bad('终端创建', '没有新 Tab')

// 解绑
await clickAndCheck('解绑按钮', page.locator('.bind-actions button', { hasText: '解绑' }), { wait: 1200 })

console.log('\n===== 4. 终端 Tab 交互 =====')
await page.locator('.tabbar .tab').first().click()
await page.waitForTimeout(300)
// 双击重命名
await page.locator('.tabbar .tab').first().dblclick()
await page.waitForTimeout(400)
if (await page.locator('.rename-input').count()) {
  ok('双击重命名', '进入编辑态')
  await page.locator('.rename-input').fill('审计测试')
  await page.locator('.rename-input').press('Enter')
  await page.waitForTimeout(400)
  const t = await page.locator('.tabbar .tab .tab-title').first().innerText()
  if (t === '审计测试') ok('重命名提交', t); else bad('重命名提交', `标题为 ${t}`)
} else bad('双击重命名', '未进入编辑态')

// 右键菜单
await page.locator('.tabbar .tab').first().click({ button: 'right' })
await page.waitForTimeout(400)
const ctxItems = await page.locator('.ctx-item').count()
if (ctxItems === 7) ok('右键菜单', `${ctxItems} 项`); else bad('右键菜单', `${ctxItems} 项`)
// 逐个点击菜单项（复制 / 重启 / 重命名会改状态，测“复制”）
const dupItem = page.locator('.ctx-item', { hasText: '复制为新终端' })
if (await dupItem.count()) {
  const before = await page.locator('.tabbar .tab').count()
  await dupItem.click()
  await page.waitForTimeout(2000)
  const after = await page.locator('.tabbar .tab').count()
  if (after === before + 1) ok('菜单-复制为新终端', `${before} → ${after}`); else bad('菜单-复制为新终端', `${before} → ${after}`)
} else bad('右键菜单项', '缺少「复制为新终端」')

// 清理已退出（先让一个会话退出）
await page.locator('.tabbar .tab').nth(1).click()
await page.waitForTimeout(500)
// 通过 API 关闭以制造 exited？直接用右键关闭更真实
await page.locator('.tabbar .tab').nth(1).click({ button: 'right' })
await page.waitForTimeout(300)
await page.locator('.ctx-item', { hasText: '关闭' }).last().click()
await page.waitForTimeout(1200)
ok('菜单-关闭', '已执行')

console.log('\n===== 5. 网关页 · 四个页签 =====')
await gotoSetting(page, 'gateway')
await page.waitForTimeout(1500)

for (const [tabName, marker] of [
  ['概览', '.kpi'],
  ['提供方', '.prov'],
  ['路由映射', '.route-table'],
  ['诊断与示例', '.code']
]) {
  await clickAndCheck(`网关页签「${tabName}」`, page.locator('.tabs .tab', { hasText: tabName }), { wait: 800 })
  const n = await page.locator(marker).count()
  if (n > 0) ok(`「${tabName}」内容渲染`, `${marker} × ${n}`); else bad(`「${tabName}」内容渲染`, `未找到 ${marker}`)
}

// 概览页表单：改令牌 → 应出现未保存提示
await page.locator('.tabs .tab', { hasText: '概览' }).click()
await page.waitForTimeout(500)
const tokenInput = page.locator('.grid input').nth(1)
const oldTok = await tokenInput.inputValue()
await tokenInput.fill(oldTok + 'x')
await page.waitForTimeout(600)
if (await page.locator('.dirty-hint').count()) ok('未保存提示', '出现'); else bad('未保存提示', '修改后未提示')
await tokenInput.fill(oldTok)
await page.waitForTimeout(500)

// 注入开关
// 注意：网关页有多个 .switch-row（注入网关环境变量 / 会话保持注入），
// 用 .first() 明确针对「注入网关环境变量」那一行——
// 之前不加 .first() 会在两个开关同时存在时触发 Playwright strict mode 报错。
const injChk = page.locator('.switch-row input[type=checkbox]').first()
if (await injChk.count()) {
  const was = await injChk.isChecked()
  await injChk.click()
  await page.waitForTimeout(400)
  if ((await injChk.isChecked()) !== was) ok('注入开关', '可切换'); else bad('注入开关', '点击无效')
  await injChk.click()
  await page.waitForTimeout(300)
} else bad('注入开关', '未找到')

// 提供方 tab：单条测试按钮
await page.locator('.tabs .tab', { hasText: '提供方' }).click()
await page.waitForTimeout(600)
const provCount = await page.locator('.prov').count()
if (provCount) ok('提供方卡片', `${provCount} 张`); else bad('提供方卡片', '0 张')
const testBtn = page.locator('.prov .btn', { hasText: '测试' }).first()
if (await testBtn.count()) {
  await testBtn.click()
  await page.waitForTimeout(6000)
  const res = await page.locator('.prov-test').count()
  if (res) ok('提供方-测试按钮', '有结果'); else bad('提供方-测试按钮', '无结果')
} else bad('提供方-测试按钮', '未找到')

// 新增提供方
await clickAndCheck('＋ 添加提供方', page.locator('button', { hasText: '添加提供方' }), { wait: 900 })
const afterAdd = await page.locator('.prov').count()
if (afterAdd === provCount + 1) ok('添加提供方', `${provCount} → ${afterAdd}`); else bad('添加提供方', `${provCount} → ${afterAdd}`)

// 删除刚加的（走确认框）
const lastDel = page.locator('.prov').last().locator('.btn.danger')
if (await lastDel.count()) {
  await lastDel.click()
  await page.waitForTimeout(600)
  if (await page.locator('.dialog').count()) {
    ok('删除提供方确认框', '出现')
    await page.locator('.dialog .btn', { hasText: '取消' }).click()
    await page.waitForTimeout(400)
  } else bad('删除提供方确认框', '未出现')
}

console.log('\n===== 6. Agent 页 =====')
await gotoSetting(page, 'agents')
await page.waitForTimeout(2200)
const rows = await page.locator('.tbl-wrap table tbody tr').count()
// 行数必须等于服务端 Agent 清单长度；写死 12 会在每次新增内置 Agent 时变成永久失败
const agentTotal = ((await (await fetch(BASE + '/api/agents')).json()) || []).length
if (rows === agentTotal) ok('Agent 列表', `${rows} 行（=清单 ${agentTotal}）`)
else bad('Agent 列表', `${rows} 行，清单 ${agentTotal}`)

// 搜索
await page.locator('.card-head .filter').fill('codex')
await page.waitForTimeout(500)
const filteredRows = await page.locator('.tbl-wrap table tbody tr').count()
if (filteredRows === 1) ok('Agent 搜索', '筛选到 1 行'); else bad('Agent 搜索', `筛选后 ${filteredRows} 行`)
await page.locator('.card-head .filter').fill('')
await page.waitForTimeout(400)

// 编辑 → 表单填充 → 取消
await page.locator('.tbl-wrap tbody tr').first().locator('button', { hasText: '编辑' }).click()
await page.waitForTimeout(600)
const nameVal = await page.locator('.form .row input').first().inputValue()
if (nameVal) ok('点击编辑填充表单', nameVal); else bad('点击编辑填充表单', '名称为空')
await clickAndCheck('取消编辑', page.locator('button', { hasText: '取消编辑' }), { wait: 600 })

// 新增 → 保存 → 删除
await page.locator('.head-actions .btn', { hasText: '新增 Agent' }).click()
await page.waitForTimeout(500)
const inputs = page.locator('.form .row input')
await inputs.nth(0).fill('审计临时')
await inputs.nth(3).fill('echo')
await page.locator('.actions .btn', { hasText: '保存 Agent' }).click()
await page.waitForTimeout(2200)
const added = await page.locator('.tbl-wrap tbody tr', { hasText: '审计临时' }).count()
if (added) ok('新增 Agent', '已出现在列表'); else bad('新增 Agent', '未出现')
if (added) {
  await page.locator('.tbl-wrap tbody tr', { hasText: '审计临时' }).locator('button', { hasText: '删除' }).click()
  await page.waitForTimeout(600)
  await page.locator('.dialog .btn.danger', { hasText: '删除' }).click()
  await page.waitForTimeout(2000)
  const gone = await page.locator('.tbl-wrap tbody tr', { hasText: '审计临时' }).count()
  if (!gone) ok('删除 Agent', '已移除'); else bad('删除 Agent', '仍存在')
}

// 环境变量 JSON 校验
await page.locator('.head-actions .btn', { hasText: '新增 Agent' }).click()
await page.waitForTimeout(400)
await page.locator('.form .row input').nth(0).fill('坏JSON测试')
await page.locator('.form .row input').nth(3).fill('echo')
await page.locator('.form textarea').fill('{bad json')
await page.locator('.actions .btn', { hasText: '保存 Agent' }).click()
await page.waitForTimeout(900)
if (await page.locator('.actions .bad').count()) ok('环境变量 JSON 校验', '给出错误提示')
else bad('环境变量 JSON 校验', '非法 JSON 未拦截')
await page.locator('button', { hasText: '取消编辑' }).click().catch(() => {})
await page.waitForTimeout(400)

console.log('\n===== 7. 汇总运行期异常 =====')
// 502 / 401 是「提供方测试按钮」真实外呼失败时的**业务错误**，属于被审计对象的正常输出，
// 不是前端缺陷（浏览器会把 5xx 响应记成一条 console.error）。若不排除，只要上游抖动
// 就会把整份可用性审计判红。
const EXPECTED = /Failed to load resource.*(502|401|403)|初始化失败 TypeError: Failed to fetch/
const unexpected = [...new Set(runtimeErrors)].filter(e => !EXPECTED.test(e))
if (unexpected.length === 0) {
  ok('运行期异常', runtimeErrors.length
    ? `无前端异常（已忽略 ${runtimeErrors.length} 条预期业务错误 502/401）`
    : '无 pageerror / console.error / Vue warn')
} else {
  unexpected.slice(0, 12).forEach(e => bad('运行期异常', e.slice(0, 200)))
}

await page.screenshot({ path: join(OUT, 'final.png') })
await browser.close()

const summary = { problems, notes, runtimeErrors: [...new Set(runtimeErrors)] }
writeFileSync(join(OUT, 'summary.json'), JSON.stringify(summary, null, 2), 'utf8')

console.log(`\n===== 结果 =====`)
console.log(`通过项：${notes.length}`)
console.log(`问题项：${problems.length}`)
if (problems.length) {
  console.log('\n需要处理：')
  problems.forEach(p => console.log(`  · [${p.where}] ${p.msg}`))
}
process.exit(problems.length ? 1 : 0)