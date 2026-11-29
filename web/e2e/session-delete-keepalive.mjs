// 会话删除 + 会话保持注入的端到端验证（Playwright + REST）。
//
// 覆盖：
//   1. 侧栏单条删除（✕ 按钮 → 确认框 → 条目消失 + 详情 404）
//   2. 批量多选删除（全选 → 删除 → 剩余数量正确）
//   3. 删除当前会话后自动切到其它会话，不残留失效 sessionId
//   4. 会话保持：默认开启、开终端即注入、关闭后清理、可立即注入
//
// 全程只用本地桩上游，不需要真实模型额度。
import { chromium } from 'playwright'
import { gotoSetting } from './_nav.mjs'
import http from 'node:http'
import { existsSync, readFileSync, rmSync } from 'node:fs'
import { join } from 'node:path'
import { installAuthFetch, applyAuthToContext } from './_auth.mjs'

const BASE = process.env.BASE || 'http://127.0.0.1:8890'
await installAuthFetch()

let pass = 0, fail = 0
const ok = (c, n, d = '') => { if (c) { pass++; console.log(`  ✓ ${n}`) } else { fail++; console.log(`  ✗ ${n} ${d}`) } }

const MODEL = 'del-ka-model'
const STUB_ID = 'del-ka-stub'
const upstream = http.createServer((req, res) => {
  let body = ''
  req.on('data', (c) => { body += c })
  req.on('end', () => {
    res.writeHead(200, { 'Content-Type': 'text/event-stream' })
    res.write('data: ' + JSON.stringify({ choices: [{ delta: { content: '好的。' } }] }) + '\n\n')
    res.write('data: ' + JSON.stringify({ choices: [{ delta: {}, finish_reason: 'stop' }], usage: { prompt_tokens: 3, completion_tokens: 2 } }) + '\n\n')
    res.write('data: [DONE]\n\n')
    res.end()
  })
})
await new Promise((r) => upstream.listen(0, '127.0.0.1', r))
const stubURL = `http://127.0.0.1:${upstream.address().port}`

const cfgBefore = await (await fetch(BASE + '/api/config')).json()
// 幂等：剔除本套件残留的桩（上一次异常退出时 restore 会把桩写回快照，再注入同名即「提供方 ID 重复」400）
cfgBefore.gateway.providers = (cfgBefore.gateway.providers || []).filter((p) => p.id !== STUB_ID)
// 剔除后若 default 指向桩，改指首个启用的提供方（否则写回的是悬空默认项）
if (cfgBefore.gateway.default === STUB_ID) cfgBefore.gateway.default = (( cfgBefore.gateway.providers.find((p) => p.enabled) || cfgBefore.gateway.providers[0] ) || {}).id || ''
const kaBefore = cfgBefore.keepAlive || { enabled: true }
async function restore() {
  await fetch(BASE + '/api/config/full', {
    method: 'POST', headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ gateway: cfgBefore.gateway, keepAlive: kaBefore })
  })
}

// 建一个不使用宿主机真实项目的临时目录：避免污染用户仓库
const workDir = join(process.env.TEMP || '/tmp', 'fa-del-ka-' + Date.now())
async function ensureDir() {
  const { mkdirSync } = await import('node:fs')
  mkdirSync(workDir, { recursive: true })
}

let browser
try {
  await ensureDir()
  // 让网关指向桩上游，保证对话能跑通（删除/注入本身不需要模型，但 UI 会先要一个会话）
  const providers = cfgBefore.gateway.providers || []
  await fetch(BASE + '/api/config/full', {
    method: 'POST', headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({
      gateway: {
        ...cfgBefore.gateway,
        providers: [{
          id: STUB_ID, name: '删除桩', baseUrl: stubURL + '/v1', apiKey: 'sk', models: [MODEL],
          enabled: true, priority: -1, custom: true, protocol: 'openai', authStyle: 'bearer', headers: {}
        }, ...providers],
        default: STUB_ID
      },
      keepAlive: { enabled: true }
    })
  })

  // ---------- 准备 4 个会话（走 API，快且稳定） ----------
  // 标题带时间戳：避免与上一次运行留下的同名会话混在一起，
  // 否则「删了一个，列表里还剩同名的另一个」会让断言假失败。
  const tag = '删除测试-' + Date.now().toString(36) + '-'
  const ids = []
  for (let i = 0; i < 4; i++) {
    const r = await (await fetch(BASE + '/api/agent/sessions', {
      method: 'POST', headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ dir: workDir, title: `${tag}${i + 1}` })
    })).json()
    ids.push(r.sessionId)
  }
  ok(ids.length === 4 && ids.every(Boolean), '已准备 4 个会话', ids.join(','))

  // ---------- 批量删除 API ----------
  const delRes = await (await fetch(BASE + '/api/agent/sessions', {
    method: 'DELETE', headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ ids: [ids[0], ids[1]] })
  })).json()
  ok(delRes.count === 2, `批量删除返回 count=2（实际 ${delRes.count}）`)
  ok(Array.isArray(delRes.deleted) && delRes.deleted.length === 2, 'deleted 为数组且含 2 项')
  ok(Array.isArray(delRes.missing), 'missing 为空时也是数组（不是 null）')

  const gone = await fetch(BASE + '/api/agent/sessions/' + ids[0])
  ok(gone.status === 404, `已删除会话详情 404（实际 ${gone.status}）`)
  const alive = await fetch(BASE + '/api/agent/sessions/' + ids[2])
  ok(alive.status === 200, '未选中的会话仍存在')

  // 幂等：再删一次应报 missing 而不是 500
  const again = await (await fetch(BASE + '/api/agent/sessions', {
    method: 'DELETE', headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ ids: [ids[0]] })
  })).json()
  ok(Array.isArray(again.missing) && again.missing.length === 1, '重复删除计入 missing（幂等）')

  // ---------- UI：单条删除 ----------
  browser = await chromium.launch()
  const ctx = await browser.newContext({ viewport: { width: 1440, height: 900 } })
  await applyAuthToContext(ctx)
  // 关掉「首次使用引导」遮罩：它是全屏 mask，会挡住顶栏按钮（其它 UI 套件也这么做）
  await ctx.addInitScript(() => {
    try { localStorage.setItem('fusionagent.onboard.v1', 'done') } catch (e) { /* ignore */ }
  })
  const page = await ctx.newPage()
  const consoleErrs = []
  page.on('console', (m) => { if (m.type() === 'error') consoleErrs.push(m.text()) })
  page.on('pageerror', (e) => consoleErrs.push('pageerror: ' + e.message))

  await page.goto(BASE, { waitUntil: 'networkidle' })
  await page.locator('[data-view="chat"]').click()
  await page.waitForTimeout(1400)
  ok(await page.locator('.agentchat').isVisible(), '对话页渲染')

  const before = await page.locator('.side-item').count()
  ok(before >= 2, `侧栏有会话条目（${before}）`)

  // hover 出删除按钮 → 点 → 确认框 → 取消（先验证「可取消」不误删）
  // 注意：侧栏是按更新时间倒序的，刚建的「删除测试-N」排在最前面。
  // 这里只动这些测试会话，绝不碰用户已有的真实会话。
  const firstItem = page.locator('.side-item', { hasText: tag }).first()
  ok(await firstItem.count() === 1, '侧栏里能找到本次测试创建的会话')
  await firstItem.hover()
  await page.waitForTimeout(200)
  const delBtn = firstItem.locator('.si-del')
  ok(await delBtn.count() === 1, '悬停后出现单条删除按钮')
  await delBtn.click()
  await page.waitForTimeout(400)
  ok(await page.locator('.dialog').count() === 1, '删除弹出确认框')
  const dlgText = await page.locator('.dialog').innerText()
  ok(/无法恢复|不可恢复|导出/.test(dlgText), '确认框说明了不可恢复风险', dlgText.slice(0, 60))
  await page.locator('.dialog .btn.ghost').click() // 取消
  await page.waitForTimeout(400)
  ok(await page.locator('.side-item', { hasText: tag }).count() === 2, '取消后测试会话数量不变')

  // 真正删除一条（仍是测试会话）
  const beforeOne = await page.locator('.side-item', { hasText: tag }).count()
  const targetTitle = await page.locator('.side-item', { hasText: tag }).first().locator('.si-title').innerText()
  await page.locator('.side-item', { hasText: tag }).first().hover()
  await page.locator('.side-item', { hasText: tag }).first().locator('.si-del').click()
  await page.waitForTimeout(350)
  await page.locator('.dialog .btn.danger').click()
  await page.waitForTimeout(900)
  const afterOne = await page.locator('.side-item', { hasText: tag }).count()
  ok(afterOne === beforeOne - 1, `单条删除后测试会话减少（${beforeOne} → ${afterOne}）`)
  const titlesNow = await page.locator('.side-item .si-title').allInnerTexts()
  ok(!titlesNow.includes(targetTitle), `被删条目已消失（${targetTitle}）`)
  ok(await page.locator('.side-item').count() >= 1, '用户其它会话未受影响')

  // ---------- UI：批量删除（只选测试会话） ----------
  await page.locator('.side-head .icon-btn[title*="批量"]').click()
  await page.waitForTimeout(350)
  ok(await page.locator('.side-bulk').count() === 1, '批量操作条出现')
  ok(await page.locator('.si-check').count() >= 1, '出现多选框')

  // 逐条勾选测试会话（不用「全选」：那会连带用户真实会话）
  const testItems = page.locator('.side-item', { hasText: tag })
  const remainingTest = await testItems.count()
  for (let i = 0; i < remainingTest; i++) {
    await testItems.nth(i).locator('.si-check').click()
    await page.waitForTimeout(120)
  }
  await page.waitForTimeout(250)
  const picked = await page.locator('.side-item.picked').count()
  ok(picked === remainingTest, `只勾选了测试会话（${picked}/${remainingTest}）`)

  const bulkDel = page.locator('.side-bulk .btn.danger')
  ok(/删除/.test(await bulkDel.innerText()), '批量删除按钮文案含「删除」')
  await bulkDel.click()
  await page.waitForTimeout(400)
  const bulkDlg = await page.locator('.dialog').innerText()
  ok(/\d+ 个会话/.test(bulkDlg), '批量确认框标明数量', bulkDlg.slice(0, 60))
  await page.locator('.dialog .btn.danger').click()
  await page.waitForTimeout(1400)
  const afterBulk = await page.locator('.side-item', { hasText: tag }).count()
  ok(afterBulk === 0, `勾选的测试会话已全部删除（剩 ${afterBulk}）`)
  ok(await page.locator('.side-bulk').count() === 0, '删除后自动退出批量模式')
  ok(await page.locator('.side-item').count() >= 1 || await page.locator('.side-empty').count() === 1,
    '列表状态自洽（要么还有会话，要么显示空态文案）')

  // ---------- 会话保持：API 层 ----------
  console.log('\n== 会话保持注入 ==')
  const ka = await (await fetch(BASE + '/api/keepalive?dir=' + encodeURIComponent(workDir) + '&agentId=fusion')).json()
  ok(ka.enabled === true, '默认开启')
  ok(typeof ka.prompt === 'string' && ka.prompt.includes('STATE.md'), '协议含 STATE.md 规则')
  ok(Array.isArray(ka.targets) && ka.targets.length >= 1, `目标文件已给出（${(ka.targets || []).join(',')}）`)
  ok(ka.hasState === false, '注入前状态文件不存在')

  const inj = await (await fetch(BASE + '/api/keepalive', {
    method: 'POST', headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ dir: workDir, agentId: 'fusion' })
  })).json()
  ok(inj.ok === true && inj.enabled === true, '立即注入成功')
  ok((inj.files || []).length >= 1, `写入指令文件（${(inj.files || []).join(',')}）`)
  ok(/会话保持/.test(inj.header || ''), '返回可读横幅摘要', inj.header)

  const statePath = join(workDir, '.fusion', 'keepalive', 'STATE.md')
  const promptPath = join(workDir, '.fusion', 'keepalive', 'PROMPT.md')
  ok(existsSync(statePath), '状态文件已落盘')
  ok(existsSync(promptPath), '协议文件已落盘')
  ok(readFileSync(promptPath, 'utf8').includes('STATE.md'), '协议内容正确')

  const agentsFile = join(workDir, 'AGENTS.md')
  ok(existsSync(agentsFile), 'AGENTS.md 已生成')
  const agentsText = readFileSync(agentsFile, 'utf8')
  ok(agentsText.includes('FUSION-KEEPALIVE:START'), '写入托管区块（可清理）')
  ok(/不要重头开始/.test(agentsText), '区块含「不要重头开始」纪律')

  // 模拟 Agent 写了进度 → 再次注入应识别为「可续接」且不覆盖进度
  const { writeFileSync } = await import('node:fs')
  writeFileSync(statePath, '# 状态\n\n## 下一步\n\n- 继续做会话保持的 UI 收尾\n', 'utf8')
  const inj2 = await (await fetch(BASE + '/api/keepalive', {
    method: 'POST', headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ dir: workDir, agentId: 'fusion' })
  })).json()
  ok(inj2.resumed === true, '已有进度时判定为可续接')
  ok(readFileSync(statePath, 'utf8').includes('继续做会话保持的 UI 收尾'), '已有进度未被覆盖')
  ok((readFileSync(agentsFile, 'utf8').match(/FUSION-KEEPALIVE:START/g) || []).length === 1, '重复注入不产生重复区块')

  // 关闭开关 → 注入应清理区块
  await fetch(BASE + '/api/config/full', {
    method: 'POST', headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ keepAlive: { enabled: false } })
  })
  const off = await (await fetch(BASE + '/api/keepalive', {
    method: 'POST', headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ dir: workDir, agentId: 'fusion' })
  })).json()
  ok(off.enabled === false, '关闭后 enabled=false')
  // 只由托管区块构成的文件，关闭后会被整个删除（不留空文件）——
  // 所以这里断言「要么没了，要么只剩用户正文」，而不是直接读内容。
  ok(!existsSync(agentsFile) || !readFileSync(agentsFile, 'utf8').includes('FUSION-KEEPALIVE:START'),
    '关闭后托管区块被清理（纯托管文件被删除，否则只移除区块）')
  ok(readFileSync(statePath, 'utf8').includes('继续做会话保持的 UI 收尾'), '关闭不影响已有进度文件')

  // ---------- 会话保持：UI ----------
  console.log('\n== 会话保持 UI ==')
  // 重新打开开关
  await fetch(BASE + '/api/config/full', {
    method: 'POST', headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ keepAlive: { enabled: true } })
  })
  await gotoSetting(page, 'gateway')
  await page.waitForTimeout(900)
  const kaBox = page.locator('.ka-row input[type="checkbox"]')
  ok(await kaBox.count() === 1, '网关页有会话保持开关')
  ok(await kaBox.isChecked(), '开关默认勾选')
  const kaHint = await page.locator('.ka-row').innerText()
  ok(/会话保持/.test(kaHint) && /\.fusion\/keepalive/.test(kaHint), '开关有说明与路径提示', kaHint.slice(0, 80))

  await page.locator('.ka-actions .btn', { hasText: '查看协议' }).click()
  await page.waitForTimeout(900)
  ok(await page.locator('.ka-info').count() === 1, '点「查看协议」展示注入状态')
  const kaInfo = await page.locator('.ka-info').innerText()
  ok(/协议/.test(kaInfo) && /状态文件/.test(kaInfo), '状态区含协议与状态文件', kaInfo.slice(0, 100))

  // ---------- 运行期异常 ----------
  const real = [...new Set(consoleErrs)].filter(e => !/Failed to load resource.*(401|403|502)/.test(e))
  ok(real.length === 0, '无前端异常', real.slice(0, 2).join(' | '))
} finally {
  await restore()
  try { await browser?.close() } catch (e) { /* ignore */ }
  upstream.close()
  try { rmSync(workDir, { recursive: true, force: true }) } catch (e) { /* ignore */ }
}

console.log(`\n合计：PASS ${pass} / FAIL ${fail}`)
process.exit(fail ? 1 : 0)