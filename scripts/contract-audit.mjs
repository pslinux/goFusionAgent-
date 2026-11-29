// 接口契约体检：把「前端会崩的响应形状」变成机器检查。
//
// 背景（本项目反复踩过 4 次）：
//   - D-118：只改网关的保存把 auth.enabled 静默清成 false（字段继承缺失）
//   - v2.7：批量删除返回 deleted:null → 前端 .length 崩
//   - v2.8：技能导入返回 imported:null → 前端 .includes 崩
//   - v2.8：预览按钮藏在有 tab 的分支里（不是形状问题，但同属「契约没写清」）
//
// 这里把两类契约固化成断言：
//   1) 集合字段永不为 null（数组 → []，对象 map → {}）
//   2) 出错时必须带可读 error 字符串（前端直接显示它）
//
// 用法：node scripts/contract-audit.mjs [--json]
import { readFileSync } from 'node:fs'
import { join, dirname } from 'node:path'
import { fileURLToPath } from 'node:url'

const __dirname = dirname(fileURLToPath(import.meta.url))
const ROOT = join(__dirname, '..')
const BASE = process.env.BASE || 'http://127.0.0.1:8890'

let cookie = ''
async function login() {
  const pass = process.env.FA_PASSWORD || 'Admin123'
  const res = await fetch(BASE + '/api/auth/login', {
    method: 'POST', headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ username: 'admin', password: pass })
  })
  if (!res.ok) throw new Error(`登录失败 ${res.status}`)
  const setC = res.headers.getSetCookie ? res.headers.getSetCookie() : []
  const c = setC.find(x => x.startsWith('fa_session='))
  if (c) cookie = c.split(';')[0]
}

async function req(method, path, body) {
  const opt = { method, headers: { 'Content-Type': 'application/json', Cookie: cookie } }
  if (body !== undefined) opt.body = JSON.stringify(body)
  const res = await fetch(BASE + path, opt)
  const text = await res.text()
  let json = null
  try { json = JSON.parse(text) } catch (e) { /* 非 JSON */ }
  return { status: res.status, body: json, text }
}

const out = []
const add = (ok, name, detail = '') => out.push({ ok, name, detail: String(detail).slice(0, 140) })

// 集合字段规范：这些 key 出现时必须是数组（不能是 null）
const ARRAY_KEYS = ['items', 'deleted', 'missing', 'wasRunning', 'imported', 'skipped',
  'targets', 'injected', 'files', 'findings', 'history', 'sources', 'roots',
  'sessions', 'modes', 'models', 'commands', 'todos', 'tasks', 'skills', 'mcp',
  'checkpoints', 'messages', 'aliases', 'providers']
// 对象 map 规范：出现时必须是对象
const OBJ_KEYS = ['failed', 'counts', 'checked']

function auditShape(name, body) {
  if (!body || typeof body !== 'object') return
  for (const k of ARRAY_KEYS) {
    if (k in body && body[k] === null) add(false, `${name} 的 ${k} 为 null`, '应返回 []')
  }
  for (const k of OBJ_KEYS) {
    if (k in body && body[k] === null) add(false, `${name} 的 ${k} 为 null`, '应返回 {}')
  }
}

async function main() {
  await login()

  // ---------- 1. 覆盖全部 GET 型集合接口 ----------
  const gets = [
    ['/api/agents', 'agents'],
    ['/api/agents/versions', 'agents/versions'],
    ['/api/providers', 'providers'],
    ['/api/terminals', 'terminals'],
    ['/api/audit?limit=3', 'audit'],
    ['/api/audit/actions', 'audit/actions'],
    ['/api/audit/days', 'audit/days'],
    ['/api/sessions?limit=3', 'sessions'],
    ['/api/sessions?limit=3&withTurns=1', 'sessions+withTurns'],
    ['/api/agent/sessions', 'agent/sessions'],
    ['/api/agent/tools?dir=' + encodeURIComponent(ROOT), 'agent/tools'],
    ['/api/agent/state?dir=' + encodeURIComponent(ROOT), 'agent/state'],
    ['/api/skills?dir=' + encodeURIComponent(ROOT), 'skills'],
    ['/api/skills/import-sources', 'skills/import-sources'],
    ['/api/keepalive?dir=' + encodeURIComponent(ROOT), 'keepalive'],
    ['/api/prompt-rules?dir=' + encodeURIComponent(ROOT), 'prompt-rules'],
    ['/api/inspector', 'inspector'],
    ['/api/users', 'users'],
    ['/api/auth/sessions', 'auth/sessions'],
    ['/api/tree?dir=' + encodeURIComponent(ROOT), 'tree'],
    ['/api/fs/roots', 'fs/roots'],
    ['/api/db/stats', 'db/stats'],
    ['/api/gateway/stats', 'gateway/stats']
  ]
  for (const [path, name] of gets) {
    const r = await req('GET', path)
    if (r.status !== 200) { add(false, `GET ${name} 非 200`, `status=${r.status}`); continue }
    add(true, `GET ${name}`)
    auditShape(`GET ${name}`, r.body)
  }

  // ---------- 2. 空集合专项（最容易返回 null 的场景）----------
  // 批量删除空 ids → 400，且 error 可读
  let r = await req('DELETE', '/api/agent/sessions', { ids: [] })
  add(r.status === 400 && typeof r.body?.error === 'string', 'DELETE 空 ids → 400 且 error 可读', `status=${r.status}`)

  // 技能导入空目录 → 400，error 可读
  r = await req('POST', '/api/skills/import', { source: 'dir:' + join(ROOT, 'no-such-dir-xyz') })
  add(r.status === 400 && typeof r.body?.error === 'string', '技能导入空目录 → 400 且 error 可读', `status=${r.status}`)

  // 未知技能名 → 400
  r = await req('POST', '/api/skills/import', { source: 'dir:' + join(ROOT, 'scripts'), names: ['nope'] })
  add(r.status === 400 && typeof r.body?.error === 'string', '未知技能名 → 400 且 error 可读', `status=${r.status}`)

  // 文件预览：缺 path 400/403、不存在 404、目录当文件 400（v3.0.0 起取代终端预览）
  r = await req('GET', '/api/file/preview')
  add((r.status === 400 || r.status === 403) && typeof r.body?.error === 'string',
    '文件预览缺 path → 400/403 且 error 可读', `status=${r.status}`)
  r = await req('GET', '/api/file/preview?path=' + encodeURIComponent(join(ROOT, 'no-such-file.md')))
  add(r.status === 404 && typeof r.body?.error === 'string', '文件不存在 → 404 且 error 可读', `status=${r.status}`)
  r = await req('GET', '/api/file/preview?path=' + encodeURIComponent(ROOT))
  add(r.status === 400 && typeof r.body?.error === 'string', '目录当文件 → 400 且 error 可读', `status=${r.status}`)

  // 巡检：重叠请求 409（用连续两次 run 模拟不了并发，这里只验正常路径 + 形状）
  r = await req('POST', '/api/inspector/run')
  if (r.status === 200) {
    add(true, 'inspector/run 成功')
    auditShape('inspector/run.report', r.body?.report)
  } else {
    add(r.status === 409 && typeof r.body?.error === 'string', 'inspector/run 重叠 → 409 且 error 可读', `status=${r.status}`)
  }

  // 保存配置：非法 gateway mode → 400 且 error 可读
  r = await req('POST', '/api/config/full', { gateway: { mode: 'bogus' } })
  add(r.status === 400 && typeof r.body?.error === 'string', '非法网关模式 → 400 且 error 可读', `status=${r.status}`)

  // 未登录匿名访问 → 401（错误体形状一致）
  const anon = await fetch(BASE + '/api/agents')
  add([401, 403].includes(anon.status), '匿名 → 401/403', `status=${anon.status}`)

  // ---------- 3. 输出 ----------
  const fail = out.filter(x => !x.ok)
  if (process.argv.includes('--json')) {
    console.log(JSON.stringify({ out, summary: { ok: out.length - fail.length, fail: fail.length } }, null, 2))
  } else {
    for (const x of out) {
      if (!x.ok) console.log(`  ✗ ${x.name}  — ${x.detail}`)
    }
    const okc = out.length - fail.length
    console.log(`\n契约体检：PASS ${okc} / FAIL ${fail.length} / 共 ${out.length}`)
    if (!fail.length) console.log('✓ 全部集合字段非 null，错误响应均带可读 error')
  }
  process.exit(fail.length ? 1 : 0)
}

main().catch(e => { console.error('体检中断：', e.message); process.exit(2) })