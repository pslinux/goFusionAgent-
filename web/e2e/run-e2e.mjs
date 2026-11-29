// 端到端 UI 测试（v1.4 界面）：覆盖工作台/目录树/终端/网关四标签/Agent 管理
// 运行: node e2e/run-e2e.mjs
import { chromium } from 'playwright'
import { gotoSetting } from './_nav.mjs'
import { installAuthFetch, applyAuthToContext } from './_auth.mjs'
import { mkdirSync, writeFileSync } from 'node:fs'
import { join } from 'node:path'

const BASE = process.env.BASE || 'http://127.0.0.1:8890'
const SHOT = 'D:\\coding\\融合Agent\\scratch\\e2e-shots'
mkdirSync(SHOT, { recursive: true })

const results = []
const consoleErrors = []
let shotSeq = 0

function record(name, ok, detail = '') {
  results.push({ name, ok, detail })
  console.log(`${ok ? 'PASS' : 'FAIL'}  ${name}${detail ? '  — ' + detail : ''}`)
}

async function shot(page, name) {
  await page.screenshot({ path: join(SHOT, `${String(++shotSeq).padStart(2, '0')}-${name}.png`) })
}

// waitFor 轮询等待条件成立，替代固定 sleep。
// 固定 sleep 会让断言随风波动：机器快时等太久，机器慢时条件还没成立就判定失败
// （实测同一份代码 55/56 与 56/56 来回跳）。这里统一按「条件成立即通过 + 上限超时」。
async function waitFor(fn, { timeout = 8000, interval = 200, label = '' } = {}) {
  const t0 = Date.now()
  for (;;) {
    let ok = false
    try { ok = await fn() } catch { ok = false }
    if (ok) return true
    if (Date.now() - t0 > timeout) {
      if (label) console.log(`  · 等待超时：${label}`)
      return false
    }
    await page.waitForTimeout(interval)
  }
}

const browser = await chromium.launch()
const ctx = await browser.newContext({ viewport: { width: 1440, height: 900 } })
await installAuthFetch()
await applyAuthToContext(ctx)
const page = await ctx.newPage()
page.on('console', m => { if (m.type() === 'error') consoleErrors.push(m.text()) })
page.on('pageerror', e => consoleErrors.push('pageerror: ' + e.message))
// 记录 4xx/5xx 的 URL：浏览器的 console 只说「Failed to load resource: 404」，
// 不带路径，事后无法定位到底是哪个请求。把路径记下来才能判断是产品缺陷
// （真缺接口）还是测试自造（临时 Agent 被删后又被检测）。
const httpFailures = []
page.on('response', r => { if (r.status() >= 400) httpFailures.push(`${r.status()} ${r.request().method()} ${r.url().replace(BASE, '')}`) })

// 干净起点：清掉上一轮遗留的终端会话与本地 Tab 缓存，避免相互污染。
//
// 注意：DELETE 之后服务端要回收 PTY，列表不会立刻变空；早先「删一次就走」的做法
// 会让上一轮的 Tab 复活成新的 Tab，导致后续「打开终端新增 Tab」变成 tabs=2。
// 因此这里必须**轮询到列表真的为空**再继续。
async function resetState() {
  for (let attempt = 0; attempt < 20; attempt++) {
    try {
      const r = await fetch(BASE + '/api/terminals')
      const j = await r.json()
      const list = j.sessions || []
      if (list.length === 0) break
      for (const s of list) {
        await fetch(BASE + '/api/terminal/' + encodeURIComponent(s.id), { method: 'DELETE' })
      }
    } catch (e) { break /* 服务未就绪 */ }
    await new Promise(r => setTimeout(r, 250))
  }
  await page.goto(BASE, { waitUntil: 'domcontentloaded' })
  await page.evaluate(() => localStorage.clear())
}
await resetState()

// ---------- 首次引导（先单独验证，再标记已看过以免遮挡后续点击） ----------
await page.goto(BASE, { waitUntil: 'networkidle' })
await page.waitForTimeout(1200)
const onboard = page.locator('.onboard')
const hasOnboard = await onboard.isVisible().catch(() => false)
record('首次引导出现', hasOnboard)
if (hasOnboard) {
  await shot(page, 'onboard')
  await page.locator('.onboard-actions .btn', { hasText: '我知道了' }).click()
  await page.waitForTimeout(500)
  record('引导可关闭', !(await onboard.isVisible().catch(() => false)))
} else {
  // 若之前已标记过，至少断言遮罩没有残留
  record('引导遮罩未残留', (await page.locator('.onboard-mask').count()) === 0)
}

// ---------- 首屏 ----------
await page.goto(BASE, { waitUntil: 'networkidle' })
await page.waitForTimeout(1000)
record('首屏加载', await page.locator('.brand').isVisible())
// 顶栏视图数（v4.1.0 信息架构重构后的口径）：
//   一级导航 = 2（对话 / 终端）+ 1 个设置入口 → 设置内 5 个分类。
// 为什么不再写死 6：上一版注释自己就写过教训「早期写死 4，加了安全设置后成了永久失败」。
// 这次不是加页面，而是把 4 个页面**合并**进设置，所以口径变成「主视图 + 设置分类」。
const viewCount = await page.locator('[data-view]').count()
record('一级导航两个主视图', viewCount === 2, `views=${viewCount}`)
record('有唯一设置入口', (await page.locator('[data-testid="open-settings"]').count()) === 1)
// 设置里的 5 个分类是"原 4 个页面 + 提示词规则"的归宿 —— 功能一个没少
await page.locator('[data-testid="open-settings"]').click()
await page.waitForTimeout(700)
const catCount = await page.locator('[data-cat]').count()
record('设置内含 5 个分类', catCount === 5, `cats=${catCount}`)
await page.locator('[data-view="workbench"]').first().click()
await page.waitForTimeout(900)
record('目录树可见', await page.locator('.sidebar').isVisible())
// 新版侧栏：树根 + 绑定条（绑定面板默认收起）
record('树根显示当前目录', await page.locator('.tree-root').isVisible())
record('绑定条可见', await page.locator('.bind-bar').isVisible())
await page.locator('.bind-summary').click()
await page.waitForTimeout(400)
record('绑定面板可展开', await page.locator('.bind-box').isVisible())
await page.locator('.bind-summary').click()
await page.waitForTimeout(300)
record('空态含快捷入口', (await page.locator('.empty-actions button').count()) === 3,
  `btn=${await page.locator('.empty-actions button').count()}`)
await shot(page, 'workbench-empty')

// ---------- 目录树 ----------
// 注意：.tree-item 现在只在「子目录」分组里出现（当前目录是树根标题，
// 也不再重复出现在「已绑定目录」分组里）。这里明确锚定子目录，
// 避免点到「已绑定目录」里的当前目录 → 面包屑不变 → 误判为「点了没反应」。
const subItems = page.locator('[data-testid="tree-body"] [data-testid="tree-dir"]')
record('目录树有目录', (await subItems.count()) > 0, `subs=${await subItems.count()}`)
const rootName = await page.locator('.tree-root .root-name').innerText().catch(() => '')
const subNames0 = await subItems.locator('.nm').allTextContents()
record('子目录列表不含当前目录自身', !subNames0.includes(rootName), `root=${rootName}`)

const before = await page.locator('.crumbs .crumb').allTextContents()
await subItems.first().click()
await page.waitForTimeout(1200)
const after = await page.locator('.crumbs .crumb').allTextContents()
record('点击子目录更新面包屑', after.length > before.length, `${before.join('/')} → ${after.join('/')}`)
await shot(page, 'tree-nav')

// 回到原目录，保证后续断言在稳定的起点上
await page.locator('.icon-btn[title="上级目录"]').click()
await page.waitForTimeout(900)

// 层级展开（新版能力）
// 注意：点击目录本身也会自动展开该层，所以进入这里时首个箭头可能已处于展开态。
// 因此不能断言「数量必须变多」，而要断言「可切换且可复位」——折叠/展开都是有效响应。
const chev = page.locator('.tree .chev-btn').first()
if (await chev.count()) {
  const n0 = await page.locator('.tree .tree-item').count()
  await chev.click()
  await waitFor(async () => (await page.locator('.tree .tree-item').count()) !== n0,
    { timeout: 8000, label: '展开箭头改变层级' })
  const n1 = await page.locator('.tree .tree-item').count()
  record('展开箭头可切换层级', n1 !== n0, `${n0} → ${n1}`)
  await page.locator('.tree .chev-btn').first().click()
  await waitFor(async () => (await page.locator('.tree .tree-item').count()) === n0,
    { timeout: 8000, label: '再次点击复位' })
  const n2 = await page.locator('.tree .tree-item').count()
  record('再次点击可复位', n2 === n0, `${n1} → ${n2}（期望 ${n0}）`)
}

await page.locator('.icon-btn[title="上级目录"]').click()
await page.waitForTimeout(800)
record('上级可返回', (await page.locator('.crumbs .crumb').allTextContents()).length <= after.length)

// 搜索（新版：跨已加载层级 + 高亮）
// 用**子目录名**做关键词：树根名（当前目录名）不会出现在子目录列表里，
// 早期用 `.tree-item .nm` 取到的可能是树根，导致搜索恒为 0 命中（真实踩过）。
const subNamesNow = await page.locator('[data-testid="tree-body"] [data-testid="tree-dir"] .nm').allTextContents()
const firstName = (subNamesNow[0] || '').trim()
await page.locator('.search-row .filter').fill(firstName)
await waitFor(async () => (await page.locator('.tree .tree-item').count()) >= 1,
  { timeout: 8000, label: '搜索结果出现' })
const hitCount = await page.locator('.tree .tree-item').count()
record('搜索能命中目录', hitCount >= 1, `hits=${hitCount} kw=${firstName}`)
record('搜索命中高亮', (await page.locator('.tree .tree-item mark').count()) >= 1)
record('搜索结果不含树根自身', !(await page.locator('.tree .tree-item .nm').allTextContents()).includes(rootName))
await page.locator('.search-row .filter').fill('')
await page.waitForTimeout(400)
record('清除搜索恢复树', (await page.locator('.tree .tree-item').count()) > 0)

// 收起 / 展开侧栏（新版：收起按钮在工作区栏右侧）
await page.locator('.ws-collapse').click()
await page.waitForTimeout(600)
record('侧栏可收起', (await page.locator('.rail').count()) === 1)
await page.locator('.rail-btn').first().click()
await page.waitForTimeout(600)
record('侧栏可展开', (await page.locator('.sidebar').count()) === 1)

// ---------- 绑定 ----------
await page.locator('.bind-summary').click()
await page.waitForTimeout(400)
// ---------- Agent 下拉（数量以服务端清单为准，避免硬编码随版本失效） ----------
const agentList = await (await fetch(BASE + '/api/agents')).json()
const builtinCount = (agentList || []).filter(a => a.builtin !== false).length
record('Agent 下拉含全部内置 Agent + 纯 Shell',
  (await page.locator('.bind-box select').first().locator('option').count()) === builtinCount + 1,
  `options=${await page.locator('.bind-box select').first().locator('option').count()} expected=${builtinCount + 1}`)
record('下拉包含纯 Shell 选项',
  (await page.locator('.bind-box select').first().locator('option[value="__shell__"]').count()) === 1)
record('绑定操作按钮齐全', (await page.locator('.bind-actions button').count()) === 2,
  `btn=${await page.locator('.bind-actions button').count()}`)
await shot(page, 'bind')

// ---------- 终端 ----------
await page.locator('.open-btn').click()
await waitFor(async () => (await page.locator('.tabbar .tab').count()) >= 1,
  { timeout: 15000, label: '打开终端后出现 Tab' })
await waitFor(async () => (await page.locator('.xterm').count()) >= 1,
  { timeout: 15000, label: 'xterm 渲染' })
await page.waitForTimeout(800)
record('打开终端新增 Tab', (await page.locator('.tabbar .tab').count()) === 1,
  `tabs=${await page.locator('.tabbar .tab').count()}`)
record('xterm 渲染', (await page.locator('.xterm').count()) >= 1)
record('Tab 运行计数显示', /\d+\s*\/\s*\d+/.test((await page.locator('.run-count').innerText()).replace(/\s+/g, '')),
  (await page.locator('.run-count').innerText()).replace(/\s+/g, ''))
await shot(page, 'terminal')

// 内联重命名（替换原生 prompt）
const tab = page.locator('.tabbar .tab').first()
await tab.dblclick()
await page.waitForTimeout(400)
record('双击进入内联重命名', (await page.locator('.rename-input').count()) === 1)
await page.locator('.rename-input').fill('我的项目')
await page.locator('.rename-input').press('Enter')
await page.waitForTimeout(500)
record('重命名生效', (await tab.locator('.tab-title').innerText()) === '我的项目',
  await tab.locator('.tab-title').innerText())
await shot(page, 'renamed')

// 右键菜单
await tab.click({ button: 'right' })
await page.waitForTimeout(400)
record('右键菜单出现', await page.locator('.ctx').isVisible())
record('右键菜单项完整', (await page.locator('.ctx-item').count()) === 7,
  `items=${await page.locator('.ctx-item').count()}`)
await shot(page, 'ctx-menu')
await page.keyboard.press('Escape').catch(() => {})
await page.locator('.ctx-mask').click({ position: { x: 5, y: 5 } }).catch(() => {})
await page.waitForTimeout(300)

// 再开一个 Tab 测试关闭其他
await page.locator('.new-tab').click()
await page.waitForTimeout(1800)
record('新建第二个 Tab', (await page.locator('.tabbar .tab').count()) === 2)

await page.locator('.tabbar .tab').first().click({ button: 'right' })
await page.waitForTimeout(300)
await page.locator('.ctx-item', { hasText: '关闭其他' }).click()
await page.waitForTimeout(600)
record('关闭其他弹确认框', await page.locator('.dialog').isVisible())
await shot(page, 'confirm-dialog')
await page.locator('.dialog .btn', { hasText: '全部关闭' }).click()
await page.waitForTimeout(1200)
record('关闭其他后只剩 1 个', (await page.locator('.tabbar .tab').count()) === 1,
  `tabs=${await page.locator('.tabbar .tab').count()}`)

// ---------- 刷新恢复 ----------
await page.reload({ waitUntil: 'networkidle' })
await page.waitForTimeout(2000)
record('刷新后 Tab 恢复', (await page.locator('.tabbar .tab').count()) >= 1)
await shot(page, 'reload')

// ---------- 网关页：四标签 ----------
await gotoSetting(page, 'gateway')
await page.waitForTimeout(1500)
record('网关页渲染', await page.locator('h2', { hasText: '模型网关' }).isVisible())
record('四个分页签', (await page.locator('.tabs .tab').count()) === 4,
  `tabs=${await page.locator('.tabs .tab').count()}`)
record('KPI 卡显示', (await page.locator('.kpi').count()) === 4)
await shot(page, 'gw-overview')

// 提供方标签
await page.locator('.tabs .tab', { hasText: '提供方' }).click()
await page.waitForTimeout(600)
const provCards = await page.locator('.prov').count()
record('提供方卡片化展示', provCards >= 1, `cards=${provCards}`)
record('启用开关存在', (await page.locator('.prov .switch').count()) >= 1)
await shot(page, 'gw-providers')

// 单提供方测试（真实外呼，可能因上游不可用而失败——只要求「给出结果」）
await page.locator('.prov .btn', { hasText: '测试' }).first().click()
await waitFor(async () => (await page.locator('.prov-test').count()) >= 1,
  { timeout: 20000, interval: 300, label: '单提供方测试结果' })
record('单提供方测试有结果', (await page.locator('.prov-test').count()) >= 1)
await shot(page, 'gw-provider-test')

// 诊断标签
await page.locator('.tabs .tab', { hasText: '诊断' }).click()
await page.waitForTimeout(500)
record('诊断页可见', await page.locator('button', { hasText: '全部连通性自检' }).isVisible())
await page.locator('button', { hasText: '全部连通性自检' }).click()
// 全部自检会逐个外呼，慢机器上可达十几秒——按结果出现轮询，最多 40s
await waitFor(async () => (await page.locator('.test-row').count()) >= 1,
  { timeout: 40000, interval: 500, label: '全部自检结果' })
await page.waitForTimeout(600)
record('自检返回结果', (await page.locator('.test-row').count()) >= 1,
  `rows=${await page.locator('.test-row').count()}`)
// 自检的「成功」取决于上游是否可用（真实外呼）。这里只断言**每条都给出了明确结论**，
// 即 ok/bad 二选一且带可核对信息；否则上游一抖动就把 UI 功能判成坏。
record('每条自检都有明确结论', await page.evaluate(() => {
  const rows = [...document.querySelectorAll('.test-row')]
  return rows.length > 0 && rows.every(r => r.classList.contains('ok') || r.classList.contains('bad'))
}))
record('自检结果带上游状态/原因', await page.evaluate(() => {
  const rows = [...document.querySelectorAll('.test-row')]
  return rows.every(r => /\d{3}|ms|错误|失败|Forbidden|未启用/.test(r.textContent || ''))
}))
record('接入示例可见', (await page.locator('.code').innerText()).includes('OPENAI_BASE_URL'))
await shot(page, 'gw-diag')

// 回概览看统计
await page.locator('.tabs .tab', { hasText: '概览' }).click()
await page.waitForTimeout(700)
record('统计分区展示', (await page.locator('.stats-body, .empty-hint').count()) >= 1)

// ---------- Agent 页 ----------
await gotoSetting(page, 'agents')
await page.waitForTimeout(2000)
record('Agent 页渲染', await page.locator('h2', { hasText: 'Agent' }).isVisible())
// 行数以服务端清单为准（内置 13 个），避免每加一个 Agent 就要改断言
const agentRows = ((await (await fetch(BASE + '/api/agents')).json()) || []).length
record('内置 Agent 全部列出', (await page.locator('.tbl-wrap table tbody tr').count()) === agentRows,
  `rows=${await page.locator('.tbl-wrap table tbody tr').count()} expected=${agentRows}`)
await page.locator('button', { hasText: '全部检测' }).click()
// 逐个检测命令可用性，按结果出现轮询
await waitFor(async () => {
  const n = await page.locator('.tbl-wrap .ok').count() + await page.locator('.tbl-wrap .bad').count()
  return n >= agentRows
}, { timeout: 30000, interval: 500, label: '可用性检测完成' })
const ok = await page.locator('.tbl-wrap .ok').count()
const bad = await page.locator('.tbl-wrap .bad').count()
record('可用性检测有结果', ok + bad >= agentRows, `ok=${ok} bad=${bad} expected>=${agentRows}`)
await shot(page, 'agents')

await page.locator('.tbl-wrap tbody tr').first().locator('button', { hasText: '编辑' }).click()
await page.waitForTimeout(500)
record('编辑填充表单', (await page.locator('.form input').first().inputValue()) !== '')
await page.locator('button', { hasText: '取消编辑' }).click()
await page.waitForTimeout(300)

// ---------- 响应式 ----------
await page.locator('[data-view="workbench"]').click()
await page.waitForTimeout(800)
for (const [w, h] of [[1440, 900], [1280, 800], [1024, 700], [900, 700]]) {
  await page.setViewportSize({ width: w, height: h })
  await page.waitForTimeout(600)
  const noOverflow = await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth + 2)
  record(`${w}px 无横向溢出`, noOverflow)
  await shot(page, `viewport-${w}`)
}

// 极窄屏下侧栏应仍可用（不小于 220px）
await page.setViewportSize({ width: 900, height: 700 })
await page.waitForTimeout(400)
const sideW = await page.evaluate(() => {
  const el = document.querySelector('.sidebar')
  return el ? el.getBoundingClientRect().width : 0
})
record('窄屏侧栏宽度合理', sideW >= 220 && sideW <= 340, `${Math.round(sideW)}px`)
await shot(page, 'narrow-sidebar')

await page.setViewportSize({ width: 1440, height: 900 })
await browser.close()

const pass = results.filter(r => r.ok).length
// 502 来自「测试失败的提供方」，属于预期业务错误，不计为前端缺陷
const realErrors = [...new Set(consoleErrors)].filter(e => !/502|401|Bad Gateway/.test(e))
const summary = { total: results.length, pass, fail: results.length - pass, consoleErrors: realErrors, httpFailures: [...new Set(httpFailures)], results }
writeFileSync(join(SHOT, 'summary.json'), JSON.stringify(summary, null, 2), 'utf8')
console.log(`\n${pass}/${results.length} 通过；非预期控制台报错 ${realErrors.length} 条`)
realErrors.forEach(e => console.log('  ! ' + e.slice(0, 160)))
if (httpFailures.length) {
  console.log('  失败请求明细（用于区分产品缺陷 / 测试自造）：')
  ;[...new Set(httpFailures)].forEach(f => console.log('    · ' + f))
}
process.exit(summary.fail === 0 && realErrors.length === 0 ? 0 : 1)