// 内置 Agent「对话页」的 UI 端到端测试（Playwright）。
//
// 覆盖：入口可见、欢迎页、会话侧栏、模式/模型选择、斜杠命令弹层、
// 流式对话渲染（Markdown）、权限确认卡片、清单/后台/技能/MCP/检查点折叠条、导出。
//
// 用本地桩上游驱动，不需要真实模型额度，也不依赖任何外部服务。
import { chromium } from 'playwright'
import http from 'node:http'
import { existsSync, readFileSync } from 'node:fs'
import { join } from 'node:path'
import { installAuthFetch, applyAuthToContext, loginHeaders } from './_auth.mjs'

const BASE = process.env.BASE || 'http://127.0.0.1:8890'
await installAuthFetch()

let pass = 0, fail = 0
const ok = (c, n, d = '') => { if (c) { pass++; console.log(`  ✓ ${n}`) } else { fail++; console.log(`  ✗ ${n} ${d}`) } }

// ---------- 桩上游：第一轮写文件，第二轮写清单，第三轮给结论 ----------
const STUB_ID = 'chatai-stub'
const MODEL = 'chatai-model'
let turn = 0
const upstream = http.createServer((req, res) => {
  let body = ''
  req.on('data', (c) => { body += c })
  req.on('end', () => {
    turn++
    res.writeHead(200, { 'Content-Type': 'text/event-stream' })
    const send = (o) => res.write('data: ' + JSON.stringify(o) + '\n\n')
    if (turn === 1) {
      send({ choices: [{ delta: { content: '先写一个文件。' } }] })
      send({ choices: [{ delta: { tool_calls: [{ index: 0, id: 'c1', type: 'function',
        function: { name: 'write_file', arguments: JSON.stringify({ path: 'ui-out.txt', content: 'ui' }) } }] } }] })
    } else if (turn === 2) {
      send({ choices: [{ delta: { tool_calls: [{ index: 0, id: 'c2', type: 'function',
        function: { name: 'todo_write', arguments: JSON.stringify({ items: [
          { text: '写文件', status: 'done' }, { text: '收尾', status: 'in_progress' }] }) } }] } }] })
    } else {
      send({ choices: [{ delta: { content: '## 完成\n\n- 已写入 `ui-out.txt`\n- 清单已更新' } }] })
      send({ choices: [{ delta: {}, finish_reason: 'stop' }], usage: { prompt_tokens: 13, completion_tokens: 8 } })
    }
    res.write('data: [DONE]\n\n')
    res.end()
  })
})
await new Promise((r) => upstream.listen(0, '127.0.0.1', r))
const stubURL = `http://127.0.0.1:${upstream.address().port}`

const cfgBefore = await (await fetch(BASE + '/api/config', { headers: await loginHeaders() })).json()
// 收尾：把桩提供方**摘掉**再写回。挂着它等于留一个指向已关闭端口的 default 提供方，
// 下一次运行就会撞 400（提供方 ID 重复），并被误读成产品故障。
async function restore() {
  const gw = { ...cfgBefore.gateway, providers: (cfgBefore.gateway.providers || []).filter((p) => p.id !== STUB_ID) }
  if (gw.default === STUB_ID) gw.default = gw.providers.find((p) => p.enabled)?.id || ''
  await fetch(BASE + '/api/config/full', {
    method: 'POST', headers: { 'Content-Type': 'application/json', ...(await loginHeaders()) },
    body: JSON.stringify({ gateway: gw })
  })
}

let browser
try {
  // 必须先剔除上一次运行残留的同名桩：restore() 只恢复 gateway 的「快照」，
  // 若上次在进程被杀/异常退出时没跑到 finally，chatai-stub 会留在真实配置里。
  // 再注入同名就 400「提供方 ID 重复」→ 桩没装上 → 后续 7 项全崩（不是产品缺陷）。
  const providers = (cfgBefore.gateway.providers || []).filter((p) => p.id !== STUB_ID)
  await fetch(BASE + '/api/config/full', {
    method: 'POST', headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({
      gateway: {
        ...cfgBefore.gateway,
        providers: [{
          id: STUB_ID, name: '对话页桩', baseUrl: stubURL + '/v1', apiKey: 'sk', models: [MODEL],
          enabled: true, priority: -1, custom: true, protocol: 'openai', authStyle: 'bearer', headers: {}
        }, ...providers],
        default: STUB_ID
      }
    })
  }).then(async (r) => {
    if (!r.ok) throw new Error(`注入桩上游失败 ${r.status}: ${(await r.text()).slice(0, 200)}`)
  })

  browser = await chromium.launch()
  const ctx = await browser.newContext({ viewport: { width: 1440, height: 900 } })
  await applyAuthToContext(ctx)
  // 关掉「首次使用引导」遮罩：它是全屏 mask，会挡住顶栏按钮。
  // 当前没有终端 tab 时它必然弹出，因此不设标记的套件在干净环境里会卡住（不是产品缺陷）。
  await ctx.addInitScript(() => {
    try { localStorage.setItem('fusionagent.onboard.v1', 'done') } catch (e) { /* ignore */ }
  })
  const page = await ctx.newPage()
  const consoleErrs = []
  page.on('console', (m) => { if (m.type() === 'error') consoleErrs.push(m.text()) })
  page.on('pageerror', (e) => consoleErrs.push('pageerror: ' + e.message))

  await page.goto(BASE, { waitUntil: 'networkidle' })
  await page.waitForTimeout(800)

  console.log('== 入口与欢迎页 ==')
  const chatBtn = page.locator('[data-view="chat"]')
  ok(await chatBtn.isVisible(), '顶栏有「Agent 对话」入口')
  await chatBtn.click()
  await page.waitForTimeout(1400)
  ok(await page.locator('.agentchat').isVisible(), '对话页渲染')
  ok(await page.locator('.side').isVisible(), '会话侧栏可见')
  // 新会话 → 欢迎页（已有历史会话时会自动打开最近一个，因此先点「＋」）
  await page.locator('.side-head .icon-btn').first().click()
  await page.waitForTimeout(700)
  ok(await page.locator('.welcome').isVisible(), '欢迎页可见（新会话）')
  const cards = await page.locator('.w-card').count()
  ok(cards === 4, `4 个快捷开始卡（实际 ${cards}）`)

  console.log('== 控件齐备 ==')
  ok(await page.locator('.mode-sel').isVisible(), '模式选择器可见')
  const modeOpts = await page.locator('.mode-sel option').count()
  ok(modeOpts === 5, `5 种模式（实际 ${modeOpts}）`)
  ok(await page.locator('.model-sel').isVisible(), '模型选择器可见')
  const headBtns = await page.locator('.ch-right .btn').count()
  ok(headBtns >= 3, `头部操作按钮 >= 3（实际 ${headBtns}）`)
  const dockTabs = await page.locator('.dock-tab').count()
  ok(dockTabs >= 5, `底部能力折叠条 >= 5（实际 ${dockTabs}）`)

  console.log('== 斜杠命令弹层 ==')
  await page.locator('.input').fill('/m')
  await page.waitForTimeout(400)
  const popItems = await page.locator('.sp-item').count()
  ok(popItems >= 2, `斜杠命令补全出现（${popItems} 项）`)
  const popText = await page.locator('.slash-pop').innerText()
  ok(/\/model/.test(popText), '补全里有 /model', popText.slice(0, 80))
  ok(/\/mode/.test(popText), '补全里有 /mode')

  console.log('== 执行斜杠命令（/mode） ==')
  await page.locator('.input').fill('/mode accept-edits')
  await page.locator('.input').press('Enter')
  await page.waitForTimeout(900)
  const toolMsgs = await page.locator('.tool-result').count()
  ok(toolMsgs >= 1, '命令结果以工具卡片呈现', `${toolMsgs} 条`)
  const modeVal = await page.locator('.mode-sel').inputValue()
  ok(modeVal === 'accept-edits', `模式已切换（${modeVal}）`)

  console.log('== 流式对话 + 权限确认 + 工具执行 ==')
  // accept-edits 模式下写文件不需要确认 → 先断言「自动放行」路径
  await page.locator('.input').fill('帮我写个文件并记录清单')
  await page.locator('.input').press('Enter')
  await page.waitForTimeout(1200)

  // 若出现确认卡片（模式或规则不同导致），自动点「允许一次」
  for (let i = 0; i < 6; i++) {
    if (await page.locator('.approval').count()) {
      ok(true, `出现权限确认卡片（第 ${i + 1} 次）`)
      const risk = await page.locator('.ap-risk').innerText()
      ok(/风险|确认/.test(risk), `卡片标注风险等级（${risk}）`)
      await page.locator('.ap-actions .btn').first().click()
      await page.waitForTimeout(600)
    } else {
      break
    }
  }

  // 等流式结束（发送按钮恢复可用 & typing 消失）
  for (let i = 0; i < 40; i++) {
    const busy = await page.locator('.typing').count()
    if (!busy) break
    await page.waitForTimeout(300)
  }
  await page.waitForTimeout(1200)

  const mdCount = await page.locator('.md').count()
  ok(mdCount >= 1, '回答以 Markdown 渲染', `${mdCount} 处`)
  const bodyText = await page.locator('.msgs').innerText()
  ok(/完成/.test(bodyText), '最终回答可见', bodyText.slice(-120))
  ok(/已写入/.test(bodyText) || /ui-out\.txt/.test(bodyText), '回答里含工具结果事实')
  const toolCards = await page.locator('.toolcall').count()
  ok(toolCards >= 1, '工具调用卡片可见', `${toolCards} 个`)

  console.log('== 文件真的写入工作目录 ==')
  // 会话目录取自左侧当前目录（state.currentDir）
  const stateResp = await (await fetch(BASE + '/api/agent/state')).json()
  ok(!!stateResp.sessionId, '会话存在', stateResp.sessionId)
  const detail = await (await fetch(BASE + '/api/agent/sessions/' + stateResp.sessionId)).json()
  const workDir = detail.workDir || ''
  ok(!!workDir, '会话有工作目录', workDir)
  if (workDir) {
    const target = join(workDir, 'ui-out.txt')
    ok(existsSync(target), '工作目录里出现 ui-out.txt')
    if (existsSync(target)) ok(readFileSync(target, 'utf8') === 'ui', '文件内容正确')
  }

  console.log('== 清单折叠条 ==')
  await page.locator('.dock-tab', { hasText: '清单' }).click()
  await page.waitForTimeout(500)
  const todoRows = await page.locator('.todo-row').count()
  ok(todoRows === 2, `清单显示 2 条（实际 ${todoRows}）`)
  ok((await page.locator('.todo-row.done').count()) === 1, '有 1 条已完成')
  const dockBadge = await page.locator('.dock-tab', { hasText: '清单' }).innerText()
  ok(/1\/2/.test(dockBadge), `折叠条显示进度（${dockBadge.trim()}）`)

  console.log('== 检查点折叠条 ==')
  await page.locator('.ch-right .btn', { hasText: '检查点' }).click()
  await page.waitForTimeout(800)
  await page.locator('.dock-tab', { hasText: '检查点' }).click()
  await page.waitForTimeout(400)
  const cpRows = await page.locator('.cp-row').count()
  ok(cpRows >= 1, `检查点已记录（${cpRows} 条）`)

  console.log('== 会话侧栏与续接 ==')
  const sideItems = await page.locator('.side-item').count()
  ok(sideItems >= 1, `侧栏有会话条目（${sideItems}）`)
  const siTitle = await page.locator('.si-item, .si-title').first().innerText()
  ok(siTitle.length > 0, `条目有标题（${siTitle}）`)

  console.log('== 导出 ==')
  const dl = page.waitForEvent('download', { timeout: 15000 }).catch(() => null)
  await page.locator('.ch-right .btn', { hasText: '导出' }).click()
  const download = await dl
  ok(!!download, '点击导出触发下载', download ? download.suggestedFilename() : 'no download')

  console.log('== 窄屏不溢出 ==')
  for (const w of [1280, 1024, 900]) {
    await page.setViewportSize({ width: w, height: 800 })
    await page.waitForTimeout(350)
    const overflow = await page.evaluate(() => document.documentElement.scrollWidth > document.documentElement.clientWidth + 2)
    ok(!overflow, `${w}px 无横向溢出`)
  }

  console.log('== 运行期异常 ==')
  const real = [...new Set(consoleErrs)].filter(e => !/Failed to load resource.*(401|403|502)/.test(e))
  ok(real.length === 0, '无前端异常', real.slice(0, 2).join(' | '))
} finally {
  await restore()
  try { await browser?.close() } catch (e) { /* ignore */ }
  upstream.close()
}

console.log(`\n合计：PASS ${pass} / FAIL ${fail}`)
process.exit(fail ? 1 : 0)