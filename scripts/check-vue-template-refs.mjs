// 静态检查：Vue 单文件组件模板里调用的标识符，必须在 `<script setup>` 里定义。
//
// 为什么需要它：v3.6.0 收尾时连续踩到两个「模板调用了但组件没定义」的函数
// （`shortDir` / `iconOf`）。它们的表现极其隐蔽：
//   · 构建**通过**（Vite 不做模板标识符解析）
//   · 页面不动声色地少渲染一块，控制台只有一行 `TypeError: xxx is not a function`
//   · 只有真正走到那条分支才会炸，所以「以前没走到」的模板分支会长期潜伏
// 这类问题单元测试和类型检查都拦不住（模板表达式不是 TS 的天下），
// 只能靠「模板里出现的裸标识符 vs script 里的声明」做集合差。
//
// 只做**集合差**，不做作用域分析：宁可漏报也不误报——
// 误报会逼人加豁免，最后没人看这个检查。
import { readFileSync, readdirSync, existsSync } from 'node:fs'
import { join } from 'node:path'

const ROOT = process.cwd()
const SRC = join(ROOT, 'web', 'src')

const BUILTIN = new Set([
  'true', 'false', 'null', 'undefined', 'Math', 'Number', 'String', 'Boolean',
  'Array', 'Object', 'JSON', 'Date', 'console', 'window', 'document',
  'parseInt', 'parseFloat', 'isNaN', 'isFinite', 'encodeURIComponent', 'decodeURIComponent',
  'event', '$event', '$slots', '$attrs', '$emit', '$props'
])

function collectScriptNames(script) {
  const names = new Set()
  const push = (n) => { if (n) names.add(n) }

  for (const m of script.matchAll(/\b(?:const|let|var)\s+([A-Za-z_$][\w$]*)/g)) push(m[1])
  for (const m of script.matchAll(/\bfunction\s+([A-Za-z_$][\w$]*)/g)) push(m[1])
  for (const m of script.matchAll(/\b(?:const|let|var)\s*\{([^}]*)\}/g)) {
    for (const part of m[1].split(',')) {
      const n = part.split(':').pop().split('=')[0].trim()
      if (/^[A-Za-z_$][\w$]*$/.test(n)) push(n)
    }
  }
  for (const m of script.matchAll(/\b(?:const|let|var)\s*\[([^\]]*)\]/g)) {
    for (const part of m[1].split(',')) {
      const n = part.split('=')[0].trim()
      if (/^[A-Za-z_$][\w$]*$/.test(n)) push(n)
    }
  }
  for (const m of script.matchAll(/import\s*\{([^}]*)\}\s*from/g)) {
    for (const part of m[1].split(',')) {
      const seg = part.trim()
      if (!seg) continue
      const as = seg.split(/\s+as\s+/)
      push((as[1] || as[0]).trim())
    }
  }
  for (const m of script.matchAll(/import\s+([A-Za-z_$][\w$]*)\s+from/g)) push(m[1])
  return names
}

function collectTemplateCalls(template) {
  // 先剥掉 HTML 注释：注释里写代码示例（`rotate(90deg)`、`foo()`）是正常写法，
  // 不该被当成「模板调用了这个函数」。实测踩过：在箭头组件注释里写了
  // 「只做 rotate(90deg)」，检查器立刻报 `未声明的标识符：rotate`。
  const code = template.replace(/<!--[\s\S]*?-->/g, '')
  const calls = new Set()
  for (const m of code.matchAll(/(^|[^.\w$@:])([A-Za-z_$][\w$]*)\s*\(/g)) {
    const name = m[2]
    if (['if', 'for', 'while', 'switch', 'return', 'typeof', 'in', 'of', 'new', 'function'].includes(name)) continue
    calls.add(name)
  }
  return calls
}

// extractTemplate 用**标签平衡**切出根 <template> 的内容。
//
// 为什么不能用正则一次匹配：SFC 允许模板里嵌套 <template v-if>（本项目
// TreeBranch.vue 就有），`/<template>([\s\S]*?)<\/template>/` 会在**内层**
// 的 </template> 处提前收尾，剩下的 `<style>` 又被当成模板内容 —— 于是 CSS 函数
// （rotate / translate / rgba / minmax / cubic-bezier）被误报成「未声明的标识符」。
// 实测：给箭头加 `transform: rotate(90deg)` 后本检查立刻误报 rotate。
function extractTemplate(text) {
  const startM = text.match(/<template(\s[^>]*)?>/)
  if (!startM) return ''
  const from = startM.index + startM[0].length
  const re = /<template(\s[^>]*)?>|<\/template>/g
  re.lastIndex = from
  let depth = 1
  let m
  while ((m = re.exec(text)) !== null) {
    if (m[0] === '</template>') {
      depth--
      if (depth === 0) return text.slice(from, m.index)
    } else {
      depth++
    }
  }
  return '' // 未闭合：当作没有可用模板，宁可跳过也不误报
}

function splitSFC(text) {
  const scriptM = text.match(/<script[^>]*>([\s\S]*?)<\/script>/)
  return {
    template: extractTemplate(text),
    script: scriptM ? scriptM[1] : ''
  }
}

function walk(dir, out = []) {
  if (!existsSync(dir)) return out
  for (const e of readdirSync(dir, { withFileTypes: true })) {
    const p = join(dir, e.name)
    if (e.isDirectory()) walk(p, out)
    else if (e.name.endsWith('.vue')) out.push(p)
  }
  return out
}

const files = walk(SRC)
let bad = 0
const checked = []

for (const f of files) {
  const text = readFileSync(f, 'utf8')
  const { template, script } = splitSFC(text)
  if (!template || !script) continue

  const declared = collectScriptNames(script)
  const calls = collectTemplateCalls(template)
  const missing = [...calls].filter((n) => !declared.has(n) && !BUILTIN.has(n))

  // 排除 script 里以「方法简写 / 对象属性函数」形式存在的
  const real = missing.filter((n) => {
    if (new RegExp(`\\b${n}\\s*:\\s*(?:async\\s*)?(?:function|\\()`).test(script)) return false
    if (new RegExp(`\\b${n}\\s*\\([^)]*\\)\\s*\\{`).test(script)) return false
    return true
  })

  const rel = f.slice(SRC.length + 1)
  checked.push({ rel, calls: calls.size })
  if (real.length) {
    bad++
    console.error(`✗ ${rel}`)
    console.error(`    模板调用了未声明的标识符：${real.join(', ')}`)
  }
}

console.log(`\n已检查 ${checked.length} 个 .vue 文件`)
if (bad) {
  console.error(`\n发现 ${bad} 个文件存在「模板引用未定义标识符」`)
  process.exit(1)
}
console.log('✓ 模板引用的函数都能在 <script setup> 里找到定义')