<template>
  <div class="page scroll">
    <div class="page-head">
      <div>
        <h2>模型网关</h2>
        <p class="desc">
          统一承接四类协议入口（OpenAI chat / Responses、Anthropic messages、Gemini 原生），按模型名自动路由到对应提供方。
        </p>
      </div>
      <div class="head-actions">
        <button class="btn ghost" @click="reload">重新载入</button>
        <button class="btn" :disabled="saving" @click="save">{{ saving ? '保存中…' : '保存配置' }}</button>
      </div>
    </div>

    <!-- 分页签：把长页面拆成 4 个关注点 -->
    <div class="tabs">
      <button v-for="t in TABS" :key="t.id" class="tab" :class="{ on: tab === t.id }"
              role="tab" :aria-selected="tab === t.id" @click="switchTab(t.id)">
        {{ t.label }}<span v-if="t.badge" class="badge">{{ t.badge }}</span>
      </button>
      <span v-if="dirty" class="dirty-hint">● 有未保存的修改</span>
    </div>

    <!-- ===== 概览 ===== -->
    <div v-show="tab === 'overview'" class="panel">
      <div class="kpis">
        <div class="kpi">
          <span class="kpi-label">运行模式</span>
          <span class="kpi-value">{{ mode === 'per-agent' ? '各 Agent 定制' : '统一网关' }}</span>
        </div>
        <div class="kpi">
          <span class="kpi-label">启用提供方</span>
          <span class="kpi-value" :class="{ warn: enabledCount === 0 }">{{ enabledCount }} / {{ providers.length }}</span>
        </div>
        <div class="kpi">
          <span class="kpi-label">累计请求</span>
          <span class="kpi-value">{{ gate.total || 0 }}</span>
        </div>
        <div class="kpi">
          <span class="kpi-label">最近调用</span>
          <span class="kpi-value small">{{ gate.lastPath || '—' }}</span>
        </div>
      </div>

      <div v-if="enabledCount === 0" class="notice warn">
        <Icon name="warning" :size="13" /> 当前没有启用的提供方，所有 Agent 的模型请求都会失败。请到「提供方」页启用至少一个并填写 API Key。
      </div>

      <div class="card">
        <div class="card-head"><span>基础设置</span></div>
        <div class="grid">
          <label>路由模式
            <select v-model="mode">
              <option value="unified">统一网关（按模型名路由）</option>
              <option value="per-agent">各 Agent 定制（按 Agent 绑定的提供方路由）</option>
            </select>
            <small>统一：所有请求按模型名找提供方；定制：按 Agent 配置走各自提供方。</small>
          </label>
          <label>默认提供方
            <select v-model="defaultId">
              <option v-for="p in providers" :key="p.id" :value="p.id">{{ p.name }}（{{ p.id }}）</option>
            </select>
            <small>所有提供方都无法匹配时的兜底。</small>
          </label>
          <label>本地网关地址
            <input v-model="localUrl" placeholder="http://127.0.0.1:8890" />
            <small>注入给 Agent 的 Base URL，留空则用当前监听地址。</small>
          </label>
          <label>访问令牌
            <input v-model="token" placeholder="留空则不校验" />
            <small>Agent 会自动带上；也可用于外部脚本调用。</small>
          </label>
        </div>
        <label class="switch-row">
          <input type="checkbox" v-model="injectEnv" />
          <span>向 Agent 子进程注入网关环境变量</span>
          <small>开启后从面板启动的 Agent 自动指向本网关，无需逐个 CLI 配置。</small>
        </label>

        <!-- 会话保持注入：默认开启，关掉会顺手清理已写入的托管区块 -->
        <div class="ka-row">
          <label class="switch-row" style="margin-top:0">
            <input type="checkbox" v-model="keepAlive" />
            <span>打开终端时注入「会话保持」提示词</span>
            <small>
              开启后每次开终端都会在项目里写入 <code>.fusion/keepalive/</code>（协议 + 状态文件），
              并给 Agent 的约定文件（CLAUDE.md / AGENTS.md / GEMINI.md）追加一段托管区块。
              长任务遇到换模型、终端重启、上下文压缩时可按状态文件续接，不必重头再来。
            </small>
          </label>
          <div class="ka-actions">
            <button class="btn ghost sm" @click="previewKeepAlive">查看协议与目标文件</button>
            <button class="btn ghost sm" :disabled="kaBusy" @click="injectKeepAliveNow">
              {{ kaBusy ? '注入中…' : '立即注入到当前目录' }}
            </button>
          </div>
          <div v-if="kaInfo" class="ka-info">
            <div><b>协议</b> <code>v{{ kaInfo.version }}</code> · 指纹 <code>{{ kaInfo.promptFp || '—' }}</code></div>
            <div><b>目标文件</b>
              <code v-for="f in kaInfo.targets" :key="f">{{ f }}</code>
              <span v-if="kaInfo.injected && kaInfo.injected.length" class="ka-ok">
                （已注入：{{ kaInfo.injected.join('、') }}）
              </span>
              <span v-else class="ka-idle">（当前目录未注入）</span>
            </div>
            <div><b>状态文件</b> <code>{{ kaInfo.statePath }}</code>
              <span :class="kaInfo.hasState ? 'ka-ok' : 'ka-idle'">
                {{ kaInfo.hasState ? '已存在，可直接续接' : '尚未生成' }}
              </span>
            </div>
          </div>
        </div>
      </div>

      <div class="card">
        <div class="card-head"><span>调用统计</span><span class="dim">确认 Agent 是否真的走了本面板网关</span>
          <button class="btn ghost sm" style="margin-left:auto" @click="loadStats">刷新</button>
        </div>
        <div v-if="gate.total" class="stats-body">
          <div class="stat-row"><span>按路径</span>
            <code v-for="(v, k) in gate.byPath" :key="k">{{ k }} ×{{ v }}</code>
          </div>
          <div class="stat-row"><span>按模型</span>
            <code v-for="(v, k) in gate.byModel" :key="k">{{ k }} ×{{ v }}</code>
          </div>
          <div class="stat-row" v-if="gate.byAgent && Object.keys(gate.byAgent).length">
            <span>按 Agent</span>
            <code v-for="(v, k) in gate.byAgent" :key="k">{{ k }} ×{{ v }}</code>
          </div>
          <div class="stat-row" v-if="gate.byStatus">
            <span>按状态</span>
            <code v-for="(v, k) in gate.byStatus" :key="k">{{ k }} ×{{ v }}</code>
          </div>
          <div class="dim small">最近一次：{{ gate.lastPath || '—' }} · {{ gate.lastModel || '—' }} · {{ gate.lastAt || '—' }}</div>
        </div>
        <div v-else class="empty-hint">还没有请求经过网关。打开一个终端或点「诊断」页自检即可产生记录。</div>
      </div>
    </div>

    <!-- ===== 提供方 ===== -->
    <div v-show="tab === 'providers'" class="panel">
      <div class="list-head">
        <span class="dim">共 {{ providers.length }} 个，已启用 {{ enabledCount }} 个</span>
        <div class="head-actions">
          <button class="btn ghost sm" @click="addProvider">＋ 添加提供方</button>
        </div>
      </div>

      <div class="tbl-wrap" v-if="providers.length">
        <div v-for="(p, i) in providers" :key="i" class="prov" :class="{ off: !p.enabled }">
          <div class="prov-top">
            <label class="switch" :title="p.enabled ? '已启用' : '已停用'">
              <input type="checkbox" v-model="p.enabled" />
              <span class="slider"></span>
            </label>
            <input v-model="p.name" class="prov-name" placeholder="提供方名称" />
            <span class="chip">{{ p.id || '未命名' }}</span>
            <span class="chip proto" :class="p.protocol">{{ p.protocol || 'openai' }}</span>
            <span class="chip auth">{{ p.authStyle || 'auto' }}</span>
            <span class="chip key" :class="{ ok: p.hasKey || p.apiKey }">
              {{ (p.hasKey || p.apiKey) ? '已配置' : '缺 Key' }}
            </span>
            <span class="spacer"></span>
            <button class="btn ghost sm" @click="testOne(p)">测试</button>
            <button class="btn danger sm" @click="removeProvider(i)">删除</button>
          </div>
          <div class="prov-grid">
            <label>Base URL
              <input v-model="p.baseUrl" placeholder="https://host/v1" />
            </label>
            <label>API Key
              <input v-model="p.apiKey" type="password"
                     :placeholder="p.hasKey ? '已保存 ' + p.keyHint + '（留空不改）' : 'sk-...'" />
            </label>
            <label>模型（逗号分隔）
              <input v-model="p.modelsText" placeholder="gpt-4o, gpt-4o-mini" />
            </label>
            <label>协议
              <select v-model="p.protocol">
                <option value="openai">openai（chat/completions）</option>
                <option value="anthropic">anthropic（messages）</option>
                <option value="both">both（两种都支持）</option>
              </select>
            </label>
            <label>鉴权方式
              <select v-model="p.authStyle">
                <option value="">auto（按协议推断）</option>
                <option value="bearer">bearer</option>
                <option value="x-api-key">x-api-key</option>
                <option value="both">both</option>
              </select>
            </label>
            <label>优先级
              <input type="number" v-model.number="p.priority" />
            </label>
          </div>
          <div v-if="p.modelsText && p.modelsText.split(',').filter(Boolean).length === 1" class="prov-hint">
            ℹ 只有一个模型：会自动把各 Agent 请求的模型名映射为它。
          </div>
          <div v-if="oneTest[i]" class="prov-test" :class="oneTest[i].ok ? 'ok' : 'bad'">
            <span v-if="oneTest[i].ok">✓ 连通 · {{ oneTest[i].latencyMs }}ms · 上游 {{ oneTest[i].upstreamStatus }}</span>
            <span v-else>✗ {{ oneTest[i].error }}<em v-if="oneTest[i].body"> — {{ String(oneTest[i].body).slice(0, 180) }}</em></span>
          </div>
        </div>
      </div>
      <div v-else class="empty-hint">还没有提供方。点「＋ 添加提供方」开始配置。</div>
    </div>

    <!-- ===== 路由映射 ===== -->
    <div v-show="tab === 'routes'" class="panel">
      <div class="card">
        <div class="card-head"><span>Agent → 提供方 / 模型</span><span class="dim">per-agent 模式下按此路由</span></div>
        <div class="tbl-wrap">
          <table class="route-table">
            <thead><tr><th>Agent</th><th>提供方</th><th>模型</th><th>启动命令</th></tr></thead>
            <tbody>
              <tr v-for="a in agentRows" :key="a.id">
                <td class="nowrap ag-name"><Icon :name="agentIconName(a.id)" :size="13" /> {{ a.name }}</td>
                <td>
                  <select v-model="a.providerId">
                    <option value="">（不指定）</option>
                    <option v-for="p in providers" :key="p.id" :value="p.id">{{ p.name }}</option>
                  </select>
                </td>
                <td><input v-model="a.model" /></td>
                <td><code class="dim">{{ a.command || 'shell' }}</code></td>
              </tr>
            </tbody>
          </table>
        </div>
      </div>
    </div>

    <!-- ===== 诊断与示例 ===== -->
    <div v-show="tab === 'diag'" class="panel">
      <div class="card">
        <div class="card-head">
          <span>连通性自检</span>
          <span class="dim">对每个启用的提供方做一次真实最小外呼</span>
          <button class="btn" style="margin-left:auto" :disabled="testing" @click="testAll">
            {{ testing ? '检测中…' : '全部连通性自检' }}
          </button>
        </div>
        <div v-if="!tests.length" class="empty-hint">点击右上角按钮开始检测；会逐个验证 Key、地址与协议是否可用。</div>
        <div v-else class="test-list">
          <div v-for="t in tests" :key="t.provider" class="test-row" :class="t.ok ? 'ok' : 'bad'">
            <b>{{ t.provider }}</b>
            <span v-if="t.ok">✓ {{ t.latencyMs }}ms · {{ t.model }} · 上游 {{ t.upstreamStatus }}</span>
            <span v-else>✗ {{ t.error }}<em v-if="t.body"> — {{ String(t.body).slice(0, 200) }}</em></span>
          </div>
        </div>
      </div>

      <div class="card">
        <div class="card-head"><span>接入示例</span>
          <button class="btn ghost sm" style="margin-left:auto" @click="copySample">复制</button>
        </div>
        <pre class="code">{{ sample }}</pre>
      </div>
    </div>
  </div>
</template>

<script setup>
import { computed, onMounted, reactive, ref, watch } from 'vue'
import { api } from '../api'
import { state } from '../store'
import { toast, confirmBox } from '../ui/feedback'
import Icon from '../components/Icon.vue'
import { agentIconName } from '../ui/agentIcon'

const mode = ref('unified')
const defaultId = ref('')
const localUrl = ref('')
const token = ref('')
const injectEnv = ref(true)
// 会话保持注入开关（默认开启，config.keepAlive）
const keepAlive = ref(true)
const kaBusy = ref(false)
const kaInfo = ref(null)
// 注入目标按「默认 Agent」判定：它决定写 CLAUDE.md 还是 AGENTS.md
const keepAliveAgentId = computed(() => state.config?.defaultAgentId || 'fusion')
const providers = ref([])
const agentRows = ref([])
const tests = ref([])
const oneTest = reactive({})
const gate = ref({})
const err = ref('')
const saving = ref(false)
const testing = ref(false)
const tab = ref('overview')
const dirty = ref(false)
const snapshot = ref('')

const usableLocal = computed(() => (localUrl.value || 'http://127.0.0.1:8890').replace(/\/+$/, ''))
const enabledCount = computed(() => providers.value.filter(p => p.enabled).length)

const TABS = computed(() => ([
  { id: 'overview', label: '概览' },
  { id: 'providers', label: '提供方', badge: providers.value.length },
  { id: 'routes', label: '路由映射' },
  { id: 'diag', label: '诊断与示例' }
]))

const sample = computed(() => `# OpenAI 兼容（面板启动 Agent 时会自动注入）
export OPENAI_BASE_URL=${usableLocal.value}/v1
export OPENAI_API_KEY=${token.value || 'fusion-local'}

curl ${usableLocal.value}/v1/chat/completions \\
  -H "Authorization: Bearer ${token.value || 'fusion-local'}" \\
  -H "Content-Type: application/json" \\
  -d '{"model":"deepseek-v4-flash","messages":[{"role":"user","content":"hi"}]}'

# Anthropic 原生（Claude Code）
export ANTHROPIC_BASE_URL=${usableLocal.value}
export ANTHROPIC_AUTH_TOKEN=${token.value || 'fusion-local'}

# Gemini 原生（Gemini CLI，面板会自动桥接）
export GOOGLE_GEMINI_BASE_URL=${usableLocal.value}
export GEMINI_API_KEY=${token.value || 'fusion-local'}`)

function payloadOf() {
  return JSON.stringify({
    mode: mode.value,
    defaultId: defaultId.value,
    localUrl: localUrl.value,
    token: token.value,
    injectEnv: injectEnv.value,
    keepAlive: { enabled: keepAlive.value },
    providers: providers.value.map(p => ({
      id: p.id, name: p.name, protocol: p.protocol || 'openai', authStyle: p.authStyle || '',
      baseUrl: p.baseUrl, apiKey: p.apiKey || '', models: splitModels(p.modelsText),
      enabled: p.enabled, priority: p.priority || 0, custom: p.custom, headers: p.headers || {}
    })),
    agents: agentRows.value
  })
}

watch(payloadOf, (now) => { dirty.value = !!snapshot.value && now !== snapshot.value }, { deep: true })

function splitModels(text) {
  return text ? text.split(',').map(s => s.trim()).filter(Boolean) : []
}

// switchTab 切换页签；滚回顶部，避免长页面切换后停在半空。
// 重复点击当前页签时滚回顶部并给一次轻提示，避免「点了没反应」的错觉。
function switchTab(next) {
  const el = document.querySelector('.page')
  if (el) el.scrollTo({ top: 0, behavior: 'smooth' })
  if (tab.value === next) {
    toast('已在「' + tabLabel(next) + '」页，已回到顶部', 'info', 1600)
    return
  }
  tab.value = next
}

function tabLabel(id) {
  const t = TABS.value.find(x => x.id === id)
  return t ? t.label : id
}

async function reload() {
  const [p, cfg] = await Promise.all([api.providers(), api.config()])
  mode.value = p.mode || 'unified'
  defaultId.value = p.default || ''
  localUrl.value = p.localUrl || 'http://127.0.0.1:8890'
  token.value = p.token || ''
  injectEnv.value = p.injectEnv !== false
  keepAlive.value = cfg.keepAlive ? cfg.keepAlive.enabled !== false : true
  providers.value = (p.providers || []).map(x => ({
    ...x,
    protocol: x.protocol || 'openai',
    authStyle: x.authStyle || '',
    modelsText: (x.models || []).join(','),
    headersText: x.headers ? JSON.stringify(x.headers) : ''
  }))
  agentRows.value = (cfg.agents || []).map(a => ({ ...a }))
  snapshot.value = payloadOf()
  dirty.value = false
}

function addProvider() {
  providers.value.push({
    id: 'custom-' + (providers.value.length + 1),
    name: '自定义网关', protocol: 'openai', authStyle: '', baseUrl: 'https://',
    apiKey: '', models: [], modelsText: '', enabled: true, priority: 99, custom: true
  })
  tab.value = 'providers'
}

async function removeProvider(i) {
  const p = providers.value[i]
  const ok = await confirmBox({
    title: '删除提供方',
    message: `确定删除「${p.name || p.id}」？引用它的 Agent 绑定会被清空。`,
    confirmText: '删除',
    danger: true
  })
  if (!ok) return
  providers.value.splice(i, 1)
}

async function save() {
  err.value = ''
  saving.value = true
  try {
    const cfg = await api.config()
    const body = {
      ...cfg,
      gateway: {
        mode: mode.value,
        default: defaultId.value || (providers.value[0] && providers.value[0].id) || '',
        localUrl: usableLocal.value,
        token: token.value,
        injectEnv: injectEnv.value,
        providers: providers.value.map(p => ({
          id: p.id, name: p.name, protocol: p.protocol || 'openai', authStyle: p.authStyle || '',
          baseUrl: p.baseUrl, apiKey: p.apiKey || '', models: splitModels(p.modelsText),
          enabled: p.enabled, priority: p.priority || 0, custom: p.custom, headers: p.headers || {}
        }))
      },
      agents: agentRows.value,
      // 会话保持开关：只提交 enabled，files 交回后端继承（避免前端覆盖用户自定义文件名）
      keepAlive: { enabled: keepAlive.value }
    }
    const res = await api.saveConfigFull(body)
    state.config = res || cfg
    state.gatewayMode = mode.value
    await reload()
    state.providers = providers.value.map(p => ({ ...p, models: splitModels(p.modelsText) }))
    state.agents = agentRows.value
    toast('网关配置已保存')
  } catch (e) {
    err.value = '保存失败：' + e.message
    toast('保存失败：' + e.message, 'error', 4200)
  } finally {
    saving.value = false
  }
}

// ---------- 会话保持 ----------

// previewKeepAlive 读取当前目录的注入状态（目标文件 / 状态文件 / 是否已注入）
async function previewKeepAlive() {
  try {
    const dir = state.currentDir || ''
    kaInfo.value = await api.keepAlive({ dir, agentId: keepAliveAgentId.value })
    if (!kaInfo.value.enabled) {
      toast('会话保持当前是关闭的；打开上方开关并保存后才会注入', 'info', 3600)
    }
  } catch (e) {
    toast('读取会话保持状态失败：' + e.message, 'error', 4200)
  }
}

// injectKeepAliveNow 立即对当前目录注入一次，让「改完开关马上见效」
async function injectKeepAliveNow() {
  if (kaBusy.value) return
  const dir = state.currentDir || ''
  if (!dir) { toast('先在左侧选择一个目录', 'info'); return }
  kaBusy.value = true
  try {
    const r = await api.injectKeepAlive({ dir, agentId: keepAliveAgentId.value })
    if (!r.enabled) {
      toast('已按「关闭」清理：托管区块已从指令文件移除', 'info', 3600)
    } else {
      toast(`已注入：${(r.files || []).join('、') || '仅状态文件'}${r.resumed ? '（检测到已有进度，可直接续接）' : ''}`)
    }
    await previewKeepAlive()
  } catch (e) {
    toast('注入失败：' + e.message, 'error', 4600)
  } finally {
    kaBusy.value = false
  }
}

async function testAll() {
  testing.value = true
  tests.value = []
  for (const p of providers.value) {
    if (!p.enabled) continue
    try {
      tests.value.push({ provider: p.id, ...(await api.testProvider(p.id)) })
    } catch (e) {
      tests.value.push({ provider: p.id, ok: false, error: e.message })
    }
  }
  testing.value = false
  const ok = tests.value.filter(t => t.ok).length
  if (tests.value.length === 0) toast('没有启用的提供方，先启用一个再检测', 'info')
  else if (ok === tests.value.length) toast(`${ok} 个提供方全部连通`)
  else toast(`${tests.value.length - ok} 个提供方连接失败，展开查看原因`, 'error', 4000)
}

async function testOne(p) {
  const idx = providers.value.indexOf(p)
  try {
    oneTest[idx] = await api.testProvider(p.id)
  } catch (e) {
    oneTest[idx] = { ok: false, error: e.message }
  }
  if (oneTest[idx].ok) toast(`${p.name} 连通（${oneTest[idx].latencyMs}ms）`)
  else toast(`${p.name} 连接失败：${oneTest[idx].error}`, 'error', 4200)
}

async function loadStats() {
  try { gate.value = await api.gatewayStats() } catch (e) { gate.value = {} }
}

async function copySample() {
  try {
    await navigator.clipboard.writeText(sample.value)
    toast('示例已复制')
  } catch (e) {
    toast('复制失败：浏览器拒绝了剪贴板访问', 'error')
  }
}

onMounted(async () => {
  try {
    await reload()
    loadStats()
  } catch (e) {
    err.value = e.message
  }
})
</script>

<style scoped>
.page { flex: 1; padding: 20px 24px 40px; }
.page-head { display: flex; align-items: flex-start; gap: 16px; margin-bottom: 14px; }
.page-head h2 { margin-bottom: 4px; }
.desc { color: var(--text-dim); line-height: 1.7; max-width: 860px; font-size: 12.5px; }
.head-actions { margin-left: auto; display: flex; gap: 8px; flex-shrink: 0; }

.tabs { display: flex; align-items: center; gap: 4px; border-bottom: 1px solid var(--border); margin-bottom: 16px; }
.tabs .tab {
  background: none; border: none; border-bottom: 2px solid transparent; color: var(--text-dim);
  padding: 8px 14px; font-size: 13px; display: flex; align-items: center; gap: 6px;
}
.tabs .tab:hover { color: var(--text); }
.tabs .tab.on { color: var(--accent); border-bottom-color: var(--accent); }
.tabs .badge { font-size: 10px; background: rgba(79,140,255,.18); color: var(--accent); border-radius: 9px; padding: 0 6px; }
.dirty-hint { margin-left: auto; font-size: 11px; color: var(--amber); }

.panel { animation: fade .18s ease; }
@keyframes fade { from { opacity: 0; transform: translateY(3px) } to { opacity: 1; transform: none } }

.kpis { display: grid; grid-template-columns: repeat(auto-fit, minmax(170px, 1fr)); gap: 10px; margin-bottom: 16px; }
.kpi { background: var(--bg-panel); border: 1px solid var(--border); border-radius: 8px; padding: 12px 14px; display: flex; flex-direction: column; gap: 6px; }
.kpi-label { font-size: 11px; color: var(--text-dim); }
.kpi-value { font-size: 17px; font-weight: 600; }
.kpi-value.small { font-size: 12.5px; font-weight: 500; word-break: break-all; }
.kpi-value.warn { color: var(--amber); }

.notice { border-radius: 8px; padding: 10px 14px; font-size: 12.5px; margin-bottom: 14px; line-height: 1.6; }
.notice.warn { background: rgba(210,153,34,.12); border: 1px solid rgba(210,153,34,.4); color: var(--amber); }

.card { background: var(--bg-panel); border: 1px solid var(--border); border-radius: 8px; padding: 16px; margin-bottom: 14px; }
.card-head { font-weight: 600; margin-bottom: 12px; display: flex; align-items: center; gap: 10px; flex-wrap: wrap; }
.card-head .dim, .dim { color: var(--text-dim); font-size: 11px; font-weight: 400; }
.grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(250px, 1fr)); gap: 14px; }
.grid label { display: flex; flex-direction: column; gap: 6px; font-size: 12px; color: var(--text-dim); }
.grid label small { color: #6b7280; font-size: 10.5px; line-height: 1.5; }
.switch-row { display: flex; align-items: center; gap: 9px; margin-top: 16px; font-size: 12.5px; flex-wrap: wrap; }
.switch-row small { color: #6b7280; font-size: 10.5px; }

/* 会话保持注入：一眼看出「注入了什么、状态文件在哪、能不能续接」 */
.ka-row { margin-top: 14px; padding-top: 14px; border-top: 1px dashed var(--border); }
.ka-actions { display: flex; gap: 8px; flex-wrap: wrap; margin-top: 10px; }
.ka-info {
  margin-top: 10px; padding: 10px 12px; border-radius: 8px;
  background: rgba(79,140,255,.06); border: 1px solid rgba(79,140,255,.22);
  font-size: 11.5px; color: var(--text-dim); display: flex; flex-direction: column; gap: 6px;
}
.ka-info b { color: var(--text); font-weight: 600; margin-right: 6px; }
.ka-info code {
  background: #0b0d11; border: 1px solid var(--border); border-radius: 4px;
  padding: 1px 6px; margin-right: 6px; color: #9ece6a; word-break: break-all;
}
.ka-ok { color: var(--green); }
.ka-idle { color: var(--text-mute); }

.list-head { display: flex; align-items: center; margin-bottom: 12px; }
.list-head .head-actions { margin-left: auto; }

.prov { background: var(--bg-panel); border: 1px solid var(--border); border-radius: 8px; padding: 12px 14px; margin-bottom: 10px; }
.prov.off { opacity: .62; }
.prov-top { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; margin-bottom: 10px; }
.prov-name { background: transparent; border: 1px solid transparent; font-size: 13px; font-weight: 600; padding: 3px 6px; max-width: 200px; }
.prov-name:hover, .prov-name:focus { border-color: var(--border); background: #0e1116; }
.chip { font-size: 10.5px; color: var(--text-dim); border: 1px solid var(--border); border-radius: 20px; padding: 2px 8px; white-space: nowrap; }
.chip.proto.openai { color: #79c0ff; border-color: rgba(121,192,255,.4); }
.chip.proto.anthropic { color: #d2a8ff; border-color: rgba(210,168,255,.4); }
.chip.proto.both { color: #7ee787; border-color: rgba(126,231,135,.4); }
.chip.key { color: var(--amber); border-color: rgba(210,153,34,.4); }
.chip.key.ok { color: var(--green); border-color: rgba(63,185,80,.4); }
.spacer { flex: 1; }
.prov-grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(190px, 1fr)); gap: 10px; }
.prov-grid label { display: flex; flex-direction: column; gap: 5px; font-size: 11px; color: var(--text-dim); }
.prov-hint { margin-top: 8px; font-size: 11px; color: var(--text-dim); }
.prov-test { margin-top: 8px; font-size: 11.5px; padding: 7px 10px; border-radius: 6px; word-break: break-all; }
.prov-test.ok { background: rgba(63,185,80,.1); color: var(--green); }
.prov-test.bad { background: rgba(248,81,73,.1); color: var(--red); }
.prov-test em { color: var(--text-dim); font-style: normal; }

/* 开关 */
.switch { position: relative; display: inline-block; width: 34px; height: 18px; flex-shrink: 0; }
.switch input { opacity: 0; width: 0; height: 0; }
.switch .slider { position: absolute; inset: 0; background: #2c3240; border-radius: 18px; transition: .18s; cursor: pointer; }
.switch .slider::before { content: ''; position: absolute; width: 13px; height: 13px; left: 2.5px; top: 2.5px; background: #8b93a7; border-radius: 50%; transition: .18s; }
.switch input:checked + .slider { background: rgba(63,185,80,.35); }
.switch input:checked + .slider::before { transform: translateX(16px); background: var(--green); }

.empty-hint { color: var(--text-dim); font-size: 12px; padding: 14px; text-align: center; border: 1px dashed var(--border); border-radius: 8px; }
.stats-body { display: flex; flex-direction: column; gap: 8px; }
.stat-row { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; font-size: 12px; color: var(--text-dim); }
.stat-row span { min-width: 62px; }
.stat-row code { background: #0e1116; border: 1px solid var(--border); border-radius: 5px; padding: 2px 7px; font-size: 11px; color: var(--text); }
.small { font-size: 11px; }
.tbl-wrap { overflow-x: auto; }
.route-table { width: 100%; border-collapse: collapse; }
.route-table th, .route-table td { text-align: left; padding: 7px 6px; border-bottom: 1px solid var(--border); font-size: 12px; }
.route-table th { color: var(--text-dim); }
.nowrap { white-space: nowrap; }
.test-list { display: flex; flex-direction: column; gap: 7px; }
.test-row { font-size: 12px; padding: 8px 12px; border-radius: 7px; border: 1px solid var(--border); background: #0e1116; word-break: break-all; }
.test-row.ok { border-color: rgba(63,185,80,.5); color: var(--green); }
.test-row.bad { border-color: rgba(248,81,73,.5); color: var(--red); }
.test-row b { color: var(--text); margin-right: 8px; }
.test-row em { color: var(--text-dim); font-style: normal; }
.code { background: #0b0d11; border: 1px solid var(--border); padding: 14px; border-radius: 6px; font-size: 11.5px; overflow-x: auto; color: #9ece6a; line-height: 1.75; }
</style>