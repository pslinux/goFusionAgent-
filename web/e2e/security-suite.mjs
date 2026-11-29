// 安全设置端到端：TOTP 绑定 / 校验 / 解绑 / 改密 / 恢复码 / 用户管理 / 会话
// 用真实 RFC6238 算法自己算动态码，验证后端实现正确（不是「接口 200 就算过」）
import crypto from 'node:crypto'
import { installAuthFetch, loginHeaders } from './_auth.mjs'

const BASE = process.env.BASE || 'http://127.0.0.1:8890'
// 默认开启登录后，脚本内的请求需要带会话 cookie（见 _auth.mjs）
await installAuthFetch()
// 本脚本的 j() 会自行构造 headers，因此显式取一次登录 cookie 合并进去
const authHeaders = await loginHeaders()
let pass = 0, fail = 0
const fails = []
const ok = (c, n, d = '') => {
  if (c) { pass++; console.log(`  ✓ ${n}`) } else { fail++; fails.push(n + (d ? ' :: ' + d : '')); console.log(`  ✗ ${n} ${d}`) }
}

let cookie = ''
async function j(path, init = {}) {
  const r = await fetch(BASE + path, {
    ...init,
    headers: {
      'Content-Type': 'application/json',
      ...authHeaders,
      ...(cookie ? { Cookie: cookie } : {}),
      ...(init.headers || {})
    }
  })
  const sc = r.headers.getSetCookie?.() || []
  for (const c of sc) {
    if (c.startsWith('fa_session=')) cookie = c.split(';')[0]
  }
  let body = null
  try { body = await r.json() } catch { body = null }
  return { status: r.status, body }
}

// ---- 真实 RFC 6238 TOTP 实现（用于校验后端算得对不对）----
function base32Decode(s) {
  const alpha = 'ABCDEFGHIJKLMNOPQRSTUVWXYZ234567'
  const clean = s.toUpperCase().replace(/=+$/, '').replace(/\s/g, '')
  let bits = 0, value = 0
  const out = []
  for (const ch of clean) {
    const idx = alpha.indexOf(ch)
    if (idx < 0) throw new Error('bad base32 char: ' + ch)
    value = (value << 5) | idx
    bits += 5
    if (bits >= 8) {
      out.push((value >>> (bits - 8)) & 0xff)
      bits -= 8
    }
  }
  return Buffer.from(out)
}

function totp(secret, t = Date.now(), period = 30, digits = 6) {
  const key = base32Decode(secret)
  const counter = Math.floor(t / 1000 / period)
  const buf = Buffer.alloc(8)
  buf.writeUInt32BE(Math.floor(counter / 0x100000000), 0)
  buf.writeUInt32BE(counter >>> 0, 4)
  const h = crypto.createHmac('sha1', key).update(buf).digest()
  const off = h[h.length - 1] & 0x0f
  const bin = ((h[off] & 0x7f) << 24) | (h[off + 1] << 16) | (h[off + 2] << 8) | h[off + 3]
  return String(bin % 10 ** digits).padStart(digits, '0')
}

console.log('== 自检：TOTP 算法与 RFC 6238 测试向量一致 ==')
{
  // RFC 6238 附录 B：secret="12345678901234567890" 的 SHA1 向量
  const secret = 'GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ'
  // T=59s → 94287082（8 位）；6 位取后 6 位 = 287082
  ok(totp(secret, 59000, 30, 8) === '94287082', 'T=59s 得到 94287082', totp(secret, 59000, 30, 8))
  ok(totp(secret, 59000, 30, 6) === '287082', 'T=59s 6 位为 287082', totp(secret, 59000, 30, 6))
  // RFC 6238 向量 T=1111111109 → 07081804
  ok(totp(secret, 1111111109000, 30, 8) === '07081804', 'T=1111111109 得到 07081804', totp(secret, 1111111109000, 30, 8))
}

console.log('== 当前登录态 ==')
{
  const me = await j('/api/auth/me')
  ok(me.status === 200, 'GET /api/auth/me')
  ok(me.body.loggedIn === true, '已登录（脚本注入了会话）')
  ok(typeof me.body.totpBound === 'boolean', 'me 返回 totpBound')
  ok(typeof me.body.mustChangePassword === 'boolean', 'me 返回 mustChangePassword')
}

console.log('== 认证设置读写 ==')
{
  const before = await j('/api/auth/settings')
  ok(before.status === 200, 'GET auth/settings')
  const upd = await j('/api/auth/settings', { method: 'POST', body: JSON.stringify({ issuer: '融合Agent测试' }) })
  ok(upd.status === 200 && upd.body.ok, '更新 issuer')
  const after = await j('/api/auth/settings')
  ok(after.body.issuer === '融合Agent测试', 'issuer 已生效', after.body.issuer)
  await j('/api/auth/settings', { method: 'POST', body: JSON.stringify({ issuer: before.body.issuer }) })
}

console.log('== 动态码绑定全流程 ==')
let secret = ''
let recoveryCodes = []
{
  const setup = await j('/api/auth/totp/setup', { method: 'POST', body: '{}' })
  ok(setup.status === 200, 'POST totp/setup 200')
  ok(!!setup.body.secret, '返回 secret')
  ok(String(setup.body.otpauthUrl || '').startsWith('otpauth://totp/'), 'otpauth URL 前缀正确')
  ok(setup.body.otpauthUrl.includes('algorithm=SHA1'), 'URL 声明 SHA1')
  ok(setup.body.otpauthUrl.includes('digits=6'), 'URL 声明 6 位')
  ok(setup.body.otpauthUrl.includes('period=30'), 'URL 声明 30 秒')
  ok(setup.body.digits === 6 && setup.body.period === 30 && setup.body.algorithm === 'SHA1', '参数符合 RFC6238')
  ok(Array.isArray(setup.body.recoveryCodes) && setup.body.recoveryCodes.length === 10, '返回 10 个恢复码')
  secret = setup.body.secret
  recoveryCodes = setup.body.recoveryCodes

  // 错误验证码必须被拒
  const bad = await j('/api/auth/totp/verify', { method: 'POST', body: JSON.stringify({ code: '000000' }) })
  ok(bad.status === 401, '错误动态码 401')

  // 用自己算出的正确验证码完成绑定
  const good = totp(secret)
  const ver = await j('/api/auth/totp/verify', { method: 'POST', body: JSON.stringify({ code: good }) })
  ok(ver.status === 200 && ver.body.ok, `正确动态码绑定成功（code=${good}）`, JSON.stringify(ver.body))

  const me = await j('/api/auth/me')
  ok(me.body.totpBound === true, '绑定后 me.totpBound = true')
}

console.log('== 恢复码可用性 ==')
{
  const me = await j('/api/auth/me')
  ok(me.body.recoveryLeft === 10, `恢复码剩余 10 个（实际 ${me.body.recoveryLeft}）`)
}

console.log('== 恢复码重新生成 ==')
{
  const bad = await j('/api/auth/recovery/regenerate', { method: 'POST', body: JSON.stringify({ password: 'wrong-password' }) })
  ok(bad.status === 401, '错误密码拒绝重新生成恢复码')
}

console.log('== 登录设备 ==')
{
  const s = await j('/api/auth/sessions')
  ok(s.status === 200 && Array.isArray(s.body.items), 'GET auth/sessions 返回列表')
  // 免登录模式下没有 cookie，列表可能为空；只要有结构即通过
  ok(s.body.items.every(x => typeof x.id === 'string' && x.id.length <= 12), '会话 id 只暴露哈希前缀')
  ok(s.body.items.every(x => x.token === undefined), '不回传可用令牌')
}

console.log('== 用户管理 ==')
let newUserId = 0
let newUserName = ''
let newUserPwd = ''
{
  const list = await j('/api/users')
  ok(list.status === 200 && Array.isArray(list.body.items), 'GET /api/users 返回列表')
  ok(list.body.items.length >= 1, `至少 1 个账号（实际 ${list.body.items.length}）`)
  ok(list.body.items.every(u => u.passwordHash === undefined), '不返回密码哈希')
  ok(list.body.items.every(u => u.totpSecret === undefined), '不返回 TOTP 密钥')

  // 非法用户名
  const bad = await j('/api/users', { method: 'POST', body: JSON.stringify({ username: 'a', password: '12345678' }) })
  ok(bad.status === 400, '过短用户名 400')

  // 新建
  newUserName = 'e2euser' + Date.now().toString().slice(-6)
  const cr = await j('/api/users', { method: 'POST', body: JSON.stringify({ username: newUserName, password: '', mustChangePassword: true }) })
  ok(cr.status === 200 && cr.body.ok, '创建账号成功')
  ok(cr.body.password && cr.body.password.length >= 8, '返回一次性初始密码')
  ok(cr.body.mustChangePassword === true, '标记需强制改密')
  newUserId = cr.body.id
  newUserPwd = cr.body.password

  // 重复用户名
  const dup = await j('/api/users', { method: 'POST', body: JSON.stringify({ username: newUserName, password: '12345678' }) })
  ok(dup.status === 409, '重复用户名 409')

  // 列表里能看到
  const list2 = await j('/api/users')
  const found = (list2.body.items || []).find(u => u.username === newUserName)
  ok(!!found, '新账号出现在列表')
  ok(found && found.mustChangePassword === true, '列表显示待改密')
  ok(found && found.totpBound === false, '新账号未绑定动态码')
}

console.log('== 新账号真实登录（密码 + 强制改密）==')
{
  // 用独立 cookie 登录新账号
  const r = await fetch(BASE + '/api/auth/login', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ username: newUserName, password: newUserPwd })
  })
  const body = await r.json()
  ok(r.status === 200, '新账号密码登录成功', JSON.stringify(body))
  ok(body.mustChangePassword === true, '登录响应带 mustChangePassword')
  const setCookie = r.headers.getSetCookie?.() || []
  const c = setCookie.find(x => x.startsWith('fa_session='))
  ok(!!c, '下发会话 cookie')

  if (c) {
    const sess = c.split(';')[0]
    // 未改密前，写操作应被门禁拦住
    const blocked = await fetch(BASE + '/api/export/terminal', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', Cookie: sess },
      body: JSON.stringify({ format: 'txt', tabs: [{ title: 'x', content: 'y' }] })
    })
    const blockedBody = await blocked.json().catch(() => ({}))
    ok(blocked.status === 403, `强制改密门禁生效（${blocked.status}）`, JSON.stringify(blockedBody))

    // 改密后应放行
    const ch = await fetch(BASE + '/api/auth/password', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', Cookie: sess },
      body: JSON.stringify({ oldPassword: newUserPwd, newPassword: 'E2eNewPass!2345' })
    })
    ok(ch.status === 200, '改密成功', await ch.text())

    const after = await fetch(BASE + '/api/export/terminal', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', Cookie: sess },
      body: JSON.stringify({ format: 'txt', tabs: [{ title: 'x', content: 'y' }] })
    })
    ok(after.status === 200, `改密后写操作放行（${after.status}）`)
  }
}

console.log('== 账号保护规则 ==')
{
  // 重置密码
  const rs = await j(`/api/users/${newUserId}/reset`, { method: 'POST', body: '{}' })
  ok(rs.status === 200 && rs.body.password, '重置密码返回新密码')

  // 停用
  const dis = await j(`/api/users/${newUserId}/disable`, { method: 'POST', body: JSON.stringify({ disabled: true }) })
  ok(dis.status === 200 && dis.body.disabled === true, '停用账号成功')

  // 停用账号无法登录
  const login = await fetch(BASE + '/api/auth/login', {
    method: 'POST', headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ username: newUserName, password: rs.body.password })
  })
  ok(login.status === 401 || login.status === 403, `停用账号无法登录（${login.status}）`)

  // 启用回来
  const en = await j(`/api/users/${newUserId}/disable`, { method: 'POST', body: JSON.stringify({ disabled: false }) })
  ok(en.status === 200, '重新启用')

  // 删除
  const del = await j(`/api/users/${newUserId}`, { method: 'DELETE' })
  ok(del.status === 200, '删除账号成功')

  const list = await j('/api/users')
  ok(!(list.body.items || []).some(u => u.id === newUserId), '删除后不在列表')
}

console.log('== 忘记密码（恢复码重置）==')
{
  // 用主账号的恢复码重置（这会消耗一个恢复码并重发一批）
  const fb = await j('/api/auth/forgot', {
    method: 'POST',
    body: JSON.stringify({ username: 'admin', recoveryCode: recoveryCodes[0], newPassword: 'Forgot!Pass123' })
  })
  ok(fb.status === 200 && fb.body.ok, '用恢复码重置密码成功', JSON.stringify(fb.body))
  ok(Array.isArray(fb.body.recoveryCodes) && fb.body.recoveryCodes.length === 10, '返回新的 10 个恢复码')

  // 同一恢复码不能重复用
  const again = await j('/api/auth/forgot', {
    method: 'POST',
    body: JSON.stringify({ username: 'admin', recoveryCode: recoveryCodes[0], newPassword: 'Forgot!Pass456' })
  })
  ok(again.status === 401, '已用过的恢复码失效')

  // 重置密码会踢掉所有会话（安全要求），因此需要重新登录才能继续。
  // 注意：admin 已绑定动态码，因此登录必须带上动态码（用同一个 secret 现算）。
  const reloginCode = totp(secret)
  const relogin = await fetch(BASE + '/api/auth/login', {
    method: 'POST', headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ username: 'admin', password: 'Forgot!Pass123', totp: reloginCode })
  })
  const reloginBody = await relogin.json().catch(() => ({}))
  const rc = (relogin.headers.getSetCookie?.() || []).find(x => x.startsWith('fa_session='))
  ok(relogin.ok, '可用新密码 + 动态码重新登录', JSON.stringify(reloginBody).slice(0, 120))
  if (rc) cookie = rc.split(';')[0]

  // 用户的动态码绑定应仍然有效（换密码不影响 TOTP）
  const me = await j('/api/auth/me')
  ok(me.body.totpBound === true, '重置密码后动态码绑定保留')
}

console.log('== 解绑动态码 ==')
{
  // 免登录模式下 actorUserID 指向 admin，用 admin 当前密码解绑
  const bad = await j('/api/auth/totp/disable', { method: 'POST', body: JSON.stringify({ password: 'wrong' }) })
  ok(bad.status === 401, '错误密码无法解绑')

  const good = await j('/api/auth/totp/disable', { method: 'POST', body: JSON.stringify({ password: 'Forgot!Pass123' }) })
  ok(good.status === 200 && good.body.bound === false, '正确密码解绑成功', JSON.stringify(good.body))

  const me = await j('/api/auth/me')
  ok(me.body.totpBound === false, '解绑后 totpBound = false')
}

// 收尾：把密码恢复为默认值，保证其他套件与手工使用不受影响
{
  const restore = await j('/api/auth/password', {
    method: 'POST',
    body: JSON.stringify({ oldPassword: 'Forgot!Pass123', newPassword: 'Admin123' })
  })
  if (restore.status === 200) {
    console.log('  · 已把 admin 密码恢复为 Admin123')
  } else {
    console.log('  ! 密码恢复失败，请运行 fusionagent reset-password')
  }
}

console.log('== 审计留痕 ==')
{
  const a = await j('/api/audit?limit=50')
  const actions = (a.body.items || []).map(x => x.action)
  ok(actions.includes('auth.totp.setup'), '记录 auth.totp.setup')
  ok(actions.includes('auth.totp.verify'), '记录 auth.totp.verify')
  ok(actions.includes('auth.user.create'), '记录 auth.user.create')
  ok(actions.includes('auth.forgot'), '记录 auth.forgot')
  ok(actions.includes('auth.totp.disable'), '记录 auth.totp.disable')
}

console.log(`\n合计：PASS ${pass} / FAIL ${fail}`)
if (fail) {
  console.log('\n失败项：')
  fails.forEach(f => console.log('  ✗ ' + f))
  process.exit(1)
}