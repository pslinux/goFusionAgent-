// 修复端到端验证（快速版）：改坏配置 → 诊断 → 修复（不触发深度实测）→ 断言恢复
// 说明：repair 内部会做一次深度复测，若该 Agent 未安装或很慢会拖长时间。
// 这里选一个已安装的 JSON 配置型 Agent，并通过环境变量控制。
import fs from 'node:fs'

const BASE = process.env.BASE || 'http://127.0.0.1:8890'
// 默认开启登录后，脚本内的请求需要带会话 cookie（见 _auth.mjs）
import { installAuthFetch } from './_auth.mjs'
await installAuthFetch()
const AGENT = process.env.AGENT || 'claude-code'
let pass = 0, fail = 0
const fails = []
const ok = (c, n, d = '') => {
  if (c) { pass++; console.log(`  ✓ ${n}`) } else { fail++; fails.push(n + (d ? ' :: ' + d : '')); console.log(`  ✗ ${n} ${d}`) }
}

const j = async (u, init) => {
  const r = await fetch(BASE + u, init)
  let b = null
  try { b = await r.json() } catch { b = null }
  return { status: r.status, body: b }
}

console.log(`== 修复验证：${AGENT} ==`)
const plan = (await j(`/api/agents/${AGENT}/config`)).body
if (!plan || !plan.path || plan.manual) { console.log('跳过：该 Agent 无自动可写配置'); process.exit(0) }
console.log(`配置文件: ${plan.path} (${plan.kind})`)

const orig = fs.existsSync(plan.path) ? fs.readFileSync(plan.path, 'utf8') : null

try {
  // 写入「坏」配置：指向别家网关，并保留一个自定义键用于验证合并
  const broken = plan.kind === 'json'
    ? JSON.stringify({
        env: {
          ANTHROPIC_BASE_URL: 'http://127.0.0.1:23333',
          ANTHROPIC_AUTH_TOKEN: 'cs-sk-broken',
          ANTHROPIC_API_KEY: 'cs-sk-broken',
          ANTHROPIC_MODEL: 'wrong-model'
        },
        e2eSurvive: 'yes'
      }, null, 2)
    : plan.kind === 'toml'
      ? `model = "wrong-model"\nmodel_provider = "fusion"\n\n[model_providers.fusion]\nname = "broken"\nbase_url = "http://127.0.0.1:23333/v1"\n\n[e2e_survive]\nkeep = "yes"\n`
      : `ANTHROPIC_BASE_URL=http://127.0.0.1:23333\nANTHROPIC_AUTH_TOKEN=cs-sk-broken\n# e2e survive comment\n`
  fs.writeFileSync(plan.path, broken, 'utf8')

  const diag1 = (await j(`/api/agents/${AGENT}/diagnose`)).body
  const cfg1 = (diag1.items || []).find(i => i.key === 'config')
  ok(!!diag1, '诊断返回')
  ok(cfg1 && cfg1.status !== 'ok', `坏配置被诊断发现（config=${cfg1?.status}）`, cfg1?.detail)

  // 修复本身不触发深度实测以外的额外成本；claude 的实测约 8-22 秒。
  // 耗时的真实构成：浅诊断 + 修配置（毫秒级）+ 一次深度复测（含 1 次 smoke）。
  // smoke 冷启动最坏会吃满 120 秒超时，所以上限给 200 秒；
  // 超过它基本只可能是「触发了联网重装」，这一条同时由下面的 ms 断言兜住。
  const t0 = Date.now()
  const rep = (await j(`/api/agents/${AGENT}/repair`, { method: 'POST' })).body
  const cost = Math.round((Date.now() - t0) / 1000)
  ok(!!rep && Array.isArray(rep.steps), '修复返回步骤')
  ok(cost < 200, `修复耗时合理（${cost}s < 200s，未触发联网重装）`)
  console.log(`  摘要: ${rep.summary}  (${cost}s)`)
  for (const s of rep.steps || []) {
    console.log(`   · ${s.ok ? '✓' : '✕'} ${s.label} — ${String(s.detail).split('\n')[0].slice(0, 90)}`)
  }

  const upgradeStep = (rep.steps || []).find(s => s.action === 'upgrade')
  ok(!!upgradeStep, '有「按需升级」步骤')
  ok(upgradeStep && /复测已通过|按需升级/.test(upgradeStep.label), '升级是按需而非无条件', upgradeStep?.label)
  // 关键：升级步骤必须「没有任何改动」。若它真的跑了 npm/mise，
  // 会联网改用户环境——这是用户最不能接受的行为。
  // 只断言耗时不严（`mise upgrade` 命中缓存时 4 秒就返回，会假通过）；
  // 因此再加上 changed 与 detail 内容双向确认。
  ok(upgradeStep && upgradeStep.changed !== true,
    `升级步骤未改动环境（changed=${upgradeStep?.changed}）`,
    String(upgradeStep?.detail || '').slice(0, 120))
  ok(/复测已通过|无需升级|没有可升级/.test(String(upgradeStep?.detail || '')),
    '升级步骤说明「不需要升级」', String(upgradeStep?.detail || '').slice(0, 120))

  const after = fs.readFileSync(plan.path, 'utf8')
  ok(!after.includes('23333'), '不再指向 23333')
  ok(after.includes('8890'), '指回本面板 8890')
  ok(after.includes('e2eSurvive') || after.includes('e2e_survive') || after.includes('e2e survive comment'),
    '用户自定义内容被保留（合并而非覆盖）')
  ok(fs.existsSync(plan.path + '.bak'), '生成 .bak 备份')

  const diag2 = (await j(`/api/agents/${AGENT}/diagnose`)).body
  const cfg2 = (diag2.items || []).find(i => i.key === 'config')
  ok(cfg2 && cfg2.status === 'ok', `修复后配置合法（${cfg2?.status}）`)

  const audit = (await j('/api/audit?action=agent.repair&limit=3')).body
  ok((audit.items || []).length > 0, '审计记录了 agent.repair')
} finally {
  if (orig !== null) fs.writeFileSync(plan.path, orig, 'utf8')
  try { fs.unlinkSync(plan.path + '.bak') } catch (e) {}
  console.log('已还原原始配置')
}

console.log(`\n合计：PASS ${pass} / FAIL ${fail}`)
if (fail) { console.log('\n失败项：'); fails.forEach(f => console.log('  ✗ ' + f)); process.exit(1) }