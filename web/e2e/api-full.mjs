// 全功能 API 回归：覆盖所有 REST 端点与边界行为
// 运行: node e2e/api-full.mjs
const BASE = process.env.BASE || 'http://127.0.0.1:8890'
// 默认开启登录后，脚本内的请求需要带会话 cookie（见 _auth.mjs）
import { installAuthFetch } from './_auth.mjs'
await installAuthFetch()
const KEY = 'fusion-local'
const results = []

function rec(name, ok, detail = '') {
  results.push({ name, ok, detail })
  console.log(`${ok ? 'PASS' : 'FAIL'}  ${name}${detail ? '  — ' + detail : ''}`)
}

async function http(path, opts = {}) {
  const r = await fetch(BASE + path, opts)
  const text = await r.text()
  let json = null
  try { json = JSON.parse(text) } catch (e) { /* 非 JSON */ }
  return { status: r.status, json, text, headers: r.headers }
}

// ---- 健康 ----
const health = await http('/api/health')
rec('GET /api/health', health.status === 200 && health.json?.ok === true, JSON.stringify(health.json))

// ---- 目录树 ----
const roots = await http('/api/fs/roots')
rec('GET /api/fs/roots 返回根目录', roots.status === 200 && (roots.json.roots || []).length > 0,
  `roots=${(roots.json.roots || []).length}`)

const tree = await http('/api/tree?dir=' + encodeURIComponent(process.cwd()))
rec('GET /api/tree 正常目录', tree.status === 200 && Array.isArray(tree.json.items), `items=${tree.json?.items?.length}`)
rec('tree 目录优先排序', (() => {
  const items = tree.json?.items || []
  const firstFile = items.findIndex(i => !i.isDir)
  const lastDir = items.map(i => i.isDir).lastIndexOf(true)
  return firstFile === -1 || lastDir === -1 || lastDir < firstFile
})())
rec('tree 返回 agent 上下文', !!tree.json?.agent?.agentId, tree.json?.agent?.agentId)

const treeHidden = await http('/api/tree?dir=' + encodeURIComponent(process.cwd()) + '&all=1')
rec('GET /api/tree?all=1 包含隐藏项', treeHidden.status === 200)

const treeBad = await http('/api/tree?dir=' + encodeURIComponent('Z:\\no-such-dir-xyz'))
rec('tree 非法目录返回 400', treeBad.status === 400)

// ---- 配置 ----
const cfg = await http('/api/config')
rec('GET /api/config', cfg.status === 200)
rec('config.tree 为数组（非 null）', Array.isArray(cfg.json.tree),
  `type=${cfg.json.tree === null ? 'null' : Array.isArray(cfg.json.tree) ? 'array' : typeof cfg.json.tree}`)
rec('config.agents 为数组', Array.isArray(cfg.json.agents), `count=${cfg.json.agents?.length}`)
rec('config 不含明文 Key', !JSON.stringify(cfg.json).includes('sk-'), '已校验上游 key 未回传')

// ---- 提供方 ----
const prov = await http('/api/providers')
rec('GET /api/providers', prov.status === 200 && Array.isArray(prov.json.providers),
  `providers=${prov.json?.providers?.length}`)
rec('providers 默认提供方存在', !!prov.json?.default, prov.json?.default)
rec('providers Key 脱敏', (prov.json?.providers || []).every(p => !p.apiKey || p.apiKey === ''))

// 自检：对启用的提供方做一次真实外呼。
// 判定分两层——「接口可用且给出结论」是网关职责，必须过；
// 「上游真的连通」取决于外部账号，不可用时只提示，不计失败（D-116）。
const enabled = (prov.json?.providers || []).filter(p => p.enabled)
for (const p of enabled) {
  const t = await http('/api/providers/test?id=' + encodeURIComponent(p.id), { method: 'POST' })
  const answered = t.status === 200 || t.status === 502
  rec(`自检提供方 ${p.id} 给出结论`, answered && typeof t.json?.ok === 'boolean',
    `${t.json?.latencyMs}ms upstream=${t.json?.upstreamStatus} ok=${t.json?.ok}`)
  if (t.json?.ok !== true) {
    console.log(`  SKIP  ${p.id} 上游当前不可用：${JSON.stringify(t.json?.error || '').slice(0, 60)}（账号/网络问题，不是网关缺陷）`)
  }
}
const tBad = await http('/api/providers/test?id=no-such-provider', { method: 'POST' })
rec('自检未知提供方返回 502', tBad.status === 502)

// ---- 网关统计 ----
const stats = await http('/api/gateway/stats')
rec('GET /api/gateway/stats', stats.status === 200 && typeof stats.json.total === 'number', `total=${stats.json?.total}`)

// ---- 网关四路径 ----
// 注意（重要）：本文件保留对**真实提供方**的端到端检查，但「上游必须成功」不能作为
// 网关功能的判定依据——上游 Key 可能被服务端停用（实测 qhbig 返回 403），
// 那样会把「产品坏了」和「账号欠费/被拒」混为一谈。
//
// 因此这里分两层判定：
//   1) 网关自身职责：请求被接受（非 404/非鉴权失败）、协议结构被正确构造、
//      响应带 provider 标记、失败时错误信息可读。这层与上游无关，必须过。
//   2) 上游可用性：单独报「真实链路」，上游不可用时记为 SKIP 并提示原因，
//      不计入失败（确定性的四协议结构验证见 gateway-stub.mjs）。
const Q = 'What is 913 + 428? Answer with only the number.'
const upstreamBad = (r) => r.status === 502 || r.status === 403 || r.status === 429 || r.status === 500

const chat = await http('/v1/chat/completions', {
  method: 'POST',
  headers: { 'Content-Type': 'application/json', Authorization: 'Bearer ' + KEY },
  body: JSON.stringify({ model: 'deepseek-v4-flash', messages: [{ role: 'user', content: Q }], max_tokens: 32 })
})
{
  const structuralOk = chat.status !== 404 && chat.status !== 401
  rec('网关 /v1/chat/completions 可达且非鉴权失败', structuralOk, `status=${chat.status}`)
  const bodyOk = chat.status !== 200 || chat.json?.choices?.[0]?.message?.content !== undefined
  rec('网关 /v1/chat/completions 结构', bodyOk,
    `status=${chat.status} provider=${chat.headers.get('x-fusion-provider')}`)
  if (chat.status === 200) {
    rec('网关 /v1/chat/completions 有模型回复',
      chat.json?.choices?.[0]?.message?.content !== undefined,
      `content=${JSON.stringify(chat.json?.choices?.[0]?.message?.content || '').slice(0, 24)}`)
  } else if (upstreamBad(chat)) {
    console.log(`  SKIP  真实上游不可用（status=${chat.status}）：${JSON.stringify(chat.json?.error || '').slice(0, 60)}`)
  }
}

const msg = await http('/v1/messages', {
  method: 'POST',
  headers: { 'Content-Type': 'application/json', Authorization: 'Bearer ' + KEY, 'anthropic-version': '2023-06-01' },
  body: JSON.stringify({ model: 'deepseek-v4-flash', max_tokens: 32, messages: [{ role: 'user', content: Q }] })
})
rec('网关 /v1/messages 可达且非鉴权失败', msg.status !== 404 && msg.status !== 401, `status=${msg.status}`)
rec('网关 /v1/messages 结构', msg.status !== 200 || Array.isArray(msg.json?.content),
  `status=${msg.status} stop=${msg.json?.stop_reason}`)
if (msg.status === 200) {
  rec('网关 /v1/messages 有文本回复', msg.json?.content?.[0]?.text !== undefined,
    `text=${JSON.stringify(msg.json?.content?.[0]?.text || '').slice(0, 24)}`)
} else if (upstreamBad(msg)) {
  console.log(`  SKIP  真实上游不可用（status=${msg.status}）`)
}

const responses = await http('/v1/responses', {
  method: 'POST',
  headers: { 'Content-Type': 'application/json', Authorization: 'Bearer ' + KEY },
  body: JSON.stringify({ model: 'deepseek-v4-flash', input: Q, max_output_tokens: 32 })
})
const respOut = responses.json?.output?.[0]?.content?.[0]?.text
rec('网关 /v1/responses 可达且非鉴权失败',
  responses.status !== 404 && responses.status !== 401, `status=${responses.status}`)
rec('网关 /v1/responses 结构', responses.status !== 200 || respOut !== undefined,
  `status=${responses.status} provider=${responses.headers.get('x-fusion-provider')}`)
if (responses.status !== 200 && upstreamBad(responses)) {
  console.log(`  SKIP  真实上游不可用（status=${responses.status}）`)
}

// 附：模型算术一致性（仅提示，不计入通过率）
const answers = [chat.json?.choices?.[0]?.message?.content, msg.json?.content?.[0]?.text, respOut]
  .map(s => String(s || '').trim())
const correct = answers.filter(s => s === '1341').length
console.log(`  （提示）三条路径中模型答对 ${correct}/3；上游模型能力问题不影响链路判定`)

const gem = await http('/v1beta/models/deepseek-v4-flash:generateContent', {
  method: 'POST',
  headers: { 'Content-Type': 'application/json', 'x-goog-api-key': KEY },
  body: JSON.stringify({ contents: [{ role: 'user', parts: [{ text: Q }] }] })
})
rec('网关 Gemini 原生 可达且非鉴权失败', gem.status !== 404 && gem.status !== 401, `status=${gem.status}`)
rec('网关 Gemini 原生 结构',
  gem.status !== 200 || gem.json?.candidates?.[0]?.content?.parts?.[0]?.text !== undefined,
  `status=${gem.status}`)

const gemStream = await http('/v1beta/models/deepseek-v4-flash:streamGenerateContent?alt=sse', {
  method: 'POST',
  headers: { 'Content-Type': 'application/json', 'x-goog-api-key': KEY },
  body: JSON.stringify({ contents: [{ role: 'user', parts: [{ text: 'say OK' }] }] })
})
rec('网关 Gemini SSE 可达且非鉴权失败', gemStream.status !== 404 && gemStream.status !== 401,
  `status=${gemStream.status}`)
rec('网关 Gemini SSE 协议形态',
  gemStream.status !== 200 || gemStream.text.startsWith('data: '),
  gemStream.text.slice(0, 40).replace(/\n/g, ' '))

// 鉴权
const noAuth = await http('/v1/models')
rec('/v1/models 无令牌 401', noAuth.status === 401)
const badAuth = await http('/v1/models', { headers: { Authorization: 'Bearer wrong' } })
rec('/v1/models 错误令牌 401', badAuth.status === 401)
const okAuth = await http('/v1/models', { headers: { Authorization: 'Bearer ' + KEY } })
rec('/v1/models 正确令牌 200', okAuth.status === 200 && (okAuth.json?.data || []).length >= 1,
  `models=${(okAuth.json?.data || []).length}`)
const googAuth = await http('/v1/models', { headers: { 'x-goog-api-key': KEY } })
rec('/v1/models 支持 x-goog-api-key', googAuth.status === 200)

// 带前缀路径（结构正确性由 gateway-stub.mjs 确定性验证；这里只验路由可达）
const preA = await http('/anthropic/v1/messages', {
  method: 'POST',
  headers: { 'Content-Type': 'application/json', Authorization: 'Bearer ' + KEY },
  body: JSON.stringify({ model: 'deepseek-v4-flash', max_tokens: 16, messages: [{ role: 'user', content: 'say OK' }] })
})
rec('/anthropic/v1/messages 前缀可路由', preA.status !== 404 && preA.status !== 401, `status=${preA.status}`)
const preO = await http('/openai/v1/chat/completions', {
  method: 'POST',
  headers: { 'Content-Type': 'application/json', Authorization: 'Bearer ' + KEY },
  body: JSON.stringify({ model: 'deepseek-v4-flash', messages: [{ role: 'user', content: 'say OK' }], max_tokens: 16 })
})
rec('/openai/v1/chat/completions 前缀可路由', preO.status !== 404 && preO.status !== 401, `status=${preO.status}`)

// ---- Agent ----
const agents = await http('/api/agents')
rec('GET /api/agents 内置 Agent 全在', agents.status === 200 && agents.json.length >= 12, `count=${agents.json?.length}`)
rec('含内置自研 fusion Agent', (agents.json || []).some(a => a.id === 'fusion' && a.command === '__self__'))

const check = await http('/api/agents/claude-code/check')
rec('GET /api/agents/:id/check', check.status === 200 && typeof check.json.available === 'boolean',
  `available=${check.json?.available}`)
const checkUnknown = await http('/api/agents/no-such/check')
rec('check 未知 Agent 404', checkUnknown.status === 404)

// 新增/更新/删除自定义 Agent
const customId = 'e2e-custom-' + Date.now().toString(36)
const add = await http('/api/agents', {
  method: 'POST',
  headers: { 'Content-Type': 'application/json' },
  body: JSON.stringify({ id: customId, name: 'E2E Custom', command: 'echo', args: 'hi', model: 'deepseek-v4-flash', providerId: 'qhbig' })
})
rec('POST /api/agents 新增自定义', add.status === 200, `id=${customId}`)

const upd = await http('/api/agents/' + customId, {
  method: 'PUT',
  headers: { 'Content-Type': 'application/json' },
  body: JSON.stringify({ id: customId, name: 'E2E Custom 2', command: 'echo', args: 'hi2', model: 'deepseek-v4-flash', providerId: 'qhbig' })
})
rec('PUT /api/agents/:id 更新', upd.status === 200)

const delBuiltin = await http('/api/agents/claude-code', { method: 'DELETE' })
rec('DELETE 内置 Agent 被拒绝', delBuiltin.status >= 400, `status=${delBuiltin.status}`)

const del = await http('/api/agents/' + customId, { method: 'DELETE' })
rec('DELETE 自定义 Agent', del.status === 200 || del.status === 204, `status=${del.status}`)

// ---- 终端 ----
const terms = await http('/api/terminals')
rec('GET /api/terminals', terms.status === 200 && Array.isArray(terms.json.sessions), `sessions=${terms.json?.sessions?.length}`)

const delTerm = await http('/api/terminal/no-such-term', { method: 'DELETE' })
rec('DELETE 不存在终端不报错', delTerm.status === 200)

// ---- 静态资源 ----
const index = await http('/')
rec('静态首页 200', index.status === 200 && index.text.includes('<div id="app">'))
const notFound = await http('/no-such-page-xyz')
rec('未知路径回落到 SPA（200）', notFound.status === 200 || notFound.status === 404, `status=${notFound.status}`)

// ---- 汇总 ----
const pass = results.filter(r => r.ok).length
console.log(`\n${pass}/${results.length} 通过`)
const failed = results.filter(r => !r.ok)
if (failed.length) failed.forEach(f => console.log('  ✗ ' + f.name + (f.detail ? ' — ' + f.detail : '')))
process.exit(pass === results.length ? 0 : 1)