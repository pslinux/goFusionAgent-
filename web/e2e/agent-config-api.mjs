// Agent 配置接口回归：plan 覆盖、manual 拒绝、合并而非覆盖、备份、404/405
const BASE = process.env.BASE || 'http://127.0.0.1:8890'
// 默认开启登录后，脚本内的请求需要带会话 cookie（见 _auth.mjs）
import { installAuthFetch } from './_auth.mjs'
await installAuthFetch()
let pass = 0
let fail = 0

function ok(cond, name, detail = '') {
  if (cond) { pass++; console.log(`  ✓ ${name}`) } else { fail++; console.log(`  ✗ ${name} ${detail}`) }
}

const j = async (url, init) => {
  const r = await fetch(BASE + url, init)
  let body = null
  try { body = await r.json() } catch { body = null }
  return { status: r.status, body }
}

console.log('== GET /api/agents/:id/config ==')
const agents = (await j('/api/agents')).body || []
ok(agents.length >= 11, `agent 数量 >= 11（实际 ${agents.length}）`)

const expects = {
  'claude-code': { kind: 'json', manual: false, pathPart: '.claude' },
  codex: { kind: 'toml', manual: false, pathPart: '.codex' },
  opencode: { kind: 'json', manual: false, pathPart: 'opencode.json' },
  pi: { kind: 'json', manual: false, pathPart: 'models.json' },
  'kimi-code': { kind: 'toml', manual: false, pathPart: '.kimi-code' },
  'gemini-cli': { kind: 'env', manual: false, pathPart: '.gemini' },
  dsh: { kind: 'env', manual: true },
  // openclaw 的配置文件是标准 JSON，面板具备深合并能力，因此应自动写入。
  // 早期断言要求它保持 manual=true（只给指引），实测导致「点修复显示成功、
  // Agent 仍指向别家网关」，已改为可自动写入（D-087）。
  openclaw: { kind: 'json', manual: false },
}

for (const [id, exp] of Object.entries(expects)) {
  const { status, body } = await j(`/api/agents/${id}/config`)
  ok(status === 200, `${id} 返回 200`, `got ${status}`)
  if (status !== 200) continue
  ok(body.kind === exp.kind, `${id} kind=${exp.kind}`, `got ${body.kind}`)
  ok(!!body.manual === exp.manual, `${id} manual=${exp.manual}`, `got ${body.manual}`)
  if (exp.pathPart) ok(String(body.path || '').includes(exp.pathPart), `${id} path 含 ${exp.pathPart}`, body.path)
  ok(typeof body.snippet === 'string' && body.snippet.length > 10, `${id} 有 snippet`)
  ok(typeof body.notes === 'string' && body.notes.length > 5, `${id} 有 notes`)
}

console.log('== 未知 Agent ==')
ok((await j('/api/agents/nope-not-exist/config')).status === 404, '未知 agent 返回 404')

console.log('== manual 拒绝写入 ==')
for (const id of ['dsh', 'grok', 'minimax-code']) {
  const { status, body } = await j(`/api/agents/${id}/config`, { method: 'POST' })
  ok(status === 400, `${id} POST 返回 400`, `got ${status}`)
  ok(body && body.plan, `${id} 400 时仍返回 plan 供指引`)
}
// openclaw 可自动写入：不应再返回 400（D-087）
{
  const { status } = await j('/api/agents/openclaw/config', { method: 'POST' })
  ok(status !== 400, 'openclaw 可自动写入（不再 manual 拒绝）', `got ${status}`)
}

console.log('== 方法限制 ==')
ok((await j('/api/agents/claude-code/config', { method: 'PUT' })).status === 405, 'PUT 返回 405')

console.log('== 写入不破坏已有配置（claude settings.json）==')
const plan = (await j('/api/agents/claude-code/config')).body
ok(plan && plan.manual === false, 'claude 可自动写入')
const before = await j('/api/agents/claude-code/config')
ok(before.body.exists === true, 'claude settings.json 已存在')

console.log(`\n合计：PASS ${pass} / FAIL ${fail}`)
if (fail > 0) process.exit(1)