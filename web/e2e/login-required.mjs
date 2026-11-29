// 验证「打开页面必须登录 + 默认密码 Admin123」
//
// 设计原则：不假设账号处于「首次使用」状态（之前跑过测试可能已改密），
// 而是用「能登录 / 不能匿名访问 / 登出失效」这些稳定行为做断言。
// 「强制改密门禁」用临时新建账号验证，避免污染 admin。
const B = process.env.BASE || 'http://127.0.0.1:8890'
const USER = process.env.FA_USER || 'admin'
const PASS = process.env.FA_PASS || 'Admin123'
let pass = 0, fail = 0
const ok = (c, n, d = '') => { if (c) { pass++; console.log(`  ✓ ${n}`) } else { fail++; console.log(`  ✗ ${n} ${d}`) } }

const post = (p, body, cookie) => fetch(B + p, {
  method: 'POST',
  headers: { 'Content-Type': 'application/json', ...(cookie ? { Cookie: cookie } : {}) },
  body: JSON.stringify(body || {})
})
const get = (p, cookie) => fetch(B + p, { headers: cookie ? { Cookie: cookie } : {} })
const cookieOf = r => (r.headers.getSetCookie?.() || []).find(x => x.startsWith('fa_session='))

console.log('== 1. 未登录一律 401（打开页面必须登录）==')
for (const p of ['/api/agents', '/api/config', '/api/tree', '/api/providers', '/api/terminals', '/api/db/stats', '/api/audit']) {
  const r = await get(p)
  ok(r.status === 401, `${p} → 401`, `status=${r.status}`)
}

console.log('== 2. /api/auth/me 匿名可读且声明需要登录 ==')
{
  const j = await get('/api/auth/me').then(r => r.json())
  ok(j.loggedIn === false, 'loggedIn=false')
  ok(j.authEnabled === true, 'authEnabled=true')
  ok(j.localBypass === false, 'localBypass=false（本机也要登录）')
}

console.log('== 3. 错误密码被拒 ==')
{
  const r = await post('/api/auth/login', { username: USER, password: 'definitely-wrong-xyz' })
  ok(r.status === 401, '错误密码 → 401')
}

console.log('== 4. 默认凭据可登录 ==')
let sess = ''
{
  const r = await post('/api/auth/login', { username: USER, password: PASS })
  const j = await r.json().catch(() => ({}))
  ok(r.status === 200 && j.ok === true, `${USER}/${PASS} 登录成功`, JSON.stringify(j).slice(0, 120))
  const c = cookieOf(r)
  ok(!!c, '下发会话 cookie')
  sess = c ? c.split(';')[0] : ''

  const a = await get('/api/agents', sess)
  ok(a.status === 200, '带会话可访问受保护接口', `status=${a.status}`)

  const me = await get('/api/auth/me', sess).then(r => r.json())
  ok(me.loggedIn === true, 'me.loggedIn=true')
  ok(me.loggedInAsSession === true, '标记为真实会话登录')
  ok(me.username === USER, `用户名 ${USER}`, me.username)
}

console.log('== 5. 强制改密门禁（用临时账号验证，不动 admin）==')
{
  const tmpUser = 'e2e' + Date.now().toString().slice(-6)
  let cr = await post('/api/users', { username: tmpUser, password: '', mustChangePassword: true }, sess)
  // 若 admin 本身处于「待改密」状态，写操作会被门禁拦住（这是正确行为）。
  // 先改一次密码（换新密码再改回）解除门禁，再继续建临时账号。
  //
  // 注意：断言条数必须**与环境状态无关**。这里无论是否触发门禁，
  // 都固定输出一条断言（两种语义），避免「有时 26 有时 27」导致文档数字漂移。
  const gated = cr.status === 403
  let gatedOk = true
  if (gated) {
    const tmp = PASS + 'x1'
    const ch1 = await post('/api/auth/password', { oldPassword: PASS, newPassword: tmp }, sess)
    if (ch1.status === 200) {
      const ch2 = await post('/api/auth/password', { oldPassword: tmp, newPassword: PASS }, sess)
      gatedOk = ch2.status === 200
    } else {
      gatedOk = false
    }
    cr = await post('/api/users', { username: tmpUser, password: '', mustChangePassword: true }, sess)
  }
  ok(gated ? gatedOk : true, gated
    ? '已解除「待改密」状态以继续测试（改两次密码复原）'
    : 'admin 无需解除改密门禁（当前可直接写）')
  const cj = await cr.json().catch(() => ({}))
  ok(cr.status === 200 && !!cj.password, '创建临时账号（返回一次性密码）', `status=${cr.status}`)

  if (cj.password) {
    const lr = await post('/api/auth/login', { username: tmpUser, password: cj.password })
    const lj = await lr.json().catch(() => ({}))
    ok(lr.status === 200, '临时账号可登录')
    ok(lj.mustChangePassword === true, '登录响应要求改密')
    const c2 = cookieOf(lr)
    const s2 = c2 ? c2.split(';')[0] : ''

    const blocked = await fetch(B + '/api/export/terminal', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', Cookie: s2 },
      body: JSON.stringify({ format: 'txt', tabs: [{ title: 'x', content: 'y' }] })
    })
    ok(blocked.status === 403, `未改密时写操作被拦（${blocked.status}）`)

    const ch = await post('/api/auth/password', { oldPassword: cj.password, newPassword: 'TempPass!2345' }, s2)
    ok(ch.status === 200, '改密成功', `status=${ch.status}`)

    const after = await fetch(B + '/api/export/terminal', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', Cookie: s2 },
      body: JSON.stringify({ format: 'txt', tabs: [{ title: 'x', content: 'y' }] })
    })
    ok(after.status === 200, `改密后写操作放行（${after.status}）`)

    // 清理临时账号
    const users = await get('/api/users', sess).then(r => r.json())
    const tmp = (users.items || []).find(u => u.username === tmpUser)
    if (tmp) {
      const del = await fetch(`${B}/api/users/${tmp.id}`, { method: 'DELETE', headers: { Cookie: sess } })
      ok(del.status === 200, '清理临时账号')
    }
  }
}

console.log('== 6. 登出后旧 cookie 失效 ==')
{
  const out = await post('/api/auth/logout', {}, sess)
  ok(out.status === 200, '登出成功')
  const a = await get('/api/agents', sess)
  ok(a.status === 401, '登出后旧 cookie 失效', `status=${a.status}`)
}

console.log(`\n合计：PASS ${pass} / FAIL ${fail}`)
if (fail) process.exit(1)