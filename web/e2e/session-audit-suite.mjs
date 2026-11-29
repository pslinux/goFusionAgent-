// 端到端验证：审计按日归档 + 会话轮次（问题+反馈）+ 掉线续接。
import { loginHeaders } from './_auth.mjs'

const B = process.env.BASE || 'http://127.0.0.1:8890'
const h = await loginHeaders()
const H = { ...h, 'Content-Type': 'application/json' }

let pass = 0
let fail = 0
const ok = (c, n, d = '') => { if (c) { pass++; console.log(`  ✓ ${n}`) } else { fail++; console.log(`  ✗ ${n} ${d}`) } }

const get = async (p) => {
  const r = await fetch(B + p, { headers: h })
  const t = await r.text()
  let j = null
  try { j = JSON.parse(t) } catch {}
  return { status: r.status, j, t }
}
const post = async (p, body = {}) => {
  const r = await fetch(B + p, { method: 'POST', headers: H, body: JSON.stringify(body) })
  const t = await r.text()
  let j = null
  try { j = JSON.parse(t) } catch {}
  return { status: r.status, j, t }
}

function ymd(d) {
  const p = (n) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())}`
}

// 注意：审计时间戳 `ts` 是 **UTC**（形如 2026-11-16T21:42:51Z），
// 而 default scope=today 在**服务端**按本地时区切日。
// 早期这里用 `ymd(new Date())`（本地日期）去 startsWith 比较 UTC 字符串，
// 在 +08 时区的 00:00–08:00 时段必然不匹配（真实踩过：
// 本地 05:43 对应 UTC 前一天 21:43，测试报「越界 200 条」）。
// 正确做法：把服务端返回的 ts 转成本地日期再比，而不是拿本地日期去比 UTC 串。
function ymdLocal(iso) {
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return ''
  return ymd(d)
}

console.log('== 1. 审计默认只返回当天 ==')
{
  const r = await get('/api/audit?limit=200')
  ok(r.status === 200, '审计接口 200')
  ok(r.j?.scope === 'today', `默认 scope=today（实际 ${r.j?.scope}）`)
  // 把 ts（UTC）转成本地日期再与「本地今天」比较——服务端也是按本地切日
  const today = ymd(new Date())
  const foreign = (r.j?.items || []).filter((it) => ymdLocal(it.ts) !== today)
  ok(foreign.length === 0, `返回项全部属于今天（越界 ${foreign.length} 条）`,
    foreign.slice(0, 2).map((x) => x.ts).join(','))
}

console.log('== 2. 日期范围查询 ==')
{
  const today = ymd(new Date())
  const y = ymd(new Date(Date.now() - 86400000))
  const r = await get(`/api/audit?from=${y}&to=${today}&limit=200`)
  ok(r.status === 200, '自定义范围 200')
  ok(r.j?.from === y && r.j?.to === today, `范围回显正确（${r.j?.from} ~ ${r.j?.to}）`)
  // 7 天范围
  const s = ymd(new Date(Date.now() - 6 * 86400000))
  const r2 = await get(`/api/audit?from=${s}&to=${today}&limit=200`)
  ok(r2.status === 200, '最近 7 天 200')
}

console.log('== 3. 可查询日期列表（库内 + 归档）==')
{
  const r = await get('/api/audit/days')
  ok(r.status === 200, 'days 接口 200')
  ok(Array.isArray(r.j?.live), '返回 live（库内日期）')
  ok(Array.isArray(r.j?.archived), '返回 archived（logs/ 归档）')
  ok(r.j?.retentionDays === 15, `保留期 15 天（实际 ${r.j?.retentionDays}）`)
  ok(typeof r.j?.archiveDir === 'string' && r.j.archiveDir.includes('logs'),
    `归档目录含 logs（${r.j?.archiveDir}）`)
}

console.log('== 4. 手动归档 ==')
{
  const r = await post('/api/audit/rotate')
  ok(r.status === 200 && r.j?.ok === true, '归档接口 200/ok')
  ok(typeof r.j?.moved === 'number', `moved=${r.j?.moved}`)
  ok(r.j?.retentionDays === 15, '返回保留期 15 天')
}

console.log('== 5. 会话列表带轮次摘要 ==')
{
  const r = await get('/api/sessions?withTurns=1&limit=20')
  ok(r.status === 200, 'sessions withTurns 200')
  ok(Array.isArray(r.j?.items), '返回 items 数组')
  if ((r.j?.items || []).length) {
    const s = r.j.items[0]
    ok('turnCount' in s, '含 turnCount')
    ok('alive' in s, '含 alive（服务端是否仍在跑）')
  } else {
    console.log('    （暂无会话记录，跳过字段检查）')
  }
}

console.log('== 6. 轮次接口可访问（问题+反馈）==')
{
  const list = await get('/api/sessions?limit=1')
  const sid = (list.j?.items || [])[0]?.id
  if (sid) {
    const r = await get(`/api/sessions/${sid}/turns?limit=50`)
    ok(r.status === 200, '轮次接口 200')
    ok(Array.isArray(r.j?.items), '返回 items 数组')
    const r2 = await get(`/api/sessions/${sid}/turns?q=test&limit=10`)
    ok(r2.status === 200, '轮次搜索 200')
  } else {
    console.log('    （暂无会话，跳过）')
  }
}

console.log('== 7. 续接会话接口 ==')
{
  const list = await get('/api/sessions?limit=1')
  const sid = (list.j?.items || [])[0]?.id
  if (sid) {
    const r = await post(`/api/sessions/${sid}/resume`)
    ok(r.status === 200, 'resume 200')
    ok(r.j?.sessionId === sid, '回显 sessionId')
    ok(typeof r.j?.alive === 'boolean', `alive=${r.j?.alive}`)
    if (!r.j.alive) {
      ok(true, `已结束 → 提供续接提示（${(r.j?.resumeHint || '无').slice(0, 40)}）`)
    } else {
      ok(true, '服务端仍存活 → 可直接重新附加')
    }
  } else {
    console.log('    （暂无会话，跳过）')
  }
}

console.log('== 8. 未知会话/未知子路径 ==')
{
  const r = await get('/api/sessions/no-such-id/turns')
  ok(r.status === 200 && (r.j?.total === 0 || (r.j?.items || []).length === 0),
    `未知会话轮次为空（total=${r.j?.total}）`)
  const r2 = await get('/api/sessions/abc/unknown-sub')
  ok(r2.status === 404, `未知子路径 404（实际 ${r2.status}）`)
}

console.log(`\n合计：PASS ${pass} / FAIL ${fail}`)
if (fail) process.exit(1)