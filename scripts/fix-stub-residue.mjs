// 修复「Agent 模型绑定被 E2E 残留污染」。
//
// 症状：面板里 12 个 Agent 的 model = "e2e-stub-model"、providerId = ""（空）。
// 结果是这些 Agent 启动后拿不到可用模型——用户在界面上看起来「都配好了」，
// 实际一问就失败。外部 Agent 的配置文件（~/.config/opencode 等）同样被写进了该模型。
//
// 做法：
//   1. 面板侧：把 model/providerId 清空，让它回落到「默认提供方的默认模型」
//      （这是首次安装时的状态：留空即用 qhbig 的 deepseek-v4-flash）；
//   2. 外部配置侧：把 e2e-stub-model 从 model 列表里摘掉，主模型改回真实模型；
//   3. 报告改了哪些地方，不做静默修改。
//
// 用法：node scripts/fix-stub-residue.mjs [--check]
import { readFileSync, writeFileSync, existsSync } from 'node:fs'
import { join } from 'node:path'
import { homedir } from 'node:os'
import { loginHeaders, BASE } from '../web/e2e/_auth.mjs'

const CHECK = process.argv.includes('--check')
const STUB = 'e2e-stub'
const REAL_MODEL = process.env.FIX_MODEL || 'deepseek-v4-flash'

const changes = []

// 注意方向：要判断「这个字符串里含桩模型名」，不是「桩模型名里含这个字符串」。
// 写反了会永远为假（`"e2e-stub".includes("e2e-stub-model") === false`），
// 脚本于是「什么都没发现、什么都没修」却报告成功——这正是要避免的静默失败。
const hasStub = (s) => String(s || '').toLowerCase().includes(STUB)

async function fixPanel() {
  const headers = { ...(await loginHeaders()), 'Content-Type': 'application/json' }
  const agents = await (await fetch(BASE + '/api/agents', { headers })).json()
  const bad = agents.filter(a => hasStub(a.model) || hasStub(a.providerId))
  console.log(`面板 Agent：${agents.length} 个，其中 ${bad.length} 个绑定了测试桩模型`)
  for (const a of bad) {
    console.log(`  · ${a.id.padEnd(16)} model=${a.model} provider=${a.providerId || '(空)'}`)
  }
  if (!bad.length) return

  if (CHECK) { changes.push(`面板 ${bad.length} 个 Agent 待修复`); return }

  for (const a of bad) {
    const body = { ...a, model: '', providerId: '' }
    const r = await fetch(BASE + '/api/agents/' + encodeURIComponent(a.id), {
      method: 'PUT', headers, body: JSON.stringify(body)
    })
    if (!r.ok) {
      const t = await r.text().catch(() => '')
      console.log(`  ✗ ${a.id} 修复失败 ${r.status} ${t.slice(0, 120)}`)
      continue
    }
    console.log(`  ✓ ${a.id} → 清空绑定（回落到默认提供方模型）`)
    changes.push(`面板 ${a.id}`)
  }
}

// 外部 Agent 的配置文件：把 e2e-stub 摘干净
const FILES = [
  ['opencode', join(homedir(), '.config', 'opencode', 'opencode.json')],
  ['openclaw', join(homedir(), '.openclaw', 'openclaw.json')],
  // 下面两个路径与 web/e2e/user-issues-suite.mjs 里查的是同一批：
  // pi 把模型放在 .pi/agent/models.json，kimi 是 .kimi-code/config.toml（不是 .kimi）
  ['pi', join(homedir(), '.pi', 'agent', 'models.json')],
  ['kimi', join(homedir(), '.kimi-code', 'config.toml')]
]

// TOML 是纯文本，改起来只需替换模型名——但要保证只改「模型值」，
// 不能碰到 provider 名或注释里恰好出现的同名字符串。
function fixToml(name, path, raw) {
  const lines = raw.split(/\r?\n/)
  let touched = 0
  const out = lines.map(line => {
    // 形如：model = "e2e-stub-model"  /  default_model = "fusion"
    const m = line.match(/^(\s*[\w.-]*model\s*=\s*)"([^"]*)"(.*)$/i)
    if (!m) return line
    const val = m[2]
    if (!val.toLowerCase().includes(STUB)) return line
    touched++
    return `${m[1]}"${REAL_MODEL}"${m[3]}`
  })
  // 形如 [models.fusion] provider="fusion" model="e2e-stub-model" 已由上面覆盖；
  // 另有 models 表里的 model = "..." 也是同一正则。
  if (!touched) return null
  return out.join('\n')
}

function fixExternal() {
  for (const [name, path] of FILES) {
    if (!existsSync(path)) { console.log(`外部 ${name}：配置不存在，跳过`); continue }
    const raw = readFileSync(path, 'utf8')
    if (!raw.toLowerCase().includes(STUB)) { console.log(`外部 ${name}：无残留`); continue }

    // TOML：只替换模型值
    if (path.endsWith('.toml')) {
      const fixed = fixToml(name, path, raw)
      if (!fixed) { console.log(`外部 ${name}：含残留但未识别到可替换的 model 行，需人工处理`); changes.push(`外部 ${name}（需人工）`); continue }
      if (CHECK) { changes.push(`外部 ${name}`); continue }
      writeFileSync(path, fixed, 'utf8')
      console.log(`外部 ${name}：已清理残留（模型 → ${REAL_MODEL}）`)
      changes.push(`外部 ${name}`)
      continue
    }

    let cfg
    try { cfg = JSON.parse(raw) } catch (e) {
      console.log(`外部 ${name}：JSON 解析失败，跳过（${e.message}）`)
      continue
    }
    const before = JSON.stringify(cfg)

    // opencode：model = "fusion/e2e-stub-model" → "fusion/<真实模型>"；provider.models 里删掉该模型
    if (typeof cfg.model === 'string' && hasStub(cfg.model)) {
      cfg.model = 'fusion/' + REAL_MODEL
    }
    for (const p of Object.values(cfg.provider || {})) {
      if (p && p.models) {
        for (const key of Object.keys(p.models)) {
          if (hasStub(key)) delete p.models[key]
        }
      }
    }
    // openclaw / pi：agents.defaults.model.primary 与 models.providers.*.models[]
    if (hasStub(cfg.agents?.defaults?.model?.primary)) {
      cfg.agents.defaults.model.primary = 'fusion/' + REAL_MODEL
    }
    for (const p of Object.values(cfg.models?.providers || {})) {
      if (Array.isArray(p?.models)) {
        p.models = p.models.filter(m => !hasStub(m?.id) && !hasStub(m?.name))
        if (!p.models.length) p.models.push({ id: REAL_MODEL, name: REAL_MODEL })
      }
    }
    // pi：顶层 providers.*.models[] 是数组形式（与 openclaw 的 models.providers 不同层）
    for (const p of Object.values(cfg.providers || {})) {
      if (Array.isArray(p?.models)) {
        p.models = p.models.filter(m => !hasStub(m?.id) && !hasStub(m?.name))
        if (!p.models.length) p.models.push({ id: REAL_MODEL, name: REAL_MODEL })
      }
    }

    if (JSON.stringify(cfg) === before) { console.log(`外部 ${name}：无需改动`); continue }
    if (CHECK) { changes.push(`外部 ${name}`); continue }
    writeFileSync(path, JSON.stringify(cfg, null, 2) + '\n', 'utf8')
    console.log(`外部 ${name}：已清理残留（主模型 → ${REAL_MODEL}）`)
    changes.push(`外部 ${name}`)
  }
}

await fixPanel()
fixExternal()

console.log(`\n${CHECK ? '待修复' : '已修复'}：${changes.length ? changes.join('、') : '无'}`)
if (CHECK && changes.length) process.exit(1)