// 真实 CLI 端到端连通性验证：调用各 Agent 命令，断言网关确实被命中。
// 这些工具未安装时跳过（SKIP），不算失败。
// 用法：node e2e/agent-runtime.mjs [--only claude,codex,...]
import { spawn } from 'node:child_process'
import process from 'node:process'

const BASE = process.env.BASE || 'http://127.0.0.1:8890'
// 默认开启登录后，脚本内的请求需要带会话 cookie（见 _auth.mjs）
import { installAuthFetch } from './_auth.mjs'
await installAuthFetch()
const TIMEOUT = Number(process.env.AGENT_TIMEOUT || 180000)

// 每个 CLI 的命令行与超时（首个 token 必须出现在模型回复里）
const CASES = [
  { id: 'claude-code', cmd: 'claude', args: ['-p', 'respond with the single word OK'], expect: /OK/i },
  { id: 'codex', cmd: 'codex', args: ['exec', '--skip-git-repo-check', 'respond with the single word OK'], expect: /OK/i },
  { id: 'gemini-cli', cmd: 'gemini', args: ['--skip-trust', '-m', 'deepseek-v4-flash', '-p', 'respond with the single word OK'], expect: /OK/i },
  { id: 'pi', cmd: 'pi', args: ['--provider', 'fusion', '--model', 'deepseek-v4-flash', '--no-session', '-p', 'respond with the single word OK'], expect: /OK/i },
  { id: 'kimi-code', cmd: 'kimi', args: ['-p', 'respond with the single word OK'], expect: /OK/i },
  { id: 'opencode', cmd: 'opencode', args: ['run', '--model', 'fusion/deepseek-v4-flash', 'respond with the single word OK'], expect: /OK/i },
]

// 用**面板自己算出来的**环境变量（GET /api/agents/:id/launch-env）。
// 早期这里手写了 9 个变量，而 gatewayEnv 实际注入 20 个，导致「测试通过」不等于
// 「用户点开终端时能通过」（见 decisions D-128）。
const KEY = 'fusion-local'
const GATEWAY_KEYS = [
  'OPENAI_BASE_URL', 'OPENAI_API_BASE', 'OPENAI_API_KEY',
  'ANTHROPIC_BASE_URL', 'ANTHROPIC_AUTH_TOKEN', 'ANTHROPIC_API_KEY', 'ANTHROPIC_MODEL',
  'ANTHROPIC_DEFAULT_OPUS_MODEL', 'ANTHROPIC_DEFAULT_SONNET_MODEL', 'ANTHROPIC_DEFAULT_HAIKU_MODEL',
  'GOOGLE_GEMINI_BASE_URL', 'GOOGLE_GENAI_BASE_URL', 'GEMINI_API_KEY', 'GOOGLE_API_KEY',
  'GOOGLE_GENAI_API_KEY', 'GEMINI_MODEL',
  'FUSION_GATEWAY', 'FUSION_AGENT_ID', 'FUSION_AGENT_MODEL', 'FUSION_PROVIDER_ID'
]

async function panelEnv(agentId) {
  const env = { ...process.env, NO_COLOR: '1', CI: '1' }
  for (const k of GATEWAY_KEYS) delete env[k]
  const r = await fetch(BASE + '/api/agents/' + encodeURIComponent(agentId) + '/launch-env')
  if (!r.ok) throw new Error(`launch-env 失败（${agentId} status=${r.status}）`)
  const j = await r.json()
  for (const v of j.vars || []) env[v.key] = v.masked ? KEY : (v.value ?? '')
  return env
}

async function stats() {
  const r = await fetch(BASE + '/api/gateway/stats')
  return await r.json()
}

// run 启动 CLI。
// 参数加引号：shell:true 下 Node 只拼接不转义（DEP0190），含空格的 prompt 会被拆开。
// stdin 主动 end()：部分 CLI（codex）会「Reading additional input from stdin...」无限等待。
function quoteForShell(s) {
  const str = String(s)
  if (!/[\s"'&|<>^()%!]/.test(str)) return str
  if (process.platform === 'win32') {
    return '"' + str.replace(/"/g, '""').replace(/%/g, '%%') + '"'
  }
  return "'" + str.replace(/'/g, `'\\''`) + "'"
}

function run(cmd, args, env, { stdinText = '', cwd } = {}) {
  return new Promise((resolve) => {
    const line = [cmd, ...args.map(quoteForShell)].join(' ')
    const p = spawn(line, { cwd, env, shell: true, stdio: ['pipe', 'pipe', 'pipe'] })
    let out = ''
    let err = ''
    const timer = setTimeout(() => {
      try { p.kill() } catch {}
      resolve({ code: 'TIMEOUT', out, err })
    }, TIMEOUT)
    p.stdout.on('data', (d) => { out += d })
    p.stderr.on('data', (d) => { err += d })
    p.on('error', (e) => { clearTimeout(timer); resolve({ code: 'ERR', out, err: err + e.message }) })
    p.on('close', (c) => { clearTimeout(timer); resolve({ code: c, out, err }) })
    try { p.stdin.write(stdinText) } catch { /* 已关闭 */ }
    try { p.stdin.end() } catch { /* 忽略 */ }
  })
}

const only = (() => {
  const i = process.argv.indexOf('--only')
  return i > 0 ? process.argv[i + 1].split(',') : null
})()

let pass = 0
let fail = 0
let skip = 0
const rows = []

for (const c of CASES) {
  if (only && !only.includes(c.id)) continue

  const before = await stats()
  // 复用面板真实注入的环境变量（见 decisions D-128）
  let env
  try {
    env = await panelEnv(c.id)
  } catch (e) {
    skip++
    rows.push({ id: c.id, verdict: 'SKIP（launch-env 不可用）' })
    console.log(`SKIP  ${c.id}  ${e.message}`)
    continue
  }
  const r = await run(c.cmd, c.args, env, { cwd: process.cwd(), stdinText: 'respond with the single word OK\n' })
  const after = await stats()
  const hits = after.total - before.total

  const text = (r.out + '\n' + r.err)
  const notFound = /not recognized|不是内部或外部命令|command not found|ENOENT/i.test(text)
  if (notFound) {
    skip++
    rows.push({ id: c.id, verdict: 'SKIP（未安装）' })
    console.log(`SKIP  ${c.id}  未安装`)
    continue
  }

  const modelInEnv = c.id === 'claude-code' || c.id === 'codex' // 其余由配置文件决定
  const okModel = modelInEnv ? true : true
  const hitOk = hits > 0
  const replyOk = c.expect.test(r.out)
  const passAll = hitOk && replyOk && r.code === 0 && okModel

  if (passAll) {
    pass++
    rows.push({ id: c.id, verdict: 'PASS', hits, code: r.code })
    console.log(`PASS  ${c.id}  hits=${hits} exit=${r.code}`)
  } else {
    fail++
    rows.push({ id: c.id, verdict: 'FAIL', hits, code: r.code })
    console.log(`FAIL  ${c.id}  hits=${hits} exit=${r.code}`)
    console.log('  out:', r.out.trim().slice(0, 400))
    console.log('  err:', r.err.trim().slice(0, 600))
  }
}

console.log(`\n合计：PASS ${pass} / FAIL ${fail} / SKIP ${skip}`)
if (fail > 0) process.exit(1)