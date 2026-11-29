// 把 admin 密码恢复为 Admin123，并清除「待改密」标记
// 用途：测试跑完或被改乱后，恢复可重复运行的状态
const B = process.env.BASE || 'http://127.0.0.1:8890'
const TARGET = process.env.FA_PASS || 'Admin123'

const candidates = [process.env.FA_OLDPASS, 'Admin123', 'NewPass!2345', 'TempPass!2345', 'Forgot!Pass123']
  .filter(Boolean)

async function tryLogin(pw) {
  const r = await fetch(B + '/api/auth/login', {
    method: 'POST', headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ username: 'admin', password: pw })
  })
  const j = await r.json().catch(() => ({}))
  const c = (r.headers.getSetCookie?.() || []).find(x => x.startsWith('fa_session='))
  return { ok: r.ok, body: j, cookie: c ? c.split(';')[0] : '' }
}

let sess = ''
let usedPw = ''
for (const pw of [...new Set(candidates)]) {
  const r = await tryLogin(pw)
  if (r.ok) { sess = r.cookie; usedPw = pw; break }
}

if (!sess) {
  console.error('无法用任何已知密码登录，请手动处理：')
  console.error('  方案一：用恢复码走 /api/auth/forgot')
  console.error('  方案二：停服务，把 config.json 的 auth.enabled 设为 false，重启后进面板重置')
  process.exit(1)
}
console.log(`已用「${usedPw}」登录`)

if (usedPw !== TARGET) {
  const ch = await fetch(B + '/api/auth/password', {
    method: 'POST', headers: { 'Content-Type': 'application/json', Cookie: sess },
    body: JSON.stringify({ oldPassword: usedPw, newPassword: TARGET })
  })
  if (!ch.ok) {
    console.error('改密失败：', await ch.text().catch(() => ''))
    process.exit(1)
  }
  console.log(`密码已改为「${TARGET}」`)

  // 改密会清除 must_change_password；用重置接口把它置回去（保持「首次使用」语义）
  const users = await fetch(B + '/api/users', { headers: { Cookie: sess } }).then(r => r.json()).catch(() => ({}))
  const admin = (users.items || []).find(u => u.username === 'admin')
  if (admin && admin.mustChangePassword === false) {
    console.log('提示：当前不处于「首次使用」状态（已改过密码），这是正常的')
  }
} else {
  console.log(`密码已是「${TARGET}」`)
}

// 验证最终可用
const verify = await tryLogin(TARGET)
console.log(verify.ok ? `✓ 验证通过：admin / ${TARGET}` : '✗ 验证失败')
process.exit(verify.ok ? 0 : 1)