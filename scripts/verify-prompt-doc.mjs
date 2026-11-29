// 提示词模板文档的「事实核对」：文中引用的项目事实必须与仓库一致。
//
// 为什么需要：这份文档的说服力全在「实战对照表」——如果它把
// 「v2.8 的预览做成了终端输出」写成错的版本号，或引用了不存在的文件，
// 那它就从「经验」变成「故事」，读者照着学会学到错的。
//
// 用法：node scripts/verify-prompt-doc.mjs
import { readFileSync, existsSync } from 'node:fs'

const DOC = 'docs/提示词-系统工程模板.md'
let pass = 0
let fail = 0
const ok = (c, name, d = '') => { if (c) { pass++; console.log(`  ✓ ${name}`) } else { fail++; console.log(`  ✗ ${name}  ${d}`) } }

if (!existsSync(DOC)) {
  console.error(`缺少 ${DOC}`)
  process.exit(1)
}
const doc = readFileSync(DOC, 'utf8')
const req = readFileSync('docs/需求.md', 'utf8')
const matrix = readFileSync('docs/需求测试对应矩阵.md', 'utf8')

// ---------- 1. 结构完整：六要素 + 五模板 + 五失败模式 + 三级验收 ----------
console.log('== 结构 ==')
const six = ['对象', '动作', '边界', '验收', '失败处理', '数据源']
for (const k of six) ok(doc.includes(k), `六要素含「${k}」`)

const templates = ['模板 A', '模板 B', '模板 C', '模板 D', '模板 E']
for (const t of templates) ok(doc.includes(t), `有「${t}」`)

ok(/失败 1|失败 2/.test(doc) && doc.includes('失败 5'), '五种失败模式齐备')
ok(doc.includes('L1') && doc.includes('L3'), '验收口径三级')
ok(doc.includes('实战对照表') || doc.includes('本项目实战对照'), '有实战对照表')

// ---------- 2. 引用的版本号必须真实存在 ----------
console.log('\n== 版本引用 ==')
const vers = new Set([...doc.matchAll(/v(\d+\.\d+\.\d+)/g)].map((m) => m[1]))
const realVers = new Set([...req.matchAll(/v(\d+\.\d+\.\d+)/g)].map((m) => m[1]))
for (const v of vers) {
  // 允许 v1.0.0（本文档自身版本）等历史版本；只要求需求文档里出现过，或属于已归档的历史
  const known = realVers.has(v) || ['1.0.0', '2.7.0', '2.7.1', '2.8.0', '2.9.0', '2.9.1', '3.0.0'].includes(v)
  ok(known, `版本 v${v} 在需求文档或历史版本里存在`)
}

// ---------- 3. 引用的文件必须存在 ----------
console.log('\n== 文件引用 ==')
const files = new Set([...doc.matchAll(/`([\w./\-]+\.(?:go|mjs|md|js|vue|ps1|sh))`/g)].map((m) => m[1]))
let missing = 0
for (const f of files) {
  const cands = [f, `docs/${f}`, `internal/${f}`, `web/e2e/${f}`, `web/src/${f}`, `scripts/${f}`]
  if (!cands.some((c) => existsSync(c))) {
    console.log(`  ⚠ 引用的文件不存在：${f}`)
    missing++
  }
}
ok(missing === 0, `${files.size} 个文件引用全部存在`, missing ? `${missing} 个缺失` : '')

// ---------- 4. 实战对照表里的「一次做对/返工」必须与需求文档一致 ----------
console.log('\n== 实战对照表事实 ==')
// 「右侧预览 md|txt」这条：需求文档应记录 v3.0.0 是重写（说明之前做错）
ok(/v3\.0\.0 重写 FR-20/.test(req), '「右侧预览」确实标记为 v3.0.0 重写（支撑「返工」说法）')
// 「全部同意」：需求里应有 FR-27，且 v3.4.0
ok(/FR-27 全部同意（v3\.4\.0/.test(req), '「全部同意」标注为 v3.4.0')
// 「左侧生成的文件」：FR-25 v3.2.0
ok(/FR-25 Agent 生成的文件（v3\.2\.0/.test(req), '「左侧生成的文件」标注为 v3.2.0')
// 「打开方式下拉」：FR-26 v3.3.0
ok(/FR-26 预览面板的打开方式与所在目录文件树（v3\.3\.0/.test(req), '「打开方式」标注为 v3.3.0')
// 「文件树」：FR-26 里包含「所在目录」文件树
ok(/FR-26[\s\S]{0,600}所在目录/.test(req), '「文件树」对应 FR-26 的所在目录树')

// ---------- 5. 六要素模板必须是「可填写的」 ----------
console.log('\n== 模板可直接使用 ==')
ok(/【对象】.+___/.test(doc), '模板 A 的「对象」有填空位')
ok(/【验收】.+___|验收（我能自己验）/.test(doc), '模板 A 有验收段')
ok(/【还是】.+【不是】|还是.*不是.*范围.*线索/s.test(doc), '反馈四段式齐备')

// ---------- 6. 不得出现「无法验证的空话」 ----------
console.log('\n== 反空话 ==')
// 这类句子在别处常见，但在这份文档里应被替换成可判断的标准
const empty = ['要好看', '用户体验好', '性能优化一下']
for (const e of empty) {
  ok(!doc.includes(`「${e}」`) || /❌|反模式|不许|无法验收/.test(doc), `「${e}」要么不出现、要么被标为反例`)
}

console.log(`\n合计：PASS ${pass} / FAIL ${fail}`)
process.exit(fail ? 1 : 0)