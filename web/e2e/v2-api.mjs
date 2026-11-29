// 新功能回归：版本 / 升级 / 诊断 / 修复 / 导出 / 审计 / 会话 / 认证 / 健康
const BASE = process.env.BASE || 'http://127.0.0.1:8890'
// 默认开启登录后，脚本内的请求需要带会话 cookie（见 _auth.mjs）
import { installAuthFetch } from './_auth.mjs'
await installAuthFetch()
let pass = 0, fail = 0
const fails = []

function ok(cond, name, detail = '') {
  if (cond) { pass++ } else { fail++; fails.push(name + (detail ? ' :: ' + detail : '')) }
}

async function j(path, init) {
  const r = await fetch(BASE + path, init)
  let body = null
  try { body = await r.json() } catch { body = null }
  return { status: r.status, body, headers: r.headers }
}

console.log('== 版本 / 健康 ==')
{
  const v = await j('/api/version')
  ok(v.status === 200 && !!v.body.version, 'GET /api/version 返回版本')
  ok(!!v.body.go, '/api/version 含 Go 版本')
  const r = await j('/api/ready')
  ok(r.status === 200 && r.body.ready === true, '/api/ready 就绪')
  ok(r.body.checks && r.body.checks.db && r.body.checks.db.ok, 'ready 检查 DB 正常')
}

console.log('== Agent 列表含内置 fusion ==')
{
  const a = await j('/api/agents')
  ok(a.status === 200 && Array.isArray(a.body), 'GET /api/agents 是数组')
  ok(a.body.length >= 12, `Agent 数 >= 12（实际 ${a.body.length}）`)
  const fusion = a.body.find(x => x.id === 'fusion')
  ok(!!fusion, '内置 fusion Agent 存在')
  ok(fusion && fusion.command === '__self__', 'fusion.command 为 __self__')
  const cfg = await j('/api/config')
  ok(cfg.status === 200, 'GET /api/config 正常')
}

console.log('== 批量版本探测 ==')
{
  const r = await j('/api/agents/versions')
  ok(r.status === 200 && Array.isArray(r.body.items), 'GET /api/agents/versions 返回 items')
  const items = r.body.items || []
  ok(items.length >= 12, `版本条目 >= 12（实际 ${items.length}）`)
  const claude = items.find(x => x.agentId === 'claude-code')
  ok(!!claude, '含 claude-code 版本信息')
  if (claude) {
    ok(claude.installed === true, 'claude-code 已安装')
    ok(!!claude.version, `claude-code 有版本号 (${claude.version})`)
    ok(!!claude.manager, `claude-code 有管理器 (${claude.manager})`)
    ok(typeof claude.canUpgrade === 'boolean', 'claude-code 有 canUpgrade')
  }
  const fusionV = items.find(x => x.agentId === 'fusion')
  ok(fusionV && fusionV.manager === 'builtin', 'fusion 标记为 builtin')
  ok(fusionV && fusionV.canUpgrade === false, 'fusion 不提供一键升级')
}

console.log('== 单个版本 & 方法限制 ==')
{
  const r = await j('/api/agents/codex/version')
  ok(r.status === 200 && r.body.agentId === 'codex', 'GET /api/agents/codex/version')
  const c = await j('/api/agents/codex/version/check', { method: 'POST', body: '{}' })
  ok(c.status === 200, 'POST version/check 记录版本')
  const bad = await j('/api/agents/nope/version')
  ok(bad.status === 404, '未知 Agent 版本 404')
  const m = await j('/api/agents/codex/version', { method: 'DELETE' })
  ok(m.status === 405, 'version 不支持 DELETE')
}

console.log('== 升级接口边界 ==')
{
  const self = await j('/api/agents/fusion/upgrade', { method: 'POST', body: '{}' })
  ok(self.status === 400, '内置 fusion 拒绝升级（随面板升级）')
  const bad = await j('/api/agents/nope/upgrade', { method: 'POST', body: '{}' })
  ok(bad.status === 404, '未知 Agent 升级 404')
  const get = await j('/api/agents/codex/upgrade')
  ok(get.status === 405, 'GET upgrade 返回 405')
}

console.log('== 诊断 ==')
{
  const r = await j('/api/agents/fusion/diagnose')
  ok(r.status === 200, 'fusion 诊断 200')
  ok(r.body.verdict === 'ok', `fusion 诊断通过（${r.body.verdict}）`)
  ok(Array.isArray(r.body.items) && r.body.items.length >= 2, '诊断返回明细项')
  ok(typeof r.body.summary === 'string' && r.body.summary.length > 0, '诊断有结论摘要')

  const c = await j('/api/agents/claude-code/diagnose')
  ok(c.status === 200, 'claude-code 诊断 200')
  ok(['ok', 'degraded', 'broken'].includes(c.body.verdict), 'claude-code 诊断给出结论')
  const keys = (c.body.items || []).map(i => i.key)
  ok(keys.includes('command'), '诊断含 command 项')
  ok(keys.includes('provider'), '诊断含 provider 项')
  ok(keys.includes('config'), '诊断含 config 项')
  ok(keys.includes('gateway'), '诊断含 gateway 项')

  const bad = await j('/api/agents/nope/diagnose')
  ok(bad.status === 404, '未知 Agent 诊断 404')
  const post = await j('/api/agents/fusion/diagnose', { method: 'POST' })
  ok(post.status === 405, 'POST diagnose 返回 405')
}

console.log('== 导出 ==')
{
  const sample = {
    name: 'regress',
    format: 'md',
    tabs: [{
      title: '测试终端', agent: 'Fusion Agent', agentId: 'fusion', model: 'deepseek-v4-flash',
      dir: 'D:/coding/x', status: 'exited', exitCode: 0, content: 'hello\nworld'
    }]
  }
  const md = await j('/api/export/terminal', { method: 'POST', body: JSON.stringify(sample) })
  ok(md.status === 200 && md.body.ok, '导出 md 成功')
  ok(typeof md.body.path === 'string' && md.body.path.includes('exports'), '导出路径在 exports 下')
  ok(/^FP-[0-9a-f]{6}$/.test(md.body.fingerprint || ''), `内容指纹格式正确 (${md.body.fingerprint})`)
  ok(md.body.lines > 3, '导出有行数统计')

  const txt = await j('/api/export/terminal', { method: 'POST', body: JSON.stringify({ ...sample, format: 'txt' }) })
  ok(txt.status === 200 && txt.body.format === 'txt', '导出 txt 成功')

  const json = await j('/api/export/terminal', { method: 'POST', body: JSON.stringify({ ...sample, format: 'json' }) })
  ok(json.status === 200 && json.body.format === 'json', '导出 json 成功')

  const badFmt = await j('/api/export/terminal', { method: 'POST', body: JSON.stringify({ ...sample, format: 'pdf' }) })
  ok(badFmt.status === 400, '非法格式返回 400')

  const empty = await j('/api/export/terminal', { method: 'POST', body: JSON.stringify({ tabs: [] }) })
  ok(empty.status === 400, '空内容返回 400')

  const get = await j('/api/export/terminal')
  ok(get.status === 405, 'GET export 返回 405')
}

console.log('== 审计 ==')
{
  const r = await j('/api/audit?limit=20')
  ok(r.status === 200 && Array.isArray(r.body.items), 'GET /api/audit 返回 items')
  ok(r.body.total > 0, `已有审计记录（${r.body.total} 条）`)
  const acts = (r.body.items || []).map(i => i.action)
  ok(acts.some(a => a.startsWith('agent.') || a.startsWith('export') || a.startsWith('terminal') || a.startsWith('auth')),
    '审计动作分类正确')

  const onlyExport = await j('/api/audit?action=export.terminal')
  ok(onlyExport.status === 200 && (onlyExport.body.items || []).every(i => i.action === 'export.terminal'),
    '按 action 过滤生效')

  const agg = await j('/api/audit/actions')
  ok(agg.status === 200 && Array.isArray(agg.body.items), '动作聚合返回 items')
  ok((agg.body.items || []).length > 0, '动作聚合非空')

  const p = await j('/api/audit/purge', { method: 'POST', body: JSON.stringify({ days: 3650 }) })
  ok(p.status === 200 && p.body.ok, '清理接口可用（0 条被删）')
  ok(p.body.deleted === 0, '保留期外无数据被删')
}

console.log('== 会话历史 ==')
{
  const r = await j('/api/sessions?limit=10')
  ok(r.status === 200 && Array.isArray(r.body.items), 'GET /api/sessions 返回 items')
  ok(typeof r.body.total === 'number', '会话有总数')
  const one = await j('/api/sessions/nope-not-exist')
  ok(one.status === 404, '不存在的会话 404')
}

console.log('== DB 统计 ==')
{
  const r = await j('/api/db/stats')
  ok(r.status === 200 && r.body.enabled === true, 'DB 已启用')
  ok(r.body.schemaVersion >= 1, 'schema 版本 >= 1')
  ok(r.body.counts && typeof r.body.counts.audit_log === 'number', '统计含表计数')
}

console.log('== 认证 ==')
{
  const me = await j('/api/auth/me')
  ok(me.status === 200, 'GET /api/auth/me 200')
  ok(me.body.loggedIn === true, '本机已登录（默认要求登录，脚本已注入会话）')
  // authEnabled 必须为 true：这正是「保存网关设置把登录关掉」那个缺陷的信号位，
  // 保留为独立断言，任何让 auth 被静默重置的改动都会在这里变红。
  ok(me.body.authEnabled === true, '默认启用登录（auth.enabled 未被任何保存操作清空）')
  ok(me.body.localBypass === false, '本机回环不免登录')

  const bad = await j('/api/auth/login', { method: 'POST', body: JSON.stringify({ username: 'admin', password: 'wrong' }) })
  ok(bad.status === 401, '错误密码 401')

  const emptyBody = await j('/api/auth/login', { method: 'POST', body: JSON.stringify({}) })
  ok(emptyBody.status === 400, '缺用户名密码 400')

  const setup = await j('/api/auth/totp/setup', { method: 'POST', body: '{}' })
  ok(setup.status === 200 && setup.body.secret, 'TOTP setup 返回密钥')
  ok(String(setup.body.otpauthUrl || '').startsWith('otpauth://totp/'), 'otpauth URL 格式正确')
  ok(setup.body.period === 30 && setup.body.digits === 6 && setup.body.algorithm === 'SHA1',
    'TOTP 参数符合 RFC6238（30s/6位/SHA1）')
  ok(Array.isArray(setup.body.recoveryCodes) && setup.body.recoveryCodes.length === 10, '生成 10 个恢复码')

  const badVerify = await j('/api/auth/totp/verify', { method: 'POST', body: JSON.stringify({ code: '000000' }) })
  ok(badVerify.status === 401, '错误动态码 401')

  const settings = await j('/api/auth/settings')
  ok(settings.status === 200 && typeof settings.body.enabled === 'boolean', 'GET auth/settings')

  const upd = await j('/api/auth/settings', { method: 'POST', body: JSON.stringify({ sessionHours: 48 }) })
  ok(upd.status === 200 && upd.body.ok, '更新 auth/settings')
  // 恢复原值，避免影响其它测试
  await j('/api/auth/settings', { method: 'POST', body: JSON.stringify({ sessionHours: 72 }) })
}

console.log('== 安全响应头 ==')
{
  const r = await fetch(BASE + '/')
  ok(r.headers.get('x-content-type-options') === 'nosniff', 'X-Content-Type-Options')
  ok(r.headers.get('x-frame-options') === 'SAMEORIGIN', 'X-Frame-Options')
  ok(!!r.headers.get('content-security-policy'), 'CSP 已设置')
  ok(r.headers.get('referrer-policy') === 'no-referrer', 'Referrer-Policy')
}

console.log('== 旧接口未回归 ==')
{
  const t = await j('/api/tree')
  ok(t.status === 200 && Array.isArray(t.body.items), '/api/tree 正常')
  const st = await j('/api/gateway/stats')
  ok(st.status === 200 && typeof st.body.total === 'number', '/api/gateway/stats 正常')
  const pr = await j('/api/providers')
  ok(pr.status === 200 && Array.isArray(pr.body.providers), '/api/providers 正常')
  const h = await j('/api/health')
  ok(h.status === 200 && h.body.ok === true, '/api/health 正常')
}

console.log(`\n合计：PASS ${pass} / FAIL ${fail}`)
if (fail) {
  console.log('\n失败项：')
  fails.forEach(f => console.log('  ✗ ' + f))
  process.exit(1)
}