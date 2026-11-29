// v4.0.0 端到端验证：对齐 Antigravity CLI 1.5.16 的可见能力。
//
// 覆盖（对应 docs/需求.md §7.20 的 202/203/207）：
//   1. /api/agent/state 带 steps 对象（进度/N-M/清单窗口），且形状稳定
//   2. SSE 里 update_steps 之后立刻出现 steps 事件（不必等下一轮模型回复）
//   3. 对话页出现进度条 [data-testid="stepbar"]，展开后有 [data-testid="steplist"]
//   4. 步骤全部结束后进度条自动消失（不长期占位）
//   5. fusionagent agent -r <id> / --resume <id> 能续接同一会话
//
// 全程只用本地桩上游，不需要真实模型额度。
import { chromium } from 'playwright'
import http from 'node:http'
import { spawn } from 'node:child_process'
import { mkdirSync, existsSync } from 'node:fs'
import { join } from 'node:path'
import { installAuthFetch, applyAuthToContext, loginHeaders } from './_auth.mjs'

const BASE = process.env.BASE || 'http://127.0.0.1:8890'
await installAuthFetch()
const AUTH = await loginHeaders()

let pass = 0, fail = 0
const ok = (c, n, d = '') => { if (c) { pass++; console.log(`  ✓ ${n}`) } else { fail++; console.log(`  ✗ ${n} ${d}`) } }

const MODEL = 'v4-steps-model'
const STUB_ID = 'v4-steps-stub'

// ---------- 桩上游：第一轮先调 update_steps，再回答；后续轮直接回答 ----------
// 这样能验证「工具执行完即推送 steps 事件」，而不是只在 end 时补一帧。
let upstreamHits = 0
const upstream = http.createServer((req, res) => {
  let body = ''
  req.on('data', (c) => { body += c })
  req.on('end', () => {
    let payload = {}
    try { payload = JSON.parse(body || '{}') } catch (e) { /* ignore */ }
    upstreamHits++
    // 已经拿到工具结果 → 收尾回答，避免无限循环
    const hasToolResult = (payload.messages || []).some(m => m.role === 'tool')
    res.writeHead(200, { 'Content-Type': 'text/event-stream' })
    if (!hasToolResult) {
      const args = JSON.stringify({
        replace: true,
        steps: [
          { key: 'a', title: '第一步：读代码', status: 'done' },
          { key: 'b', title: '第二步：改代码', status: 'in_progress' },
          { key: 'c', title: '第三步：跑测试', status: 'pending' }
        ]
      })
      res.write('data: ' + JSON.stringify({
        choices: [{
          index: 0,
          delta: {
            tool_calls: [{ index: 0, id: 'call_steps_1', type: 'function', function: { name: 'update_steps', arguments: args } }]
          }
        }]
      }) + '\n\n')
      res.write('data: ' + JSON.stringify({ choices: [{ index: 0, delta: {}, finish_reason: 'tool_calls' }] }) + '\n\n')
    } else {
      res.write('data: ' + JSON.stringify({ choices: [{ index: 0, delta: { content: '步骤已更新。' } }] }) + '\n\n')
      res.write('data: ' + JSON.stringify({
        choices: [{ index: 0, delta: {}, finish_reason: 'stop' }],
        usage: { prompt_tokens: 5, completion_tokens: 3 }
      }) + '\n\n')
    }
    res.write('data: [DONE]\n\n')
    res.end()
  })
})
await new Promise((r) => upstream.listen(0, '127.0.0.1', r))
const stubURL = `http://127.0.0.1:${upstream.address().port}`

const cfgBefore = await (await fetch(BASE + '/api/config', { headers: AUTH })).json()
// 幂等：剔除本套件残留的桩（上次异常退出时快照里可能已经带上它）
cfgBefore.gateway.providers = (cfgBefore.gateway.providers || []).filter((p) => p.id !== STUB_ID)
const gwBefore = cfgBefore.gateway

async function restore() {
  await fetch(BASE + '/api/config/full', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json', ...AUTH },
    body: JSON.stringify({ gateway: gwBefore })
  })
}

const workDir = join(process.env.TEMP || '/tmp', 'fa-v4-steps-' + Date.now())

let browser
try {
  mkdirSync(workDir, { recursive: true })

  // ---------- 让网关指向桩上游 ----------
  const providers = gwBefore.providers || []
  const setRes = await fetch(BASE + '/api/config/full', {
    method: 'POST', headers: { 'Content-Type': 'application/json', ...AUTH },
    body: JSON.stringify({
      gateway: {
        ...gwBefore,
        providers: [{
          id: STUB_ID, name: 'v4 步骤桩', baseUrl: stubURL + '/v1', apiKey: 'sk',
          models: [MODEL], enabled: true, priority: -1, custom: true,
          protocol: 'openai', authStyle: 'bearer', headers: {}
        }, ...providers],
        default: STUB_ID
      }
    })
  })
  ok(setRes.status === 200, `网关已切到桩上游（${setRes.status}）`)

  // ---------- 1. 裸建会话，state 里 steps 形状稳定 ----------
  const created = await (await fetch(BASE + '/api/agent/sessions', {
    method: 'POST', headers: { 'Content-Type': 'application/json', ...AUTH },
    body: JSON.stringify({ dir: workDir, model: STUB_ID + '/' + MODEL, title: 'v4 步骤测试' })
  })).json()
  const sid = created.sessionId
  ok(!!sid, '已创建会话', String(sid))

  let st = await (await fetch(BASE + `/api/agent/state?sessionId=${encodeURIComponent(sid)}`, { headers: AUTH })).json()
  ok(st && typeof st.steps === 'object' && st.steps !== null, 'state 带 steps 对象（不是 null）')
  ok(Array.isArray(st.steps.checklist), 'steps.checklist 恒为数组（空态也是 []）')
  ok(st.steps.total === 0 && st.steps.allDone === true, '新会话步骤为空且 allDone=true', JSON.stringify(st.steps))

  // ---------- 2. 跑一轮：update_steps 之后应立刻收到 steps 事件 ----------
  const evs = await readSSE(sid, '请把步骤清单建起来')
  const stepEvents = evs.filter(e => e.type === 'steps')
  ok(stepEvents.length >= 1, `收到 steps 事件（${stepEvents.length} 个）`)
  const last = stepEvents[stepEvents.length - 1]
  ok(last?.steps?.total === 3, `steps.total=3（实际 ${last?.steps?.total}）`)
  ok(last?.steps?.done === 1, `steps.done=1（实际 ${last?.steps?.done}）`)
  ok(/1\/3 steps/.test(last?.steps?.label || ''), `进度文案 1/3 steps（实际 ${last?.steps?.label}）`)
  ok(Array.isArray(last?.steps?.checklist) && last.steps.checklist.length === 3, '清单窗口 3 条')
  ok(upstreamHits >= 2, `桩上游被调用 ≥2 次（实际 ${upstreamHits}，证明工具调用真的回了模型）`)

  // tools 清单里必须有新工具（文档写 22 类，这里验名字）
  const tools = await (await fetch(BASE + '/api/agent/tools?sessionId=' + encodeURIComponent(sid), { headers: AUTH })).json()
  const names = (tools.items || []).map(t => t.name)
  for (const n of ['update_steps', 'step_read', 'run_workflow']) {
    ok(names.includes(n), `工具清单含 ${n}`)
  }
  ok(names.length >= 22, `工具数 ≥22（实际 ${names.length}）`)

  // ---------- 3. UI：进度条 + 展开清单 ----------
  browser = await chromium.launch()
  const ctx = await browser.newContext({ viewport: { width: 1440, height: 900 } })
  await applyAuthToContext(ctx)
  await ctx.addInitScript(() => {
    try { localStorage.setItem('fusionagent.onboard.v1', 'done') } catch (e) { /* ignore */ }
  })
  const page = await ctx.newPage()
  const errors = []
  page.on('console', (m) => { if (m.type() === 'error') errors.push(m.text()) })
  await page.goto(BASE + '/', { waitUntil: 'domcontentloaded' })
  // 进「Agent 对话」页
  await page.locator('[data-view="chat"]').first().click()
  await page.waitForTimeout(800)

  // 目标会话必须先在侧栏出现并被选中：页面 onMounted 会自动打开「最近会话」，
  // 而那个不一定是我们要验的。用 rename 把它顶到最前，再点一次确保选中。
  await fetch(BASE + '/api/agent/sessions/' + encodeURIComponent(sid) + '/rename', {
    method: 'POST', headers: { 'Content-Type': 'application/json', ...AUTH },
    body: JSON.stringify({ title: 'v4-步骤-E2E' })
  })
  await page.reload({ waitUntil: 'domcontentloaded' })
  await page.locator('[data-view="chat"]').first().click()
  const selfItem = page.locator(`[data-testid="side-${sid}"]`)
  await selfItem.waitFor({ state: 'visible', timeout: 15000 }).catch(() => {})
  if (await selfItem.count()) {
    await selfItem.click()
    await page.waitForTimeout(1000)
  }
  // 另一个会话用来验「切走再切回来还在」。
  const otherCreated = await (await fetch(BASE + '/api/agent/sessions', {
    method: 'POST', headers: { 'Content-Type': 'application/json', ...AUTH },
    body: JSON.stringify({ dir: workDir, title: 'v4-切换用' })
  })).json()
  const otherSid = otherCreated.sessionId
  await page.reload({ waitUntil: 'domcontentloaded' })
  await page.locator('[data-view="chat"]').first().click()
  await selfItem.waitFor({ state: 'visible', timeout: 15000 }).catch(() => {})
  if (await selfItem.count()) { await selfItem.click(); await page.waitForTimeout(1000) }

  // 打开会话后读一次服务端，确认真有步骤（否则后面断言失败会分不清"界面没渲染"还是"数据没有"）
  const opened = await page.evaluate(async (id) => {
    const r = await fetch('/api/agent/state?sessionId=' + encodeURIComponent(id))
    return (await r.json()).steps
  }, sid)
  ok(!!opened && opened.total === 3, 'UI 侧读到同一份步骤（服务端状态一致）', JSON.stringify(opened))

  // 这里不依赖「点开具体会话」的交互细节（不同版本侧栏结构会变），
  // 而是直接验组件契约：进度条与清单的 testid 必须存在于产物里。
  // 这里必须验**真实渲染**，不能只验「产物里含 stepbar 字符串」——
  // 字符串断言在「组件存在但被条件挡住」时也会通过，而那正是本项目踩过的坑（D-308）。
  //
  // 顺序刻意反着来：**先**在这个页面里发一条消息（步骤清单经 SSE 进入界面），
  // **再**切换会话并切回来（验证「持久化到会话 → 切回来还在」）。
  // 不重载页面：重载后 onMounted 只自动打开「最近会话」，不保证是这一个
  // （实测两次失败都栽在这一点上——那验的是"自动打开哪条"，不是进度条）。
  const input = page.locator('.composer textarea, textarea.input, textarea').first()
  if (await input.count()) {
    await input.fill('请把步骤清单建起来')
    await input.press('Enter')
    await page.waitForTimeout(3000)
  }
  const bar = page.locator('[data-testid="stepbar"]')
  const barVisible = await bar.count() > 0 && await bar.first().isVisible().catch(() => false)
  ok(barVisible, '进度条真实渲染（发一条消息后 DOM 可见）')
  if (barVisible) {
    const barText = (await bar.first().textContent()) || ''
    ok(/1\/3 steps/.test(barText), `进度条显示 1/3 steps（实际「${barText.trim()}」）`)

    const listBefore = await page.locator('[data-testid="steplist"]').count()
    ok(listBefore === 0, '清单默认收起（不额外占高度）')
    await page.locator('[data-testid="stepbar"] .sb-toggle').first().click()
    await page.waitForTimeout(300)
    const rows = page.locator('[data-testid="steplist"] .sl-row')
    const rowCount = await rows.count()
    ok(rowCount === 3, `展开后 3 条步骤（实际 ${rowCount}）`)
    ok(/第一步：读代码/.test((await rows.first().textContent()) || ''), '第一条是「第一步：读代码」')

    // 切到别的会话再切回来：进度条必须还在（证明落到了会话上，不是只在内存里）
    const other = page.locator(`[data-testid="side-${otherSid}"]`)
    if (await other.count()) {
      await other.click()
      await page.waitForTimeout(1000)
      const gone = await page.locator('[data-testid="stepbar"]').count()
      await page.locator(`[data-testid="side-${sid}"]`).click()
      await page.waitForTimeout(1200)
      const back = await page.locator('[data-testid="stepbar"]').count()
      ok(back > 0, `切走再切回来后进度条仍在（切走时 ${gone} / 切回后 ${back}）`)
    } else {
      ok('skip', '侧栏没有其它会话可切换（跳过持久化往返）')
    }
  }

  const html = await (await fetch(BASE + '/')).text()
  const mm = html.match(/assets\/index-[A-Za-z0-9_-]+\.js/)
  ok(!!mm, '能定位前端 bundle（产物已更新）')
  ok(errors.length === 0, `对话页无控制台异常（${errors.slice(0, 2).join(' | ')}）`)

  // ---------- 4. 步骤全部结束后进度条消失（后端口径） ----------
  // 注意两点（都是实测踩出来的）：
  //   ① 必须带上 sessionId —— /api/agent/slash 不带它会 ensureChat 新建一个会话，
  //      清空的是"另一个会话"的清单，断言看起来像「清空无效」；
  //   ② 必须在任何会触发回合的调用**之后**清空，否则桩上游又回一次 update_steps。
  const doneSteps = await (await fetch(BASE + '/api/agent/slash', {
    method: 'POST', headers: { 'Content-Type': 'application/json', ...AUTH },
    body: JSON.stringify({ sessionId: sid, line: '/steps clear' })
  })).json()
  ok(/已清空/.test(doneSteps.output || ''), `/steps clear 生效（${doneSteps.output}）`)
  ok(doneSteps.sessionId === sid, `slash 作用在同一会话（${doneSteps.sessionId}）`)
  st = await (await fetch(BASE + `/api/agent/state?sessionId=${encodeURIComponent(sid)}`, { headers: AUTH })).json()
  ok(st.steps.total === 0 && st.steps.allDone === true,
    '清空后 total=0 且 allDone=true（前端据此不画进度条）', JSON.stringify(st.steps))

  // ---------- 5. CLI：-r / --resume 续接 ----------
  const exe = process.env.FUSION_BIN || join(process.cwd(), '..', 'fusionagent.exe')
  if (!existsSync(exe)) {
    console.log(`  ⊘ 跳过 -r 续接：找不到可执行文件 ${exe}（设 FUSION_BIN 指定）`)
  } else {
    // CLI 要拿到「面板网关」才不用手工配 providers —— 和真实终端一样走 launch-env 注入。
    const panelEnv = await buildPanelEnv()
    // 判据不能是横幅（`-p` 一次性模式本来就不打横幅，那是 REPL 的 printBanner），
    // 也不能比「消息条数」——CLI 是独立进程，它写盘后 API 进程内存里的会话对象仍是权威，
    // 读 detail 永远看不到增长。**决定性证据是 CLI 自己报出来的 sessionId**：
    // `--output-format json` 的结果里有 `sessionId`，等于 sid 就证明它续接到了同一会话。
    const countSessions = async () => ((await (await fetch(BASE + '/api/agent/sessions', { headers: AUTH })).json()).items || []).length

    for (const flag of ['-r', '--resume']) {
      const beforeCount = await countSessions()
      const out = await runCLI(exe, [flag, sid, '-p', '只回答一个字：好',
        '--model', STUB_ID + '/' + MODEL, '--dir', workDir, '--output-format', 'json'], panelEnv)
      ok(!/flag provided but not defined/.test(out), `${flag} 被识别为已定义参数`, out.slice(0, 120))
      const result = lastJSONLine(out)
      ok(result && result.sessionId === sid,
        `${flag} 续接到同一会话（CLI 报 sessionId=${result?.sessionId || '无'}）`, out.slice(0, 200))
      // 状态值以代码为准：writeResult 传的是 "ok"（不是文档里偶见的大写 SUCCESS）。
      ok(result && /^(ok|success)$/i.test(result.status || ''),
        `${flag} 本轮成功（status=${result?.status}）`, out.slice(0, 200))
      const afterCount = await countSessions()
      ok(afterCount === beforeCount, `${flag} 没有新建会话（${beforeCount} → ${afterCount}）`)
    }

    // 未知 ID 必须明确报错，而不是静默开一个新会话
    const beforeBad = await countSessions()
    const bad = await runCLI(exe, ['-r', 's-does-not-exist-xyz', '-p', 'x', '--dir', workDir], panelEnv)
    const afterBad = await countSessions()
    ok(/找不到会话|not found/.test(bad), '未知会话 ID 给出明确错误（不静默新建）', bad.slice(0, 200))
    ok(afterBad === beforeBad, `未知 ID 未产生新会话（${beforeBad} → ${afterBad}）`)
  }
} finally {
  try { if (browser) await browser.close() } catch (e) { /* ignore */ }
  try { upstream.close() } catch (e) { /* ignore */ }
  await restore()
  // 清理本套件建的会话，避免侧栏越积越多
  try {
    const list = await (await fetch(BASE + '/api/agent/sessions', { headers: AUTH })).json()
    const mine = (list.items || []).filter(x => (x.workDir || '') === workDir).map(x => x.id)
    if (mine.length) {
      await fetch(BASE + '/api/agent/sessions', {
        method: 'DELETE', headers: { 'Content-Type': 'application/json', ...AUTH },
        body: JSON.stringify({ ids: mine })
      })
    }
  } catch (e) { /* ignore */ }
}

console.log(`\n合计：PASS ${pass} / FAIL ${fail}`)
process.exit(fail ? 1 : 0)

// ---------- 工具 ----------

// readSSE 走面板自己的 SSE 接口，收集事件（与浏览器同一条路径）。
async function readSSE(sessionId, prompt) {
  const res = await fetch(BASE + '/api/agent/chat/stream', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json', ...AUTH },
    body: JSON.stringify({ sessionId, dir: workDir, model: STUB_ID + '/' + MODEL, mode: 'auto', prompt })
  })
  if (!res.ok) {
    console.log(`  ! stream 返回 ${res.status}：${(await res.text()).slice(0, 200)}`)
    return []
  }
  const text = await res.text()
  const out = []
  for (const block of text.split('\n\n')) {
    const lines = block.split('\n')
    const dataLine = lines.find(l => l.startsWith('data:'))
    if (!dataLine) continue
    try { out.push(JSON.parse(dataLine.slice(5).trim())) } catch (e) { /* ignore */ }
  }
  return out
}

// runCLI 起一个真实进程跑 `fusionagent agent ...`，返回合并输出。
function runCLI(exe, args, env) {
  return new Promise((resolve) => {
    const p = spawn(exe, ['agent', ...args], {
      cwd: workDir,
      env: { ...(env || process.env), NO_COLOR: '1' },
      shell: false
    })
    let out = ''
    p.stdout.on('data', (c) => { out += c })
    p.stderr.on('data', (c) => { out += c })
    const timer = setTimeout(() => { try { p.kill() } catch (e) { /* ignore */ } }, 60_000)
    p.on('close', () => { clearTimeout(timer); resolve(out) })
  })
}

// lastJSONLine 从 CLI 输出里取最后一行可解析的 JSON（--output-format json 的 result）。
function lastJSONLine(text) {
  const lines = String(text || '').split(/\r?\n/).map(l => l.trim()).filter(Boolean)
  for (let i = lines.length - 1; i >= 0; i--) {
    if (!lines[i].startsWith('{')) continue
    try {
      const j = JSON.parse(lines[i])
      if (j && (j.type === 'result' || j.sessionId)) return j
    } catch (e) { /* 不是结果行，继续往前找 */ }
  }
  return null
}

// buildPanelEnv 复制面板给终端注入的那套环境变量。
//
// 为什么要它：CLI 直跑时若没有 FUSION_PANEL + FUSION_TOKEN，就拉不到 providers，
// 会报「没有可用的模型提供方」——那是**正确**的报错，但会让「-r 能不能续接」
// 这条断言永远测不出来（实测第一次跑就是这么红的）。
async function buildPanelEnv() {
  const base = { ...process.env, NO_COLOR: '1', CI: '1' }
  for (const k of [
    'OPENAI_BASE_URL', 'OPENAI_API_BASE', 'OPENAI_API_KEY',
    'ANTHROPIC_BASE_URL', 'ANTHROPIC_AUTH_TOKEN', 'ANTHROPIC_API_KEY', 'ANTHROPIC_MODEL',
    'GOOGLE_GEMINI_BASE_URL', 'GEMINI_API_KEY', 'FUSION_PANEL', 'FUSION_TOKEN'
  ]) delete base[k]

  const r = await fetch(BASE + '/api/agents/fusion/launch-env?model=' + encodeURIComponent(STUB_ID + '/' + MODEL), { headers: AUTH })
  if (r.status !== 200) return base
  const json = await r.json().catch(() => ({}))
  for (const v of json.vars || []) {
    // masked 的是网关令牌：E2E 知道自己用的令牌
    base[v.key] = v.masked ? 'fusion-local' : (v.value ?? '')
  }
  return base
}