// 端到端验证：真实调用各 CLI，检查网关是否被命中
import { spawn } from 'node:child_process'
import path from 'node:path'

const BASE = process.env.BASE || 'http://127.0.0.1:8890'
const CWD = process.env.CWD_DIR || 'D:\\coding\\融合Agent\\scratch\\tomltest'

async function stats() {
  const r = await fetch(BASE + '/api/gateway/stats')
  return await r.json()
}

function run(cmd, args, timeoutMs = 90000, extraEnv = {}) {
  return new Promise((resolve) => {
    const env = {
      ...process.env,
      // 面板注入的变量（模拟终端环境）
      OPENAI_BASE_URL: BASE + '/v1',
      OPENAI_API_BASE: BASE + '/v1',
      OPENAI_API_KEY: 'fusion-local',
      ANTHROPIC_BASE_URL: BASE,
      ANTHROPIC_AUTH_TOKEN: 'fusion-local',
      ANTHROPIC_API_KEY: 'fusion-local',
      GOOGLE_GEMINI_BASE_URL: BASE,
      GOOGLE_GENAI_BASE_URL: BASE,
      GEMINI_API_KEY: 'fusion-local',
      ...extraEnv,
    }
    delete env.GOOGLE_API_KEY
    // Windows 下 .ps1/.cmd 需要 shell；用引号包住每个含空格的参数，避免被拆开
    const line = [cmd, ...args.map((a) => (/[\s"]/.test(a) ? `"${a.replace(/"/g, '\\"')}"` : a))].join(' ')
    // stdin 用 'ignore'（Windows 下的 NUL），否则部分 CLI 会一直等输入而挂住
    const p = spawn(line, { cwd: CWD, env, shell: true, stdio: ['ignore', 'pipe', 'pipe'] })
    let out = ''
    let err = ''
    const timer = setTimeout(() => {
      try { p.kill() } catch {}
      resolve({ code: 'TIMEOUT', out, err })
    }, timeoutMs)
    p.stdout.on('data', (d) => { out += d })
    p.stderr.on('data', (d) => { err += d })
    p.on('error', (e) => { clearTimeout(timer); resolve({ code: 'ERR', out, err: err + e.message }) })
    p.on('close', (c) => { clearTimeout(timer); resolve({ code: c, out, err }) })
  })
}

const which = process.argv[2]

if (which === 'pi') {
  const before = await stats()
  const r = await run('pi', ['--provider', 'fusion', '--model', 'deepseek-v4-flash', '--no-session', '-p', 'say OK and nothing else'], 90000)
  const after = await stats()
  console.log(`exit=${r.code} hits=${after.total - before.total}`)
  console.log('OUT:', r.out.trim().slice(0, 300))
  console.log('ERR:', r.err.trim().slice(0, 500))
}

if (which === 'kimi') {
  const before = await stats()
  const r = await run('kimi', ['-p', 'say OK and nothing else'], 90000)
  const after = await stats()
  console.log(`exit=${r.code} hits=${after.total - before.total}`)
  console.log('OUT:', r.out.trim().slice(0, 300))
  console.log('ERR:', r.err.trim().slice(0, 500))
}

if (which === 'opencode') {
  const before = await stats()
  const r = await run('opencode', ['run', 'say OK and nothing else'], 90000)
  const after = await stats()
  console.log(`exit=${r.code} hits=${after.total - before.total}`)
  console.log('OUT:', r.out.trim().slice(0, 300))
  console.log('ERR:', r.err.trim().slice(0, 500))
}

if (which === 'claude') {
  const before = await stats()
  const r = await run('claude', ['-p', 'say OK and nothing else'], 90000)
  const after = await stats()
  console.log(`exit=${r.code} hits=${after.total - before.total}`)
  console.log('OUT:', r.out.trim().slice(0, 300))
  console.log('ERR:', r.err.trim().slice(0, 500))
}

if (which === 'codex') {
  const before = await stats()
  const r = await run('codex', ['exec', '--skip-git-repo-check', '-c', 'model_provider=fusion', 'say OK and nothing else'], 120000)
  const after = await stats()
  console.log(`exit=${r.code} hits=${after.total - before.total}`)
  console.log('OUT:', r.out.trim().slice(0, 400))
  console.log('ERR:', r.err.trim().slice(0, 800))
}

if (which === 'gemini') {
  const before = await stats()
  const r = await run('gemini', ['--skip-trust', '-m', 'deepseek-v4-flash', '-p', 'say OK and nothing else'], 90000)
  const after = await stats()
  console.log(`exit=${r.code} hits=${after.total - before.total}`)
  console.log('OUT:', r.out.trim().slice(0, 300))
  console.log('ERR:', r.err.trim().slice(0, 500))
}