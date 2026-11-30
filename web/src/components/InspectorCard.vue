<template>
  <div class="insp" :class="{ compact }">
    <div class="ip-head">
      <span class="ip-ico"><Icon name="warning" :size="14" /></span>
      <div class="ip-title">
        <b>监察史巡检</b>
        <span class="ip-sub">
          {{ st.agentName || '默认 Agent' }} 每 {{ st.intervalMinutes || 10 }} 分钟巡检各 Agent 与终端
          <template v-if="st.nextRun"> · 下次 {{ fmtTime(st.nextRun) }}</template>
        </span>
      </div>
      <span class="ip-badge" :class="healthClass">{{ healthText }}</span>
      <button class="btn ghost sm" :disabled="running" @click="runNow">
        {{ running ? '巡检中…' : '立即巡检' }}
      </button>
      <button class="btn ghost sm" @click="toggleOpen">{{ open ? '收起' : '详情' }}</button>
    </div>

    <!-- 展开：设置 + 发现列表 -->
    <div v-if="open" class="ip-body">
      <div class="ip-settings">
        <label class="st-row">
          <input v-model="form.enabled" type="checkbox" @change="save" />
          <span>启用定时巡检</span>
        </label>
        <label class="st-row">
          <span class="st-label">周期</span>
          <select v-model.number="form.intervalMinutes" @change="save">
            <option v-for="m in INTERVALS" :key="m" :value="m">{{ m }} 分钟</option>
          </select>
        </label>
        <label class="st-row">
          <span class="st-label">回看</span>
          <select v-model.number="form.lookbackMinutes" @change="save">
            <option v-for="m in LOOKBACKS" :key="m" :value="m">{{ m }} 分钟</option>
          </select>
        </label>
        <label class="st-row">
          <input v-model="form.autoFix" type="checkbox" @change="save" />
          <span title="只做模型/提供方重新校准，不安装、不升级、不杀进程">自动校准模型（保守）</span>
        </label>
        <label class="st-row">
          <span class="st-label">承担者</span>
          <select v-model="form.agentId" @change="save">
            <option value="">（默认 Agent）</option>
            <option v-for="a in agents" :key="a.id" :value="a.id">{{ a.name }}</option>
          </select>
        </label>
      </div>

      <div v-if="st.lastError" class="ip-err">{{ st.lastError }}</div>

      <div v-if="!findings.length" class="ip-empty">
        <template v-if="st.last">本次巡检未发现问题。</template>
        <template v-else>还没有巡检结果：点「立即巡检」看一次，或等下一个周期。</template>
      </div>

      <div v-else class="ip-findings">
        <div v-for="(f, i) in findings" :key="i" class="ip-f" :class="f.severity">
          <span class="ip-sev">{{ sevLabel(f.severity) }}</span>
          <div class="ip-f-body">
            <div class="ip-f-title">{{ f.title }}</div>
            <div v-if="f.evidence" class="ip-f-ev">{{ f.evidence }}</div>
            <div v-if="f.action" class="ip-f-act">→ {{ f.action }}</div>
          </div>
        </div>
      </div>

      <div v-if="st.autoFixed && st.autoFixed.length" class="ip-auto">
        已自动校准：{{ st.autoFixed.join('、') }}
      </div>

      <div v-if="st.history && st.history.length" class="ip-hist">
        <span class="dim">最近巡检：</span>
        <span v-for="(h, i) in st.history.slice(-5).reverse()" :key="i" class="ip-h"
              :class="{ bad: h.high > 0, warn: h.high === 0 && h.mid > 0 }">
          {{ fmtTime(h.at) }} · {{ h.summary }}
        </span>
      </div>
    </div>
  </div>
</template>

<script setup>
import { computed, onMounted, reactive, ref } from 'vue'
import { state } from '../store'
import { toast } from '../ui/feedback'
import { inspectorApi } from '../api/preview'
import Icon from './Icon.vue'

// compact：放在对话页时更紧凑（只显示一行）。
defineProps({
  compact: { type: Boolean, default: false }
})

const INTERVALS = [1, 5, 10, 15, 30, 60, 120, 360]
const LOOKBACKS = [5, 10, 15, 30, 60, 120, 360, 1440]

const st = ref({})
const open = ref(false)
const running = ref(false)
const form = reactive({ enabled: true, intervalMinutes: 10, lookbackMinutes: 10, autoFix: false, agentId: '' })

const agents = computed(() => state.agents || [])
const findings = computed(() => (st.value.last && st.value.last.findings) || [])

const healthText = computed(() => {
  if (!st.value.enabled) return '未启用'
  if (!st.value.last) return '待巡检'
  const c = st.value.last.counts || {}
  if ((c.high || 0) > 0) return `${c.high} 个问题`
  if ((c.mid || 0) > 0) return `${c.mid} 个中风险`
  return '正常'
})
const healthClass = computed(() => {
  if (!st.value.enabled) return 'off'
  if (!st.value.last) return 'idle'
  const c = st.value.last.counts || {}
  if ((c.high || 0) > 0) return 'bad'
  if ((c.mid || 0) > 0) return 'warn'
  return 'ok'
})

function sevLabel(s) {
  return { high: '高', mid: '中', low: '低', info: '提示' }[s] || s
}

function fmtTime(iso) {
  if (!iso) return '-'
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return iso
  const p = n => String(n).padStart(2, '0')
  return `${p(d.getHours())}:${p(d.getMinutes())}`
}

async function load({ silent } = {}) {
  try {
    const r = await inspectorApi.status()
    st.value = r || {}
    form.enabled = r.enabled !== false
    form.intervalMinutes = r.intervalMinutes || 10
    form.lookbackMinutes = r.lookbackMinutes || r.intervalMinutes || 10
    form.autoFix = !!r.autoFix
    form.agentId = r.agentId || ''
  } catch (e) {
    if (!silent) toast('读取巡检状态失败：' + e.message, 'error', 3600)
  }
}

async function save() {
  try {
    const r = await inspectorApi.save({ ...form })
    if (r && r.status) st.value = r.status
    // 参数被收敛时必须说出来：静默改值会让用户以为设置没生效
    const warns = r?.warnings || []
    if (warns.length) {
      toast(warns.join('；'), 'info', 5200)
      // 把收敛后的真实值写回表单，避免界面显示的还是非法值
      if (r.status) {
        form.intervalMinutes = r.status.intervalMinutes
        form.lookbackMinutes = r.status.lookbackMinutes
      }
    } else {
      toast('巡检设置已保存')
    }
  } catch (e) {
    toast('保存失败：' + e.message, 'error', 4200)
  }
}

async function runNow() {
  if (running.value) return
  running.value = true
  try {
    const r = await inspectorApi.run()
    const rep = r.report || {}
    st.value = { ...st.value, last: rep }
    open.value = true
    if (rep.healthy) toast('巡检完成：未发现问题')
    else toast(`巡检完成：${rep.summary}`, 'info', 4200)
  } catch (e) {
    toast('巡检失败：' + e.message, 'error', 4600)
  } finally {
    running.value = false
  }
}

function toggleOpen() {
  open.value = !open.value
  if (open.value) load({ silent: true })
}

onMounted(() => load({ silent: true }))

defineExpose({ reload: load })
</script>

<style scoped>
.insp {
  border: 1px solid var(--border); border-radius: 9px; background: var(--bg-panel);
  padding: 9px 12px; margin-bottom: 12px;
}
.insp.compact { padding: 7px 10px; margin-bottom: 8px; }
.ip-head { display: flex; align-items: center; gap: 9px; flex-wrap: wrap; }
.ip-ico { font-size: 15px; }
.ip-title { display: flex; flex-direction: column; min-width: 0; flex: 1; }
.ip-title b { font-size: 12.5px; }
.ip-sub { font-size: 10.5px; color: var(--text-mute); }
.ip-badge {
  font-size: 10.5px; border-radius: 10px; padding: 1px 8px; white-space: nowrap;
  border: 1px solid var(--border); color: var(--text-dim);
}
.ip-badge.ok { color: var(--green); border-color: rgba(63,185,80,.45); background: rgba(63,185,80,.1); }
.ip-badge.warn { color: var(--amber); border-color: rgba(210,153,34,.45); background: rgba(210,153,34,.1); }
.ip-badge.bad { color: var(--red); border-color: rgba(248,81,73,.5); background: rgba(248,81,73,.1); }
.ip-badge.idle, .ip-badge.off { color: var(--text-mute); }

.ip-body { margin-top: 10px; padding-top: 9px; border-top: 1px dashed var(--border); display: flex; flex-direction: column; gap: 9px; }
.ip-settings { display: flex; align-items: center; gap: 14px; flex-wrap: wrap; font-size: 11.5px; }
.st-row { display: flex; align-items: center; gap: 5px; color: var(--text-dim); }
.st-row input { accent-color: var(--accent); }
.st-row select { font-size: 11px; padding: 2px 5px; }
.st-label { color: var(--text-mute); }

.ip-err { color: var(--red); font-size: 11.5px; }
.ip-empty { font-size: 11.5px; color: var(--text-mute); }

.ip-findings { display: flex; flex-direction: column; gap: 5px; max-height: 240px; overflow-y: auto; }
.ip-f { display: flex; gap: 8px; padding: 6px 8px; border-radius: 6px; background: rgba(255,255,255,.02); border-left: 3px solid var(--border); }
.ip-f.high { border-left-color: var(--red); }
.ip-f.mid { border-left-color: var(--amber); }
.ip-f.low { border-left-color: var(--accent); }
.ip-f.info { border-left-color: var(--text-mute); }
.ip-sev { font-size: 10px; color: var(--text-mute); flex-shrink: 0; padding-top: 1px; }
.ip-f-body { min-width: 0; }
.ip-f-title { font-size: 12px; }
.ip-f-ev { font-size: 10.5px; color: var(--text-dim); word-break: break-all; }
.ip-f-act { font-size: 10.5px; color: var(--accent); }

.ip-auto { font-size: 11px; color: var(--green); }
.ip-hist { display: flex; flex-wrap: wrap; gap: 8px; font-size: 10.5px; }
.ip-h { color: var(--text-mute); }
.ip-h.warn { color: var(--amber); }
.ip-h.bad { color: var(--red); }
.dim { color: var(--text-mute); }
</style>