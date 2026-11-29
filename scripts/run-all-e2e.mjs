// 全量 E2E 批量执行器：串行跑 test.bat 编排里的全部套件，汇总结果。
//
// 为什么单独一个脚本：test.bat 还包含 vet / 单测 / 构建，跑一轮十几分钟；
// 迭代期间需要只重跑「E2E 全量」并快速看到「哪个套件挂了、挂了几项」。
import { execFileSync } from 'node:child_process'
import { readdirSync, existsSync } from 'node:fs'
import { join, dirname } from 'node:path'
import { fileURLToPath } from 'node:url'

const __dirname = dirname(fileURLToPath(import.meta.url))
const ROOT = join(__dirname, '..')
const E2E = join(ROOT, 'web', 'e2e')

// 与 test.bat / test.sh 编排一致的顺序（辅助/探针脚本不在其中）
const SUITES = [
  'run-e2e.mjs',
  'gateway-stub.mjs',
  'api-full.mjs',
  'deep-interaction.mjs',
  'component-audit.mjs',
  'terminal-buttons.mjs',
  'file-preview.mjs',
  'artifacts-suite.mjs',
  'preview-v33.mjs',
  'preview-tree-v361.mjs',
  'allowall-suite.mjs',
  'permissions.mjs',
  'tree-suite.mjs',
  'tree-v36.mjs',
  'workspace-suite.mjs',
  'folder-picker-suite.mjs',
  'mkdir-api.mjs',
  'agent-config-api.mjs',
  'v2-api.mjs',
  'v2-ui.mjs',
  'repair-e2e.mjs',
  'security-suite.mjs',
  'security-ui.mjs',
  'antigravity-suite.mjs',
  'repair-agent-suite.mjs',
  'session-audit-suite.mjs',
  'session-turns-live.mjs',
  'login-required.mjs',
  'login-ui.mjs',
  'brand-title-suite.mjs',
  'user-issues-suite.mjs',
  'bind-inherit-ui.mjs',
  'antigravity-noauth.mjs',
  'agent-chat-live.mjs',
  'agent-chat-ui.mjs',
  'session-delete-keepalive.mjs',
  'v271-features.mjs',
  'v28-features.mjs',
  'a11y-audit.mjs',
  'resilience-live.mjs',
  'dedupe-live.mjs',
  'goal-audit.mjs',
  'ia-audit.mjs',
  'v4-steps.mjs',
  'agent-live-stub.mjs'
]

const only = process.argv[2]
const list = only ? SUITES.filter(s => s.includes(only)) : SUITES

const results = []
const t0 = Date.now()
for (const s of list) {
  const p = join(E2E, s)
  if (!existsSync(p)) {
    results.push({ suite: s, ok: false, note: '文件不存在' })
    console.log(`✗ ${s}  文件不存在`)
    continue
  }
  const st = Date.now()
  let ok = true
  let note = ''
  try {
    const out = execFileSync('node', [p], {
      cwd: join(ROOT, 'web'),
      encoding: 'utf8',
      timeout: 8 * 60 * 1000,
      env: { ...process.env }
    })
    // 从输出里抓「合计：PASS n / FAIL m」
    const m = out.match(/PASS\s+(\d+)\s*\/\s*FAIL\s+(\d+)/)
    if (m) note = `PASS ${m[1]} / FAIL ${m[2]}`
    if (m && Number(m[2]) > 0) ok = false
  } catch (e) {
    ok = false
    const m = String(e.stdout || '').match(/PASS\s+(\d+)\s*\/\s*FAIL\s+(\d+)/)
    note = m ? `PASS ${m[1]} / FAIL ${m[2]}` : '异常退出'
    // 抓第一条失败行，便于定位
    const f = String(e.stdout || '').split('\n').find(l => l.includes('✗'))
    if (f) note += ` | ${f.trim().slice(0, 90)}`
  }
  const dur = ((Date.now() - st) / 1000).toFixed(1)
  console.log(`${ok ? '✓' : '✗'} ${s.padEnd(32)} ${dur.padStart(6)}s  ${note}`)
  results.push({ suite: s, ok, note, dur })
}

const bad = results.filter(r => !r.ok)
console.log(`\n套件：${results.length} 个，失败 ${bad.length} 个，总耗时 ${((Date.now() - t0) / 1000).toFixed(0)}s`)
if (bad.length) {
  console.log('\n失败清单：')
  for (const b of bad) console.log(`  - ${b.suite}：${b.note}`)
}
process.exit(bad.length ? 1 : 0)