// v2.7.1 新增交互的端到端验证：顶部提示词规则 / 终端全屏 / 工具面板 / 技能导入 / 底部折叠。
//
// 全部走本地面板，不依赖外部模型服务。
import { chromium } from 'playwright'
import { existsSync, readFileSync, mkdirSync, writeFileSync, rmSync } from 'node:fs'
import { join } from 'node:path'
import { installAuthFetch, applyAuthToContext } from './_auth.mjs'
import { gotoSetting } from './_nav.mjs'

const BASE = process.env.BASE || 'http://127.0.0.1:8890'
await installAuthFetch()

let pass = 0, fail = 0
const ok = (c, n, d = '') => { if (c) { pass++; console.log(`  ✓ ${n}`) } else { fail++; console.log(`  ✗ ${n} ${d}`) } }

const cfgBefore = await (await fetch(BASE + '/api/config')).json()
async function restore() {
  await fetch(BASE + '/api/config/full', {
    method: 'POST', headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({
      gateway: cfgBefore.gateway,
      promptRules: cfgBefore.promptRules || { enabled: false, text: '', scope: 'all' },
      keepAlive: cfgBefore.keepAlive || { enabled: true }
    })
  })
}

// 临时工作目录：避免污染用户真实项目
const workDir = join(process.env.TEMP || '/tmp', 'fa-v271-' + Date.now())

let browser
try {
  mkdirSync(workDir, { recursive: true })

  console.log('== 提示词规则：API 契约 ==')
  const r0 = await (await fetch(BASE + '/api/prompt-rules?dir=' + encodeURIComponent(workDir))).json()
  ok(typeof r0.text === 'string', 'GET 返回规则正文')
  ok(Array.isArray(r0.targets) && r0.targets.length >= 1, `返回目标文件（${(r0.targets || []).join(',')}）`)
  ok(r0.affectsCli === undefined || typeof r0.affectsCli === 'boolean', '返回 affectsCli 标志')

  // 保存一条规则
  await fetch(BASE + '/api/config/full', {
    method: 'POST', headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ promptRules: { enabled: true, text: '- E2E 规则：先给结论', scope: 'all' } })
  })
  const inj = await (await fetch(BASE + '/api/prompt-rules', {
    method: 'POST', headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ dir: workDir, agentId: 'fusion' })
  })).json()
  ok(inj.ok === true && inj.enabled === true, '立即注入成功')
  ok(inj.chars > 0, `返回字符数（${inj.chars}）`)
  ok(/提示词规则/.test(inj.header || ''), '返回可读横幅', inj.header)

  const rulesFile = join(workDir, '.fusion', 'keepalive', 'RULES.md')
  ok(existsSync(rulesFile), 'RULES.md 已落盘')
  ok(readFileSync(rulesFile, 'utf8').includes('E2E 规则'), '规则正文正确')
  const agentsMd = join(workDir, 'AGENTS.md')
  ok(existsSync(agentsMd) && readFileSync(agentsMd, 'utf8').includes('FUSION-RULES:START'),
    'AGENTS.md 写入规则区块（与 keepalive 区块分开）')

  console.log('\n== 技能导入：两段式 ==')
  const srcs = await (await fetch(BASE + '/api/skills/import-sources')).json()
  ok(Array.isArray(srcs.sources) && srcs.sources.length >= 5, `列出来源（${(srcs.sources || []).length} 个）`)
  const ids = (srcs.sources || []).map(s => s.id)
  for (const want of ['claude', 'gemini', 'codex', 'copilot', 'vscode', 'codebuddy']) {
    ok(ids.includes(want), `来源含 ${want}`)
  }

  // 自建技能库 → 先列后导（防止 600+ 全量导入）
  // 名字带时间戳：插件目录是全局的，上一次运行导入过的同名技能会让本次变成「跳过」——
  // 那是测试不幂等，不是产品缺陷。
  const tag = Date.now().toString(36)
  const A = 'skill-a-' + tag
  const B = 'skill-b-' + tag
  const lib = join(workDir, 'mylib')
  for (const n of [A, B]) {
    const d = join(lib, n)
    mkdirSync(d, { recursive: true })
    writeFileSync(join(d, 'SKILL.md'), `---\nname: ${n}\ndescription: E2E ${n}\n---\n\n# ${n}\n`, 'utf8')
  }
  const listRes = await (await fetch(BASE + '/api/skills/import', {
    method: 'POST', headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ source: 'dir:' + lib, list: true })
  })).json()
  ok(listRes.total === 2, `列出 2 个技能（实际 ${listRes.total}）`)
  ok((listRes.items || []).every(i => typeof i.exists === 'boolean'), '每项标注是否已导入')

  // 只导其中一个
  const imp = await (await fetch(BASE + '/api/skills/import', {
    method: 'POST', headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ source: 'dir:' + lib, names: [A] })
  })).json()
  ok(imp.count === 1 && (imp.imported || []).includes(A), `只导入了选中的 1 个（${imp.imported}）`)
  ok(!(imp.imported || []).includes(B), '未选中的没有被导入')

  // 未知名字要 400
  const bad = await fetch(BASE + '/api/skills/import', {
    method: 'POST', headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ source: 'dir:' + lib, names: ['nope'] })
  })
  ok(bad.status === 400, `未知技能名返回 400（实际 ${bad.status}）`)

  // ---------- UI ----------
  browser = await chromium.launch()
  const ctx = await browser.newContext({ viewport: { width: 1440, height: 900 } })
  await applyAuthToContext(ctx)
  await ctx.addInitScript(() => {
    try { localStorage.setItem('fusionagent.onboard.v1', 'done') } catch (e) { /* ignore */ }
  })
  const page = await ctx.newPage()
  const errs = []
  page.on('console', (m) => { if (m.type() === 'error') errs.push(m.text()) })
  page.on('pageerror', (e) => errs.push('pageerror: ' + e.message))

  await page.goto(BASE, { waitUntil: 'networkidle' })
  await page.waitForTimeout(900)

  console.log('\n== UI：提示词规则（v4.1.0 起入口在设置中心）==')
  // 原来顶栏有常驻的 📋 按钮；v4.1.0 把它收进设置 › 提示词规则，
  // 但**弹窗本身没变**（规则编辑器仍是同一个组件）。
  // 断言路径：设置 › 提示词规则 → 点「打开规则编辑器」→ 弹窗出现。
  await gotoSetting(page, 'rules')
  await page.waitForTimeout(600)
  ok((await page.locator('[data-testid="settings-cat-rules"]').count()) === 1, '设置内有「提示词规则」分类')
  const openRulesBtn = page.locator('.rules-card button, .rules-host button').first()
  ok(await openRulesBtn.isVisible(), '设置内有「打开规则编辑器」按钮')
  await openRulesBtn.click()
  await page.waitForTimeout(900)
  ok(await page.locator('.rules-dlg').isVisible(), '弹窗打开')
  const ta = page.locator('.rd-text')
  ok(await ta.count() === 1, '有规则编辑框')
  ok((await ta.inputValue()).includes('E2E 规则'), '回显已保存的规则')
  ok(await page.locator('.rd-preset').count() >= 3, '提供快速模板')
  // 点模板 → 正文被替换
  await page.locator('.rd-preset').first().click()
  await page.waitForTimeout(300)
  ok((await ta.inputValue()).length > 10, '模板已填入正文')
  // 关闭不保存
  await page.locator('.rd-x').click()
  await page.waitForTimeout(300)
  ok(await page.locator('.rules-dlg').count() === 0, '弹窗可关闭')

  console.log('\n== UI：技能导入（对话页底部折叠条） ==')
  await page.locator('[data-view="chat"]').click()
  await page.waitForTimeout(1400)
  const skillsTab = page.locator('.dock-tab', { hasText: '技能' })
  ok(await skillsTab.count() === 1, '底部有「技能」折叠条')
  await skillsTab.click()
  await page.waitForTimeout(600)
  ok(await page.locator('.dock-head').count() >= 1, '技能面板有标题行')
  const importBtn = page.locator('.dock-head .btn', { hasText: '导入技能' })
  ok(await importBtn.count() === 1, '有「导入技能」按钮')
  await importBtn.click()
  await page.waitForTimeout(1500)
  ok(await page.locator('.sk-dlg').isVisible(), '导入弹窗打开')
  const srcBtns = await page.locator('.sk-src').count()
  ok(srcBtns >= 5, `列出来源按钮（${srcBtns}）`)
  // 有可用来源时点第一个能列出技能
  const usable = page.locator('.sk-src:not(.off)').first()
  if (await usable.count()) {
    await usable.click()
    await page.waitForTimeout(2000)
    const listedCount = await page.locator('.sk-skill').count()
    ok(listedCount >= 1, `列出技能供勾选（${listedCount} 个）`)
    ok(await page.locator('.sk-skill input[type="checkbox"]').count() >= 1, '每个技能有复选框')
  }
  await page.locator('.sk-x').click()
  await page.waitForTimeout(300)

  console.log('\n== UI：工具面板 ==')
  const toolsTab = page.locator('.dock-tab', { hasText: '工具' })
  ok(await toolsTab.count() === 1, '底部有「工具」折叠条')
  await toolsTab.click()
  await page.waitForTimeout(1500)
  const toolRows = await page.locator('.tool-row').count()
  ok(toolRows >= 10, `工具列表已加载（${toolRows} 个）`)
  ok(await page.locator('.tool-filter').count() === 1, '有筛选框')
  // 筛选
  await page.locator('.tool-filter').fill('grep')
  await page.waitForTimeout(400)
  const filtered = await page.locator('.tool-row').count()
  ok(filtered >= 1 && filtered < toolRows, `筛选生效（${toolRows} → ${filtered}）`)
  // 插入模板
  await page.locator('.tool-row .btn', { hasText: '插入' }).first().click()
  await page.waitForTimeout(400)
  const inputVal = await page.locator('.input').inputValue()
  ok(/请调用工具/.test(inputVal), '插入后输入框出现调用模板', inputVal.slice(0, 60))
  await page.locator('.input').fill('')
  await page.locator('.tool-filter').fill('')

  console.log('\n== UI：底部折叠条可折叠 ==')
  ok(await page.locator('.dock-fold').count() === 1, '有折叠开关')
  await page.locator('.dock-fold').click()
  await page.waitForTimeout(400)
  ok(await page.locator('.dock-body').count() === 0, '折叠后底部面板收起')

  console.log('\n== UI：终端全屏 ==')
  await page.locator('[data-view="workbench"]').click()
  await page.waitForTimeout(800)
  const fsBtn = page.locator('.icon-act', { hasText: '全屏' })
  const hasFsBtn = await fsBtn.count() === 1
  ok(hasFsBtn || await page.locator('.term-empty').count() === 1, '工作台可见（无终端时显示空态）')
  if (hasFsBtn) {
    await fsBtn.click()
    await page.waitForTimeout(700)
    ok(await page.locator('.workbench.is-fs').count() === 1, '进入全屏（覆盖整个视口）')
    const box = await page.locator('.workbench.is-fs').boundingBox()
    const vp = page.viewportSize()
    ok(box && Math.abs(box.width - vp.width) < 3 && Math.abs(box.height - vp.height) < 3,
      `全屏尺寸贴合视口（${box?.width}x${box?.height}）`)
    // Esc 退出
    await page.keyboard.press('Escape')
    await page.waitForTimeout(600)
    ok(await page.locator('.workbench.is-fs').count() === 0, 'Esc 退出全屏')
  }

  console.log('\n== 运行期异常 ==')
  const real = [...new Set(errs)].filter(e => !/Failed to load resource.*(401|403|502)/.test(e))
  ok(real.length === 0, '无前端异常', real.slice(0, 2).join(' | '))
} finally {
  await restore()
  try { await browser?.close() } catch (e) { /* ignore */ }
  try { rmSync(workDir, { recursive: true, force: true }) } catch (e) { /* ignore */ }
}

console.log(`\n合计：PASS ${pass} / FAIL ${fail}`)
process.exit(fail ? 1 : 0)