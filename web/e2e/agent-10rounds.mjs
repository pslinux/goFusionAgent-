// 每个 Agent 连续跑 N 轮真实问答（默认 10 轮），记录成功率/延迟/网关命中增量。
// 用法：
//   node e2e/agent-10rounds.mjs                 # 全部 Agent × 10 轮
//   node e2e/agent-10rounds.mjs --rounds 10
//   node e2e/agent-10rounds.mjs --only claude-code,codex
//   node e2e/agent-10rounds.mjs --skip-slow     # 跳过已知受限的 Agent
import { spawn } from 'node:child_process'
import process from 'node:process'
import { writeFileSync, mkdirSync } from 'node:fs'
import { join } from 'node:path'
import { installAuthFetch, apiJSONRetry } from './_auth.mjs'

const BASE = process.env.BASE || 'http://127.0.0.1:8890'
await installAuthFetch()

const argv = process.argv.slice(2)
const arg = (name, def) => {
  const i = argv.indexOf(name)
  return i >= 0 ? argv[i + 1] : def
}
const ROUNDS = Number(arg('--rounds', '10'))
const ONLY = arg('--only', '') ? arg('--only', '').split(',') : null
const PER_TIMEOUT = Number(arg('--timeout', '180000'))
const OUTDIR = arg('--out', 'D:\\coding\\融合Agent\\scratch\\agent10')

mkdirSync(OUTDIR, { recursive: true })

// 每个 Agent 的调用方式。expect 用来判断「模型真的回了话」。
const CASES = [
  { id: 'fusion', label: 'Fusion Agent（自带）', cmd: '__self__',
    args: ['-p', 'reply with the single word OK'], expect: /\bOK\b/i },
  { id: 'claude-code', label: 'Claude Code', cmd: 'claude',
    args: ['-p', 'reply with the single word OK'], expect: /\bOK\b/i },
  { id: 'codex', label: 'Codex', cmd: 'codex',
    args: ['exec', '--skip-git-repo-check', 'reply with the single word OK'], expect: /\bOK\b/i },
  { id: 'gemini-cli', label: 'Gemini CLI', cmd: 'gemini',
    args: ['--skip-trust', '-m', 'deepseek-v4-flash', '-p', 'reply with the single word OK'], expect: /\bOK\b/i },
  { id: 'opencode', label: 'OpenCode', cmd: 'opencode',
    args: ['run', '--model', 'fusion/deepseek-v4-flash', 'reply with the single word OK'], expect: /\bOK\b/i },
  { id: 'pi', label: 'Pi', cmd: 'pi',
    args: ['--provider', 'fusion', '--model', 'deepseek-v4-flash', '--no-session', '-p', 'reply with the single word OK'], expect: /\bOK\b/i },
  { id: 'kimi-code', label: 'Kimi Code', cmd: 'kimi',
    args: ['-p', 'reply with the single word OK'], expect: /\bOK\b/i },
  { id: 'hermes', label: 'Hermes', cmd: 'hermes',
    args: ['-z', 'reply with the single word OK', '--cli'], expect: /\bOK\b/i },
  { id: 'openclaw', label: 'OpenClaw', cmd: 'openclaw',
    // 新版本在 mise shims 下；用 shim 绝对路径避免 PATH 抢占旧版。
    // 注意用 -m/--message 短选项：长选项后接中文/多词句子时，
    // 经 shell 拼接容易被拆成多个参数（实测报 `no command "with"`）。
    args: ['agent', '--local', '-m', 'reply with the single word OK'],
    expect: /\bOK\b/i, useShim: true },
]

// 用面板的真实注入集，而不是手写副本（见 decisions D-128）。
// 压测要证明「用户点开终端时能跑通」，就必须用面板自己算出来的变量。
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
  for (const v of j.vars || []) env[v.key] = v.masked ? 'fusion-local' : (v.value ?? '')
  return env
}

async function stats() {
  // 采样失败会让「网关命中」判定失真（hits=-1），因此：
  //  1) 用 apiJSONRetry：遇到 401（会话被别的测试吊销）自动重登
  //  2) 失败重试 4 次，仍失败才返回 -1
  for (let attempt = 0; attempt < 4; attempt++) {
    const { status, body } = await apiJSONRetry('/api/gateway/stats')
    if (status === 200 && body && typeof body.total === 'number') return body
    if (attempt === 3) {
      console.error('  [stats] 采样失败: status=' + status)
      return { total: -1 }
    }
    await new Promise((res) => setTimeout(res, 300))
  }
  return { total: -1 }
}

function resolveCmd(c) {
  if (c.useShim) {
    // openclaw 的新版在 mise shims 下；优先用它
    const shim = process.env.OPENCLAW_SHIM ||
      (process.env.OPENCLAW_EXE || 'openclaw')
    return shim
  }
  if (c.cmd === '__self__') {
    return process.env.FUSION_BIN || 'D:\\coding\\融合Agent\\fusionagent.exe'
  }
  return c.cmd
}

function runOnce(c) {
  return new Promise((resolve) => {
    const real = resolveCmd(c)

    // __self__ 需要 `agent` 子命令
    const fullArgs = c.cmd === '__self__' ? ['agent', ...c.args] : c.args
    const line = [real, ...fullArgs.map((a) => (/[\s"]/.test(a) ? `"${a.replace(/"/g, '\\"')}"` : a))].join(' ')

    const env = c.env
    const t0 = Date.now()
    const p = spawn(line, { cwd: 'D:\\coding\\融合Agent', env, shell: true, stdio: ['pipe', 'pipe', 'pipe'] })
    let out = ''
    let err = ''
    let done = false
    const finish = (code) => {
      if (done) return
      done = true
      clearTimeout(timer)
      resolve({ code, out, err, ms: Date.now() - t0 })
    }
    const timer = setTimeout(() => {
      try { p.kill() } catch {}
      finish('TIMEOUT')
    }, PER_TIMEOUT)
    p.stdout.on('data', (d) => { out += d })
    p.stderr.on('data', (d) => { err += d })
    p.on('error', (e) => { err += e.message; finish('ERR') })
    p.on('close', (code) => finish(code))
    // 部分 CLI 会读 stdin 并无限等待（codex: "Reading additional input from stdin..."）
    try { p.stdin.end() } catch { /* 忽略 */ }
  })
}

const pad = (s, n) => String(s ?? '').padEnd(n).slice(0, n)
const padL = (s, n) => String(s ?? '').padStart(n)

// 让日志即时落盘：Node 的输出默认按行缓冲，长跑时看不到进度。
// 这里显式写 stdout 并保证每行 flush（Windows 下尤其明显）。
const say = (...args) => {
  const line = args.join(' ')
  process.stdout.write(line + '\n')
  if (process.stdout._handle && process.stdout._handle.setBlocking) {
    try { process.stdout._handle.setBlocking(true) } catch {}
  }
}

const summary = []
let totalPass = 0
let totalFail = 0
let totalSkip = 0

console.log(`== Agent ${ROUNDS} 轮压测（命中统计来自 /api/gateway/stats）==\n`)

for (const c of CASES) {
  if (ONLY && !ONLY.includes(c.id)) continue

  console.log(`--- ${c.label} (${c.id}) ---`)
  const rounds = []
  let skipThis = false

  for (let i = 1; i <= ROUNDS; i++) {
    const before = await stats()
    // 每轮都用面板真实注入的环境变量（见 decisions D-128）
    let cEnv
    try {
      cEnv = await panelEnv(c.id || c.cmd || 'fusion')
    } catch (e) {
      say(`  ⊘ ${c.label} 跳过：${e.message}`)
      skipThis = true
      break
    }
    const r = await runOnce({ ...c, env: cEnv })
    const after = await stats()
    const hits = (after.total >= 0 && before.total >= 0) ? after.total - before.total : -1

    const text = r.out + '\n' + r.err
    const notFound = /not recognized|不是内部或外部命令|command not found|ENOENT/i.test(text)
    if (i === 1 && notFound) {
      skipThis = true
      console.log('  SKIP  未安装')
      break
    }

    const replyOk = c.expect.test(r.out)
    // 命中数允许 >=1；某些 Agent 内部可能重试多次
    const hitOk = hits >= 1

    // 退出码判定要区分两种情况：
    //  - 真正的失败（没回复 / 没命中 / 显式报错）
    //  - 「回复成功但收尾时有告警」：openclaw 会在插件清理阶段打印
    //    "Plugin xxx cleanup failed" 并返回 exit=1，但模型回答已经产出。
    //    这类收尾告警不能算 Agent 不可用，否则会把可用工具误判为坏。
    const cleanupOnly = /Plugin .* cleanup failed|cleanup remains pending|did not settle|Prepared plugin generation cleanup failed/i.test(r.err)
    const codeOk = r.code === 0 || (replyOk && hitOk && cleanupOnly)

    const ok = replyOk && hitOk && codeOk

    rounds.push({ round: i, ok, hits, ms: r.ms, code: r.code, replyOk, hitOk })
    const tag = ok ? 'PASS' : 'FAIL'
    console.log(`  ${padL(i, 2)}/${ROUNDS}  ${tag}  hits=${padL(hits, 2)}  ${padL(r.ms, 6)}ms  exit=${r.code}`)
    if (!ok) {
      console.log('        reply=' + (replyOk ? 'ok' : 'NO') + ' hit=' + (hitOk ? 'ok' : 'NO'))
      console.log('        out: ' + r.out.trim().slice(0, 200).replace(/\n/g, ' | '))
      console.log('        err: ' + r.err.trim().slice(0, 300).replace(/\n/g, ' | '))
    }
  }

  if (skipThis) {
    totalSkip++
    summary.push({ id: c.id, label: c.label, verdict: 'SKIP（未安装）' })
    console.log('')
    continue
  }

  const pass = rounds.filter((x) => x.ok).length
  const fail = rounds.length - pass
  const ms = rounds.map((x) => x.ms)
  const avg = ms.length ? Math.round(ms.reduce((a, b) => a + b, 0) / ms.length) : 0
  const max = ms.length ? Math.max(...ms) : 0
  const min = ms.length ? Math.min(...ms) : 0
  const hitsSum = rounds.reduce((a, b) => a + Math.max(b.hits, 0), 0)

  totalPass += pass
  totalFail += fail
  summary.push({
    id: c.id, label: c.label,
    verdict: fail === 0 ? 'PASS' : 'FAIL',
    pass, fail, rounds: rounds.length,
    avgMs: avg, maxMs: max, minMs: min, hits: hitsSum,
  })
  console.log(`  => ${pass}/${rounds.length} 通过 | 平均 ${avg}ms | 最快 ${min}ms | 最慢 ${max}ms | 命中 ${hitsSum}\n`)
}

console.log('================ 汇总 ================')
console.log(pad('Agent', 24) + pad('结论', 8) + pad('通过', 8) + pad('平均(ms)', 10) + pad('最慢(ms)', 10) + '命中')
console.log('-'.repeat(78))
for (const s of summary) {
  if (s.verdict.startsWith('SKIP')) {
    console.log(pad(s.label, 24) + pad('SKIP', 8))
    continue
  }
  console.log(pad(s.label, 24) + pad(s.verdict, 8) + pad(`${s.pass}/${s.rounds}`, 8) +
    pad(s.avgMs, 10) + pad(s.maxMs, 10) + s.hits)
}
console.log('-'.repeat(78))
console.log(`合计：PASS ${totalPass} / FAIL ${totalFail} / SKIP ${totalSkip} 个 Agent`)

const report = {
  at: new Date().toISOString(),
  rounds: ROUNDS,
  base: BASE,
  summary,
  totalPass, totalFail, totalSkip,
}
writeFileSync(join(OUTDIR, 'agent-10rounds.json'), JSON.stringify(report, null, 2), 'utf8')
console.log('\n报告：' + join(OUTDIR, 'agent-10rounds.json'))

if (totalFail > 0) process.exit(1)