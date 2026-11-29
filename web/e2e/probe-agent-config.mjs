// 临时探测：逐个 Agent 取配置方案
const BASE = process.env.BASE || 'http://127.0.0.1:8890'
const items = await (await fetch(BASE + '/api/agents')).json()
for (const a of items) {
  const r = await fetch(`${BASE}/api/agents/${a.id}/config`)
  const j = await r.json()
  console.log(`${a.id.padEnd(14)} ${String(r.status).padEnd(4)} kind=${String(j.kind).padEnd(5)} manual=${j.manual ? 'Y' : 'N'} exists=${j.exists ? 'Y' : 'N'} path=${j.path || '-'}`)
}