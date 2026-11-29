// 「Agent 生成的文件」端到端验证（v3.2.0）：
//
// 用户那句话是「左侧生成的文件；右侧可以选择左侧文件支持预览」。
// 这一套盯的就是这条链路的三个环节：
//   1. 内置 Agent 真的写了文件 → 后端台账自动记一条（不需要用户去「扫描」）；
//   2. 左侧「Agent 生成」分组出现这个文件（含来源标签）；
//   3. 点它 → 右侧预览显示**这个文件的内容**（渲染正确，不是别的文件）。
// 另加两条护栏：
//   4. 外部 CLI 在终端里写的文件（面板看不到工具调用）能用「扫描」发现；
//   5. 预览关掉后再点文件，面板会自动回来（否则用户以为点坏了）。
//
// 为什么必须用桩上游：真实模型不保证调用工具，而且会消耗额度。
import http from 'node:http'
import { mkdtempSync, writeFileSync, readFileSync, existsSync } from 'node:fs'
import { join } from 'node:path'
import { tmpdir } from 'node:os'
import { chromium } from 'playwright'
import { installAuthFetch, applyAuthToContext, loginHeaders } from './_auth.mjs'

const BASE = process.env.BASE || 'http://127.0.0.1:8890'
const SHOT = join(process.cwd(), 'e2e', 'shots')
let pass = 0, fail = 0
const ok = (c, n, d = '') => { if (c) { pass++; console.log(`  ✓ ${n}${d ? ' — ' + d : ''}`) } else { fail++; console.log(`  ✗ ${n}${d ? ' — ' + d : ''}`) } }

await installAuthFetch()
const authHeaders = await loginHeaders()

// ---------- 桩上游：第一轮要求 write_file，随后收尾 ----------
const STUB_ID = 'artifacts-stub'
const MODEL = 'artifacts-model'
const FILE = 'agent-report.md'
const MARK = 'ARTIFACT-' + Date.now()
let turn = 0
const upstream = http.createServer((req, res) => {
  let body = ''
  req.on('data', (c) => { body += c })
  req.on('end', () => {
    if (!req.url.includes('/chat/completions')) { res.writeHead(404).end('{}'); return }
    turn++
    res.writeHead(200, { 'Content-Type': 'text/event-stream', 'Cache-Control': 'no-cache' })
    const send = (o) => res.write('data: ' + JSON.stringify(o) + '\n\n')
    if (turn === 1) {
      send({ choices: [{ delta: { tool_calls: [{
        index: 0, id: 'call_a1', type: 'function',
        function: {
          name: 'write_file',
          arguments: JSON.stringify({ path: FILE, content: `# 报告\n\n标记 ${MARK}\n` })
        }
      }] } }] })
    } else {
      send({ choices: [{ delta: { content: '已生成报告。' } }] })
      send({ choices: [{ delta: {}, finish_reason: 'stop' }], usage: { prompt_tokens: 5, completion_tokens: 3 } })
    }
    res.write('data: [DONE]\n\n')
    res.end()
  })
})
await new Promise((r) => upstream.listen(0, '127.0.0.1', r))
const stubURL = `http://127.0.0.1:${upstream.address().port}`

// ---------- 备份 / 还原网关配置 ----------
const cfgBefore = await (await fetch(BASE + '/api/config', { headers: authHeaders })).json()
// 幂等：剔除本套件残留的桩（上一次异常退出时 restore 会把桩写回快照，再注入同名即「提供方 ID 重复」400）
cfgBefore.gateway.providers = (cfgBefore.gateway.providers || []).filter((p) => p.id !== STUB_ID)
// 剔除后若 default 指向桩，改指首个启用的提供方（否则写回的是悬空默认项）
if (cfgBefore.gateway.default === STUB_ID) cfgBefore.gateway.default = (( cfgBefore.gateway.providers.find((p) => p.enabled) || cfgBefore.gateway.providers[0] ) || {}).id || ''
const providersBefore = cfgBefore.gateway.providers || []
const restore = async () => {
  await fetch(BASE + '/api/config/full', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json', ...authHeaders },
    body: JSON.stringify({ gateway: cfgBefore.gateway })
  })
}

const workDir = mkdtempSync(join(tmpdir(), 'fa-artifacts-'))
let sid = ''
const browser = await chromium.launch()
try {
  // 1) 注册桩提供方并设为默认
  const stubProvider = {
    id: STUB_ID, name: '生成物桩', baseUrl: stubURL + '/v1', apiKey: 'stub',
    models: [MODEL], enabled: true, priority: -1,
    custom: true, protocol: 'openai', authStyle: 'bearer', headers: {}
  }
  const put = await fetch(BASE + '/api/config/full', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json', ...authHeaders },
    body: JSON.stringify({
      gateway: { ...cfgBefore.gateway, providers: [stubProvider, ...providersBefore], default: STUB_ID }
    })
  })
  ok(put.status === 200, '桩提供方注册成功', `status=${put.status}`)

  // 2) 清空台账（隔离上一轮的残留）
  await fetch(BASE + '/api/artifacts/clear', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json', ...authHeaders },
    body: JSON.stringify({ dir: workDir })
  })

  console.log('\n== 内置 Agent 写文件 → 自动入账 ==')
  const created = await (await fetch(BASE + '/api/agent/sessions', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json', ...authHeaders },
    body: JSON.stringify({ dir: workDir, model: STUB_ID + '/' + MODEL })
  })).json()
  sid = created.sessionId
  ok(!!sid, '会话已创建', sid)

  // 用 auto 模式：写文件不弹确认（本用例要验证的是「记账」，不是权限）
  const chat = await fetch(BASE + '/api/agent/chat', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json', ...authHeaders },
    body: JSON.stringify({ sessionId: sid, prompt: '写一份报告', mode: 'auto' })
  })
  ok(chat.ok, '对话请求已受理', `status=${chat.status}`)
  await chat.text() // 读完流，确保工具执行完

  const target = join(workDir, FILE)
  ok(existsSync(target), '文件真的写到了磁盘', target)
  ok(readFileSync(target, 'utf8').includes(MARK), '文件内容是本轮生成的')

  const listed = await (await fetch(BASE + '/api/artifacts?dir=' + encodeURIComponent(workDir), { headers: authHeaders })).json()
  const hit = (listed.items || []).find((i) => i.name === FILE)
  ok(!!hit, '台账自动记录了这次写入（无需手动扫描）', `${(listed.items || []).length} 条`)
  if (hit) {
    ok(hit.source === 'builtin', '来源标为内置 Agent 工具调用', hit.source)
    ok(hit.tool === 'write_file', '记录了具体工具名', hit.tool)
    ok(hit.sessionId === sid, '可追溯到会话', hit.sessionId)
    ok(hit.kind === 'markdown', '类型由扩展名推导', hit.kind)
  }

  // 3) 外部 CLI 场景：文件是终端里写的，面板收不到工具调用 → 扫描发现
  console.log('\n== 扫描：外部 CLI 写的文件也能发现 ==')
  const external = join(workDir, 'from-terminal.txt')
  writeFileSync(external, 'written by an external CLI\n', 'utf8')
  const scanned = await (await fetch(BASE + '/api/artifacts/scan?dir=' + encodeURIComponent(workDir) + '&minutes=10', {
    headers: authHeaders
  })).json()
  const extHit = (scanned.items || []).find((i) => i.name === 'from-terminal.txt')
  ok(!!extHit, '扫描发现终端里写的文件', `found=${scanned.found}`)
  if (extHit) ok(extHit.source === 'scan', '来源标为扫描', extHit.source)

  // ---------- UI ----------
  console.log('\n== 左侧分组 + 右侧预览 ==')
  const ctx = await browser.newContext({ viewport: { width: 1500, height: 940 } })
  await applyAuthToContext(ctx)
  await ctx.addInitScript(() => {
    try {
      localStorage.setItem('fusionagent.onboard.v1', 'done')
      localStorage.removeItem('fusionagent.file.selected')
    } catch (e) { /* ignore */ }
  })
  const page = await ctx.newPage()
  page.setDefaultTimeout(10000)
  const errs = []
  page.on('pageerror', (e) => errs.push('pageerror: ' + e.message))
  page.on('console', (m) => { if (m.type() === 'error') errs.push('console: ' + m.text()) })

  await page.goto(BASE, { waitUntil: 'networkidle' })
  await page.locator('[data-view="workbench"]').click()
  await page.waitForTimeout(500)

  // 切到测试目录（路径框最稳）
  await page.locator('.path-input').fill(workDir)
  await page.locator('.path-input').press('Enter')
  await page.waitForTimeout(1200)

  // v4.1.0：「Agent 生成」从树内分组改为**底部抽屉**（与文件树是两套语义，混排会互相干扰）。
  // 断言随之改为「抽屉存在且能展开」—— 仍是"左侧能看到生成的文件"这个用户诉求。
  const drawerHead = page.locator('[data-testid="art-drawer"] .art-head')
  ok(await drawerHead.count() === 1, '左侧有「生成的文件」抽屉')
  // 抽屉默认收起：先展开，否则条目不可见
  const drawer = page.locator('[data-testid="art-drawer"]')
  if (!(await drawer.evaluate((el) => el.classList.contains('open')).catch(() => false))) {
    await drawerHead.click()
    await page.waitForTimeout(500)
  }

  const artItem = page.locator('[data-testid="tree-artifact"]', { hasText: FILE })
  ok(await artItem.count() === 1, '分组里出现 Agent 生成的文件')
  const toolLabel = await artItem.locator('.art-tool').innerText().catch(() => '')
  ok(/write_file|编辑|扫描/.test(toolLabel), '条目标出了来源/工具', toolLabel)

  // 先关掉预览：验证「点左侧文件会自动把预览叫回来」
  await page.locator('.preview-toggle').click()
  await page.waitForTimeout(300)
  ok(await page.locator('.preview').count() === 0, '预览已关闭')

  await artItem.click()
  await page.waitForTimeout(900)
  ok(await page.locator('.preview').count() === 1, '点文件后预览自动出现')
  ok(await page.locator('.preview .pv-sub').innerText() === FILE, '标题是点中的那个文件')
  const body = await page.locator('.preview .pv-md').innerHTML().catch(() => '')
  ok(body.includes(MARK), '右侧渲染的是该文件内容（唯一标记命中）')

  // 扫描出来的那条也能点开预览（两条来源行为一致）
  const extItem = page.locator('[data-testid="tree-artifact"]', { hasText: 'from-terminal.txt' })
  ok(await extItem.count() === 1, '扫描结果也在列表里')
  if (await extItem.count()) {
    await extItem.click()
    await page.waitForTimeout(800)
    ok(await page.locator('.preview .pv-sub').innerText() === 'from-terminal.txt', '点扫描项也切换了预览')
    const txt = await page.locator('.preview .pv-txt').innerText().catch(() => '')
    ok(txt.includes('external CLI'), '内容来自该文件')
  }

  // 「清空」只清列表，不删磁盘文件——这是用户对「清空列表」的预期
  console.log('\n== 清空列表不删文件 ==')
  const before = await page.locator('[data-testid="tree-artifact"]').count()
  await drawerHead.locator('.mini-btn', { hasText: '清空' }).click()
  await page.locator('.dialog .actions .btn', { hasText: '清空列表' }).first().click()
  await page.waitForTimeout(800)
  const after = await page.locator('[data-testid="tree-artifact"]').count()
  ok(after === 0, `列表已清空（${before} → ${after}）`)
  ok(existsSync(target), '磁盘上的文件仍在（清空的是索引）')

  ok(errs.length === 0, '控制台无错误', errs.slice(0, 2).join(' | '))

  await page.screenshot({ path: join(SHOT, 'artifacts-sidebar.png') }).catch(() => {})
  await ctx.close()
} finally {
  try { await restore() } catch (e) { /* ignore */ }
  if (sid) {
    try {
      await fetch(BASE + '/api/agent/sessions/' + sid, { method: 'DELETE', headers: authHeaders })
    } catch (e) { /* ignore */ }
  }
  await browser.close()
  upstream.close()
}

console.log(`\n合计：PASS ${pass} / FAIL ${fail}`)
// 刻意不写 e2e/last-run.json：那是 goal-audit 的实测摘要，
// 被别的套件覆盖后 doc-numbers 会把「goal-audit 断言数」判成漂移（真实踩到过）。
process.exit(fail ? 1 : 0)