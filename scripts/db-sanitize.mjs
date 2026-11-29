// 数据库脱敏：把本地运行库里的账号、口令、令牌、动态码、恢复码、IP、绝对路径抹掉。
//
// 为什么需要它：data/fusionagent.db 已在 .gitignore，但「分享一个可复现的库」「排查时发我一份库」
// 这类场景仍会把真实账号与路径带出去。手工改 SQLite 一定会漏（settings 里还躺着明文 TOTP 密钥
// 和恢复码，它们不在 users 表里），所以做成脚本 + 可校验。
//
// 用法：
//   node scripts/db-sanitize.mjs --check                      # 只报告，有敏感数据则退出码 1
//   node scripts/db-sanitize.mjs --out _internal/x/clean.db   # 生成脱敏副本（源库不动）
//   node scripts/db-sanitize.mjs --in-place                   # 就地脱敏（先自动备份 .pre-sanitize-<ts>.bak）
//
// 原则：
//   1. 默认不改源库，只生成副本 —— 服务在跑时不会读到半截数据；
//   2. 脱敏是**删除**而不是「改好看」：密钥/令牌/恢复码直接清空，会话直接删行；
//   3. 路径只保留末段名字，避免暴露目录结构与项目名；
//   4. 报告里不回显任何脱敏前的原值。
import { DatabaseSync } from 'node:sqlite'
import { existsSync, mkdirSync, copyFileSync, rmSync, statSync } from 'node:fs'
import { dirname, resolve } from 'node:path'

const args = process.argv.slice(2)
const CHECK = args.includes('--check')
const IN_PLACE = args.includes('--in-place')
const outIdx = args.indexOf('--out')
const OUT = outIdx >= 0 ? args[outIdx + 1] : null
const SRC = (args.find(a => a.startsWith('--src=')) || '').slice(6) || 'data/fusionagent.db'

if (!existsSync(SRC)) {
  console.error(`找不到数据库：${SRC}`)
  process.exit(2)
}
if (!CHECK && !IN_PLACE && !OUT) {
  console.error('用法：--check | --out <目标.db> | --in-place')
  process.exit(2)
}

// ---------- 脱敏规则 ----------

// 文本字段里的密钥样式。顺序有意义：先处理更具体的，再处理泛化的。
// 替换值一律用函数返回：字符串里的 `$2a$10$` 会被 String.replace 当成分组引用，
// 直接写字符串会把 bcrypt 脱敏结果写坏（真踩过）。
const TEXT_RULES = [
  [/sk-[A-Za-z0-9_-]{10,}/g, () => 'sk-<redacted>'],
  [/ghp_[A-Za-z0-9]{20,}/g, () => 'ghp_<redacted>'],
  [/github_pat_[A-Za-z0-9_]{20,}/g, () => 'github_pat_<redacted>'],
  [/xox[baprs]-[A-Za-z0-9-]{10,}/g, () => 'xox-<redacted>'],
  [/AKIA[0-9A-Z]{16}/g, () => 'AKIA<redacted>'],
  [/\$2[aby]\$\d{2}\$[./A-Za-z0-9]{53}/g, () => '$2a$10$<redacted>'],
  [/\beyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}/g, () => 'jwt-<redacted>'],
  [/[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}/g, () => '<email>'],
  // 绝对路径：Windows 盘符 / macOS / Linux 家目录
  [/[A-Za-z]:\\[^\s"'`,;)]*/g, () => '<path>'],
  [/(?:^|[\s"'(=])\/(?:home|Users)\/[^\s"'`,;)]*/g, () => ' <path>'],
  [/(?:^|[\s"'(=])\/(?:root|opt|srv|var\/lib)\/[^\s"'`,;)]*/g, () => ' <path>'],
]

const redactText = (s) => {
  let out = String(s)
  for (const [re, to] of TEXT_RULES) out = out.replace(re, to)
  return out
}

// IP：回环与非敏感值保留（127.0.0.1 是「本机」语义，不是身份信息）
// 必须幂等：已替换成 <ip> 的再处理一次不变
const redactIp = (s) => {
  const v = String(s || '')
  if (!v) return ''
  if (v === '127.0.0.1' || v === '::1' || v === '0.0.0.0') return v
  if (/^<ip>(,\s*<ip>)*$/.test(v)) return v
  return v
    .replace(/\b(?:\d{1,3}\.){3}\d{1,3}\b/g, '<ip>')
    .replace(/\b[0-9a-f]{0,4}(?::[0-9a-f]{0,4}){3,}\b/gi, '<ip>')
}

// 路径只留末段：D:\coding\多Agent调度 → <path>/多Agent调度
// 必须幂等：已经脱敏过的 <path>/xxx 再处理一次结果不变，否则 --check 永远报警
const maskPath = (p) => {
  const v = String(p || '').trim()
  if (!v) return ''
  if (v.startsWith('<path>')) return v
  const parts = v.replace(/[\\/]+$/, '').split(/[\\/]+/).filter(Boolean)
  const base = parts.length ? parts[parts.length - 1] : ''
  return base ? `<path>/${base}` : '<path>'
}

// 列名命中即整列清空（用列名判断而不是看值像不像，避免漏）
// 注意排除「标记位」：must_change_password / recovery_used 是 0/1 开关，不是凭据本身
const isSecretCol = (c) =>
  !/^(must_change_password|recovery_used|recovery_pending|totp_required)$/i.test(c) &&
  /pass(word)?|passwd|secret|token|api[_-]?key|apikey|code_hash|credential/i.test(c)
const isIpCol = (c) => /(^|_)ip$|_ip$/i.test(c)
const isPathCol = (c) => /^(dir|path|target|file|workdir)$/i.test(c)

// 每张表的额外规则。第二个参数是行序号（从 0 起）：
// users.username 有 UNIQUE 约束，不能全部映射成同一个字符串，否则 UPDATE 直接冲突。
const TABLE_RULES = {
  users: (row, i) => ({
    ...row,
    // 账号名本身是身份信息：换成序号，既不重名也不泄露原名
    username: `user-${i + 1}`,
    display_name: '',
    password_hash: '<redacted>',
    totp_secret: '',
    totp_bound_at: '',
    last_login_ip: redactIp(row.last_login_ip),
    recovery_used: 0,
  }),
  // 会话令牌整表清空：哈希也不留，否则等于留了一把可枚举的钥匙
  auth_sessions: () => null,
  recovery_codes: () => null,
  // 真实问答内容属于用户语料
  session_turns: (row) => ({
    ...row,
    question: row.question ? '<redacted question>' : '',
    answer: row.answer ? '<redacted answer>' : '',
  }),
  terminal_sessions: (row) => ({
    ...row,
    dir: maskPath(row.dir),
    title: row.title ? maskPath(row.title) : '',
    user: row.user ? 'user-<redacted>' : '',
    ip: redactIp(row.ip),
  }),
  audit_log: (row) => ({
    ...row,
    target: redactText(row.target),
    detail: redactText(row.detail),
    actor: row.actor ? 'user-<redacted>' : '',
    ip: redactIp(row.ip),
    user_agent: row.user_agent ? '<ua>' : '',
  }),
  agent_versions: (row) => ({ ...row, note: redactText(row.note) }),
}

// settings 里的键值：totp_pending:* / recovery_pending:* 是明文密钥与明文恢复码
const sanitizeSettings = (db, dryRun) => {
  const rows = db.prepare('SELECT key, value FROM settings').all()
  const hits = []
  for (const { key, value } of rows) {
    const v = String(value ?? '')
    // 幂等：已脱敏的不再重复计入，否则自检永远不通过
    if (v === '<redacted>') continue
    const isPlainSecret =
      /^(totp_pending|recovery_pending):/i.test(key) ||
      /^(totp_secret|api_?key|gateway_?token)$/i.test(key) ||
      // 兜底：很长的纯 Base32（TOTP 密钥就是这种形状）
      /^[A-Z2-7]{16,}$/.test(v) ||
      // 兜底：逗号分隔的恢复码串
      /^[0-9a-f]{5}-[0-9a-f]{5}(,[0-9a-f]{5}-[0-9a-f]{5})+$/i.test(v)
    if (isPlainSecret) {
      hits.push({ key, kind: /recovery/i.test(key) ? '恢复码' : '动态码密钥' })
      if (!dryRun) db.prepare('UPDATE settings SET value = ? WHERE key = ?').run('<redacted>', key)
    } else if (redactText(v) !== v) {
      hits.push({ key, kind: '文本含密钥/路径' })
      if (!dryRun) db.prepare('UPDATE settings SET value = ? WHERE key = ?').run(redactText(v), key)
    }
  }
  return hits
}

// ---------- 扫描 / 执行 ----------

const open = (path, readOnly) => new DatabaseSync(path, readOnly ? { readOnly: true } : {})

function tableNames(db) {
  return db
    .prepare("SELECT name FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%' ORDER BY name")
    .all()
    .map(r => r.name)
}

function scan(db) {
  const report = []
  for (const t of tableNames(db)) {
    const cols = db.prepare(`PRAGMA table_info("${t}")`).all()
    const rows = db.prepare(`SELECT * FROM "${t}"`).all()
    let rowsHit = 0
    const colsHit = new Set()
    const rule = TABLE_RULES[t]
    for (let idx = 0; idx < rows.length; idx++) {
      const row = rows[idx]
      let hit = false
      for (const c of cols) {
        const v = row[c.name]
        if (v === null || v === '') continue
        const name = c.name
        if (isSecretCol(name)) {
          // 只有真填了值的才算命中；空串/占位不算
          if (String(v) !== '<redacted>' && String(v) !== '') { colsHit.add(name); hit = true }
        } else if (isIpCol(name)) {
          if (redactIp(v) !== String(v)) { colsHit.add(name); hit = true }
        } else if (isPathCol(name)) {
          if (maskPath(v) !== String(v)) { colsHit.add(name); hit = true }
        } else if (typeof v === 'string' && redactText(v) !== v) {
          colsHit.add(name); hit = true
        }
      }
      // 表级规则（删行/改内容）也要计入，且必须基于真实比较而不是无条件命中
      if (rule) {
        const next = rule(row, idx)
        if (next === null) hit = true
        else if (cols.some(c => String(next[c.name] ?? '') !== String(row[c.name] ?? ''))) hit = true
      }
      if (hit) rowsHit++
    }
    if (rowsHit) report.push({ table: t, rows: rowsHit, total: rows.length, cols: [...colsHit] })
  }
  return report
}

if (CHECK) {
  const db = open(SRC, true)
  const report = scan(db)
  const settingsHits = sanitizeSettings(db, true)
  db.close()

  if (!report.length && !settingsHits.length) {
    console.log('✓ 未发现需要脱敏的数据')
    process.exit(0)
  }
  console.log('✗ 发现敏感数据（不显示原值）：')
  for (const r of report) {
    console.log(`  ${r.table.padEnd(20)} ${String(r.rows).padStart(5)}/${String(r.total).padEnd(5)} 行  ${r.cols.join(', ')}`)
  }
  for (const s of settingsHits) {
    console.log(`  settings.${s.key.padEnd(24)} ${s.kind}`)
  }
  process.exit(1)
}

// ---- 生成目标库 ----
let target = SRC
if (IN_PLACE) {
  const stamp = new Date().toISOString().replace(/[-:T]/g, '').slice(0, 14)
  const backup = `${SRC}.pre-sanitize-${stamp}.bak`
  copyFileSync(SRC, backup)
  console.log(`已备份源库 → ${backup}`)
  // WAL 里的页要先合并，否则备份与后续读取看到的是旧数据
  const d = open(SRC, false)
  d.exec('PRAGMA wal_checkpoint(TRUNCATE)')
  d.close()
} else {
  target = resolve(OUT)
  mkdirSync(dirname(target), { recursive: true })
  if (existsSync(target)) rmSync(target, { force: true })
  const d = open(SRC, false)
  d.exec('PRAGMA wal_checkpoint(TRUNCATE)')
  d.exec(`VACUUM INTO '${target.replace(/'/g, "''")}'`)
  d.close()
  console.log(`已生成副本 → ${target}`)
}

// ---- 执行脱敏 ----
const db = open(target, false)
db.exec('PRAGMA foreign_keys = OFF')
let totalTouched = 0

db.exec('BEGIN')
try {
  for (const t of tableNames(db)) {
    const rule = TABLE_RULES[t]
    const cols = db.prepare(`PRAGMA table_info("${t}")`).all().map(c => c.name)
    const rows = db.prepare(`SELECT rowid AS __rid, * FROM "${t}"`).all()
    let touched = 0

    for (let idx = 0; idx < rows.length; idx++) {
      const raw = rows[idx]
      const { __rid, ...row } = raw
      let next = rule ? rule(row, idx) : row
      if (next === null) {
        // 整行删除
        db.prepare(`DELETE FROM "${t}" WHERE rowid = ?`).run(__rid)
        touched++
        continue
      }
      // 通用兜底：规则没覆盖到的列也要过一遍
      next = { ...next }
      for (const c of cols) {
        const v = next[c]
        if (v === undefined || v === null) continue
        if (typeof v !== 'string') continue
        if (isSecretCol(c)) next[c] = v ? `<redacted>` : ''
        else if (isIpCol(c)) next[c] = redactIp(v)
        else if (isPathCol(c)) next[c] = maskPath(v)
        else next[c] = redactText(v)
      }
      const changed = cols.some(c => String(next[c] ?? '') !== String(row[c] ?? ''))
      if (changed) {
        const sets = cols.map(c => `"${c}" = ?`).join(', ')
        db.prepare(`UPDATE "${t}" SET ${sets} WHERE rowid = ?`).run(...cols.map(c => next[c] ?? ''), __rid)
        touched++
      }
    }
    if (touched) {
      console.log(`  ${t.padEnd(20)} 处理 ${String(touched).padStart(5)} 行`)
      totalTouched += touched
    }
  }

  const settingsHits = sanitizeSettings(db, false)
  if (settingsHits.length) {
    console.log(`  settings             处理 ${String(settingsHits.length).padStart(5)} 项`)
    totalTouched += settingsHits.length
  }

  // 删掉的会话与恢复码会让库变小，顺便压掉页内的旧残留
  db.exec('COMMIT')
  db.exec('VACUUM')
} catch (e) {
  try { db.exec('ROLLBACK') } catch {}
  db.close()
  console.error('脱敏失败：', e.message)
  process.exit(1)
}

db.close()

const before = statSync(SRC).size
const after = statSync(target).size
console.log(`\n完成：共处理 ${totalTouched} 处`)
console.log(`源库 ${(before / 1024).toFixed(0)} KB → 目标 ${(after / 1024).toFixed(0)} KB`)

// 收尾自检：目标库不应再有敏感样式
const verify = open(target, true)
const rest = scan(verify)
const restSettings = sanitizeSettings(verify, true)
verify.close()
if (rest.length || restSettings.length) {
  console.log('\n⚠ 仍有残留，请检查规则：')
  for (const r of rest) console.log(`  ${r.table} ${r.rows}/${r.total} 行 ${r.cols.join(', ')}`)
  for (const s of restSettings) console.log(`  settings.${s.key} ${s.kind}`)
  process.exit(1)
}
console.log('✓ 自检通过：目标库未检出账号/口令/令牌/恢复码/绝对路径')