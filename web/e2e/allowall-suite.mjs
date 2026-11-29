// 「全部同意」端到端验证（v3.4.0，用户需求「修改还是需要人工挨个确认，增加全部同意功能」）。
//
// 真实痛点：内置 Agent 一轮里要改 5 个文件，默认模式下会弹 5 次确认。
// 「本次会话都允许」只记住「工具 + 目录/命令首词」，换目录就重新问——所以用户说「还是要挨个确认」。
//
// 这一套用桩上游让 Agent **确实连写多个不同目录的文件**，然后断言：
//   1. 未开「全部同意」时，确认次数 > 1（证明问题真实存在，否则后面的断言没有意义）；
//   2. 打开「全部同意」后，同一轮里确认次数为 0（不再打断）；
//   3. 关闭后恢复逐个确认；
//   4. 高危命令在「全部同意」下**仍然**会问；再开「连高危也放行」才彻底静默。
//
// 为什么必须端到端：Confirm 的判定链路是 前端按钮 → POST /api/agent/permissions →
// runtime.Decide → SSE approval 事件。任何一层断掉，用户看到的都是「还是要确认」。
import http from 'node:http'
import { mkdtempSync, mkdirSync, writeFileSync, existsSync } from 'node:fs'
import { join } from 'node:path'
import { tmpdir } from 'node:os'
import { chromium } from 'playwright'
import { installAuthFetch, applyAuthToContext, loginHeaders } from './_auth.mjs'

const BASE = process.env.BASE || 'http://127.0.0.1:8890'
let pass = 0, fail = 0
const ok = (c, n, d = '') => { if (c) { pass++; console.log(`  ✓ ${n}${d ? ' — ' + d : ''}`) } else { fail++; console.log(`  ✗ ${n}${d ? ' — ' + d : ''}`) } }

await installAuthFetch()
const auth = await loginHeaders()

// ---------- 桩上游：每轮写一个不同目录的文件，最后收尾 ----------
const STUB_ID = 'allowall-stub'
const MODEL = 'allowall-model'
const PATHS = ['a/one.md', 'b/two.md', 'c/three.md']
let turn = 0
const stub = http.createServer((req, res) => {
  let body = ''
  req.on('data', (c) => { body += c })
  req.on('end', () => {
    if (!req.url.includes('/chat/completions')) { res.writeHead(404).end('{}'); return }
    turn++
    res.writeHead(200, { 'Content-Type': 'text/event-stream', 'Cache-Control': 'no-cache' })
    const send = (o) => res.write('data: ' + JSON.stringify(o) + '\n\n')
    if (turn <= PATHS.length) {
      send({ choices: [{ delta: { tool_calls: [{
        index: 0, id: 'call_' + turn, type: 'function',
        function: { name: 'write_file', arguments: JSON.stringify({ path: PATHS[turn - 1], content: 'v' + turn }) }
      }] } }] })
    } else if (turn === PATHS.length + 1) {
      // 一条高危命令：验证「全部同意」不会顺带放行
      send({ choices: [{ delta: { tool_calls: [{
        index: 0, id: 'call_danger', type: 'function',
        function: { name: 'run_command', arguments: JSON.stringify({ command: 'rm -rf /' }) }
      }] } }] })
    } else {
      send({ choices: [{ delta: { content: '完成。' } }] })
      send({ choices: [{ delta: {}, finish_reason: 'stop' }], usage: { prompt_tokens: 3, completion_tokens: 2 } })
    }
    res.write('data: [DONE]\n\n')
    res.end()
  })
})
await new Promise((r) => stub.listen(0, '127.0.0.1', r))
const stubURL = `http://127.0.0.1:${stub.address().port}`

const cfgBefore = await (await fetch(BASE + '/api/config', { headers: auth })).json()
// 幂等：剔除本套件残留的桩（上一次异常退出时 restore 会把桩写回快照，再注入同名即「提供方 ID 重复」400）
cfgBefore.gateway.providers = (cfgBefore.gateway.providers || []).filter((p) => p.id !== STUB_ID)
// 剔除后若 default 指向桩，改指首个启用的提供方（否则写回的是悬空默认项）
if (cfgBefore.gateway.default === STUB_ID) cfgBefore.gateway.default = (( cfgBefore.gateway.providers.find((p) => p.enabled) || cfgBefore.gateway.providers[0] ) || {}).id || ''
const providersBefore = cfgBefore.gateway.providers || []
const restore = () => fetch(BASE + '/api/config/full', {
  method: 'POST',
  headers: { 'Content-Type': 'application/json', ...auth },
  body: JSON.stringify({ gateway: cfgBefore.gateway })
})

const workDir = mkdtempSync(join(tmpdir(), 'fa-allowall-'))
for (const d of ['a', 'b', 'c']) mkdirSync(join(workDir, d), { recursive: true })

let sid = ''
const browser = await chromium.launch()
try {
  await fetch(BASE + '/api/config/full', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json', ...auth },
    body: JSON.stringify({
      gateway: {
        ...cfgBefore.gateway, default: STUB_ID,
        providers: [{ id: STUB_ID, name: '全部同意桩', baseUrl: stubURL + '/v1', apiKey: 'k', models: [MODEL], enabled: true, priority: -1, custom: true, protocol: 'openai', authStyle: 'bearer', headers: {} }, ...providersBefore]
      }
    })
  })

  const created = await (await fetch(BASE + '/api/agent/sessions', {
    method: 'POST', headers: { 'Content-Type': 'application/json', ...auth },
    body: JSON.stringify({ dir: workDir, model: STUB_ID + '/' + MODEL })
  })).json()
  sid = created.sessionId
  ok(!!sid, '会话已创建', sid)

  // ---------- 后端接口 ----------
  console.log('\n== 接口：默认关闭 → 打开 → 关闭 ==')
  {
    const g = await (await fetch(BASE + '/api/agent/permissions?sessionId=' + sid, { headers: auth })).json()
    ok(g.permission?.allowAll === false, '默认关闭（保守默认）')

    const on = await (await fetch(BASE + '/api/agent/permissions', {
      method: 'POST', headers: { 'Content-Type': 'application/json', ...auth },
      body: JSON.stringify({ sessionId: sid, allowAll: true })
    })).json()
    ok(on.permission?.allowAll === true, '打开后返回已开启')
    ok(on.permission?.fullySilent === false, '只开常规放行时不是完全静默')
    ok((on.permission?.warning || '').includes('高危'), '明确解释「高危仍会问」', on.permission?.warning?.slice(0, 40))

    const g2 = await (await fetch(BASE + '/api/agent/permissions?sessionId=' + sid, { headers: auth })).json()
    ok(g2.permission?.allowAll === true, '再读一次仍是开启（状态已落盘到运行时）')

    const off = await (await fetch(BASE + '/api/agent/permissions', {
      method: 'POST', headers: { 'Content-Type': 'application/json', ...auth },
      body: JSON.stringify({ sessionId: sid, allowAll: false })
    })).json()
    ok(off.permission?.allowAll === false && off.permission?.allowAllDanger === false, '关闭后两个开关都归零')
  }

  // ---------- 一次带确认的对话：先证明「默认会挨个问」 ----------
  //
  // 用 SSE 直接消费，统计 approval 事件数。每次确认都点「允许一次」。
  async function runTurn(decide) {
    turn = 0
    let approvals = 0
    const res = await fetch(BASE + '/api/agent/chat', {
      method: 'POST', headers: { 'Content-Type': 'application/json', ...auth },
      body: JSON.stringify({ sessionId: sid, prompt: '写三个文件', mode: 'default' })
    })
    if (!res.ok) throw new Error('chat ' + res.status)
    const reader = res.body.getReader()
    const dec = new TextDecoder()
    let buf = ''
    while (true) {
      const { done, value } = await reader.read()
      if (done) break
      buf += dec.decode(value, { stream: true })
      let i
      while ((i = buf.indexOf('\n\n')) >= 0) {
        const chunk = buf.slice(0, i)
        buf = buf.slice(i + 2)
        for (const line of chunk.split('\n')) {
          const t = line.trim()
          if (!t.startsWith('data:')) continue
          let ev = null
          try { ev = JSON.parse(t.slice(5).trim()) } catch { continue }
          if (ev.type === 'approval') {
            approvals++
            const body = decide(approvals)
            await fetch(BASE + '/api/agent/approve', {
              method: 'POST', headers: { 'Content-Type': 'application/json', ...auth },
              body: JSON.stringify({ sessionId: sid, id: ev.tool?.id, allow: true, remember: false, ...body })
            })
          }
        }
      }
    }
    return approvals
  }

  console.log('\n== 默认：确认次数 > 1（问题真实存在） ==')
  const n1 = await runTurn(() => ({}))
  ok(n1 > 1, `未开「全部同意」时多次确认（${n1} 次）`)
  ok(existsSync(join(workDir, 'a', 'one.md')), '第一个文件已写入')

  // ---------- 打开「全部同意」后：不再逐个问 ----------
  console.log('\n== 全部同意：同一轮里 0 次确认 ==')
  await fetch(BASE + '/api/agent/permissions', {
    method: 'POST', headers: { 'Content-Type': 'application/json', ...auth },
    body: JSON.stringify({ sessionId: sid, allowAll: true })
  })
  const n2 = await runTurn(() => ({}))
  // 最后一个 approval 应是高危那条（rm -rf / 仍会问）
  ok(n2 === 1, `只开常规放行时仅高危那次询问（${n2} 次）`)
  ok(existsSync(join(workDir, 'b', 'two.md')) && existsSync(join(workDir, 'c', 'three.md')),
    '三个文件都写成功（不再被打断）')

  console.log('\n== 连高危也放行：0 次确认 ==')
  await fetch(BASE + '/api/agent/permissions', {
    method: 'POST', headers: { 'Content-Type': 'application/json', ...auth },
    body: JSON.stringify({ sessionId: sid, allowAll: true, allowAllDanger: true })
  })
  const n3 = await runTurn(() => ({}))
  ok(n3 === 0, `完全静默（${n3} 次确认）`)

  // ---------- 关闭后恢复 ----------
  console.log('\n== 关闭后恢复逐个确认 ==')
  await fetch(BASE + '/api/agent/permissions', {
    method: 'POST', headers: { 'Content-Type': 'application/json', ...auth },
    body: JSON.stringify({ sessionId: sid, allowAll: false })
  })
  const n4 = await runTurn(() => ({}))
  ok(n4 > 1, `关闭后又开始询问（${n4} 次）`)

  // ---------- UI ----------
  console.log('\n== UI：顶栏按钮与确认卡片 ==')
  const ctx = await browser.newContext({ viewport: { width: 1500, height: 940 } })
  await applyAuthToContext(ctx)
  await ctx.addInitScript(() => { try { localStorage.setItem('fusionagent.onboard.v1', 'done') } catch (e) {} })
  const page = await ctx.newPage()
  page.setDefaultTimeout(12000)
  const errs = []
  page.on('pageerror', (e) => errs.push('pageerror: ' + e.message))
  page.on('console', (m) => { if (m.type() === 'error') errs.push('console: ' + m.text()) })

  await page.goto(BASE, { waitUntil: 'networkidle' })
  await page.locator('[data-view="chat"]').click()
  await page.waitForTimeout(1200)

  const btn = page.locator('[data-testid="perm-allowall"]')
  ok(await btn.count() === 1, '顶栏有「全部同意」按钮')
  ok(/全部同意/.test(await btn.innerText()), '按钮文案清晰', (await btn.innerText()).trim())

  await btn.click()
  await page.waitForTimeout(900)
  ok(/已全部同意/.test(await btn.innerText()), '点击后按钮状态变为「已全部同意」')
  ok(await page.locator('[data-testid="perm-allowall-danger"]').count() === 1,
    '出现「连高危也放行」第二颗按钮（拆开而不是合并）')

  await page.locator('[data-testid="perm-allowall-danger"]').click()
  await page.waitForTimeout(900)
  ok(await page.locator('[data-testid="perm-allowall-danger"]').count() === 0,
    '完全静默后不再显示「连高危也放行」')

  // 再点一次主按钮 → 关闭
  await btn.click()
  await page.waitForTimeout(800)
  ok(/全部同意/.test(await btn.innerText()) && !/已全部同意/.test(await btn.innerText()),
    '再点一次恢复逐个确认')

  ok(errs.length === 0, '控制台无错误', errs.slice(0, 2).join(' | '))
  await page.screenshot({ path: join(process.cwd(), 'e2e', 'shots', 'allowall.png') }).catch(() => {})
  await ctx.close()
} finally {
  try { await restore() } catch (e) { /* ignore */ }
  if (sid) {
    try { await fetch(BASE + '/api/agent/sessions/' + sid, { method: 'DELETE', headers: auth }) } catch (e) { /* ignore */ }
  }
  await browser.close()
  stub.close()
}

console.log(`\n合计：PASS ${pass} / FAIL ${fail}`)
process.exit(fail ? 1 : 0)