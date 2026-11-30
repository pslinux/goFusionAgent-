<template>
  <div class="page scroll">
    <div class="page-head">
      <div>
        <h2>Agent 工具管理</h2>
        <p class="desc">
          管理已整合的 AI 编程代理。内置 {{ builtinCount }} 款（含面板自带、无需安装的 <b>Fusion Agent</b>）。
          「检测」查命令是否可用，「升级」按包管理器更新到最新版，「修复」在 Agent 不可用时自动校准模型、重写配置，必要时升级。
        </p>
        <p class="desc tip">
          <Icon name="info" :size="13" /> 若某个工具「没用上面板配置的模型」或「一直要求登录」，通常是它<b>自带的配置文件覆盖了面板注入</b>
          （Claude Code 的 <code>~/.claude/settings.json</code>、OpenCode 的 <code>opencode.json</code> 等）。
          点 <b>修复</b> 会一次性处理这些问题；点 <b>配置</b> 可查看将要写入的原文。
        </p>
      </div>
      <div class="head-actions">
        <button class="btn ghost" :disabled="checkingAll" @click="checkAll">
          {{ checkingAll ? '检测中…' : '全部检测' }}
        </button>
        <button class="btn ghost" :disabled="versioning" @click="checkVersions">
          {{ versioning ? '检查更新…' : '检查更新' }}
        </button>
        <button class="btn ghost" title="从 VS Code / CodeBuddy / Claude / Gemini 等导入技能" @click="openSkillImport">
          <Icon name="download" :size="13" /> 导入技能
        </button>
        <button class="btn" @click="resetForm">＋ 新增 Agent</button>
      </div>
    </div>

    <!-- 监察史巡检：默认 Agent 兼任总管，巡检各 Agent 与终端状态 -->
    <InspectorCard ref="inspectorEl" />

    <div class="kpis">
      <div class="kpi"><span class="kpi-label">内置</span><span class="kpi-value">{{ builtinCount }}</span></div>
      <div class="kpi"><span class="kpi-label">自定义</span><span class="kpi-value">{{ agents.length - builtinCount }}</span></div>
      <div class="kpi"><span class="kpi-label">命令可用</span><span class="kpi-value ok">{{ availableCount }}</span></div>
      <div class="kpi"><span class="kpi-label">未安装</span><span class="kpi-value warn">{{ checkedCount - availableCount }}</span></div>
      <div class="kpi">
        <span class="kpi-label">默认 Agent</span>
        <span class="kpi-value default-kpi">{{ defaultAgentName }}</span>
      </div>
      <div class="kpi">
        <span class="kpi-label">修复工具</span>
        <span class="kpi-value repair-kpi" title="某个 Agent 损坏时，由它推动修复">{{ repairAgentName }}</span>
      </div>
    </div>

    <div class="card">
      <div class="card-head">
        <span>Agent 列表</span>
        <input v-model="filter" class="filter" placeholder="搜索名称或命令…" />
      </div>
      <div class="tbl-wrap">
        <table>
          <thead>
            <tr>
              <th></th><th>名称</th><th>启动命令</th><th>版本</th>
              <th>默认模型</th><th>提供方</th><th>可用性</th><th class="ops-col">操作</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="a in filtered" :key="a.id" :class="{ editing: form.id === a.id && editing }">
              <td class="ico"><Icon :name="agentIconName(a.id)" :size="14" /></td>
              <td>
                <div class="name">
                  {{ a.name }}
                  <span v-if="a.builtin" class="builtin" title="内置（可编辑不可删）">内置</span>
                  <span v-if="a.id === defaultAgentId" class="default-tag" title="新建终端默认使用它">默认</span>
                </div>
                <div class="aid">{{ a.id }}</div>
              </td>
              <td><code>{{ a.command === '__self__' ? '（面板自带）' : (a.command || 'shell') }}{{ a.args ? ' ' + a.args : '' }}</code></td>
              <td class="nowrap">
                <span v-if="versions[a.id] && versions[a.id].version" class="ver">v{{ versions[a.id].version }}</span>
                <span v-else class="dim">—</span>
                <span v-if="versions[a.id] && versions[a.id].manager && versions[a.id].manager !== 'unknown'"
                      class="mgr" :title="'安装来源：' + versions[a.id].manager">{{ versions[a.id].manager }}</span>
              </td>
              <td class="nowrap">{{ a.model || '—' }}</td>
              <td class="nowrap dim">{{ a.providerId || '—' }}</td>
              <td>
                <span v-if="checks[a.id] === undefined" class="dim">未检测</span>
                <span v-else-if="checking[a.id]" class="dim">检测中…</span>
                <span v-else-if="checks[a.id].available" class="ok" :title="checks[a.id].path">✓ 可用</span>
                <span v-else class="bad" :title="checks[a.id].reason">{{ shortReason(checks[a.id]) }}</span>
              </td>
              <td class="ops">
                <button class="btn ghost sm" @click="edit(a)">编辑</button>
                <button class="btn ghost sm" @click="diagnose(a)" title="逐项体检：命令/版本/配置/网关/模型/实测">诊断</button>
                <button class="btn sm repair-btn" :disabled="repairing[a.id]"
                        @click="repair(a)" title="自动修复：校准模型 → 重写配置 → 必要时升级 → 复测">
                  {{ repairing[a.id] ? '修复中…' : '修复' }}
                </button>
                <button class="btn sm upd-btn" :disabled="upgrading[a.id] || !canUpgrade(a)"
                        :title="upgradeTip(a)" @click="upgrade(a)">
                  {{ upgrading[a.id] ? '升级中…' : '⤒ 升级' }}
                </button>
                <button class="btn sm cfg-btn" @click="openConfig(a)" title="查看/写入该工具指向面板网关的配置">配置</button>
                <button v-if="a.id !== defaultAgentId" class="btn ghost sm" @click="setDefault(a)" title="设为默认 Agent">设为默认</button>
                <button v-if="a.id !== repairAgentId" class="btn ghost sm" @click="setRepairAgent(a)" title="设为修复工具：其它 Agent 损坏时由它推动修复">设为修复工具</button>
                <span v-else class="repair-tag" title="当前修复工具">修复工具</span>
                <button v-if="!a.builtin" class="btn danger sm" @click="remove(a.id)">删除</button>
              </td>
            </tr>
            <tr v-if="filtered.length === 0">
              <td colspan="8" class="empty">没有匹配「{{ filter }}」的 Agent</td>
            </tr>
          </tbody>
        </table>
      </div>
    </div>

    <div class="card">
      <div class="card-head">
        <span>{{ editing ? '编辑 Agent：' + (form.name || form.id) : '新增 Agent' }}</span>
        <span v-if="editing && form.builtin" class="dim">内置 Agent 可编辑，但不可删除</span>
        <button v-if="editing" class="btn ghost sm" style="margin-left:auto" @click="resetForm">取消编辑</button>
      </div>
      <div class="form">
        <label class="row"><span>名称</span><input v-model="form.name" placeholder="Claude Code" /></label>
        <label class="row"><span>ID</span>
          <input v-model="form.id" :disabled="editing" placeholder="留空自动生成，如 my-agent" />
          <span v-if="editing" class="hint" title="内置/已存在的 Agent 不允许改 ID，避免目录绑定失效">不可改</span>
          <span v-else-if="!form.id && form.name" class="hint">将生成：{{ slugify(form.name) }}</span>
        </label>
        <label class="row"><span>图标</span><input v-model="form.icon" style="width:70px" placeholder="图标名（可选）" /></label>
        <label class="row"><span>启动命令</span><input v-model="form.command" placeholder="claude 或 C:\path\claude.exe" /></label>
        <label class="row wide"><span>默认参数</span><input v-model="form.args" placeholder="--dangerously-skip-permissions" /></label>
        <label class="row"><span>默认模型</span><input v-model="form.model" placeholder="claude-sonnet-4-20250514" /></label>
        <label class="row"><span>提供方</span>
          <select v-model="form.providerId">
            <option value="">（不指定）</option>
            <option v-for="p in state.providers" :key="p.id" :value="p.id">{{ p.name }}</option>
          </select>
        </label>
        <label class="row wide"><span>描述</span><input v-model="form.description" placeholder="一句话说明该 Agent 的定位" /></label>
        <label class="row wide"><span>环境变量</span>
          <textarea v-model="form.envText" rows="3" placeholder='{"HTTP_PROXY":"http://127.0.0.1:7890"}'></textarea>
        </label>
      </div>

      <!-- 提示词规则并入 Agent 关联（用户要求：提示词规则并入 Agent 关联）
           之所以放在「编辑 Agent」里而不是只留顶栏入口：
           规则的真实归属是「这个 Agent 的行为约束」，用户改 Agent 时最该看见它。 -->
      <div class="rules-block">
        <div class="rb-head">
          <span><Icon name="file-text" :size="13" /> 提示词规则（与当前 Agent 关联）</span>
          <span class="dim">对所有对话生效；内置 Agent 直接进系统提示，外部 CLI 写入其约定文件</span>
          <button class="btn ghost sm" style="margin-left:auto" @click="openRulesFromAgent">在弹窗中编辑</button>
        </div>
        <label class="rb-switch">
          <input v-model="agentRules.enabled" type="checkbox" />
          <span>为该 Agent 启用规则</span>
          <small v-if="agentRules.enabled">保存 Agent 时一并写入</small>
        </label>
        <div class="rb-row">
          <span class="hint">生效范围</span>
          <label class="rb-rd"><input v-model="agentRules.scope" type="radio" value="all" /> 内置 + 外部 CLI</label>
          <label class="rb-rd"><input v-model="agentRules.scope" type="radio" value="builtin" /> 仅内置</label>
        </div>
        <textarea v-model="agentRules.text" class="rb-text" rows="4"
                  placeholder="- 回答用中文，先给结论&#10;- 改动前先读文件，不要凭记忆猜"></textarea>
        <div class="rb-foot">
          <span class="dim">{{ (agentRules.text || '').length }} 字符</span>
          <span v-if="agentRules.msg" :class="agentRules.msgType === 'bad' ? 'bad' : 'dim'">{{ agentRules.msg }}</span>
          <!-- 独立保存：规则块在「新增 Agent」表单里，若只提供「保存 Agent」，
               用户没填名称/命令时点它是提前 return，规则根本存不上（E2E 抓到的真问题）。 -->
          <button class="btn ghost sm" style="margin-left:auto" @click="saveRulesOnly">保存规则</button>
        </div>
      </div>
      <div class="actions">
        <button class="btn" :disabled="saving" @click="save">{{ saving ? '保存中…' : '保存 Agent' }}</button>
        <button v-if="editing" class="btn ghost" @click="check(form.id)">检测命令</button>
        <span v-if="formErr" class="bad">{{ formErr }}</span>
      </div>
    </div>

    <!-- 诊断 / 修复结果弹窗 -->
    <div v-if="dlg.open" class="mask" @click.self="closeDlg">
      <div class="dlg wide">
        <div class="dlg-head">
          <span v-if="dlg.agent" class="dlg-title"><Icon :name="agentIconName(dlg.agent.id)" :size="14" /> {{ dlg.agent.name }} · {{ dlg.mode === 'diag' ? '诊断结果' : '修复结果' }}</span>
          <span v-if="dlg.report" class="verdict" :class="dlg.report.verdict">{{ verdictText(dlg.report.verdict) }}</span>
          <button class="dlg-x" @click="closeDlg">×</button>
        </div>
        <div class="dlg-body">
          <div v-if="dlg.loading" class="dim">正在检查（深度检测会真跑一次问答，可能需要 1-2 分钟）…</div>

          <!-- 诊断明细 -->
          <template v-else-if="dlg.report">
            <p class="summary">{{ dlg.report.summary }}</p>
            <div class="checks">
              <div v-for="it in dlg.report.items" :key="it.key" class="check">
                <span class="ck-ico" :class="it.status">{{ statusIcon(it.status) }}</span>
                <div class="ck-body">
                  <div class="ck-label">
                    {{ it.label }}
                    <span v-if="it.fixable" class="fixable">可自动修复</span>
                  </div>
                  <div class="ck-detail">{{ it.detail }}</div>
                  <div v-if="it.fixHint && it.status !== 'ok'" class="ck-hint">{{ it.fixHint }}</div>
                </div>
              </div>
            </div>

            <!-- 修复步骤 -->
            <template v-if="dlg.steps && dlg.steps.length">
              <div class="steps-head">修复步骤</div>
              <div class="steps">
                <div v-for="(s, i) in dlg.steps" :key="i" class="step">
                  <span class="ck-ico" :class="s.ok ? 'ok' : 'fail'">{{ s.ok ? '✓' : '✕' }}</span>
                  <div class="ck-body">
                    <div class="ck-label">{{ s.label }}<span class="ms">{{ s.ms }}ms</span></div>
                    <pre class="ck-log">{{ s.detail }}</pre>
                  </div>
                </div>
              </div>
            </template>

            <div v-if="dlg.manual && dlg.manual.length" class="manual">
              <div class="manual-head">需要你手动处理</div>
              <ul><li v-for="(m, i) in dlg.manual" :key="i">{{ m }}</li></ul>
            </div>
          </template>
        </div>
        <div class="dlg-foot">
          <button class="btn ghost" @click="closeDlg">关闭</button>
          <button v-if="dlg.mode === 'diag'" class="btn" :disabled="repairing[dlg.agent?.id]"
                  @click="repair(dlg.agent)">
            {{ repairing[dlg.agent?.id] ? '修复中…' : '一键修复' }}
          </button>
          <button v-else class="btn ghost" @click="rediagnose">重新诊断</button>
        </div>
      </div>
    </div>

    <!-- 升级结果弹窗 -->
    <div v-if="up.open" class="mask" @click.self="up.open = false">
      <div class="dlg wide">
        <div class="dlg-head">
          <span v-if="up.agent" class="dlg-title"><Icon :name="agentIconName(up.agent.id)" :size="14" /> {{ up.agent.name }} · 升级结果</span>
          <span class="verdict" :class="up.result?.ok ? 'ok' : 'fail'">{{ up.result?.ok ? '成功' : '失败' }}</span>
          <button class="dlg-x" @click="up.open = false">×</button>
        </div>
        <div class="dlg-body">
          <div v-if="up.loading" class="dim">正在执行升级，可能需要几分钟…</div>
          <template v-else-if="up.result">
            <div class="up-row">
              <span class="cfg-label">命令</span>
              <code>{{ up.result.command }}</code>
            </div>
            <div class="up-row">
              <span class="cfg-label">版本</span>
              <code>{{ up.result.before || '?' }}</code> → <code class="hl">{{ up.result.after || '?' }}</code>
              <span v-if="up.result.changed" class="cfg-tag exists">已更新</span>
              <span v-else class="cfg-tag">未变化（可能已是最新）</span>
            </div>
            <div class="up-row"><span class="cfg-label">耗时</span><span class="dim">{{ up.result.durationS }} 秒</span></div>
            <p v-if="up.result.error" class="bad">{{ up.result.error }}</p>
            <div class="cfg-code-head"><span>升级日志</span></div>
            <pre class="cfg-code">{{ up.result.log || '（无输出）' }}</pre>
          </template>
        </div>
        <div class="dlg-foot">
          <button class="btn" @click="up.open = false">关闭</button>
        </div>
      </div>
    </div>

    <!-- 配置接入弹窗 -->
    <div v-if="cfgModal.open" class="mask" @click.self="closeConfig">
      <div class="dlg">
        <div class="dlg-head">
          <span v-if="cfgModal.agent" class="dlg-title"><Icon :name="agentIconName(cfgModal.agent.id)" :size="14" /> {{ cfgModal.agent.name }} · 接入配置</span>
          <button class="dlg-x" @click="closeConfig">×</button>
        </div>
        <div v-if="cfgModal.loading" class="dlg-body dim">读取中…</div>
        <div v-else-if="cfgModal.plan" class="dlg-body">
          <div class="cfg-row">
            <span class="cfg-label">配置文件</span>
            <code class="cfg-path">{{ cfgModal.plan.path || '（无固定配置文件）' }}</code>
            <span v-if="cfgModal.plan.path" class="cfg-tag" :class="cfgModal.plan.exists ? 'exists' : 'missing'">
              {{ cfgModal.plan.exists ? '已存在' : '不存在' }}
            </span>
          </div>
          <div class="cfg-row">
            <span class="cfg-label">格式</span>
            <span class="cfg-tag">{{ cfgModal.plan.kind }}</span>
            <span v-if="cfgModal.plan.manual" class="cfg-tag warn">需手动合并</span>
          </div>
          <p class="cfg-note">{{ cfgModal.plan.notes }}</p>
          <div v-if="cfgModal.plan.extra" class="cfg-extra">
            <span v-for="(v, k) in cfgModal.plan.extra" :key="k">
              <code>{{ k }}</code> = <code>{{ v }}</code>
            </span>
          </div>
          <div class="cfg-code-head">
            <span>应写入的内容</span>
            <button class="btn ghost sm" @click="copySnippet">复制</button>
          </div>
          <pre class="cfg-code">{{ cfgModal.plan.snippet }}</pre>
          <p v-if="cfgModal.msg" class="cfg-msg" :class="cfgModal.ok ? 'ok' : 'bad'">{{ cfgModal.msg }}</p>
        </div>
        <div class="dlg-foot">
          <button class="btn ghost" @click="closeConfig">关闭</button>
          <button v-if="cfgModal.plan && !cfgModal.plan.manual && cfgModal.plan.path"
                  class="btn" :disabled="cfgModal.writing" @click="applyConfig">
            {{ cfgModal.writing ? '写入中…' : '写入配置文件' }}
          </button>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup>
import { computed, onMounted, reactive, ref } from 'vue'
import { api } from '../api'
import { state, init } from '../store'
import { toast, confirmBox } from '../ui/feedback'
import { openSkillImport } from '../ui/skillImport'
import { rulesDlg, loadRules, saveRules } from '../ui/rules'
import InspectorCard from '../components/InspectorCard.vue'
import Icon from '../components/Icon.vue'
import { agentIconName } from '../ui/agentIcon'

const agents = ref([])
const editing = ref(false)
const checks = reactive({})
const checking = reactive({})
const checkingAll = ref(false)
const saving = ref(false)
const formErr = ref('')
const filter = ref('')

// 版本 / 升级
const versions = ref({})
const versioning = ref(false)
const upgrading = reactive({})

// 诊断 / 修复
const repairing = reactive({})
const dlg = reactive({ open: false, mode: 'diag', agent: null, loading: false, report: null, steps: null, manual: null })
const up = reactive({ open: false, agent: null, loading: false, result: null })

const defaultAgentId = ref('fusion')
// 修复工具：某个 Agent 损坏时由它推动修复，与 defaultAgentId 互相独立
const repairAgentId = ref('fusion')

const emptyForm = { name: '', id: '', icon: '', command: '', args: '', model: '', providerId: '', description: '', envText: '', builtin: false }
const form = reactive({ ...emptyForm })

// 与 Agent 关联的提示词规则（编辑区里就地改，保存 Agent 时一并落盘）
const agentRules = reactive({ enabled: false, scope: 'all', text: '', msg: '', msgType: 'ok' })

// 巡检卡片的引用：手动巡检后刷新列表可用（当前仅保留实例，避免重复请求）
const inspectorEl = ref(null)

async function loadInspector() {
  // 组件自己会在 onMounted 拉状态；这里只保证「进入页面就能看到」
  try { await inspectorEl.value?.reload?.({ silent: true }) } catch (e) { /* ignore */ }
}

async function loadAgentRules() {
  try {
    const r = await api.promptRules({})
    agentRules.enabled = r.enabled === true
    agentRules.scope = r.scope || 'all'
    agentRules.text = r.text || ''
    agentRules.msg = ''
  } catch (e) {
    agentRules.msg = '读取规则失败：' + e.message
    agentRules.msgType = 'bad'
  }
}

// openRulesFromAgent 打开全局规则弹窗（与顶栏同一个弹窗，避免两套编辑器）
function openRulesFromAgent() {
  rulesDlg.open = true
  loadRules(api).catch(() => {})
}

// saveAgentRules 把编辑区里的规则写回配置；失败不阻断 Agent 保存，
// 但要在界面上说清楚（否则用户以为规则也保存了）。
async function saveAgentRules() {
  try {
    const cfg = await api.config()
    await api.saveConfigFull({
      ...cfg,
      promptRules: {
        enabled: agentRules.enabled,
        text: agentRules.text,
        scope: agentRules.scope
      }
    })
    agentRules.msg = '规则已随 Agent 一并保存'
    agentRules.msgType = 'ok'
    return true
  } catch (e) {
    agentRules.msg = '规则保存失败：' + e.message
    agentRules.msgType = 'bad'
    return false
  }
}

const cfgModal = reactive({ open: false, loading: false, writing: false, agent: null, plan: null, msg: '', ok: false })

const builtinCount = computed(() => agents.value.filter(a => a.builtin).length)
const checkedCount = computed(() => Object.keys(checks).length)
const availableCount = computed(() => Object.values(checks).filter(c => c && c.available).length)
const defaultAgentName = computed(() => {
  const a = agents.value.find(x => x.id === defaultAgentId.value)
  return a ? a.name : (defaultAgentId.value || '—')
})
const repairAgentName = computed(() => {
  const a = agents.value.find(x => x.id === repairAgentId.value)
  return a ? a.name : (repairAgentId.value || '—')
})
const filtered = computed(() => {
  const kw = filter.value.trim().toLowerCase()
  if (!kw) return agents.value
  return agents.value.filter(a =>
    (a.name || '').toLowerCase().includes(kw) ||
    (a.id || '').toLowerCase().includes(kw) ||
    (a.command || '').toLowerCase().includes(kw))
})

function shortReason(c) {
  if (!c) return '不可用'
  const r = c.reason || '不可用'
  return r.length > 18 ? r.slice(0, 18) + '…' : r
}

function statusIcon(s) {
  return s === 'ok' ? '✓' : s === 'warn' ? '!' : s === 'skip' ? '·' : '✕'
}

function verdictText(v) {
  return v === 'ok' ? '一切正常' : v === 'degraded' ? '有警告' : '不可用'
}

function canUpgrade(a) {
  const v = versions.value[a.id]
  if (!v) return false
  if (a.command === '__self__') return false
  return !!(v.installed && v.canUpgrade && v.upgradeCmd)
}

function upgradeTip(a) {
  const v = versions.value[a.id]
  if (!v) return '先点「检查更新」获取版本信息'
  if (a.command === '__self__') return '内置 Agent 随面板升级'
  if (!v.installed) return '未安装：' + (v.note || '请先安装')
  if (!v.canUpgrade) return v.note || '未识别到可用的升级方式'
  return '将执行：' + v.upgradeCmd
}

// ---------- 版本 ----------

async function checkVersions() {
  versioning.value = true
  try {
    const r = await api.allAgentVersions(true)
    const map = {}
    for (const it of r.items || []) map[it.agentId] = it
    versions.value = map
    const inst = (r.items || []).filter(x => x.installed).length
    toast(`已检查 ${r.items.length} 个 Agent：${inst} 个已安装`)
  } catch (e) {
    toast('检查更新失败：' + e.message, 'error', 4200)
  } finally {
    versioning.value = false
  }
}

async function upgrade(a) {
  if (upgrading[a.id]) return
  const v = versions.value[a.id]
  const ok = await confirmBox({
    title: '升级 ' + a.name,
    message: `将执行：${v?.upgradeCmd}\n\n当前版本 ${v?.version || '未知'}。升级过程会联网下载，可能需要几分钟。`,
    confirmText: '开始升级'
  })
  if (!ok) return
  upgrading[a.id] = true
  up.open = true
  up.agent = a
  up.loading = true
  up.result = null
  try {
    up.result = await api.upgradeAgent(a.id)
    if (up.result.ok) {
      toast(up.result.changed ? `已升级到 ${up.result.after}` : '升级完成（版本未变化）')
    } else {
      toast('升级失败：' + (up.result.error || '见日志'), 'error', 5200)
    }
    // 升级后刷新版本与可用性
    await checkVersions()
    await check(a.id)
  } catch (e) {
    toast('升级失败：' + e.message, 'error', 5200)
    up.result = { ok: false, log: String(e.message), before: v?.version, after: '', command: v?.upgradeCmd }
  } finally {
    upgrading[a.id] = false
    up.loading = false
  }
}

// ---------- 诊断 / 修复 ----------

async function diagnose(a) {
  dlg.open = true
  dlg.mode = 'diag'
  dlg.agent = a
  dlg.loading = true
  dlg.report = null
  dlg.steps = null
  dlg.manual = null
  try {
    dlg.report = await api.diagnoseAgent(a.id, true)
  } catch (e) {
    toast('诊断失败：' + e.message, 'error', 4200)
  } finally {
    dlg.loading = false
  }
}

function rediagnose() {
  const a = dlg.agent
  if (a) diagnose(a)
}

async function repair(a) {
  if (!a || repairing[a.id]) return
  const ok = await confirmBox({
    title: '修复 ' + a.name,
    message: '将依次执行：校准模型与提供方 → 重写配置文件（旧文件备份为 .bak）→ 缺失时安装/升级 → 深度复测。\n\n期间会调用该 Agent 真实发一次问答，可能需要 1-2 分钟。',
    confirmText: '开始修复'
  })
  if (!ok) return

  repairing[a.id] = true
  dlg.open = true
  dlg.mode = 'repair'
  dlg.agent = a
  dlg.loading = true
  dlg.report = null
  dlg.steps = null
  dlg.manual = null
  try {
    const r = await api.repairAgent(a.id)
    dlg.report = r.after
    dlg.steps = r.steps || []
    dlg.manual = r.manualSteps || []
    if (r.fixed) toast('修复成功：' + r.summary)
    else if (r.ok) toast(r.summary)
    else toast('修复未完成：' + r.summary, 'error', 6000)
    await load()
    await check(a.id)
  } catch (e) {
    toast('修复失败：' + e.message, 'error', 5200)
  } finally {
    repairing[a.id] = false
    dlg.loading = false
  }
}

function closeDlg() {
  dlg.open = false
}

// ---------- 默认 Agent ----------

async function setDefault(a) {
  try {
    const r = await api.setDefaultAgent(a.id)
    defaultAgentId.value = r.defaultAgentId
    toast(`已把「${a.name}」设为默认 Agent`)
    await init()
  } catch (e) {
    toast('设置失败：' + e.message, 'error')
  }
}

// 设置修复工具（其它 Agent 损坏时由它推动修复）
async function setRepairAgent(a) {
  try {
    const r = await api.setRepairAgent(a.id)
    repairAgentId.value = r.repairAgentId
    toast(`已把「${a.name}」设为修复工具`)
    await init()
  } catch (e) {
    // 后端会拒绝未安装的 Agent（救援通道不能本身不可用）
    toast('设置失败：' + e.message, 'error', 6000)
  }
}

// ---------- 配置接入 ----------

async function openConfig(a) {
  cfgModal.open = true
  cfgModal.loading = true
  cfgModal.agent = a
  cfgModal.plan = null
  cfgModal.msg = ''
  try {
    cfgModal.plan = await api.agentConfigPlan(a.id)
  } catch (e) {
    cfgModal.msg = '读取配置方案失败：' + e.message
    cfgModal.ok = false
  } finally {
    cfgModal.loading = false
  }
}

function closeConfig() {
  cfgModal.open = false
  cfgModal.plan = null
  cfgModal.msg = ''
}

async function applyConfig() {
  if (!cfgModal.agent) return
  cfgModal.writing = true
  cfgModal.msg = ''
  try {
    const r = await api.writeAgentConfig(cfgModal.agent.id)
    cfgModal.ok = true
    cfgModal.msg = '已写入 ' + (r.written || cfgModal.plan.path) + '（原文件已备份为 .bak）。请重启该工具的终端生效。'
    toast('配置已写入，重启终端后生效')
  } catch (e) {
    cfgModal.ok = false
    cfgModal.msg = '写入失败：' + e.message
  } finally {
    cfgModal.writing = false
  }
}

async function copySnippet() {
  const s = cfgModal.plan && cfgModal.plan.snippet
  if (!s) return
  try {
    await navigator.clipboard.writeText(s)
    toast('配置内容已复制')
  } catch (e) {
    toast('复制失败：浏览器拒绝剪贴板访问', 'error')
  }
}

// ---------- 增删改查 ----------

function resetForm() {
  editing.value = false
  Object.assign(form, emptyForm)
  formErr.value = ''
}

function edit(a) {
  editing.value = true
  Object.assign(form, {
    ...a,
    args: a.args || '',
    envText: a.env && Object.keys(a.env).length ? JSON.stringify(a.env) : ''
  })
  formErr.value = ''
}

async function load() {
  agents.value = await api.agents()
}

async function check(id) {
  if (!id) return
  checking[id] = true
  try { checks[id] = await api.checkAgent(id) } catch (e) { checks[id] = { available: false, reason: e.message } }
  checking[id] = false
}

async function checkAll() {
  checkingAll.value = true
  await Promise.all(agents.value.map(a => check(a.id)))
  checkingAll.value = false
  toast(`检测完成：${availableCount.value} 个可用，${checkedCount.value - availableCount.value} 个未安装`)
}

function parseEnv(text) {
  if (!text || !text.trim()) return {}
  const obj = JSON.parse(text)
  const out = {}
  Object.keys(obj).forEach(k => { out[k] = String(obj[k]) })
  return out
}

function slugify(name) {
  const ascii = String(name || '')
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, '-')
    .replace(/^-+|-+$/g, '')
  if (ascii) return ascii
  const suffix = Date.now().toString(36).slice(-5)
  return 'agent-' + suffix
}

async function save() {
  formErr.value = ''
  if (!form.name.trim()) { formErr.value = '请填写名称'; return }
  if (!form.command.trim()) { formErr.value = '请填写启动命令'; return }
  let env = {}
  try {
    env = parseEnv(form.envText)
  } catch (e) {
    formErr.value = '环境变量必须是合法 JSON，例如 {"HTTP_PROXY":"http://127.0.0.1:7890"}'
    return
  }
  const payload = {
    name: form.name.trim(),
    id: editing.value ? form.id : (form.id.trim() || slugify(form.name)),
    icon: form.icon || '',
    command: form.command.trim(),
    args: form.args,
    model: form.model,
    providerId: form.providerId,
    description: form.description,
    env,
    builtin: !!form.builtin
  }
  saving.value = true
  try {
    if (editing.value) await api.updateAgent(form.id, { ...payload, id: form.id })
    else await api.saveAgent(payload)
    // 规则与 Agent 一起保存：用户改完 Agent 期望「这一套」都生效，
    // 而不是还要记得去顶栏再点一次保存。
    await saveAgentRules()
    await load()
    await init()
    if (editing.value) await check(form.id)
    resetForm()
    toast(agentRules.msgType === 'bad' ? 'Agent 已保存（规则未保存，见提示）' : 'Agent 与提示词规则已保存',
      agentRules.msgType === 'bad' ? 'error' : 'ok', agentRules.msgType === 'bad' ? 5200 : 2600)
  } catch (e) {
    formErr.value = '保存失败：' + e.message
    toast('保存失败：' + e.message, 'error', 4200)
  } finally {
    saving.value = false
  }
}

async function remove(id) {
  const ok = await confirmBox({
    title: '删除 Agent',
    message: `确定删除「${id}」？该 Agent 的目录绑定会被清空。`,
    confirmText: '删除',
    danger: true
  })
  if (!ok) return
  try {
    await api.deleteAgent(id)
    await load()
    await init()
    toast('已删除')
  } catch (e) {
    toast('删除失败：' + e.message, 'error', 4200)
  }
}

// saveRulesOnly 只保存规则（不动 Agent）。用于「还没填完 Agent 表单，但想先存规则」。
async function saveRulesOnly() {
  const ok = await saveAgentRules()
  if (ok) toast('提示词规则已保存')
  else toast('规则保存失败：' + agentRules.msg, 'error', 4600)
}

onMounted(async () => {
  await load()
  await loadAgentRules()
  await loadInspector()
  if (!form.providerId && state.providers.length) form.providerId = state.providers[0].id
  // 默认 Agent 由后端配置决定
  try {
    const cfg = await api.config()
    if (cfg.defaultAgentId) defaultAgentId.value = cfg.defaultAgentId
    // 修复工具（与默认 Agent 独立）
    if (cfg.repairAgentId) repairAgentId.value = cfg.repairAgentId
  } catch (e) { /* 忽略 */ }
  checkAll()
  checkVersions()
})
</script>

<style scoped>
.page { flex: 1; padding: 20px 24px 40px; }
.page-head { display: flex; align-items: flex-start; gap: 16px; margin-bottom: 14px; }
.page-head h2 { margin-bottom: 4px; }
.desc { color: var(--text-dim); line-height: 1.7; max-width: 900px; font-size: 12.5px; }
.head-actions { margin-left: auto; display: flex; gap: 8px; flex-shrink: 0; }

.kpis { display: grid; grid-template-columns: repeat(auto-fit, minmax(140px, 1fr)); gap: 10px; margin-bottom: 14px; }
.kpi { background: var(--bg-panel); border: 1px solid var(--border); border-radius: 8px; padding: 11px 14px; display: flex; flex-direction: column; gap: 5px; }
.kpi-label { font-size: 11px; color: var(--text-dim); }
.kpi-value { font-size: 17px; font-weight: 600; }
.kpi-value.ok { color: var(--green); }
.kpi-value.warn { color: var(--amber); }
.default-kpi { font-size: 13.5px; }

.card { background: var(--bg-panel); border: 1px solid var(--border); border-radius: 8px; padding: 16px; margin-bottom: 14px; }
.card-head { font-weight: 600; margin-bottom: 12px; display: flex; align-items: center; gap: 10px; flex-wrap: wrap; }
.card-head .dim { color: var(--text-dim); font-size: 11px; font-weight: 400; }
.card-head .filter { margin-left: auto; width: 200px; font-size: 12px; padding: 5px 9px; }

.tbl-wrap { overflow-x: auto; }
table { width: 100%; border-collapse: collapse; }
th, td { text-align: left; padding: 8px 6px; border-bottom: 1px solid var(--border); font-size: 12px; vertical-align: middle; }
th { color: var(--text-dim); white-space: nowrap; font-weight: 500; }
tbody tr:hover { background: rgba(255,255,255,.025); }
tbody tr.editing { background: rgba(79,140,255,.08); }
td.ico { font-size: 15px; text-align: center; width: 30px; }
.name { font-size: 12.5px; }
.builtin { font-size: 9.5px; color: var(--text-dim); border: 1px solid var(--border); border-radius: 4px; padding: 0 5px; margin-left: 6px; }
.default-tag { font-size: 9.5px; color: #ffb454; border: 1px solid rgba(255,180,84,.5); border-radius: 4px; padding: 0 5px; margin-left: 6px; }
.repair-kpi { font-size: 13.5px; color: #7ee0a0; }
.repair-tag { font-size: 9.5px; color: #7ee0a0; border: 1px solid rgba(126,224,160,.5); border-radius: 4px; padding: 0 5px; margin-right: 4px; }
.aid { font-size: 10.5px; color: #6b7280; }
.ops-col { width: 1%; }
td.ops { white-space: nowrap; }
td.ops .btn { margin-right: 4px; margin-bottom: 2px; }
.nowrap { white-space: nowrap; }
.dim { color: var(--text-dim); }
.ok { color: var(--green); }
.bad { color: var(--red); }
.empty { text-align: center; color: var(--text-dim); padding: 18px; }
code { background: #0e1116; padding: 1px 6px; border-radius: 4px; font-size: 11px; }
.ver { font-family: Consolas, "Cascadia Mono", monospace; font-size: 11px; color: #9ec1ff; }
.mgr { font-size: 9.5px; color: var(--text-dim); border: 1px solid var(--border); border-radius: 8px; padding: 0 5px; margin-left: 5px; }

.form { display: grid; grid-template-columns: 1fr 1fr; gap: 12px; max-width: 820px; }
.row { display: flex; align-items: center; gap: 10px; }
.row.wide { grid-column: span 2; }
.row span { width: 78px; color: var(--text-dim); font-size: 12px; flex-shrink: 0; }
.row .hint { width: auto; color: #6b7280; font-size: 10.5px; white-space: nowrap; }
.row input, .row select, .row textarea { flex: 1; min-width: 0; }
.actions { margin-top: 14px; display: flex; gap: 10px; align-items: center; }

.cfg-btn { background: rgba(79,140,255,.16); color: var(--accent); }
.cfg-btn:hover { background: rgba(79,140,255,.26); }
.repair-btn { background: rgba(255,180,84,.16); color: #ffb454; border: 1px solid rgba(255,180,84,.35); }
.repair-btn:hover:not(:disabled) { background: rgba(255,180,84,.28); }
.upd-btn { background: rgba(63,185,80,.14); color: #56d364; border: 1px solid rgba(63,185,80,.32); }
.upd-btn:hover:not(:disabled) { background: rgba(63,185,80,.26); }
.upd-btn:disabled { opacity: .45; }

/* 弹窗 */
.mask { position: fixed; inset: 0; background: rgba(4,6,10,.66); display: flex; align-items: center; justify-content: center; z-index: 9400; }
.dlg { width: min(720px, 92vw); max-height: 86vh; background: var(--bg-panel); border: 1px solid var(--border); border-radius: 11px; box-shadow: 0 22px 60px rgba(0,0,0,.6); display: flex; flex-direction: column; overflow: hidden; }
.dlg.wide { width: min(860px, 94vw); }
.dlg-head { display: flex; align-items: center; gap: 10px; padding: 12px 14px; border-bottom: 1px solid var(--border); font-size: 13.5px; font-weight: 600; }
.dlg-x { margin-left: auto; background: none; border: none; color: var(--text-dim); font-size: 17px; }
.dlg-x:hover { color: var(--red); }
.dlg-body { padding: 14px; overflow-y: auto; display: flex; flex-direction: column; gap: 10px; }
.dlg-foot { display: flex; justify-content: flex-end; gap: 8px; padding: 10px 14px; border-top: 1px solid var(--border); }

.verdict { font-size: 10.5px; font-weight: 500; padding: 2px 8px; border-radius: 9px; }
.verdict.ok { background: rgba(46,160,67,.16); color: #56d364; }
.verdict.degraded { background: rgba(210,153,34,.16); color: var(--amber); }
.verdict.broken { background: rgba(248,81,73,.16); color: #ff7b72; }
.verdict.fail { background: rgba(248,81,73,.16); color: #ff7b72; }

.summary { font-size: 12.5px; color: var(--text); margin: 0; }
.checks, .steps { display: flex; flex-direction: column; gap: 8px; }
.check, .step { display: flex; gap: 10px; align-items: flex-start; background: #12151c; border-radius: 7px; padding: 9px 11px; }
.ck-ico { width: 18px; text-align: center; font-size: 12px; flex-shrink: 0; padding-top: 1px; }
.ck-ico.ok { color: #56d364; }
.ck-ico.warn { color: var(--amber); }
.ck-ico.fail { color: #ff7b72; }
.ck-ico.skip { color: #6b7280; }
.ck-body { flex: 1; min-width: 0; }
.ck-label { font-size: 12px; display: flex; align-items: center; gap: 8px; }
.fixable { font-size: 9.5px; color: var(--accent); border: 1px solid rgba(79,140,255,.4); border-radius: 8px; padding: 0 5px; }
.ck-detail { font-size: 11.5px; color: var(--text-dim); line-height: 1.7; word-break: break-word; margin-top: 2px; }
.ck-hint { font-size: 11px; color: var(--amber); margin-top: 3px; }
.ck-log { font-size: 10.5px; color: #8b949e; background: #0b0d11; border-radius: 5px; padding: 7px 9px; margin: 5px 0 0; white-space: pre-wrap; word-break: break-all; max-height: 200px; overflow: auto; }
.ms { font-size: 9.5px; color: #6b7280; }
.steps-head { font-size: 12px; color: var(--text-dim); margin-top: 4px; }
.manual { background: rgba(210,153,34,.09); border: 1px solid rgba(210,153,34,.3); border-radius: 7px; padding: 10px 12px; }
.manual-head { font-size: 11.5px; color: var(--amber); margin-bottom: 5px; }
.manual ul { margin: 0 0 0 16px; font-size: 11.5px; color: var(--text-dim); line-height: 1.8; }

.up-row { display: flex; align-items: center; gap: 8px; font-size: 11.5px; flex-wrap: wrap; }
.up-row .hl { color: #56d364; }

.cfg-row { display: flex; align-items: center; gap: 8px; font-size: 11.5px; flex-wrap: wrap; }
.cfg-label { color: var(--text-dim); min-width: 62px; }
.cfg-path { font-size: 11px; word-break: break-all; }
.cfg-tag { font-size: 10px; border: 1px solid var(--border); border-radius: 10px; padding: 1px 7px; color: var(--text-dim); }
.cfg-tag.exists { color: var(--green); border-color: rgba(63,185,80,.45); }
.cfg-tag.missing { color: var(--amber); border-color: rgba(210,153,34,.45); }
.cfg-tag.warn { color: var(--amber); border-color: rgba(210,153,34,.45); }
.cfg-note { font-size: 11.5px; color: var(--text-dim); line-height: 1.75; background: #12151c; border-left: 3px solid var(--accent); border-radius: 5px; padding: 8px 11px; }
.cfg-extra { display: flex; flex-wrap: wrap; gap: 8px; font-size: 11px; }
.cfg-code-head { display: flex; align-items: center; justify-content: space-between; font-size: 11.5px; color: var(--text-dim); margin-top: 2px; }
.cfg-code { background: #0b0d11; border: 1px solid var(--border); border-radius: 7px; padding: 12px; font-size: 11px; line-height: 1.7; color: #9ece6a; overflow-x: auto; max-height: 260px; white-space: pre-wrap; word-break: break-all; }
.cfg-msg { font-size: 11.5px; line-height: 1.7; }
.cfg-msg.ok { color: var(--green); }
.cfg-msg.bad { color: var(--red); }
.tip { color: var(--amber) !important; font-size: 11.5px !important; background: rgba(210,153,34,.08); border: 1px solid rgba(210,153,34,.28); border-radius: 7px; padding: 8px 11px !important; }
@media (max-width: 1100px) {
  .form { grid-template-columns: 1fr; }
  .row.wide { grid-column: span 1; }
}
</style>