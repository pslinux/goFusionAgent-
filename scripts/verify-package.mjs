// 包内验收：确认包内能力在**解包后的产物**里真的生效（不是只在源码目录里）。
// 用法：node scripts/verify-package.mjs http://127.0.0.1:8897
// 版本不写死：默认只校验「三段式语义版本」；要钉具体版本时传 FA_VERSION=4.1.1
// （写死过一次后果：包升版后这条永远红，别人就开始习惯性忽略它）。
const BASE = process.argv[2] || 'http://127.0.0.1:8897'
const USER = process.env.FA_USER || 'admin'
const PASS = process.env.FA_PASS || 'Admin123'

let pass = 0, fail = 0
const ok = (c, n, d = '') => { if (c) { pass++; console.log(`  ✓ ${n}${d ? ' — ' + d : ''}`) } else { fail++; console.log(`  ✗ ${n}${d ? ' — ' + d : ''}`) } }

// 登录（首次登录强制改密会拦写操作，所以这里只做读操作 + 允许的写）
let cookie = ''
async function login() {
  const r = await fetch(BASE + '/api/auth/login', {
    method: 'POST', headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ username: USER, password: PASS })
  })
  if (!r.ok) throw new Error(`登录失败 ${r.status}：${(await r.text()).slice(0, 120)}`)
  const body = await r.json().catch(() => ({}))
  const c = (r.headers.getSetCookie?.() || []).find(x => x.startsWith('fa_session='))
  cookie = c ? c.split(';')[0] : ''
  return body
}

// 新解压的包第一次登录会被「强制改密」拦住，连 /thinking 这类写操作都是 403。
// 验收要跑通斜杠命令，就必须先完成改密 —— 这不是绕过安全策略，
// 而是走产品规定的必由路径（旧密码 → 新密码），且改的是本次验收用的临时库。
async function changePasswordIfNeeded() {
  const me = await (await fetch(BASE + '/api/auth/me', { headers: { Cookie: cookie } })).json()
  if (!me.mustChangePassword) return false
  const next = PASS + 'X9!'
  const r = await fetch(BASE + '/api/auth/password', {
    method: 'POST', headers: { 'Content-Type': 'application/json', Cookie: cookie },
    body: JSON.stringify({ oldPassword: PASS, newPassword: next })
  })
  if (!r.ok) throw new Error(`改密失败 ${r.status}：${(await r.text()).slice(0, 160)}`)
  // 改密后旧会话失效，必须重新登录
  await loginWith(next)
  return true
}

async function loginWith(pw) {
  const r = await fetch(BASE + '/api/auth/login', {
    method: 'POST', headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ username: USER, password: pw })
  })
  if (!r.ok) throw new Error(`重新登录失败 ${r.status}`)
  const c = (r.headers.getSetCookie?.() || []).find(x => x.startsWith('fa_session='))
  cookie = c ? c.split(';')[0] : ''
}

await login()
const changed = await changePasswordIfNeeded()
if (changed) console.log('  ℹ 首次登录：已按产品要求完成强制改密（临时库）')
const H = { Cookie: cookie }
const j = async (p) => (await fetch(BASE + p, { headers: H })).json()

console.log('== 版本 ==')
const v = await j('/api/version')
// 版本号不写死：包每次升版都会让它红一次，而它要验的是「解包后的产物能跑、能力在册」。
// 需要钉具体版本时传 FA_VERSION=4.1.1。
const EXPECT = process.env.FA_VERSION || ''
if (EXPECT) ok(v.version === EXPECT, `版本为 ${EXPECT}`, v.version)
else ok(/^\d+\.\d+\.\d+$/.test(String(v.version)), '版本号格式合法', v.version)

console.log('== 内置 Agent 能力（v4.0.0 起）==')
const tools = await j('/api/agent/tools')
const names = (tools.items || []).map(t => t.name)
ok(names.includes('update_steps'), 'update_steps 在册', `${names.length} 个工具`)
ok(names.includes('step_read'), 'step_read 在册')
ok(names.includes('run_workflow'), 'run_workflow 在册')
ok(names.length === 22, `工具数 = 22`, String(names.length))

const st = await j('/api/agent/state')
ok(!!st.steps && typeof st.steps.total === 'number' && Array.isArray(st.steps.checklist),
  'state 带 steps 结构', `total=${st.steps?.total} allDone=${st.steps?.allDone}`)
ok(Array.isArray(st.skillRoots) && st.skillRoots.some(r => r.source === 'agents'),
  '技能来源含 ~/.agents/skills')
const cmds = new Set((st.commands || []).map(c => c.name))
ok(cmds.has('/thinking'), '/thinking 在册')
ok(cmds.has('/steps'), '/steps 在册')
ok(typeof st.showThinking === 'boolean' && typeof st.compactAt === 'string',
  'showThinking / compactAt 字段可读', `showThinking=${st.showThinking} compactAt="${st.compactAt}"`)

console.log('== 前端产物 ==')
const html = await (await fetch(BASE + '/')).text()
const m = html.match(/assets\/index-[A-Za-z0-9_-]+\.(?:js|css)/g) || []
ok(m.length >= 2, `首页引用 ${m.length} 个静态资源`)
for (const f of m.filter(x => x.endsWith('.js'))) {
  const res = await fetch(BASE + '/' + f)
  const js = await res.text()
  ok(res.ok && js.length > 10000, `${f} 可下载且非空`, `${Math.round(js.length / 1024)} KB`)
  ok(js.includes('stepbar') && js.includes('steplist'), '产物含进度条组件')
  // 工具说明是**后端**下发的（tools 接口），不在前端产物里 —— 这里不查 bundle，
  // 只确认前端有「工具面板」这个 UI 锚点，语义边界才不会糊。
  ok(js.includes('工具'), '产物含工具面板入口')
}

console.log('== 内置 Agent 的工具面板与斜杠 ==')
const slash = async (line) => (await fetch(BASE + '/api/agent/slash', {
  method: 'POST', headers: { 'Content-Type': 'application/json', ...H },
  body: JSON.stringify({ sessionId: st.sessionId, line })
})).json()
const t1 = await slash('/thinking')
ok(/思考流/.test(t1.output || ''), '/thinking 可执行', (t1.output || '').slice(0, 40))
const t2 = await slash('/steps')
ok(/步骤清单/.test(t2.output || ''), '/steps 可执行', (t2.output || '').slice(0, 40))

// ---- v4.1.1：版本探测并发 + 15s 缓存（这是「修复要等 4 分半」的真瓶颈） ----
console.log('== v4.1.1 版本探测性能 ==')
const timeIt = async (p) => {
  const t = Date.now()
  const r = await fetch(BASE + p, { headers: H })
  const body = await r.json().catch(() => ({}))
  return { ms: Date.now() - t, ok: r.ok, body }
}
const first = await timeIt('/api/agents/versions')
const second = await timeIt('/api/agents/versions')
const fresh = await timeIt('/api/agents/versions?fresh=1')
ok(first.ok && Array.isArray(first.body.items) && first.body.items.length > 0,
  '版本接口返回条目', `${first.body.items?.length} 个`)
// 串行 spawn 13 个 CLI 在开发机实测 15~32s；并发后 6.1~6.5s。
// 阈值取 25s：既是「并发确实生效」的下界证据，也不会被一台慢机器误伤。
ok(first.ms < 25000, '首次探测 < 25s（并发生效）', `${(first.ms / 1000).toFixed(1)}s`)
ok(second.ms < Math.max(800, first.ms / 2), '命中缓存明显更快', `${second.ms}ms vs ${first.ms}ms`)
ok(fresh.ok && fresh.body.items?.length === first.body.items?.length, '?fresh=1 绕过缓存仍返回全量')

// ---- v4.1.0：设置单入口（前端产物里的锚点，避免再摊成 4 个一级栏目） ----
console.log('== v4.1.0 信息架构锚点 ==')
const html2 = await (await fetch(BASE + '/')).text()
const jsFiles = (html2.match(/assets\/index-[A-Za-z0-9_-]+\.js/g) || [])
let bundle = ''
for (const f of jsFiles) bundle += await (await fetch(BASE + '/' + f)).text()
ok(bundle.includes('open-settings'), '产物含设置入口锚点（data-testid="open-settings"）')
ok(bundle.includes('data-cat') || bundle.includes('set-cat'), '产物含设置分类锚点')
ok(bundle.includes('art-drawer'), '产物含生成物底部抽屉')

console.log(`\n合计：PASS ${pass} / FAIL ${fail}`)
process.exit(fail ? 1 : 0)