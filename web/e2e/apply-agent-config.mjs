const BASE = process.env.BASE || 'http://127.0.0.1:8890'
const ids = (process.env.IDS || 'pi,codex,kimi-code,openclaw,gemini-cli,opencode,claude-code').split(',')

for (const id of ids) {
  const r = await fetch(`${BASE}/api/agents/${id}/config`, { method: 'POST' })
  let j = {}
  try { j = await r.json() } catch { j = { error: 'non-json' } }
  console.log(`${id.padEnd(14)} ${r.status} ${j.written || j.error || ''}`)
}