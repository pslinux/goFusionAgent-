// 验证方案：Claude Code 的 settings.json env vs 进程环境变量 谁优先
// 用隔离 CLAUDE_CONFIG_DIR 测试四种组合
import { spawn } from 'node:child_process'
import { mkdirSync, writeFileSync } from 'node:fs'
import { join } from 'node:path'

const GW = 'http://127.0.0.1:8890'
const TOKEN = 'fusion-local'
const MODEL = 'deepseek-v4-flash'
const LAB = 'D:\\coding\\融合Agent\\scratch\\claude-probe'

function run(cmd, env, timeoutMs = 90000) {
  return new Promise((resolve) => {
    const p = spawn(cmd, [], { env, cwd: LAB, shell: true, windowsHide: true })
    let out = ''
    const t = setTimeout(() => { try { p.kill() } catch (e) {} }, timeoutMs)
    p.stdout.on('data', d => { out += d.toString() })
    p.stderr.on('data', d => { out += d.toString() })
    p.on('close', code => { clearTimeout(t); resolve({ code, out }) })
  })
}

async function stats() {
  return (await (await fetch(GW + '/api/gateway/stats')).json()).total || 0
}

function prep(dirName, settingsEnv) {
  const dir = join(LAB, dirName)
  mkdirSync(dir, { recursive: true })
  writeFileSync(join(dir, 'settings.json'), JSON.stringify({ env: settingsEnv, includeCoAuthoredBy: false }, null, 2), 'utf8')
  return dir
}

const base = {
  ...process.env,
  ANTHROPIC_BASE_URL: GW,
  ANTHROPIC_AUTH_TOKEN: TOKEN,
  ANTHROPIC_API_KEY: TOKEN,
  ANTHROPIC_MODEL: MODEL,
  ANTHROPIC_DEFAULT_SONNET_MODEL: MODEL,
  ANTHROPIC_DEFAULT_OPUS_MODEL: MODEL,
  ANTHROPIC_DEFAULT_HAIKU_MODEL: MODEL,
  NO_COLOR: '1'
}

async function probe(label, settingsEnv) {
  const dir = prep(label.replace(/[^a-z0-9]/gi, '-'), settingsEnv)
  const before = await stats()
  const r = await run(`claude -p "say OK" < NUL`, { ...base, CLAUDE_CONFIG_DIR: dir })
  const after = await stats()
  const clean = r.out.replace(/\x1b\][^\x07\x1b]*(\x07|\x1b\\)/g, '').replace(/\x1b\[[0-9;?]*[ -/]*[@-~]/g, '').trim()
  console.log(`\n[${label}] exit=${r.code} gatewayHits=${after - before}`)
  console.log('  out:', clean.split(/\r?\n/).filter(Boolean).slice(0, 4).join(' | ').slice(0, 260))
  return { label, hits: after - before, out: clean }
}

mkdirSync(LAB, { recursive: true })

// A: settings.json 的 env 指向 23333（模拟用户现状）—— 预期失败
await probe('A-settings-指向23333', {
  ANTHROPIC_BASE_URL: 'http://127.0.0.1:23333',
  ANTHROPIC_AUTH_TOKEN: 'cs-sk-bogus',
  ANTHROPIC_MODEL: 'e0bbea9e-56ab-4945-99fc-20226955eb2e:deepseek-v4-flash'
})

// B: settings.json 无 env —— 预期走进程环境变量 → 成功
await probe('B-settings-无env', {})

// C: settings.json 的 env 与进程一致（都指向面板）—— 预期成功
await probe('C-settings-同面板', {
  ANTHROPIC_BASE_URL: GW,
  ANTHROPIC_AUTH_TOKEN: TOKEN,
  ANTHROPIC_API_KEY: TOKEN,
  ANTHROPIC_MODEL: MODEL,
  ANTHROPIC_DEFAULT_SONNET_MODEL: MODEL,
  ANTHROPIC_DEFAULT_OPUS_MODEL: MODEL,
  ANTHROPIC_DEFAULT_HAIKU_MODEL: MODEL
})