// 验证「Antigravity 能力吸收」：agy 1.5.10 的功能由内置 Fusion Agent 承载，
// 且完全不依赖 Google 登录 / OAuth。
//
// 这个套件替代了 v2.4 的 antigravity-suite（当时断言「清单里有 agy 条目」）。
// 用户明确要求去掉需要 Google 登录验证的功能，因此现在的断言口径是：
//   - 清单里不再有需要 OAuth 的 antigravity
//   - 免登录变体 antigravity-key 仍在，且注入网关
//   - 内置 Agent 暴露了 agy 的全套能力（模式/工具/会话/斜杠命令）
//   - 诊断里没有任何「需要登录」的失败项
const B = process.env.BASE || 'http://127.0.0.1:8890'
import { installAuthFetch } from './_auth.mjs'
await installAuthFetch()

let pass = 0, fail = 0
const ok = (c, n, d = '') => { if (c) { pass++; console.log(`  ✓ ${n}`) } else { fail++; console.log(`  ✗ ${n} ${d}`) } }
const j = async (p) => (await fetch(B + p)).json()

console.log('== 清单：不再有需要 Google 登录的条目 ==')
const agents = await j('/api/agents')
ok(Array.isArray(agents), '/api/agents 返回数组')
const ag = agents.find(x => x.id === 'antigravity')
ok(!ag, 'antigravity（需 Google OAuth）已从清单移除', ag ? `仍存在：${ag.command}` : '')
const key = agents.find(x => x.id === 'antigravity-key')
ok(!!key, 'antigravity-key（免登录·走网关）在清单中')
if (key) {
  ok(key.command === 'gemini', `底命令为 gemini（实际 ${key.command}）`)
  ok(key.builtin === true, '标记为内置')
}

console.log('== 内置 Agent 吸收 agy 能力 ==')
const st = await j('/api/agent/state')
ok(!!st.sessionId, '会话可用', st.sessionId)
ok((st.modes || []).length === 5, '五种执行模式', `modes=${(st.modes || []).length}`)
const modeIDs = (st.modes || []).map(m => m.id)
for (const m of ['default', 'accept-edits', 'auto', 'plan', 'yolo']) {
  ok(modeIDs.includes(m), `含模式 ${m}`)
}
ok(Array.isArray(st.commands) && st.commands.length >= 20, '斜杠命令齐备', `${(st.commands || []).length} 个`)
const cmdNames = (st.commands || []).map(c => c.name)
for (const c of ['/model', '/mode', '/session', '/compact', '/checkpoint', '/rewind',
  '/todo', '/skills', '/mcp', '/tasks', '/sandbox', '/allow', '/deny', '/status', '/export']) {
  ok(cmdNames.includes(c), `含命令 ${c}`)
}

console.log('== 工具集（对齐 agy 1.5.10）==')
const tools = await j('/api/agent/tools')
const names = (tools.items || []).map(t => t.name)
const required = [
  'read_file', 'write_file', 'edit_file', 'multi_edit', 'apply_patch',
  'list_dir', 'glob', 'grep', 'run_command',
  'task_list', 'task_output', 'task_kill',
  'todo_write', 'todo_read', 'skill_list', 'skill_view',
  'web_fetch', 'web_search', 'task_agent'
]
for (const n of required) ok(names.includes(n), `含工具 ${n}`)
ok(names.length >= 19, `工具数量 >= 19（实际 ${names.length}）`)

console.log('== 会话管理 ==')
const created = await (await fetch(B + '/api/agent/sessions', {
  method: 'POST', headers: { 'Content-Type': 'application/json' },
  body: JSON.stringify({ dir: process.cwd(), title: 'e2e-会话' })
})).json()
ok(!!created.sessionId, '可新建会话', created.sessionId)
const sid = created.sessionId
const list = await j('/api/agent/sessions')
ok((list.items || []).some(x => x.id === sid), '会话出现在列表里')
const detail = await j('/api/agent/sessions/' + sid)
ok(detail.sessionId === sid, '可读取会话详情')
const renamed = await (await fetch(B + '/api/agent/sessions/' + sid + '/rename', {
  method: 'POST', headers: { 'Content-Type': 'application/json' },
  body: JSON.stringify({ title: '改过的名字' })
})).json()
ok(renamed.title === '改过的名字', '可重命名')
const cp = await (await fetch(B + '/api/agent/sessions/' + sid + '/checkpoint', {
  method: 'POST', headers: { 'Content-Type': 'application/json' },
  body: JSON.stringify({ label: 'e2e 检查点' })
})).json()
ok((cp.checkpoints || []).length >= 1, '可打检查点')
const rw = await (await fetch(B + '/api/agent/sessions/' + sid + '/rewind', {
  method: 'POST', headers: { 'Content-Type': 'application/json' },
  body: JSON.stringify({ index: 0 })
})).json()
ok(Array.isArray(rw.messages), '可回退到检查点')
const exported = await j('/api/agent/sessions/' + sid + '/export?format=md')
ok(typeof exported.content === 'string' && exported.content.includes('会话：'), '可导出 Markdown')
const fork = await (await fetch(B + '/api/agent/sessions/' + sid + '/fork', { method: 'POST' })).json()
ok(!!fork.sessionId && fork.sessionId !== sid, '可分叉会话', fork.sessionId)
await fetch(B + '/api/agent/sessions/' + fork.sessionId, { method: 'DELETE' })
const removed = await fetch(B + '/api/agent/sessions/' + sid, { method: 'DELETE' })
ok(removed.status === 200, '可删除会话')

console.log('== 斜杠命令（服务端执行）==')
const slash = async (line) => (await (await fetch(B + '/api/agent/slash', {
  method: 'POST', headers: { 'Content-Type': 'application/json' },
  body: JSON.stringify({ line })
})).json())
const m = await slash('/model')
ok(/当前模型/.test(m.output || ''), '/model 返回当前模型')
const md = await slash('/mode auto')
ok(/auto/.test(md.output || ''), '/mode 可切换')
const bad = await slash('/mode 胡说')
ok(!!bad.error, '非法模式给出错误')
const h = await slash('/help')
ok(/\/compact/.test(h.output || ''), '/help 列出命令')

console.log('== 诊断：无登录要求 ==')
const dg = await j('/api/agents/fusion/diagnose')
ok(!!dg.verdict, `诊断结论：${dg.verdict}`)
const login = (dg.items || []).find(i => i.key === 'login')
ok(login && login.status === 'ok', `登录项为 ok（${login?.status}）`)
ok(login && /无需/.test(login.detail || ''), `说明「无需登录」（${login?.detail}）`)
const gw = (dg.items || []).find(i => i.key === 'gateway')
ok(gw && gw.status === 'ok', `网关项为 ok（${gw?.status}）`)

console.log('== 前端产物包含新页面 ==')
{
  const idx = await fetch(B + '/')
  const html = await idx.text()
  const mm = html.match(/assets\/index-[A-Za-z0-9_-]+\.js/)
  if (mm) {
    const js = await (await fetch(B + '/' + mm[0])).text()
    ok(js.includes('data-view="chat"') || js.includes('对话'), '产物含「对话」入口')
    ok(js.includes('Fusion Agent'), '产物含 Fusion Agent 品牌')
  } else {
    ok(false, '未能定位前端 bundle')
  }
}

console.log(`\n合计：PASS ${pass} / FAIL ${fail}`)
process.exit(fail ? 1 : 0)