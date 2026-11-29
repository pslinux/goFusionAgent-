// 验证「Antigravity（免 Google 登录·走网关）」真的能用：
// 用面板注入的真实环境变量启动底层的 gemini CLI，问一句并断言拿到回答。
import { spawn } from 'node:child_process'
import { installAuthFetch } from './_auth.mjs'

const BASE = process.env.BASE || 'http://127.0.0.1:8890'
await installAuthFetch()

const KEY = 'fusion-local'
async function launchEnv(agentId, model) {
  const r = await fetch(`${BASE}/api/agents/${agentId}/launch-env?model=${encodeURIComponent(model)}`)
  if (!r.ok) throw new Error('launch-env ' + r.status)
  const j = await r.json()
  const env = { ...process.env, NO_COLOR: '1', CI: '1' }
  for (const v of j.vars || []) env[v.key] = v.masked ? KEY : (v.value ?? '')
  return { env, meta: j }
}

function quote(s) {
  if (!/[\s"'&|<>^()%!]/.test(s)) return s
  return process.platform === 'win32'
    ? '"' + s.replace(/"/g, '""').replace(/%/g, '%%') + '"'
    : "'" + s.replace(/'/g, `'\\''`) + "'"
}

function run(cmd, args, env, timeoutMs = 120000) {
  return new Promise((resolve) => {
    const line = [cmd, ...args.map(quote)].join(' ')
    const p = spawn(line, { shell: true, env, stdio: ['pipe', 'pipe', 'pipe'] })
    let out = '', err = ''
    const t = setTimeout(() => { try { p.kill() } catch {} ; resolve({ code: 'TIMEOUT', out, err }) }, timeoutMs)
    p.stdout.on('data', d => { out += d })
    p.stderr.on('data', d => { err += d })
    p.on('close', c => { clearTimeout(t); resolve({ code: c, out, err }) })
    p.on('error', e => { clearTimeout(t); resolve({ code: 'ERR', out, err: err + e.message }) })
    try { p.stdin.end() } catch {}
  })
}

const MODEL = 'deepseek-v4-flash'
const { env, meta } = await launchEnv('antigravity-key', MODEL)
console.log(`launch-env: model=${meta.model} skipped=${meta.skipped} vars=${(meta.vars || []).length}`)
console.log(`GEMINI_BASE=${env.GOOGLE_GEMINI_BASE_URL}  GEMINI_KEY=${env.GEMINI_API_KEY ? '已注入' : '缺失'}`)

const before = await (await fetch(BASE + '/api/gateway/stats')).json()
const r = await run('gemini', ['--skip-trust', '-m', MODEL, '-p', 'reply with the single word OK'], env)
const after = await (await fetch(BASE + '/api/gateway/stats')).json()
const hits = (after.total || 0) - (before.total || 0)

const text = r.out + '\n' + r.err
console.log('\n--- 结果 ---')
console.log('exit =', r.code)
console.log('网关命中 =', hits)
console.log('stdout =', JSON.stringify(r.out.trim().slice(0, 120)))
if (!r.out.includes('OK')) console.log('stderr =', r.err.trim().slice(0, 300).replace(/\n/g, ' '))

const okReply = /OK/i.test(r.out)
const okHits = hits > 0
console.log('\n' + (okReply ? '✓' : '✗') + ' 无需 Google 登录即拿到回答')
console.log((okHits ? '✓' : '✗') + ' 请求确实经过面板网关')
process.exit(okReply && okHits ? 0 : 1)