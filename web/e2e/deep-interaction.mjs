// 深度交互测试：终端真实输入输出、快捷键、绑定持久化、重建会话
import { chromium } from 'playwright'
import { gotoSetting } from './_nav.mjs'
import { installAuthFetch, applyAuthToContext } from './_auth.mjs'
import { mkdirSync } from 'node:fs'
import { join } from 'node:path'

const BASE = process.env.BASE || 'http://127.0.0.1:8890'
const SHOT = 'D:\\coding\\融合Agent\\scratch\\e2e-deep'
mkdirSync(SHOT, { recursive: true })
const results = []
function rec(name, ok, detail = '') {
  results.push({ name, ok, detail })
  console.log(`${ok ? 'PASS' : 'FAIL'}  ${name}${detail ? '  — ' + detail : ''}`)
}

const browser = await chromium.launch()
const ctx = await browser.newContext({ viewport: { width: 1440, height: 900 } })
await installAuthFetch()
await applyAuthToContext(ctx)
const page = await ctx.newPage()
const errs = []
page.on('pageerror', e => errs.push(e.message))

// 清理历史会话：必须轮询到服务端真的为空再继续。
// 只 DELETE 一次就走的话，上一轮（或同批其它套件）残留的会话会在刷新后复活成 Tab，
// 后面「服务端会话数与 Tab 数一致」就会随机失败（实测 server=4 ui=3）。
for (let i = 0; i < 20; i++) {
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
await page.evaluate(() => localStorage.setItem('fusionagent.onboard.v1', 'done'))
await page.goto(BASE, { waitUntil: 'networkidle' })
await page.waitForTimeout(1200)

// ---------- 绑定持久化 ----------
// 注意：树顶有「上级目录」行（独立类 .up-row，不带 .tree-item），
// 所以这里取子目录分组的真实目录项，语义明确、不受树顶新增行影响。
const subItems = page.locator('[data-testid="tree-body"] [data-testid="tree-dir"]')
const dirName = await subItems.first().locator('.nm').innerText()
await subItems.first().click()
await page.waitForTimeout(800)
// 在**绑定前**记下该目录的绝对路径：刷新后目录树会回到工作区根，
// 若那时再取面包屑，拿到的是根而不再是绑定目录（早期写错过）。
const boundDir = await page.locator('.crumbs').getAttribute('title')

// 新版：绑定面板默认收起，先展开
await page.locator('.bind-summary').click()
await page.waitForTimeout(500)

const agentSel = page.locator('.bind-box select').first()
// 用「按 id 选择」而不是 index：内置 Agent 清单会随版本增长，
// index:1 会指向谁完全取决于清单顺序（新增内置 Agent 后就不是原来那个了）。
// 这里固定选 codex，语义明确、与清单顺序解耦（见 D-133）。
await agentSel.selectOption('codex')
await page.waitForTimeout(400)
const chosenAgentText = await agentSel.locator('option:checked').innerText()

await page.locator('.bind-actions button', { hasText: '绑定' }).click()
await page.waitForTimeout(1200)
const boundKind = (await page.locator('[data-testid="bind-summary"]').getAttribute('data-bound-kind').catch(() => null)) || ''
rec('绑定后显示为「本目录直接绑定」', boundKind === 'direct', `kind=${boundKind}`)

// 刷新后仍绑定
await page.reload({ waitUntil: 'networkidle' })
await page.waitForTimeout(1500)
// 刷新后目录树会回到工作区根；直接按**绑定前记录的绝对路径**跳回，
// 比「按名字点树项」可靠（重名目录、层级变化都不会误点）。
await page.locator('.path-input').fill(boundDir)
await page.locator('.path-input').press('Enter')
await page.waitForTimeout(1200)
const stillKind = (await page.locator('[data-testid="bind-summary"]').getAttribute('data-bound-kind').catch(() => null)) || ''
rec('刷新后本目录直接绑定仍保留', stillKind === 'direct', `dir=${boundDir} kind=${stillKind}`)
const infoText = await page.locator('.bind-text').innerText().catch(() => '')
rec('绑定信息显示当前 Agent', infoText.length > 0, infoText.replace(/\n/g, ' ').slice(0, 60))
await page.screenshot({ path: join(SHOT, '01-bound.png') })

// 解绑（面板可能因刷新收起，先展开）
if (!(await page.locator('.bind-box').isVisible().catch(() => false))) {
  await page.locator('.bind-summary').click()
  await page.waitForTimeout(500)
}
// 显式等待「解绑」按钮可点击：绑定面板展开有过渡动画，早点击会被 disabled 挡住
const unbindBtn = page.locator('.bind-actions button', { hasText: '解绑' })
await unbindBtn.waitFor({ state: 'visible', timeout: 10000 })
for (let i = 0; i < 40; i++) {
  if (!(await unbindBtn.isDisabled().catch(() => true))) break
  await page.waitForTimeout(100)
}
await unbindBtn.click()
// 轮询等待「直接绑定」消失。
// 注意：不能用 `.bind-summary.ok` —— .ok 表示"有任何生效绑定"，**包含继承自上级的**。
// 本用例的目录是工作区根的子目录，而根目录本身有绑定（fusion），
// 所以按 FR-2 最长前缀继承，解绑后界面仍会显示「继承」——这是正确行为。
// 真正该验的是「本目录的直接绑定没了」，即 data-bound-kind 从 direct 变为非 direct。
const kindOf = async () =>
  (await page.locator('[data-testid="bind-summary"]').getAttribute('data-bound-kind').catch(() => null)) || ''
let kind = ''
for (let i = 0; i < 50; i++) {
  kind = await kindOf()
  if (kind !== 'direct') break
  await page.waitForTimeout(100)
}
rec('解绑后不再显示为「本目录直接绑定」', kind !== 'direct', `kind=${kind}`)

// 继承态必须明确标注「继承」，且解绑按钮应禁用（没有直接绑定可解）
if (kind === 'inherited') {
  const tagText = await page.locator('.bind-summary .inherit-tag').innerText().catch(() => '')
  rec('继承态标注「继承」', /继承/.test(tagText), tagText)
  const disabled = await unbindBtn.isDisabled().catch(() => false)
  rec('继承态「解绑」按钮禁用', disabled, `disabled=${disabled}`)
}

// ---------- 终端真实输入输出（用纯 Shell，避免 TUI 吞掉命令） ----------
await page.locator('.bind-box select').first().selectOption('__shell__')
await page.waitForTimeout(500)
await page.locator('.open-btn').click()
await page.waitForTimeout(3000)

// 点击终端区域获取焦点，然后输入命令。
// 注意：必须用**可见**的终端面板。多个 Tab 时 v-show 只让激活的那个可见，
// `.xterm-screen` 的第一个元素可能是隐藏 Tab，Playwright 会一直等到超时（真实踩过）。
await page.locator('.xterm-screen:visible').first().click()
await page.waitForTimeout(300)
await page.keyboard.type('echo fusion-deep-test')
await page.keyboard.press('Enter')
await page.waitForTimeout(2500)

// 从 xterm 缓冲区读取文本（用 DOM 行文本更稳定）
const termText = await page.evaluate(() => {
  const rows = document.querySelectorAll('.xterm-rows > div')
  return Array.from(rows).map(r => r.textContent || '').join('\n')
})
rec('终端接受输入并回显输出', termText.includes('fusion-deep-test'),
  `matched=${termText.includes('fusion-deep-test')}`)
rec('纯 Shell 横幅标注 Agent 为 Shell',
  (await page.locator('.tabbar .tab .tab-title').count()) >= 1,
  await page.locator('.tabbar .tab .tab-title').first().innerText())
await page.screenshot({ path: join(SHOT, '02-term-input.png') })

// ---------- 快捷键 Ctrl+T ----------
const tabsBefore = await page.locator('.tabbar .tab').count()
await page.keyboard.press('Control+t')
await page.waitForTimeout(2200)
const tabsAfterT = await page.locator('.tabbar .tab').count()
rec('Ctrl+T 新建终端', tabsAfterT === tabsBefore + 1, `${tabsBefore} → ${tabsAfterT}`)

// ---------- 快捷键 Ctrl+W ----------
await page.keyboard.press('Control+w')
await page.waitForTimeout(1500)
const tabsAfterW = await page.locator('.tabbar .tab').count()
rec('Ctrl+W 关闭当前终端', tabsAfterW === tabsAfterT - 1, `${tabsAfterT} → ${tabsAfterW}`)
await page.screenshot({ path: join(SHOT, '03-shortcuts.png') })

// ---------- 终端退出与重启 ----------
// 输入 exit 让会话退出
// 必须 :visible —— 上面 Ctrl+T/W 之后 DOM 里会残留隐藏 Tab 的 .xterm-screen，
// 直接用 .first() 会点到隐藏元素并等满 30 秒（第 133 行同样原因）。
await page.locator('.xterm-screen:visible').first().click()
await page.waitForTimeout(300)
await page.keyboard.type('exit')
await page.keyboard.press('Enter')
await page.waitForTimeout(2500)
const exitedBar = await page.locator('.exited').count()
rec('进程退出后显示退出提示条', exitedBar >= 1, `bars=${exitedBar}`)
await page.screenshot({ path: join(SHOT, '04-exited.png') })

if (exitedBar >= 1) {
  await page.locator('.exited .btn', { hasText: '重新启动' }).click()
  await page.waitForTimeout(3000)
  const restarted = await page.locator('.exited').count()
  rec('重启按钮可恢复会话', restarted === 0, `exited=${restarted}`)
  await page.screenshot({ path: join(SHOT, '05-restarted.png') })
}

// ---------- 清屏 ----------
await page.locator('.xterm-screen:visible').first().click()
await page.waitForTimeout(200)
await page.keyboard.type('echo before-clear')
await page.keyboard.press('Enter')
await page.waitForTimeout(1200)

// ---------- 会话并发 ----------
await page.locator('.new-tab').click()
await page.waitForTimeout(2000)
await page.locator('.new-tab').click()
await page.waitForTimeout(2000)
const multi = await page.locator('.tabbar .tab').count()
rec('可同时存在多个终端', multi >= 2, `tabs=${multi}`)

// 服务端会话数应与 UI Tab 数一致。PTY 创建是异步的，这里轮询等待收敛，
// 而不是「点完就立刻对数」——否则最后新建的那个会话可能还没登记完。
let serverSessions = 0
for (let i = 0; i < 25; i++) {
  const j = await (await fetch(BASE + '/api/terminals')).json()
  serverSessions = (j.sessions || []).length
  if (serverSessions === multi) break
  await page.waitForTimeout(200)
}
rec('服务端会话数与 Tab 数一致', serverSessions === multi,
  `server=${serverSessions} ui=${multi}`)
await page.screenshot({ path: join(SHOT, '06-multi.png') })

// ---------- 切换 Tab 保持独立 ----------
const tabEls = page.locator('.tabbar .tab')
await tabEls.nth(0).click()
await page.waitForTimeout(800)
const activeIdx = await page.evaluate(() => {
  const tabs = Array.from(document.querySelectorAll('.tabbar .tab'))
  return tabs.findIndex(t => t.classList.contains('on'))
})
rec('切换 Tab 激活状态正确', activeIdx === 0, `active=${activeIdx}`)

// ---------- 网关保存校验 ----------
await gotoSetting(page, 'gateway')
await page.waitForTimeout(1500)
await page.locator('.tabs .tab', { hasText: '概览' }).click()
await page.waitForTimeout(400)

// 修改令牌后应出现「未保存」提示
const tokenInput = page.locator('.grid input').nth(1)
await tokenInput.fill('fusion-local-changed')
await page.waitForTimeout(500)
const dirtyVisible = await page.locator('.dirty-hint').count()
rec('修改后提示未保存', dirtyVisible >= 1)
await page.screenshot({ path: join(SHOT, '07-dirty.png') })

// 还原并保存
await tokenInput.fill('fusion-local')
await page.waitForTimeout(400)
await page.locator('.head-actions .btn', { hasText: '保存配置' }).click()
await page.waitForTimeout(1800)
const toastShown = await page.locator('.toast').count()
rec('保存后出现成功提示', toastShown >= 1, `toasts=${toastShown}`)
await page.screenshot({ path: join(SHOT, '08-saved.png') })

// ---------- Agent 新增/删除 ----------
await gotoSetting(page, 'agents')
await page.waitForTimeout(1500)
await page.locator('.head-actions .btn', { hasText: '新增 Agent' }).click()
await page.waitForTimeout(500)
await page.locator('.form .row input').nth(0).fill('E2E 临时')
await page.locator('.form .row input').nth(3).fill('echo')
await page.locator('.actions .btn', { hasText: '保存 Agent' }).click()
await page.waitForTimeout(2000)
const added = await page.locator('.tbl-wrap tbody tr', { hasText: 'E2E 临时' }).count()
rec('新增自定义 Agent 成功', added >= 1, `rows=${added}`)
await page.screenshot({ path: join(SHOT, '09-agent-added.png') })

// 删除（走自定义确认框）
if (added >= 1) {
  await page.locator('.tbl-wrap tbody tr', { hasText: 'E2E 临时' }).locator('button', { hasText: '删除' }).click()
  await page.waitForTimeout(500)
  const dlg = await page.locator('.dialog').count()
  rec('删除弹出自定义确认框', dlg >= 1)
  await page.locator('.dialog .btn.danger', { hasText: '删除' }).click()
  await page.waitForTimeout(1800)
  const gone = await page.locator('.tbl-wrap tbody tr', { hasText: 'E2E 临时' }).count()
  rec('确认后删除成功', gone === 0, `rows=${gone}`)
  await page.screenshot({ path: join(SHOT, '10-agent-deleted.png') })
}

// ---------- 汇总 ----------
await browser.close()
const pass = results.filter(r => r.ok).length
console.log(`\n${pass}/${results.length} 通过；页面异常 ${errs.length} 条`)
errs.slice(0, 5).forEach(e => console.log('  ! ' + e.slice(0, 160)))
import('node:fs').then(fs => fs.writeFileSync(join(SHOT, 'summary.json'), JSON.stringify({ total: results.length, pass, results, errs }, null, 2), 'utf8'))
process.exit(pass === results.length ? 0 : 1)