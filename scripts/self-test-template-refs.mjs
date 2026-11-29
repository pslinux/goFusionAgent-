// 反向验证 check-vue-template-refs.mjs：改了切分逻辑与注释剥离后，
// 必须仍然抓得到「模板真的调用了未定义函数」，否则这个闸门就成了摆设。
import { readFileSync, writeFileSync, copyFileSync, unlinkSync } from 'node:fs'
import { execFileSync } from 'node:child_process'

const VUE = 'web/src/components/TreeBranch.vue'
const BAK = 'web/src/components/TreeBranch.vue.bak-refcheck'

let pass = 0, fail = 0
const ok = (c, n, d = '') => { if (c) { pass++; console.log(`  ✓ ${n}${d ? ' — ' + d : ''}`) } else { fail++; console.log(`  ✗ ${n}${d ? ' — ' + d : ''}`) } }

const original = readFileSync(VUE, 'utf8')
copyFileSync(VUE, BAK)

function runCheck() {
  try {
    execFileSync('node', ['scripts/check-vue-template-refs.mjs'], { encoding: 'utf8', stdio: 'pipe' })
    return { code: 0, out: '' }
  } catch (e) {
    return { code: e.status ?? 1, out: String(e.stdout || '') + String(e.stderr || '') }
  }
}

try {
  // 基线：当前代码应当通过
  let r = runCheck()
  ok(r.code === 0, '基线通过（无未定义调用）', `exit=${r.code}`)

  // 用例 1：真注入一个未定义函数调用 → 必须报错
  writeFileSync(VUE, original.replace('{{ dir.name }}', '{{ dir.name }}{{ notDefinedFn() }}'), 'utf8')
  r = runCheck()
  ok(r.code === 1, '注入 notDefinedFn() → 退出码 1', `exit=${r.code}`)
  ok(/notDefinedFn/.test(r.out), '报错里点名 notDefinedFn', r.out.split('\n').filter(l => l.includes('notDefinedFn'))[0] || '')

  // 用例 2：只在**注释**里写函数调用 → 不该报错（本轮修的就是这个）
  writeFileSync(VUE, original.replace('{{ dir.name }}', '{{ dir.name }}<!-- 示例：rotate(90deg) / foo() -->'), 'utf8')
  r = runCheck()
  ok(r.code === 0, '注释里的 rotate()/foo() 不误报', `exit=${r.code}`)

  // 用例 3：CSS 里的函数（在 <style> 内）→ 不该报错
  writeFileSync(VUE, original.replace('transform: rotate(0deg);', 'transform: rotate(0deg) scale(1.0001);'), 'utf8')
  r = runCheck()
  ok(r.code === 0, '<style> 里的 scale() 不误报', `exit=${r.code}`)
} finally {
  writeFileSync(VUE, original, 'utf8')
  try { unlinkSync(BAK) } catch (e) { /* ignore */ }
}

// 收尾：确认真文件已还原且仍然通过
const r = runCheck()
ok(r.code === 0, '收尾：真文件还原且仍通过', `exit=${r.code}`)

console.log(`\n合计：PASS ${pass} / FAIL ${fail}`)
process.exit(fail ? 1 : 0)