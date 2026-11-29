// 网关四协议「结构正确性」测试 —— 用**本地桩上游**，不依赖任何外部服务。
//
// 为什么必须这样做：
//   此前 api-full 直接拿真实提供方（qhbig）验「/v1/chat/completions 返回 200」。
//   一旦该 Key 在服务端失效（实测返回 403），整条断言就变红，看起来像「网关坏了」，
//   实际是外部账号问题。网关的职责是「正确转发 + 正确协议结构」，
//   这件事完全可以用桩上游确定性地验证。
//
// 桩上游模拟 OpenAI 兼容服务：
//   POST /v1/chat/completions  → 返回 choices[0].message.content
//   POST /v1/messages          → 返回 content[0].text（anthropic 形态）
//   POST /v1/responses         → 返回 output[0].content[0].text
// 然后验证面板四个入口都能把上游结果转成各自协议的结构。
import http from 'node:http'
import { installAuthFetch } from './_auth.mjs'

const BASE = process.env.BASE || 'http://127.0.0.1:8890'
const KEY = 'fusion-local'
const STUB_ID = 'e2e-stub'

await installAuthFetch()
const results = []
const rec = (n, ok, d = '') => {
  results.push({ n, ok, d })
  console.log(`${ok ? 'PASS' : 'FAIL'}  ${n}${d ? '  — ' + d : ''}`)
}

// ---------- 桩上游 ----------
const seen = []
const stub = http.createServer((req, res) => {
  let body = ''
  req.on('data', c => { body += c })
  req.on('end', () => {
    let parsed = {}
    try { parsed = JSON.parse(body || '{}') } catch { parsed = {} }
    seen.push({ path: req.url, auth: req.headers.authorization || '', key: req.headers['x-api-key'] || '', model: parsed.model })
    const send = (obj, sse) => {
      res.writeHead(200, { 'Content-Type': sse ? 'text/event-stream' : 'application/json' })
      res.end(JSON.stringify(obj))
    }
    if (req.url.endsWith('/v1/chat/completions')) {
      // 回显收到的 model，便于断言「单一模型上游自动改写」
      return send({
        id: 'stub-1', object: 'chat.completion', created: 1, model: parsed.model,
        choices: [{ index: 0, message: { role: 'assistant', content: 'STUB_OK' }, finish_reason: 'stop' }],
        usage: { prompt_tokens: 1, completion_tokens: 1, total_tokens: 2 }
      })
    }
    if (req.url.endsWith('/v1/messages')) {
      return send({
        id: 'stub-m', type: 'message', role: 'assistant', model: parsed.model,
        content: [{ type: 'text', text: 'STUB_OK' }],
        stop_reason: 'end_turn', usage: { input_tokens: 1, output_tokens: 1 }
      })
    }
    if (req.url.endsWith('/v1/responses')) {
      return send({
        id: 'stub-r', object: 'response', status: 'completed', model: parsed.model,
        output: [{ type: 'message', role: 'assistant', content: [{ type: 'output_text', text: 'STUB_OK' }] }],
        usage: { input_tokens: 1, output_tokens: 1, total_tokens: 2 }
      })
    }
    res.writeHead(404, { 'Content-Type': 'application/json' })
    res.end(JSON.stringify({ error: 'stub: unknown path ' + req.url }))
  })
})
await new Promise(r => stub.listen(0, '127.0.0.1', r))
const stubPort = stub.address().port
const stubURL = `http://127.0.0.1:${stubPort}`
console.log(`桩上游已启动：${stubURL}\n`)

const http_ = async (path, opts = {}) => {
  const r = await fetch(BASE + path, opts)
  const text = await r.text()
  let json = null
  try { json = JSON.parse(text) } catch { /* 非 JSON */ }
  return { status: r.status, json, text, headers: r.headers }
}

// ---------- 备份配置 ----------
const cfg0 = await http_('/api/config')
if (cfg0.status !== 200) {
  console.log('无法读取 /api/config，终止')
  stub.close()
  process.exit(1)
}
const savedGateway = JSON.parse(JSON.stringify(cfg0.json.gateway || {}))
// 幂等：剔除本套件残留的桩（上一次异常退出时 restore 会把桩写回快照，再注入同名即「提供方 ID 重复」400）
savedGateway.providers = (savedGateway.providers || []).filter((p) => p.id !== STUB_ID)
// 剔除后若 default 指向桩，改指首个启用的提供方（否则写回的是悬空默认项）
if (savedGateway.default === STUB_ID) savedGateway.default = (( savedGateway.providers.find((p) => p.enabled) || savedGateway.providers[0] ) || {}).id || ''
const savedDefaultAgent = cfg0.json.defaultAgentId

let restored = false
async function restore() {
  if (restored) return
  restored = true
  // 只回写 gateway 段：agent 的 apiKey 已被脱敏为 ""，normalizeProviders 会按 ID 沿用旧 Key
  const r = await http_('/api/config/full', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ gateway: savedGateway, defaultAgentId: savedDefaultAgent })
  })
  const after = await http_('/api/config')
  const same = JSON.stringify((after.json.gateway?.providers || []).map(p => p.id).sort()) ===
               JSON.stringify((savedGateway.providers || []).map(p => p.id).sort())
  console.log(`\n配置已还原（状态 ${r.status}，providers 一致=${same}）`)
}

try {
  // ---------- 注册桩提供方 ----------
  // 单模型 + protocol=both：既服务 OpenAI 路径，也服务 Anthropic 路径
  const stubProvider = {
    id: STUB_ID,
    name: 'E2E 桩上游',
    baseUrl: stubURL + '/v1',
    apiKey: 'stub-key',
    models: ['stub-only-model'],
    enabled: true,
    priority: -1,
    custom: true,
    protocol: 'both',
    authStyle: 'both',
    headers: {}
  }
  const put = await http_('/api/config/full', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({
      gateway: {
        ...savedGateway,
        // 桩放最前且默认，确保没有被别的提供方抢先命中
        providers: [stubProvider, ...(savedGateway.providers || [])],
        default: STUB_ID
      }
    })
  })
  rec('注册桩提供方', put.status === 200 &&
    (put.json.gateway?.providers || []).some(p => p.id === STUB_ID), `status=${put.status}`)
  rec('桩提供方 Key 不回传明文',
    (put.json.gateway?.providers || []).every(p => !p.apiKey || p.apiKey === ''))

  const provs = await http_('/api/providers')
  rec('桩提供方已启用', (provs.json?.providers || []).some(p => p.id === STUB_ID && p.enabled))

  // ---------- 自检（桩必然连通） ----------
  const self = await http_('/api/providers/test?id=' + STUB_ID, { method: 'POST' })
  rec('自检桩提供方成功', self.status === 200 && self.json?.ok === true,
    `${self.json?.latencyMs}ms upstream=${self.json?.upstreamStatus}`)

  // ---------- 四协议入口 ----------
  // 一律请求一个**上游不存在的模型名**，用来验证「单一模型上游自动改写」。
  const AGENT_MODEL = 'claude-sonnet-4-20250514'

  const chat = await http_('/v1/chat/completions', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json', Authorization: 'Bearer ' + KEY },
    body: JSON.stringify({ model: AGENT_MODEL, messages: [{ role: 'user', content: 'ping' }], max_tokens: 8 })
  })
  rec('网关 /v1/chat/completions 结构',
    chat.status === 200 && chat.json?.choices?.[0]?.message?.content === 'STUB_OK',
    `status=${chat.status} content=${JSON.stringify(chat.json?.choices?.[0]?.message?.content)}`)

  const msg = await http_('/v1/messages', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json', Authorization: 'Bearer ' + KEY, 'anthropic-version': '2023-06-01' },
    body: JSON.stringify({ model: AGENT_MODEL, max_tokens: 8, messages: [{ role: 'user', content: 'ping' }] })
  })
  rec('网关 /v1/messages 结构',
    msg.status === 200 && msg.json?.content?.[0]?.text === 'STUB_OK' && msg.json?.type === 'message',
    `status=${msg.status} type=${msg.json?.type}`)

  const resp = await http_('/v1/responses', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json', Authorization: 'Bearer ' + KEY },
    body: JSON.stringify({ model: AGENT_MODEL, input: 'ping', max_output_tokens: 8 })
  })
  rec('网关 /v1/responses 结构',
    resp.status === 200 && resp.json?.output?.[0]?.content?.[0]?.text === 'STUB_OK',
    `status=${resp.status}`)

  const gem = await http_('/v1beta/models/' + AGENT_MODEL + ':generateContent', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json', 'x-goog-api-key': KEY },
    body: JSON.stringify({ contents: [{ role: 'user', parts: [{ text: 'ping' }] }] })
  })
  rec('网关 Gemini 原生 结构',
    gem.status === 200 && gem.json?.candidates?.[0]?.content?.parts?.[0]?.text === 'STUB_OK',
    `status=${gem.status}`)

  const gemSse = await http_('/v1beta/models/' + AGENT_MODEL + ':streamGenerateContent?alt=sse', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json', 'x-goog-api-key': KEY },
    body: JSON.stringify({ contents: [{ role: 'user', parts: [{ text: 'ping' }] }] })
  })
  rec('网关 Gemini SSE 结构',
    gemSse.status === 200 && gemSse.text.startsWith('data: '),
    `status=${gemSse.status} head=${JSON.stringify(gemSse.text.slice(0, 20))}`)

  // 前缀兼容：Agent 常把 BaseURL 拼成 /anthropic/v1 或 /openai/v1
  const preA = await http_('/anthropic/v1/messages', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json', Authorization: 'Bearer ' + KEY, 'anthropic-version': '2023-06-01' },
    body: JSON.stringify({ model: AGENT_MODEL, max_tokens: 8, messages: [{ role: 'user', content: 'ping' }] })
  })
  rec('/anthropic 前缀兼容', preA.status === 200 && preA.json?.content?.[0]?.text === 'STUB_OK',
    `status=${preA.status}`)

  const preO = await http_('/openai/v1/chat/completions', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json', Authorization: 'Bearer ' + KEY },
    body: JSON.stringify({ model: AGENT_MODEL, messages: [{ role: 'user', content: 'ping' }], max_tokens: 8 })
  })
  rec('/openai 前缀兼容', preO.status === 200 && preO.json?.choices?.[0]?.message?.content === 'STUB_OK',
    `status=${preO.status}`)

  // ---------- 单一模型上游：模型名必须被改写 ----------
  const hitModels = seen.map(s => s.model).filter(Boolean)
  rec('单一模型上游自动改写模型名',
    hitModels.length > 0 && hitModels.every(m => m === 'stub-only-model'),
    `上游收到的 model=${[...new Set(hitModels)].join(',') || '(空)'}`)
  rec('上游确实被调用（命中数 > 0）', seen.length > 0, `hits=${seen.length}`)
  rec('AuthStyle=both 时两种鉴权头都发送',
    seen.some(s => s.auth.includes('stub-key')) && seen.some(s => s.key === 'stub-key'),
    `bearer=${seen.filter(s => s.auth).length} xapikey=${seen.filter(s => s.key).length}`)

  // ---------- 令牌校验 ----------
  const noTok = await fetch(BASE + '/v1/chat/completions', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ model: AGENT_MODEL, messages: [] })
  })
  rec('无令牌访问 /v1/* 返回 401', noTok.status === 401, `status=${noTok.status}`)

  const badTok = await fetch(BASE + '/v1/chat/completions', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json', Authorization: 'Bearer wrong-token' },
    body: JSON.stringify({ model: AGENT_MODEL, messages: [] })
  })
  rec('错误令牌被拒 401', badTok.status === 401, `status=${badTok.status}`)

  // ---------- 统计 ----------
  const stats = await http_('/api/gateway/stats')
  rec('网关统计记录桩调用', stats.status === 200 && (stats.json?.total || 0) > 0,
    `total=${stats.json?.total}`)

  // ---------- 未知提供方 ----------
  const unknown = await http_('/api/providers/test?id=definitely-not-exist', { method: 'POST' })
  rec('自检未知提供方给出失败结论', unknown.status === 502 && unknown.json?.ok === false,
    `status=${unknown.status}`)
} finally {
  await restore()
  stub.close()
}

const pass = results.filter(r => r.ok).length
console.log(`\n合计：PASS ${pass} / FAIL ${results.length - pass}（共 ${results.length} 项）`)
results.filter(r => !r.ok).forEach(r => console.log(`  ✗ ${r.n} ${r.d}`))
process.exit(pass === results.length ? 0 : 1)