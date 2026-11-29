// mkdir 接口回归：正常创建、已存在 409、父目录缺失 400、空路径 400
const BASE = 'http://127.0.0.1:8890'
// 默认开启登录后，脚本内的请求需要带会话 cookie（见 _auth.mjs）
import { installAuthFetch } from './_auth.mjs'
await installAuthFetch()
const os = await import('node:os')
const path = await import('node:path')
const fs = await import('node:fs')

const results = []
const rec = (n, ok, d = '') => { results.push({ n, ok, d }); console.log(`${ok ? 'PASS' : 'FAIL'}  ${n}${d ? '  — ' + d : ''}`) }

async function mkdir(p) {
  const r = await fetch(BASE + '/api/fs/mkdir', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ path: p })
  })
  return { status: r.status, body: await r.json().catch(() => null) }
}

const base = fs.mkdtempSync(path.join(os.tmpdir(), 'fa-mkdir-'))
const target = path.join(base, 'new-folder')

// 1) 正常创建
const r1 = await mkdir(target)
rec('正常创建文件夹', r1.status === 200 && fs.existsSync(target), `status=${r1.status}`)

// 2) 已存在 → 409
const r2 = await mkdir(target)
rec('重复创建返回 409', r2.status === 409, `status=${r2.status} ${r2.body?.error || ''}`)

// 3) 父目录缺失 → 400
const r3 = await mkdir(path.join(base, 'no-such-parent', 'child'))
rec('父目录缺失返回 400', r3.status === 400, `status=${r3.status} ${r3.body?.error || ''}`)

// 4) 空路径 → 400
const r4 = await mkdir('   ')
rec('空路径返回 400', r4.status === 400, `status=${r4.status}`)

// 5) 方法错误 → 405
const r5 = await fetch(BASE + '/api/fs/mkdir', { method: 'GET' })
rec('GET 返回 405', r5.status === 405, `status=${r5.status}`)

// 清理
try { fs.rmSync(base, { recursive: true, force: true }) } catch (e) { /* ignore */ }

const pass = results.filter(r => r.ok).length
console.log(`\n${pass}/${results.length} 通过`)
process.exit(pass === results.length ? 0 : 1)