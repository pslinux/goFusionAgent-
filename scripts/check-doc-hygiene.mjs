// 文档卫生检查：小节编号唯一性 + 字符层面的「看不见的脏」
//
// 为什么需要它：2026-11-24 复检时在 7 份文档里查出三类手工看不出的缺陷 ——
//   1. docs/部署.md 有 3 处重复小节号（5.6×2 / 5.7×2 / 5.15×2）
//   2. docs/需求测试对应矩阵.md 有 5 处重号，全是复制粘贴「本轮实测口径」时带过去的 9.1
//   3. docs/测试.md 混进一个 \u0007（BEL）控制字符，v3.6.1 新增段落还用了 LF 而全文是 CRLF
// 这三类都不会让 Markdown 渲染报错、也不会让任何测试失败 —— 它们只会让「按编号引用」
// 和「grep/diff」永久带上歧义，而人眼在 1400 行的文档里绝无可能发现。
//
// 用法：
//   node scripts/check-doc-hygiene.mjs          # 报告
//   node scripts/check-doc-hygiene.mjs --check  # 有缺陷则退出码 1（供 test.bat / test.sh）
//
// 检查项：
//   1. 小节编号在同一份文档内唯一（`##` ~ `####` 后的 `N[.N...]`）
//   2. 无 C0 控制字符（\t / \n / \r 除外）
//   3. 换行风格统一（全 CRLF 或全 LF，不混用）
//   4. 无 UTF-8 BOM（Markdown 带 BOM 会让首行标题失效）
import { readFileSync, existsSync } from 'node:fs'

const check = process.argv.includes('--check')
// 清单可用环境变量覆盖：自检脚本在临时副本上注入缺陷，避免「测检查器」时改坏真文档。
const FILES = process.env.HYGIENE_FILES ? process.env.HYGIENE_FILES.split(';') : [
  'docs/需求.md',
  'docs/过程.md',
  'docs/测试.md',
  'docs/审计.md',
  'docs/部署.md',
  'docs/总结.md',
  'docs/需求测试对应矩阵.md',
  'docs/提示词-系统工程模板.md',
  'README.md'
]

let problems = 0
const bad = (f, msg) => { console.log(`  ✗ ${f}  ${msg}`); problems++ }
const ok = (msg) => console.log(`  ✓ ${msg}`)

console.log('== 文档卫生 ==')

for (const f of FILES) {
  if (!existsSync(f)) { bad(f, '文件不存在'); continue }
  const buf = readFileSync(f)

  // ---------- 编码层面 ----------
  if (buf[0] === 0xEF && buf[1] === 0xBB && buf[2] === 0xBF) bad(f, '带 UTF-8 BOM（首行标题会失效）')

  const text = buf.toString('utf8')
  const ctrl = []
  for (let i = 0; i < text.length; i++) {
    const c = text.charCodeAt(i)
    if (c < 32 && c !== 10 && c !== 13 && c !== 9) ctrl.push({ i, code: c })
  }
  for (const c of ctrl.slice(0, 3)) {
    const line = text.slice(0, c.i).split(/\r?\n/).length
    bad(f, `第 ${line} 行有控制字符 U+${c.code.toString(16).padStart(4, '0').toUpperCase()}`)
  }
  if (ctrl.length > 3) bad(f, `另有 ${ctrl.length - 3} 处控制字符`)

  // 换行风格：混用会让「按行 diff」出现假变更（v3.6.1 新增段落用 LF，其余 CRLF）
  const crlf = (text.match(/\r\n/g) || []).length
  const lfOnly = (text.match(/\n/g) || []).length - crlf
  if (crlf > 0 && lfOnly > 0) bad(f, `换行混用（CRLF ${crlf} 行 / LF ${lfOnly} 行）`)

  // ---------- 小节编号唯一性 ----------
  const seen = new Map()
  const dups = []
  text.split(/\r?\n/).forEach((l, i) => {
    const m = l.match(/^(#{2,4})\s+(\d+(?:\.\d+)*[a-z]?)\.?\s/)
    if (!m) return
    const key = m[2]
    if (seen.has(key)) dups.push(`${key}（L${seen.get(key) + 1} 与 L${i + 1}）`)
    else seen.set(key, i)
  })
  for (const d of dups) bad(f, `小节编号重复：${d}`)
}

if (problems === 0) {
  ok(`${FILES.length} 份文档：小节编号唯一、无控制字符、换行统一、无 BOM`)
} else {
  console.log(`\n发现 ${problems} 处文档卫生问题`)
}
process.exit(check && problems > 0 ? 1 : 0)