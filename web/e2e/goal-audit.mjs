// 全目标功能核对：把用户提过的每条需求变成可执行断言，逐条判定 ✅/⚠️/❌
// 这份脚本是「验收口径」的落地——不只测 API 200，还测「用户能不能用到」。
const BASE = process.env.BASE || 'http://127.0.0.1:8890'
// 默认开启登录后，脚本内的请求需要带会话 cookie（见 _auth.mjs）
import { installAuthFetch } from './_auth.mjs'
import { anonRequest } from './_anon.mjs'
await installAuthFetch()

const rows = []
function rec(req, item, ok, detail = '') {
  rows.push({ req, item, ok, detail })
}

async function j(path, init) {
  const r = await fetch(BASE + path, init)
  let body = null
  try { body = await r.json() } catch { body = null }
  return { status: r.status, body, headers: r.headers }
}
const post = (p, b) => j(p, { method: 'POST', body: JSON.stringify(b || {}) })

// ---------- R1 统一网关 ----------
{
  const v = await j('/api/version')
  rec('R1', '服务运行', v.status === 200, v.body?.version)
  const p = await j('/api/providers')
  const enabled = (p.body?.providers || []).filter(x => x.enabled)
  rec('R1', '有启用的提供方', enabled.length > 0, `${enabled.length} 个`)
  rec('R1', '提供方 Key 不明文回传', (p.body?.providers || []).every(x => !x.apiKey), '')
  // 四协议入口存在（未带令牌应 401 而非 404）
  for (const [name, path] of [
    ['OpenAI chat', '/v1/chat/completions'],
    ['OpenAI Responses', '/v1/responses'],
    ['Anthropic messages', '/v1/messages']
  ]) {
    const r = await fetch(BASE + path, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: '{}' })
    rec('R1', `${name} 入口存在`, r.status === 401 || r.status === 400, `status=${r.status}`)
  }
  const g = await fetch(BASE + '/v1beta/models/gemini-2.5-pro:generateContent', { method: 'POST' })
  rec('R1', 'Gemini 原生入口存在', g.status !== 404, `status=${g.status}`)
  const pre = await fetch(BASE + '/anthropic/v1/messages', { method: 'POST' })
  rec('R1', '/anthropic 前缀兼容', pre.status !== 404, `status=${pre.status}`)
  const st = await j('/api/gateway/stats')
  rec('R1', '网关统计可用', st.status === 200 && typeof st.body?.total === 'number')
}

// ---------- R2 导出 ----------
{
  const md = await post('/api/export/terminal', {
    format: 'md', tabs: [{ title: 't', agent: 'a', dir: 'D:/x', content: 'hello' }]
  })
  rec('R2', '导出 Markdown', md.status === 200 && md.body?.ok, md.body?.filename)
  rec('R2', 'Markdown 含内容指纹', /^FP-[0-9a-f]{6}$/.test(md.body?.fingerprint || ''), md.body?.fingerprint)
  const txt = await post('/api/export/terminal', { format: 'txt', tabs: [{ title: 't', content: 'x' }] })
  rec('R2', '导出纯文本', txt.status === 200 && txt.body?.format === 'txt')
  const json = await post('/api/export/terminal', { format: 'json', tabs: [{ title: 't', content: 'x' }] })
  rec('R2', '导出 JSON', json.status === 200 && json.body?.format === 'json')
  rec('R2', '落盘到 exports/', String(md.body?.path || '').includes('exports'))
  const bad = await post('/api/export/terminal', { format: 'pdf', tabs: [{ title: 't', content: 'x' }] })
  rec('R2', '非法格式被拒', bad.status === 400)
}

// ---------- R3 SQLite + 审计 + 会话 ----------
{
  const db = await j('/api/db/stats')
  rec('R3', 'SQLite 已启用', db.body?.enabled === true)
  rec('R3', 'schema 已迁移', (db.body?.schemaVersion || 0) >= 2, `v${db.body?.schemaVersion}`)
  const a = await j('/api/audit?limit=5')
  rec('R3', '审计可查', a.status === 200 && Array.isArray(a.body?.items))
  rec('R3', '审计有记录', (a.body?.total || 0) > 0, `${a.body?.total} 条`)
  const acts = await j('/api/audit/actions')
  rec('R3', '审计动作聚合', Array.isArray(acts.body?.items))
  const s = await j('/api/sessions?limit=5')
  rec('R3', '会话历史可查', s.status === 200 && Array.isArray(s.body?.items))
  const purge = await post('/api/audit/purge', { days: 3650 })
  rec('R3', '审计保留期清理', purge.status === 200 && purge.body?.ok)
}

// ---------- R4 登录 + 动态码（本轮重点） ----------
{
  const me = await j('/api/auth/me')
  rec('R4', '登录状态接口', me.status === 200 && typeof me.body?.loggedIn === 'boolean')
  rec('R4', '返回 totpBound（决定是否展开动态码）', typeof me.body?.totpBound === 'boolean')
  rec('R4', '返回 mustChangePassword', typeof me.body?.mustChangePassword === 'boolean')
  rec('R4', '返回 recoveryLeft（剩余恢复码）', typeof me.body?.recoveryLeft === 'number', `${me.body?.recoveryLeft}`)

  const st = await j('/api/auth/settings')
  rec('R4', '认证开关可读', st.status === 200 && typeof st.body?.enabled === 'boolean')
  const up = await post('/api/auth/settings', { sessionHours: 72 })
  rec('R4', '认证开关可写', up.status === 200 && up.body?.ok)

  const bad = await post('/api/auth/login', { username: 'admin', password: '__wrong__' })
  rec('R4', '错误密码被拒', bad.status === 401)

  const setup = await post('/api/auth/totp/setup')
  rec('R4', '动态码绑定：生成密钥', setup.status === 200 && !!setup.body?.secret)
  rec('R4', '动态码绑定：二维码内容（otpauth）', String(setup.body?.otpauthUrl || '').startsWith('otpauth://totp/'))
  rec('R4', '动态码参数 RFC6238（30s/6位/SHA1）',
    setup.body?.period === 30 && setup.body?.digits === 6 && setup.body?.algorithm === 'SHA1')
  rec('R4', '动态码绑定：下发恢复码', (setup.body?.recoveryCodes || []).length === 10)

  const bv = await post('/api/auth/totp/verify', { code: '000000' })
  rec('R4', '动态码校验：错误码被拒', bv.status === 401)

  const u = await j('/api/users')
  rec('R4', '账号管理：列表', u.status === 200 && Array.isArray(u.body?.items))
  rec('R4', '账号管理：不泄露哈希/密钥',
    (u.body?.items || []).every(x => x.passwordHash === undefined && x.totpSecret === undefined))

  const fu = await post('/api/auth/forgot', { username: 'admin', recoveryCode: 'x', newPassword: '12345678' })
  rec('R4', '忘记密码：错误恢复码被拒', fu.status === 401)

  const sess = await j('/api/auth/sessions')
  rec('R4', '登录设备列表', sess.status === 200 && Array.isArray(sess.body?.items))
  rec('R4', '设备列表不返回可用令牌', (sess.body?.items || []).every(x => x.token === undefined))
}

// ---------- R5 企业级 + 跨平台 ----------
{
  const r = await fetch(BASE + '/')
  rec('R5', 'CSP 响应头', !!r.headers.get('content-security-policy'))
  rec('R5', 'nosniff', r.headers.get('x-content-type-options') === 'nosniff')
  rec('R5', 'X-Frame-Options', r.headers.get('x-frame-options') === 'SAMEORIGIN')
  rec('R5', 'Referrer-Policy', r.headers.get('referrer-policy') === 'no-referrer')
  const ready = await j('/api/ready')
  rec('R5', '就绪检查', ready.body?.ready === true)
  rec('R5', '就绪检查含 DB', ready.body?.checks?.db?.ok === true)
}

// ---------- R6 版本 + 升级 ----------
{
  const all = await j('/api/agents/versions')
  rec('R6', '批量版本探测', all.status === 200 && (all.body?.items || []).length >= 13,
    `${(all.body?.items || []).length} 个`)
  const inst = (all.body?.items || []).filter(x => x.installed)
  rec('R6', '识别安装来源（manager）', inst.every(x => !!x.manager), inst.map(x => x.manager).join(','))
  rec('R6', '可升级的有升级命令', inst.filter(x => x.canUpgrade).every(x => !!x.upgradeCmd))
  rec('R6', '不可升级的有原因（不静默）', inst.filter(x => !x.canUpgrade).every(x => !!x.note))

  const self = await post('/api/agents/fusion/upgrade')
  rec('R6', '内置 Agent 拒绝升级', self.status === 400)
  const nf = await post('/api/agents/nope/upgrade')
  rec('R6', '未知 Agent 升级 404', nf.status === 404)
}

// ---------- R7 诊断 + 修复 ----------
{
  const d = await j('/api/agents/fusion/diagnose')
  rec('R7', '诊断接口', d.status === 200 && !!d.body?.verdict, d.body?.verdict)
  // 诊断项完整性：用「外部 Agent」验证（内置 fusion 走的是 builtin 分支，项不同）
  const dExt = await j('/api/agents/claude-code/diagnose')
  const keys = (dExt.body?.items || []).map(i => i.key)
  rec('R7', '诊断含 command/version/provider/config/gateway',
    ['command', 'version', 'provider', 'config', 'gateway'].every(k => keys.includes(k)), keys.join(','))
  // 内置 Agent 的检查项（builtin + gateway）
  const dSelf = await j('/api/agents/fusion/diagnose')
  const selfKeys = (dSelf.body?.items || []).map(i => i.key)
  rec('R7', '内置 Agent 诊断走 builtin 分支', selfKeys.includes('builtin'), selfKeys.join(','))

  const dd = await j('/api/agents/claude-code/diagnose')
  rec('R7', '深度诊断可跑', dd.status === 200)
  const rep = await j('/api/agents/nope/repair', { method: 'POST' })
  rec('R7', '未知 Agent 修复 404', rep.status === 404)

  // 修复能识别「配置指向别家网关」
  const rp = await post('/api/agents/fusion/repair')
  rec('R7', '内置 Agent 可修复', rp.status === 200 && Array.isArray(rp.body?.steps))
}

// ---------- R8 默认 Agent ----------
{
  const cfg = await j('/api/config')
  rec('R8', '有 defaultAgentId', !!cfg.body?.defaultAgentId, cfg.body?.defaultAgentId)
  const agents = await j('/api/agents')
  const def = (agents.body || []).find(a => a.id === cfg.body?.defaultAgentId)
  rec('R8', '默认 Agent 真实存在', !!def, def?.name)
  const set = await post('/api/agents/codex/default')
  rec('R8', '可切换默认 Agent', set.status === 200 && set.body?.defaultAgentId === 'codex')
  await post('/api/agents/fusion/default')
}

// ---------- R9 兼容并包 + R10 Antigravity 能力吸收 ----------
{
  const agents = await j('/api/agents')
  const list = agents.body || []
  rec('R9', 'Agent 总数 >= 12', list.length >= 12, `${list.length} 个`)
  rec('R9', '含自研 fusion', list.some(a => a.id === 'fusion' && a.command === '__self__'))
  // v2.5：需要 Google 登录的 agy 条目被移除，能力并入内置 Agent（用户要求）
  rec('R10', '不再有需要 Google 登录的 antigravity', !list.some(a => a.id === 'antigravity'))
  rec('R10', '保留免登录变体 antigravity-key', list.some(a => a.id === 'antigravity-key'))

  const st = await j('/api/agent/state')
  rec('R10', '内置 Agent 有五种执行模式', (st.body?.modes || []).length === 5,
    `modes=${(st.body?.modes || []).length}`)
  rec('R10', '内置 Agent 会话可用', !!st.body?.sessionId, st.body?.sessionId)
  const tl = await j('/api/agent/tools')
  const names = (tl.body?.items || []).map(x => x.name)
  rec('R10', '内置 Agent 工具集覆盖 agy（>=19）', names.length >= 19, `${names.length} 个`)
  rec('R10', '含 apply_patch / multi_edit / task_agent',
    ['apply_patch', 'multi_edit', 'task_agent'].every(n => names.includes(n)))

  const dg = await j('/api/agents/fusion/diagnose')
  const loginItem = (dg.body?.items || []).find(i => i.key === 'login')
  rec('R10', '诊断明确「无需登录」',
    loginItem?.status === 'ok' && /无需/.test(loginItem?.detail || ''), loginItem?.detail)
  const gwItem = (dg.body?.items || []).find(i => i.key === 'gateway')
  rec('R10', '网关项正常（不再有 OAuth 跳过）', gwItem?.status === 'ok', gwItem?.status)
}

// ---------- R12 打开页面首先需要登录 + 默认密码 Admin123 ----------
{
  // 注意：installAuthFetch 给全局 fetch 打了补丁（自动加 Cookie），
  // 因此「匿名请求」必须用 node:http 直发，否则测出来的其实是已登录态。
  // 早期用 raw(fetch) 写这段断言，结果 4 条 401 全部误判为 200（真实踩过）。

  // 匿名访问受保护接口必须 401（不能因为本机就放行）
  for (const p of ['/api/agents', '/api/config', '/api/tree', '/api/db/stats']) {
    const r = await anonRequest(p)
    rec('R12', `匿名 ${p} → 401`, r.status === 401, `status=${r.status}`)
  }

  const me = await anonRequest('/api/auth/me')
  rec('R12', 'auth.enabled = true', me.body?.authEnabled === true, `authEnabled=${me.body?.authEnabled}`)
  rec('R12', 'auth.localBypass = false（本机也要登录）', me.body?.localBypass === false, `localBypass=${me.body?.localBypass}`)
  rec('R12', '匿名时 loggedIn = false', me.body?.loggedIn === false, `loggedIn=${me.body?.loggedIn}`)

  // 默认密码必须能登录（这是用户明确要求的值）
  const lr = await anonRequest('/api/auth/login', {
    method: 'POST',
    body: { username: 'admin', password: 'Admin123' },
  })
  rec('R12', 'admin / Admin123 可登录', lr.status === 200 && lr.body?.ok === true, `status=${lr.status}`)

  // 错误密码必须被拒（不能有任何「万能密码」）
  const bad = await anonRequest('/api/auth/login', {
    method: 'POST',
    body: { username: 'admin', password: 'definitely-wrong-xyz' },
  })
  rec('R12', '错误密码被拒（401）', bad.status === 401, `status=${bad.status}`)
}

// ---------- R13 Agent 修复/升级可靠性（本轮新增） ----------
{
  // 内置 Agent 必须显示可用（曾被判「命令不在 PATH」）
  const chk = await j('/api/agents/fusion/check')
  rec('R13', '内置 fusion Agent 显示可用', chk.body?.available === true, `available=${chk.body?.available}`)
  rec('R13', '内置 Agent 标记 selfManaged', chk.body?.selfManaged === true)

  // OpenClaw 必须可自动写入配置（不再只给 manual 片段）
  // 注意：GET /api/agents/:id/config 返回的是**扁平**的 plan 对象（无 plan 包装），
  // 早期按 body.plan.xxx 取值，导致断言恒为 undefined（真实踩过）。
  const oc = await j('/api/agents/openclaw/config')
  const ocPlan = oc.body?.plan || oc.body || {}
  rec('R13', 'OpenClaw 配置可自动写入（非 manual）', ocPlan.manual !== true, `manual=${ocPlan.manual}`)
  rec('R13', 'OpenClaw 片段为合法 JSON', (() => {
    try { JSON.parse(ocPlan.snippet || ''); return true } catch { return false }
  })())

  // 诊断接口对每个内置 Agent 都必须能返回结论（不能崩）
  let diagOk = 0
  const ids = ['fusion', 'claude-code', 'codex', 'gemini-cli', 'opencode', 'pi', 'openclaw', 'hermes', 'kimi-code', 'dsh', 'antigravity-key']
  for (const id of ids) {
    const d = await j('/api/agents/' + id + '/diagnose')
    if (d.status === 200 && typeof d.body?.verdict === 'string') diagOk++
  }
  rec('R13', '11 个 Agent 诊断接口均返回结论', diagOk === ids.length, `${diagOk}/${ids.length}`)
}

// ---------- 前端资源可达 ----------
{
  const idx = await fetch(BASE + '/')
  const html = await idx.text()
  rec('UI', '首页可访问', idx.status === 200 && html.length > 100)
  // 前端 bundle 里应含安全设置相关文案（证明新页面已打进产物）
  const m = html.match(/assets\/index-[A-Za-z0-9_-]+\.js/)
  if (m) {
    const js = await (await fetch(BASE + '/' + m[0])).text()
    rec('UI', '产物含「安全设置」页面', js.includes('安全设置'))
    rec('UI', '产物含「动态码」向导', js.includes('绑定动态码') || js.includes('动态码'))
    rec('UI', '产物含二维码库', /qrcode|QRCode|otpauth/.test(js))
    rec('UI', '产物含「忘记密码」入口', js.includes('忘记密码'))
    rec('UI', '产物含「账号管理」', js.includes('账号管理'))
  } else {
    rec('UI', '找到前端 bundle', false)
  }
}

// ---------- 输出 ----------
const byReq = {}
for (const r of rows) {
  ;(byReq[r.req] = byReq[r.req] || []).push(r)
}
let pass = 0, fail = 0
console.log('需求逐条核对：\n')
for (const [req, items] of Object.entries(byReq)) {
  const bad = items.filter(i => !i.ok)
  const mark = bad.length === 0 ? '✅' : '❌'
  console.log(`${mark} ${req}  (${items.length - bad.length}/${items.length})`)
  for (const i of items) {
    if (i.ok) { pass++ } else {
      fail++
      console.log(`     ✗ ${i.item} ${i.detail}`)
    }
  }
}
console.log(`\n合计：PASS ${pass} / FAIL ${fail}（共 ${rows.length} 项核对）`)

// 把「实测断言数」落一份机器可读的摘要：
// 文档里的「共 N 项」长期靠人抄，已经漂移过（73 vs 90）。
// 写出 last-run.json 后，scripts/doc-numbers.mjs 可以直接读真实值比对，
// 不再需要人肉或静态解析源码（rec() 在循环里，静态计数会少算）。
try {
  const { writeFileSync } = await import('node:fs')
  const { dirname, join } = await import('node:path')
  const { fileURLToPath } = await import('node:url')
  const here = dirname(fileURLToPath(import.meta.url))
  writeFileSync(join(here, 'last-run.json'), JSON.stringify({
    suite: 'goal-audit',
    pass, fail, total: rows.length,
    at: new Date().toISOString()
  }, null, 2) + '\n', 'utf8')
} catch (e) { /* 写不了摘要不影响测试结论 */ }

if (fail) process.exit(1)
