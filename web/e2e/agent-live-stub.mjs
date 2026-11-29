// 验收 #14 的确定性版本：让**真实安装的 CLI** 通过面板网关拿到回答。
//
// 为什么需要这一套：
//   原来的 agent-runtime.mjs 直接对着真实上游（qhbig）跑。一旦该 Key 在服务端失效，
//   所有 CLI 都会「失败」，看起来像「面板接不进来」，实际是账号问题。
//   验收要的是「CLI 能不能穿过面板网关」，这件事完全可以用本地桩上游确定性验证。
//
// 做法：
//   1. 起一个 OpenAI 兼容桩上游（进程内 node:http）；
//   2. 把它注册为**启用的默认提供方**，并把每个 Agent 的 providerId/model 指过去；
//   3. 对每个 Agent 调 POST /api/agents/:id/config 写入它的原生配置文件（留 .bak）；
//   4. 用面板注入的同一套环境变量启动真实 CLI，问一句，断言：
//        a) 回答里出现我们的标记
//        b) 网关命中数增长（证明它真的走了面板，而不是直连别处）
//   5. finally 里**逐字节写回**配置快照（config 对象 + 各 Agent 原生配置文件）。
//
// 约定：未安装的 CLI 记 SKIP（不是失败）；dsh 无自动写入，单独跳过。
import http from 'node:http'
import { spawn } from 'node:child_process'
import { readFileSync, writeFileSync, existsSync, mkdirSync } from 'node:fs'
import { join, dirname } from 'node:path'
import { installAuthFetch, loginHeaders } from './_auth.mjs'

const BASE = process.env.BASE || 'http://127.0.0.1:8890'
const KEY = 'fusion-local'
const STUB_ID = 'e2e-live-stub'
const MARK = 'STUB_ANSWER_OK'
// 模型名用一个「谁都不会真的存在的」名字，确保命中桩提供方而不是别的
const MODEL = 'e2e-stub-model'

await installAuthFetch()
const authHeaders = await loginHeaders()

let pass = 0, fail = 0, skip = 0
const ok = (c, n, d = '') => { if (c) { pass++; console.log(`  ✓ ${n}${d ? ' — ' + d : ''}`) } else { fail++; console.log(`  ✗ ${n}${d ? ' — ' + d : ''}`) } }
const sk = (n, d = '') => { skip++; console.log(`  ⊘ ${n}${d ? ' — ' + d : ''}`) }

// ---------- 桩上游：按请求路径回不同协议的表达 ----------
let hits = 0
const stub = http.createServer((req, res) => {
  let body = ''
  req.on('data', c => { body += c })
  req.on('end', () => {
    let p = {}
    try { p = JSON.parse(body || '{}') } catch { /* 允许空体 */ }
    hits++
    const json = (o) => { res.writeHead(200, { 'Content-Type': 'application/json' }); res.end(JSON.stringify(o)) }
    if (req.url.includes('/chat/completions')) {
      // 流式请求必须回 SSE chunk 序列，并以 finish_reason 收尾。
      // 只回普通 JSON 时，pi 会报 `Stream ended without finish_reason`（实测命中 4 次后失败）。
      const wantsStream = p.stream === true || String(req.headers.accept || '').includes('text/event-stream')
      if (wantsStream) {
        res.writeHead(200, { 'Content-Type': 'text/event-stream', 'Cache-Control': 'no-cache' })
        const chunk = (delta, finish) => res.write('data: ' + JSON.stringify({
          id: 'stub', object: 'chat.completion.chunk', created: 1, model: p.model,
          choices: [{ index: 0, delta, finish_reason: finish === undefined ? null : finish }]
        }) + '\n\n')
        chunk({ role: 'assistant', content: '' })
        chunk({ content: MARK })
        chunk({}, 'stop')
        res.write('data: [DONE]\n\n')
        res.end()
        return
      }
      return json({
        id: 'stub', object: 'chat.completion', created: 1, model: p.model,
        choices: [{ index: 0, message: { role: 'assistant', content: MARK }, finish_reason: 'stop' }],
        usage: { prompt_tokens: 1, completion_tokens: 1, total_tokens: 2 }
      })
    }
    if (req.url.includes('/messages')) {
      return json({
        id: 'stub', type: 'message', role: 'assistant', model: p.model,
        content: [{ type: 'text', text: MARK }], stop_reason: 'end_turn',
        usage: { input_tokens: 1, output_tokens: 1 }
      })
    }
    if (req.url.includes('/responses')) {
      // codex 的 wire_api="responses" 要求**SSE 事件流**，不是单个 JSON：
      // 只回 JSON 会让它反复重试（实测命中 13 次后放弃）。这里按 OpenAI Responses
      // 的事件序列回写：response.created → output_item.added → output_text.delta
      //              → output_item.done → response.completed
      if (String(req.headers.accept || '').includes('text/event-stream') || p.stream === true) {
        res.writeHead(200, { 'Content-Type': 'text/event-stream', 'Cache-Control': 'no-cache' })
        const ev = (type, obj) => res.write(`event: ${type}\ndata: ${JSON.stringify({ type, ...obj })}\n\n`)
        const rid = 'resp_stub_1', itemId = 'item_stub_1'
        ev('response.created', { response: { id: rid, object: 'response', status: 'in_progress', model: p.model, output: [] } })
        ev('response.in_progress', { response: { id: rid, object: 'response', status: 'in_progress', model: p.model, output: [] } })
        ev('response.output_item.added', {
          output_index: 0,
          item: { id: itemId, type: 'message', role: 'assistant', status: 'in_progress', content: [] }
        })
        ev('response.content_part.added', {
          item_id: itemId, output_index: 0, content_index: 0,
          part: { type: 'output_text', text: '', annotations: [] }
        })
        ev('response.output_text.delta', { item_id: itemId, output_index: 0, content_index: 0, delta: MARK })
        ev('response.output_text.done', { item_id: itemId, output_index: 0, content_index: 0, text: MARK })
        ev('response.content_part.done', {
          item_id: itemId, output_index: 0, content_index: 0,
          part: { type: 'output_text', text: MARK, annotations: [] }
        })
        ev('response.output_item.done', {
          output_index: 0,
          item: {
            id: itemId, type: 'message', role: 'assistant', status: 'completed',
            content: [{ type: 'output_text', text: MARK, annotations: [] }]
          }
        })
        ev('response.completed', {
          response: {
            id: rid, object: 'response', status: 'completed', model: p.model,
            output: [{
              id: itemId, type: 'message', role: 'assistant', status: 'completed',
              content: [{ type: 'output_text', text: MARK, annotations: [] }]
            }],
            usage: { input_tokens: 1, output_tokens: 1, total_tokens: 2 }
          }
        })
        res.end('data: [DONE]\n\n')
        return
      }
      return json({
        id: 'stub', object: 'response', status: 'completed', model: p.model,
        output: [{ type: 'message', role: 'assistant', content: [{ type: 'output_text', text: MARK }] }],
        usage: { input_tokens: 1, output_tokens: 1, total_tokens: 2 }
      })
    }
    json({ error: 'stub unknown path ' + req.url })
  })
})
await new Promise(r => stub.listen(0, '127.0.0.1', r))
const stubPort = stub.address().port
const stubURL = `http://127.0.0.1:${stubPort}`
console.log(`桩上游：${stubURL}\n`)

const api = async (path, opts = {}) => {
  const r = await fetch(BASE + path, {
    ...opts,
    headers: { 'Content-Type': 'application/json', ...authHeaders, ...(opts.headers || {}) }
  })
  let json = null
  try { json = await r.json() } catch { /* 非 JSON */ }
  return { status: r.status, json }
}

// ---------- 备份 & 还原 ----------
const cfg0 = await api('/api/config')
const savedGateway = JSON.parse(JSON.stringify(cfg0.json.gateway || {}))
const savedAgents = JSON.parse(JSON.stringify(cfg0.json.agents || []))
const savedRest = {
  tree: cfg0.json.tree,
  defaultAgentId: cfg0.json.defaultAgentId,
  repairAgentId: cfg0.json.repairAgentId
}
// 关键：在任何写入之前先快照各 Agent 的原生配置文件。
// 注意顺序：CONFIG_FILES 在下方定义，const 有暂时性死区（TDZ），
// 这里若提前调用 snapshotFiles() 会抛
// `ReferenceError: Cannot access 'CONFIG_FILES' before initialization`（真实踩过）。
// 因此把「调用」放在定义之后（见下方 `const configSnapshot = snapshotFiles()`）。
let restored = false
// 配置文件快照：测试前把每个 Agent 的原生配置文件读进内存，结束后**原样写回**。
//
// 为什么必须这样（真实事故）：
//   早期 restore() 只调 POST /api/agents/:id/config —— 那是「按**当前**配置再写一遍」，
//   而此时面板配置还指向桩提供方，于是把 e2e-stub-model 又写回去了。
//   结果 8 个 Agent 的配置文件全部被污染（pi 403、codex 404…），
//   而脚本却打印「配置已还原」。这是「还原逻辑方向反了」。
//
// 正确做法：进入测试前先把这些文件**逐字节**存下来，finally 里逐字节写回。
const HOME = process.env.USERPROFILE || process.env.HOME
// 与 agent-config 里 plan.path 一致的落点（dsh 无自动写入，不在此列）
const CONFIG_FILES = [
  join(HOME, '.claude', 'settings.json'),
  join(HOME, '.codex', 'config.toml'),
  join(HOME, '.gemini', '.env'),
  join(HOME, '.pi', 'agent', 'models.json'),
  join(HOME, '.kimi-code', 'config.toml'),
  join(HOME, '.config', 'opencode', 'opencode.json'),
  join(HOME, '.openclaw', 'openclaw.json'),
  join(HOME, 'AppData', 'Local', 'hermes', 'config.yaml')
]

// 现在才调用（必须在 CONFIG_FILES 定义之后，否则 TDZ 报错）
const configSnapshot = snapshotFiles()
if (configSnapshot.length) {
  console.log(`已快照 ${configSnapshot.length} 个 Agent 配置文件（结束后原样写回）`)
} else {
  console.warn('⚠ 未快照到任何 Agent 配置文件，测试结束将无法自动还原')
}

// snapshotFiles 读入所有存在文件的原始字节；返回 [{path, data}] 与缺失清单。
function snapshotFiles() {
  const saved = []
  for (const p of CONFIG_FILES) {
    if (!existsSync(p)) continue
    saved.push({ path: p, data: readFileSync(p) })
  }
  return saved
}

// restoreFiles 把快照原样写回。逐字节，因此不依赖任何格式解析。
function restoreFiles(saved) {
  let ok = 0
  for (const f of saved) {
    try {
      mkdirSync(dirname(f.path), { recursive: true })
      writeFileSync(f.path, f.data)
      ok++
    } catch (e) {
      console.log(`  ✗ 还原失败 ${f.path}: ${e.message}`)
    }
  }
  // 校验：写回后不应再出现桩模型名
  const dirty = saved.filter(f => {
    try { return /e2e-stub/.test(readFileSync(f.path, 'utf8')) } catch { return false }
  })
  return { ok, total: saved.length, dirty: dirty.map(f => f.path) }
}

async function restore() {
  if (restored) return
  restored = true

  // 1) 先恢复各 Agent 的原生配置文件（这是最容易被漏掉的一步）
  const r = restoreFiles(configSnapshot)
  console.log(`\nAgent 配置文件：${r.ok}/${r.total} 已原样写回${r.dirty.length ? '，仍有残留：' + r.dirty.join(', ') : ''}`)

  // 2) 再恢复面板自己的 config（gateway + agents + tree/default 等）
  const resp = await api('/api/config/full', {
    method: 'POST',
    body: JSON.stringify({ gateway: savedGateway, agents: savedAgents, ...savedRest })
  })
  const after = await api('/api/config')
  const sameProviders = JSON.stringify((after.json.gateway?.providers || []).map(p => p.id).sort()) ===
                        JSON.stringify((savedGateway.providers || []).map(p => p.id).sort())
  const stubLeft = (after.json.gateway?.providers || []).filter(p => p.id.startsWith('e2e-')).length
  console.log(`面板配置已还原（status ${resp.status}，providers 一致=${sameProviders}，残留桩=${stubLeft}）`)
}

// ---------- 各 CLI 的提问方式（参数均已对照各自的 --help 核实） ----------
// 关键教训：这里必须用 shell:true（npm 安装的是 .ps1/.cmd 垫片，直接 spawn 会 ENOENT），
// 而 shell:true 下 Node **不会**给参数加引号，只做字符串拼接 ——
// 于是 "reply with the token" 会被 cmd 拆成三个参数，codex 报
// "unexpected argument 'with' found"、gemini 报 "Cannot use both a positional prompt
// and the --prompt flag together"。所以每个参数都要自己 quoteForShell。
const CASES = [
  { id: 'claude-code', cmd: 'claude', args: ['-p', 'reply with the token'] },
  // codex exec 接受位置参数 [PROMPT]
  { id: 'codex', cmd: 'codex', args: ['exec', '--skip-git-repo-check', 'reply with the token'] },
  // gemini：位置参数 query 会进交互模式，非交互必须用 -p
  { id: 'gemini-cli', cmd: 'gemini', args: ['--skip-trust', '-m', MODEL, '-p', 'reply with the token'] },
  // pi：位置参数就是消息
  { id: 'pi', cmd: 'pi', args: ['--provider', 'fusion', '--model', MODEL, '--no-session', 'reply with the token'] },
  { id: 'kimi-code', cmd: 'kimi', args: ['-p', 'reply with the token'] },
  // opencode run [message..] 是位置参数；--model 需 provider/model
  { id: 'opencode', cmd: 'opencode', args: ['run', '--model', 'fusion/' + MODEL, 'reply with the token'] },
  // openclaw：必须走 `agent` 子命令；--local 用嵌入模式（不依赖后台 Gateway 常驻）。
  // 早期写成 `openclaw --agent main --message ...`，实测报
  // `OpenClaw does not know the command "main"` —— 那是把 agent id 当成了子命令。
  { id: 'openclaw', cmd: 'openclaw', args: ['agent', '--local', '--agent', 'main', '-m', 'reply with the token'] },
  // hermes 非交互用 -z PROMPT
  { id: 'hermes', cmd: 'hermes', args: ['-z', 'reply with the token'] }
]

// buildPanelEnv 用**面板自己算出来的**环境变量启动 CLI。
//
// 早期版本在这里手写了一份"近似"变量表，结果与 gatewayEnv 的实现逐渐漂移
// （漏了 ANTHROPIC_MODEL / ANTHROPIC_DEFAULT_*_MODEL / FUSION_* / GEMINI_MODEL 等）。
// 那时"测试通过"只证明「我猜的变量能让 CLI 工作」，不证明「用户点开终端时能工作」。
//
// 现在改成：先调 GET /api/agents/:id/launch-env?model=<桩模型> 拿面板的真实注入集，
// 再叠到 process.env 上启动 CLI —— 测试与产品共用同一份事实。
//
// 注意：令牌在该接口里是打码的，这里用本地已知的网关令牌回填（E2E 知道自己的令牌）。
async function buildPanelEnv(agentId, model) {
  const base = { ...process.env, NO_COLOR: '1', CI: '1' }
  // 先清掉系统里可能指向别家网关的变量，再由面板的真实注入集覆盖
  for (const k of [
    'OPENAI_BASE_URL', 'OPENAI_API_BASE', 'OPENAI_API_KEY',
    'ANTHROPIC_BASE_URL', 'ANTHROPIC_AUTH_TOKEN', 'ANTHROPIC_API_KEY', 'ANTHROPIC_MODEL',
    'ANTHROPIC_DEFAULT_OPUS_MODEL', 'ANTHROPIC_DEFAULT_SONNET_MODEL', 'ANTHROPIC_DEFAULT_HAIKU_MODEL',
    'GOOGLE_GEMINI_BASE_URL', 'GOOGLE_GENAI_BASE_URL', 'GEMINI_API_KEY', 'GOOGLE_API_KEY',
    'GOOGLE_GENAI_API_KEY', 'GEMINI_MODEL'
  ]) delete base[k]

  const r = await api('/api/agents/' + agentId + '/launch-env?model=' + encodeURIComponent(model))
  if (r.status !== 200) {
    throw new Error(`launch-env 失败（agent=${agentId} status=${r.status}）`)
  }
  const applied = []
  for (const v of r.json.vars || []) {
    if (v.masked) {
      // 打码的是网关令牌：E2E 知道自己用的令牌
      base[v.key] = KEY
    } else {
      // 含 cleared（显式置空）也必须真的置为空串
      base[v.key] = v.value ?? ''
    }
    applied.push(v.key)
  }
  return { env: base, applied, meta: r.json }
}

// quoteForShell 给 cmd/PowerShell 传参时必须显式加引号。
// shell:true 时 Node 只做字符串拼接、**不做转义**（官方 DEP0190 警告），
// 含空格的 prompt 会被拆成多个参数——实测 codex 因此报 `unexpected argument 'with' found`，
// gemini 报「位置参数与 -p 不能同用」。windows 用双引号，其它平台用单引号。
function quoteForShell(s) {
  const str = String(s)
  if (!/[\s"'&|<>^()%!]/.test(str)) return str
  if (process.platform === 'win32') {
    // 双引号包裹；内部的 " 用 "" 转义（cmd 规则），% 写成 %% 避免变量展开
    return '"' + str.replace(/"/g, '""').replace(/%/g, '%%') + '"'
  }
  return "'" + str.replace(/'/g, `'\\''`) + "'"
}

// stdin 需要主动关闭/写入：
//   - codex exec 无位置参数时会「Reading additional input from stdin...」并**一直等**；
//   - pi 同理。这里给所有 CLI 一个有内容的 stdin 并立即 end，
//     对不读 stdin 的工具没有副作用，对读的工具正好提供 prompt。
function run(cmd, args, env, { stdinText = '', timeoutMs = 120000 } = {}) {
  return new Promise((resolve) => {
    const line = [cmd, ...args.map(quoteForShell)].join(' ')
    const p = spawn(line, { windowsHide: true, env, shell: true, stdio: ['pipe', 'pipe', 'pipe'] })
    let out = '', err = ''
    const t = setTimeout(() => { try { p.kill() } catch {} ; resolve({ code: 'TIMEOUT', out, err }) }, timeoutMs)
    p.stdout.on('data', d => { out += d })
    p.stderr.on('data', d => { err += d })
    p.on('error', e => { clearTimeout(t); resolve({ code: 'ERR', out, err: err + e.message }) })
    p.on('close', c => { clearTimeout(t); resolve({ code: c, out, err }) })
    try { p.stdin.write(stdinText) } catch { /* 已关闭 */ }
    try { p.stdin.end() } catch { /* 忽略 */ }
  })
}

const gwStats = async () => (await api('/api/gateway/stats')).json || {}

// 只跑指定 Agent：--only claude-code,pi
const onlyArg = (() => {
  const i = process.argv.indexOf('--only')
  return i > 0 ? process.argv[i + 1].split(',').map(s => s.trim()) : null
})()
const runCases = onlyArg ? CASES.filter(c => onlyArg.includes(c.id)) : CASES

try {
  // ---------- 先清掉上一轮可能残留的桩提供方（幂等） ----------
  // 上一次被 kill 时 finally 不会执行，桩提供方会留在配置里；
  // 直接再注册同名 ID 会被后端判「提供方 ID 重复」→ 400。
  {
    const cur = await api('/api/config')
    const leftovers = (cur.json?.gateway?.providers || []).filter(p => p.id.startsWith('e2e-'))
    if (leftovers.length) {
      const gw = { ...cur.json.gateway }
      gw.providers = gw.providers.filter(p => !p.id.startsWith('e2e-'))
      if (gw.default.startsWith('e2e-')) gw.default = gw.providers.find(p => p.enabled)?.id || ''
      const agents = (cur.json.agents || []).map(a =>
        (a.providerId || '').startsWith('e2e-') ? { ...a, providerId: '', model: '' } : a)
      await api('/api/config/full', { method: 'POST', body: JSON.stringify({ gateway: gw, agents }) })
      console.log(`已清理 ${leftovers.length} 个残留桩提供方`)
    }
  }

  // ---------- 注册桩提供方 + 把所有 Agent 指向它 ----------
  const stubProvider = {
    id: STUB_ID, name: 'E2E 真实 CLI 桩上游', baseUrl: stubURL + '/v1',
    apiKey: 'stub-key', models: [MODEL], enabled: true, priority: -1,
    custom: true, protocol: 'both', authStyle: 'both', headers: {}
  }
  const agentsToPoint = savedAgents.map(a => {
    // dsh 无自动写入，单独跳过（其它 Agent 全部指向桩，验证真实 CLI 穿透）
    if (a.id === 'dsh') return a
    return { ...a, providerId: STUB_ID, model: MODEL }
  })
  const put = await api('/api/config/full', {
    method: 'POST',
    body: JSON.stringify({
      gateway: { ...savedGateway, providers: [stubProvider, ...(savedGateway.providers || [])], default: STUB_ID },
      agents: agentsToPoint
    })
  })
  ok(put.status === 200 && (put.json?.gateway?.providers || []).some(p => p.id === STUB_ID),
    '桩提供方已注册并设为默认', `status=${put.status}`)

  // ---------- 逐个 Agent：写配置 → 真跑 CLI → 断言 ----------
  for (const c of runCases) {
    console.log(`\n== ${c.id} ==`)
    const w = await api('/api/agents/' + c.id + '/config', { method: 'POST', body: '{}' })
    const plan = w.json?.plan || w.json || {}
    if (w.status !== 200) {
      sk(`${c.id} 跳过`, `配置写入失败（status=${w.status}）${plan.error || ''}`)
      continue
    }
    ok(true, `${c.id} 配置已写入本面板网关`, plan.path || '')

    const notFound = (txt) => /not recognized|不是内部或外部命令|command not found|ENOENT/i.test(txt)
    // 外部 Agent 自身的运行环境故障：**不是**面板/网关的问题，不能算 FAIL。
    //
    // 实测（2026-11-27）踩到的：openclaw 报
    //   DoctorSqliteMaintenanceLockUnavailableError ... holder 10576 ...
    //   last renewed 5396837 s ago（约 62 天前的陈旧 Gateway 锁）
    // 我直接手敲 `openclaw agent --local --agent main -m "..."` 也 exit=1，
    // 与面板、网关、本次改动都无关 —— 它的锁在 ~/.openclaw/tmp/，是机器级状态。
    // 判据必须是「它自己起不来」，不能写成「只要失败就跳过」，否则真的回归会被吞掉：
    //   - 必须带 exit 码（非 0/非 TIMEOUT）
    //   - 且命中它自己的环境故障关键字
    //   - 且网关一次都没被命中（delta=0：证明请求根本没发出来）
    const selfBroken = /cannot verify Gateway ownership|recover-lock|require backed-up migration custody|DoctorSqliteMaintenanceLockUnavailableError/i
    const before = (await gwStats()).total || 0

    // 用**面板真实注入的**环境变量启动（不再手写副本）
    let panel
    try {
      panel = await buildPanelEnv(c.id, MODEL)
    } catch (e) {
      sk(`${c.id} 跳过`, e.message)
      continue
    }
    ok(true, `${c.id} 采用面板注入的 ${panel.applied.length} 个环境变量`, '')

    // 环境变量必须真的指向本面板（否则 CLI 可能直连外部服务却"看起来成功"）
    const pointsToPanel = [
      panel.env.OPENAI_BASE_URL, panel.env.ANTHROPIC_BASE_URL,
      panel.env.GOOGLE_GEMINI_BASE_URL, panel.env.FUSION_GATEWAY
    ].filter(Boolean).every(u => String(u).startsWith(BASE))
    ok(pointsToPanel, `${c.id} 注入地址指向本面板`, `OPENAI=${panel.env.OPENAI_BASE_URL || '-'}`)

    const r = await run(c.cmd, c.args, panel.env, { stdinText: 'reply with the token\n' })
    const after = (await gwStats()).total || 0
    const delta = after - before
    const text = r.out + '\n' + r.err

    if (notFound(text)) { sk(`${c.id} 跳过`, '命令未安装'); continue }

    // 它自己的运行环境坏了（陈旧锁 / 未跑 doctor --fix）→ SKIP，并把原始原因打出来。
    if (r.code !== 0 && delta === 0 && selfBroken.test(text)) {
      sk(`${c.id} 跳过`, `Agent 自身环境不可用（与面板无关）：${(text.match(selfBroken) || [''])[0]}`)
      continue
    }

    ok(text.includes(MARK),
      `${c.id} 拿到桩上游回答`,
      `exit=${r.code} 命中=${delta} 输出=${JSON.stringify(r.out.trim().slice(0, 60))}`)
    ok(delta > 0, `${c.id} 请求确实经过面板网关`, `网关命中 +${delta}`)
    if (!text.includes(MARK)) {
      console.log('     stderr:', r.err.trim().slice(0, 300).replace(/\n/g, ' '))
    }
  }

  // ---------- 例外确认 ----------
  console.log('\n== 例外确认 ==')
  {
    // v2.5：不再有需要 Google OAuth 的 Agent；所有内置 Agent 都必须接网关
    const list = (await api('/api/agents')).json || []
    ok(!list.some(a => a.id === 'antigravity'),
      '清单里已无需要 Google 登录的 antigravity 条目')
    const dg = await api('/api/agents/fusion/diagnose')
    const items = dg.json?.items || []
    ok(items.some(i => i.key === 'login' && i.status === 'ok'),
      '内置 Agent 的诊断标注「无需登录」')
    const dd = await api('/api/agents/dsh/config')
    ok((dd.json?.plan || dd.json || {}).manual === true,
      'dsh 明确声明需手动配置（不谎称自动写入）')
  }
} finally {
  await restore()
  stub.close()
}

console.log(`\n合计：PASS ${pass} / FAIL ${fail} / SKIP ${skip}`)
process.exit(fail === 0 ? 0 : 1)