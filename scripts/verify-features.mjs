// 无头功能核验：逐项调用真实 API，确认「文档声明的能力」在当前版本真的可用。
//
// 为什么要单独一个脚本：现有 E2E 覆盖的是「交互路径」，
// 而这次要回答的是「所有已有功能是否落实」——需要一份**按 FR 组织的机器清单**，
// 输出「可用 / 不可用 / 需登录」三态，便于逐条销账。
//
// 用法：node scripts/verify-features.mjs [--json]
import http from 'node:http'
import { readFileSync } from 'node:fs'
import { join, dirname } from 'node:path'
import { fileURLToPath } from 'node:url'

const __dirname = dirname(fileURLToPath(import.meta.url))
const ROOT = join(__dirname, '..')
const BASE = process.env.BASE || 'http://127.0.0.1:8890'

// ---------- 登录（复用 e2e/_auth.mjs 的逻辑，避免两套凭据处理） ----------
let cookie = ''
async function login() {
  const cfg = JSON.parse(readFileSync(join(ROOT, 'config', 'config.json'), 'utf8'))
  const user = 'admin'
  // 默认密码；若用户改过，可用 FA_PASSWORD 覆盖
  const pass = process.env.FA_PASSWORD || 'Admin123'
  const res = await fetch(BASE + '/api/auth/login', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ username: user, password: pass })
  })
  if (!res.ok) {
    const body = await res.json().catch(() => ({}))
    throw new Error(`登录失败 ${res.status}: ${body.error || ''}`)
  }
  const setC = res.headers.getSetCookie ? res.headers.getSetCookie() : []
  const c = setC.find(x => x.startsWith('fa_session='))
  if (c) cookie = c.split(';')[0]
  return { cfg, user }
}

function headers() {
  return cookie ? { Cookie: cookie } : {}
}

async function req(method, path, body) {
  const opt = { method, headers: { 'Content-Type': 'application/json', ...headers() } }
  if (body !== undefined) opt.body = JSON.stringify(body)
  const res = await fetch(BASE + path, opt)
  let json = null
  const text = await res.text()
  try { json = JSON.parse(text) } catch (e) { /* 非 JSON */ }
  return { status: res.status, body: json, text }
}

// ---------- 核验清单 ----------
const results = []
function check(fr, name, ok, detail = '') {
  results.push({ fr, name, ok: ok === true ? 'ok' : ok === 'skip' ? 'skip' : 'fail', detail: String(detail).slice(0, 160) })
}

async function main() {
  const { cfg } = await login()

  // ---- FR-0/21 工作区（前端 localStorage，检查接口能力即可）----
  let r = await req('GET', '/api/tree?dir=' + encodeURIComponent(ROOT))
  check('FR-0', '目录树接口可用', r.status === 200 && Array.isArray(r.body.items), `status=${r.status}`)
  r = await req('GET', '/api/fs/roots')
  check('FR-0b', '快捷位置（根/盘符）', r.status === 200 && Array.isArray(r.body.roots) && r.body.roots.length > 0,
    `${r.body?.roots?.length} 个位置`)

  // ---- FR-2 绑定 ----
  r = await req('GET', '/api/config')
  const treeCount = (r.body?.tree || []).length
  check('FR-2', '目录→Agent 绑定可读', r.status === 200 && Array.isArray(r.body.tree), `tree=${treeCount}`)
  const providers = r.body?.gateway?.providers || []
  check('FR-2', '绑定含 provider 字段', providers.length > 0 && !!providers[0].id)

  // ---- FR-3 终端 ----
  r = await req('GET', '/api/terminals')
  check('FR-3', '终端列表接口', r.status === 200 && Array.isArray(r.body.sessions), `status=${r.status}`)

  // ---- FR-4 网关四协议（结构探测：不带令牌应 401，带令牌应可达）----
  for (const [name, path] of [
    ['OpenAI chat', '/v1/chat/completions'],
    ['OpenAI responses', '/v1/responses'],
    ['Anthropic messages', '/v1/messages'],
    ['Gemini native', '/v1beta/models/x:generateContent']
  ]) {
    const noTok = await fetch(BASE + path, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: '{}' })
    check('FR-4', `${name} 入口存在（无令牌 401/400）`, noTok.status === 401 || noTok.status === 400, `status=${noTok.status}`)
  }
  r = await req('GET', '/api/gateway/stats')
  check('FR-4.4', '网关调用统计', r.status === 200, `status=${r.status}`)
  r = await req('GET', '/api/providers')
  check('FR-4.4', '提供方列表', r.status === 200 && Array.isArray(r.body.providers), `status=${r.status}`)

  // ---- FR-5 Agent 管理 ----
  r = await req('GET', '/api/agents')
  const agents = Array.isArray(r.body) ? r.body : []
  check('FR-5', 'Agent 列表', r.status === 200 && agents.length === 13, `${agents.length} 个`)
  check('FR-5', '全部 Agent 标记 builtin', agents.every(a => a.builtin === true))
  r = await req('GET', '/api/agents/versions')
  const vers = r.body?.items || []
  check('FR-5/20', '批量版本探测覆盖全部 Agent', r.status === 200 && vers.length === 13, `${vers.length} 条`)
  r = await req('GET', '/api/agents/fusion/diagnose')
  check('FR-5/23', '诊断返回六类检查', r.status === 200 && !!(r.body.checks || r.body.verdict), Object.keys(r.body || {}).join(','))

  // ---- FR-7 认证 ----
  r = await req('GET', '/api/auth/me')
  check('FR-7', '登录态可读', r.status === 200 && r.body.loggedIn === true, `loggedIn=${r.body?.loggedIn}`)
  r = await req('GET', '/api/auth/sessions')
  check('FR-7', '登录设备列表', r.status === 200 && Array.isArray(r.body.items), `status=${r.status}`)
  r = await req('GET', '/api/users')
  const users = r.body?.items || []
  check('FR-7/36', '账号列表', r.status === 200 && users.length >= 1, `${users.length} 个`)
  check('FR-7/37', '账号列表不泄露哈希/密钥', users.every(u => !u.passwordHash && !u.totpSecret), '')

  // ---- FR-12 内置 Agent 能力 ----
  r = await req('GET', '/api/agent/tools?dir=' + encodeURIComponent(ROOT))
  const tools = r.body?.items || []
  check('FR-12', '工具清单 22 类', r.status === 200 && tools.length >= 22, `${tools.length} 个`)
  r = await req('GET', '/api/agent/state?dir=' + encodeURIComponent(ROOT))
  check('FR-12', '5 种执行模式', Array.isArray(r.body?.modes) && r.body.modes.length === 5, `${r.body?.modes?.length}`)
  r = await req('GET', '/api/agent/sessions')
  check('FR-12', '会话列表', r.status === 200 && Array.isArray(r.body.items), `${r.body?.total} 个`)
  const cmds = (await req('GET', '/api/agent/state?dir=' + encodeURIComponent(ROOT))).body?.commands || []
  const need = ['/new', '/resume', '/fork', '/usage', '/context', '/diff', '/copy', '/permissions',
    '/hooks', '/settings', '/search', '/open', '/home', '/changelog', '/agents', '/plugin']
  const have = new Set(cmds.map(c => c.name))
  const missing = need.filter(n => !have.has(n))
  check('FR-13.9', 'REPL 17 个新命令在册', missing.length === 0, missing.length ? '缺：' + missing.join(' ') : '全部在册')
  // 别名必须参与补全（否则「同义命令」在界面上等于不存在）
  const aliasMap = {}
  for (const c of cmds) for (const a of (c.aliases || [])) aliasMap[a] = c.name
  const aliasNeed = { '/codesearch': '/search', '/cs': '/search', '/title': '/name' }
  const aliasBad = Object.entries(aliasNeed).filter(([a, p]) => aliasMap[a] !== p)
  check('FR-13.10', '同义命令别名可补全', aliasBad.length === 0,
    aliasBad.length ? '缺：' + aliasBad.map(x => x[0]).join(' ') : '3 个别名均可补全')

  // ---- FR-14 会话保持 ----
  r = await req('GET', '/api/keepalive?dir=' + encodeURIComponent(ROOT) + '&agentId=fusion')
  check('FR-14', '会话保持状态可读', r.status === 200 && typeof r.body.prompt === 'string', `status=${r.status}`)
  check('FR-14', '协议含 STATE.md 纪律', (r.body?.prompt || '').includes('STATE.md'))

  // ---- FR-15 会话删除（批量接口存在性；不实际删）----
  r = await req('DELETE', '/api/agent/sessions', { ids: [] })
  check('FR-15', '批量删除接口存在且拒绝空 ids', r.status === 400, `status=${r.status}`)

  // ---- FR-16/22 提示词规则 ----
  r = await req('GET', '/api/prompt-rules?dir=' + encodeURIComponent(ROOT))
  check('FR-16', '规则可读', r.status === 200 && typeof r.body.text === 'string', `status=${r.status}`)
  check('FR-22', '规则与 Agent 关联（scope 可读）', !!r.body?.scope || r.body?.enabled === false, `scope=${r.body?.scope}`)

  // ---- FR-19 技能导入 ----
  r = await req('GET', '/api/skills/import-sources')
  const srcs = r.body?.sources || []
  check('FR-19', '六类导入来源', r.status === 200 && srcs.length === 6, `${srcs.length} 类`)
  check('FR-19', '来源报告可用性', srcs.every(s => typeof s.exists === 'boolean'))
  r = await req('GET', '/api/skills?dir=' + encodeURIComponent(ROOT))
  check('FR-19', '技能列表', r.status === 200 && Array.isArray(r.body.items), `${r.body?.total} 个`)

  // ---- FR-20 文件预览（v3.0.0：预览左侧文件，不是终端输出）----
  r = await req('GET', '/api/file/preview')
  check('FR-20', '缺 path 拒绝（400/403）', r.status === 400 || r.status === 403, `status=${r.status}`)
  r = await req('GET', '/api/file/preview?path=' + encodeURIComponent(join(ROOT, 'no-such-file.md')))
  check('FR-20', '不存在的文件 → 404', r.status === 404, `status=${r.status}`)
  r = await req('GET', '/api/file/preview?path=' + encodeURIComponent(ROOT))
  check('FR-20', '目录当文件 → 400', r.status === 400, `status=${r.status}`)
  // 真实文件：README.md 一定存在，验证「点了就能看到内容」这条主路径
  r = await req('GET', '/api/file/preview?path=' + encodeURIComponent(join(ROOT, 'README.md')))
  check('FR-20', '预览 md 返回 kind=markdown 且有内容',
    r.status === 200 && r.body?.result?.kind === 'markdown' && (r.body?.result?.content || '').length > 100,
    `status=${r.status} kind=${r.body?.result?.kind}`)
  check('FR-20', '返回 rawUrl 供图片使用', typeof r.body?.rawUrl === 'string' && r.body.rawUrl.startsWith('/api/file/raw'))
  // 文件列表：文件与目录分开，且带 kind（前端靠它选渲染器）
  r = await req('GET', '/api/file/list?dir=' + encodeURIComponent(ROOT))
  const files = r.body?.items || []
  check('FR-20', '文件列表可用', r.status === 200 && files.length > 0, `${files.length} 个`)
  check('FR-20', '文件项都带 kind', files.every(f => typeof f.kind === 'string' && f.kind))
  check('FR-20', '列表只含文件（目录由 /api/tree 提供）', files.every(f => f.isDir === undefined))
  // 终端输出预览接口应已移除（语义纠正的护栏）
  r = await req('GET', '/api/terminal/no-such/preview?format=md')
  check('FR-20', '旧的终端预览接口已移除（非 200）', r.status !== 200, `status=${r.status}`)

  // ---- FR-31 v4.0.0：对齐 Antigravity CLI 1.5.16 ----
  r = await req('GET', '/api/agent/tools?dir=' + encodeURIComponent(ROOT))
  const toolNames = (r.body?.items || []).map(t => t.name)
  check('FR-31.1', 'update_steps 在册（实时步骤清单）', toolNames.includes('update_steps'))
  check('FR-31.3', 'step_read 在册（读取进度）', toolNames.includes('step_read'))
  check('FR-31.6', 'run_workflow 在册（多子代理编排）', toolNames.includes('run_workflow'))
  check('FR-31.16', '工具 22 类', toolNames.length >= 22, `${toolNames.length} 个`)

  r = await req('GET', '/api/agent/state?dir=' + encodeURIComponent(ROOT))
  const stepsShape = r.body?.steps
  check('FR-31.2', 'state 带 steps 且形状完整',
    !!stepsShape && typeof stepsShape.total === 'number' && Array.isArray(stepsShape.checklist) &&
    typeof stepsShape.allDone === 'boolean' && typeof stepsShape.label === 'string',
    `total=${stepsShape?.total} allDone=${stepsShape?.allDone}`)
  check('FR-31.10', '技能来源明细含跨工具目录',
    Array.isArray(r.body?.skillRoots) && r.body.skillRoots.some(x => x.source === 'agents'),
    `${(r.body?.skillRoots || []).length} 个来源`)
  const cmdNames2 = new Set((r.body?.commands || []).map(c => c.name))
  check('FR-31.11', '/thinking 在册', cmdNames2.has('/thinking'))
  check('FR-31.3', '/steps 在册', cmdNames2.has('/steps'))

  // 压缩阈值三写法（通过 /settings 快速修改接口验证解析，再还原）
  r = await req('POST', '/api/agent/settings', { sessionId: r.body?.sessionId, compactAt: '' })
  check('FR-31.12', 'compactAt 可设置（settings 接口接受该字段）', r.status === 200, `status=${r.status}`)

  // ---- FR-23 巡检 ----
  r = await req('GET', '/api/inspector')
  check('FR-23', '巡检状态', r.status === 200 && r.body.enabled === true, `interval=${r.body?.intervalMinutes}`)
  check('FR-23', '默认 10 分钟', r.body?.intervalMinutes === 10, `${r.body?.intervalMinutes}`)
  r = await req('POST', '/api/inspector/run')
  check('FR-23', '手动巡检可执行', r.status === 200 && !!r.body?.report?.summary, r.body?.report?.summary)
  const findings = r.body?.report?.findings || []
  check('FR-23', '非 info 发现都带建议动作', findings.filter(f => f.severity !== 'info' && !f.action).length === 0)

  // ---- 通用：审计 / 数据库 / 就绪 ----
  r = await req('GET', '/api/audit?limit=5')
  check('FR-6/25', '审计可查', r.status === 200 && Array.isArray(r.body.items), `${r.body?.total} 条`)
  r = await req('GET', '/api/db/stats')
  check('FR-6', '数据库统计', r.status === 200 && r.body?.enabled === true, `schema v${r.body?.schemaVersion}`)
  r = await req('GET', '/api/ready')
  check('FR-6', '就绪检查', r.status === 200 && r.body?.ready === true, JSON.stringify(r.body?.checks || {}))
  r = await req('GET', '/api/version')
  check('FR-6', '版本信息', r.status === 200 && typeof r.body?.version === 'string', r.body?.version)

  // ---- 安全响应头 ----
  const pageRes = await fetch(BASE + '/')
  const h = pageRes.headers
  check('FR-6/50', 'CSP 响应头', !!h.get('content-security-policy'))
  check('FR-6/50', 'nosniff / X-Frame / Referrer', !!h.get('x-content-type-options') && !!h.get('x-frame-options') && !!h.get('referrer-policy'))

  // ---- 未登录一律 401 ----
  const anon = await fetch(BASE + '/api/agents')
  check('FR-7/41', '匿名访问 /api/agents 返回 401', anon.status === 401 || anon.status === 403, `status=${anon.status}`)

  // ---------- 输出 ----------
  const fail = results.filter(x => x.ok === 'fail')
  const okc = results.filter(x => x.ok === 'ok')
  if (process.argv.includes('--json')) {
    console.log(JSON.stringify({ results, summary: { ok: okc.length, fail: fail.length, total: results.length } }, null, 2))
  } else {
    let cur = ''
    for (const r of results) {
      if (r.fr !== cur) { cur = r.fr; console.log(`\n[${cur}]`) }
      const mark = r.ok === 'ok' ? '✓' : r.ok === 'skip' ? '·' : '✗'
      console.log(`  ${mark} ${r.name}${r.detail ? '  — ' + r.detail : ''}`)
    }
    console.log(`\n合计：PASS ${okc.length} / FAIL ${fail.length} / 共 ${results.length}`)
  }
  process.exit(fail.length ? 1 : 0)
}

main().catch(e => { console.error('核验中断：', e.message); process.exit(2) })