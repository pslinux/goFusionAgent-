<template>
  <div class="audit">
    <div class="head">
      <div class="tabs">
        <button :class="['tab', sub==='audit'&&'on']" @click="switchTo('audit')">审计日志</button>
        <button :class="['tab', sub==='sessions'&&'on']" @click="switchTo('sessions')">会话历史</button>
        <button :class="['tab', sub==='system'&&'on']" @click="switchTo('system')">系统状态</button>
      </div>
      <div class="actions">
        <span v-if="sub!=='system'" class="total">共 {{ total }} 条</span>
        <button class="btn ghost sm" :disabled="loading" @click="reload">{{ loading ? '加载中…' : '刷新' }}</button>
      </div>
    </div>

    <!-- 审计日志 -->
    <div v-if="sub==='audit'" class="pane">
      <!-- 日期范围：默认只看当天；历史在 logs/，可切换范围查看 -->
      <div class="filters date-row">
        <span class="lbl">范围</span>
        <select v-model="f.range" @change="onRangeChange">
          <option value="today">今天</option>
          <option value="yesterday">昨天</option>
          <option value="7d">最近 7 天</option>
          <option value="15d">最近 15 天（归档上限）</option>
          <option value="custom">自定义…</option>
        </select>
        <template v-if="f.range==='custom'">
          <input type="date" v-model="f.from" @change="reload" />
          <span class="dim">至</span>
          <input type="date" v-model="f.to" @change="reload" />
        </template>
        <span class="dim range-hint">{{ rangeHint }}</span>
        <button class="btn ghost sm" @click="rotate" :disabled="rotating"
                title="把今天之前的记录归档到 logs/，并清理超过 15 天的文件">
          {{ rotating ? '归档中…' : '立即归档' }}
        </button>
      </div>

      <div class="filters">
        <input v-model.trim="f.q" placeholder="搜索动作 / 目标 / 明细" @keyup.enter="reload" />
        <select v-model="f.action" @change="reload">
          <option value="">全部动作</option>
          <option v-for="a in actions" :key="a.action" :value="a.action">
            {{ a.action }}（{{ a.count }}）
          </option>
        </select>
        <select v-model="f.result" @change="reload">
          <option value="">全部结果</option>
          <option value="ok">成功</option>
          <option value="fail">失败</option>
          <option value="warn">警告</option>
        </select>
        <button class="btn sm" @click="reload">查询</button>
        <button class="btn ghost sm" @click="exportCsv">导出 CSV</button>
      </div>

      <div class="table-wrap">
        <table>
          <thead>
            <tr>
              <th style="width:150px">时间</th>
              <th style="width:170px">动作</th>
              <th>目标 / 明细</th>
              <th style="width:90px">操作者</th>
              <th style="width:120px">来源</th>
              <th style="width:70px">结果</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="e in rows" :key="e.id">
              <td class="mono dim">{{ fmtTime(e.ts) }}</td>
              <td><code class="act">{{ e.action }}</code></td>
              <td class="detail">
                <span v-if="e.target" class="target">{{ e.target }}</span>
                <span v-if="e.detail" class="dim">{{ e.detail }}</span>
              </td>
              <td class="dim">{{ e.actor || '-' }}</td>
              <td class="dim mono">{{ e.ip || '-' }}</td>
              <td>
                <span :class="['badge', e.result]">{{ resultText(e.result) }}</span>
              </td>
            </tr>
            <tr v-if="!rows.length">
              <td colspan="6" class="empty">暂无审计记录。操作一下面板（开关终端、保存配置、执行升级等）就会产生记录。</td>
            </tr>
          </tbody>
        </table>
      </div>

      <div class="pager">
        <button class="btn ghost sm" :disabled="offset === 0" @click="prev">上一页</button>
        <span class="dim">第 {{ page }} / {{ pages }} 页</span>
        <button class="btn ghost sm" :disabled="offset + limit >= total" @click="next">下一页</button>
        <span class="spacer"></span>
        <button class="btn ghost sm" @click="purge">清理 30 天前</button>
      </div>
    </div>

    <!-- 会话历史 -->
    <div v-else-if="sub==='sessions'" class="pane">
      <div class="filters">
        <input v-model.trim="sf.q" placeholder="搜索标题 / 目录 / Agent" @keyup.enter="reload" />
        <select v-model="sf.agentId" @change="reload">
          <option value="">全部 Agent</option>
          <option v-for="a in agents" :key="a.id" :value="a.id">{{ a.name }}</option>
        </select>
        <button class="btn sm" @click="reload">查询</button>
      </div>

      <div class="table-wrap">
        <table>
          <thead>
            <tr>
              <th style="width:34px"></th>
              <th style="width:160px">开始时间</th>
              <th>Agent / 模型</th>
              <th>目录</th>
              <th style="width:80px">轮次</th>
              <th style="width:110px">时长</th>
              <th style="width:90px">状态</th>
              <th style="width:110px">操作</th>
            </tr>
          </thead>
          <tbody>
            <template v-for="s in sessions" :key="s.id">
              <tr :class="{ 'row-open': openTurns[s.id] }">
                <td>
                  <button class="chev" :class="{ open: openTurns[s.id] }"
                          @click="toggleTurns(s)" :title="openTurns[s.id] ? '收起' : '展开问题与反馈'">
                    ▸
                  </button>
                </td>
                <td class="mono dim">{{ fmtTime(s.startedAt) }}</td>
                <td>
                  <div class="agent-cell">
                    <b>{{ s.agentName || s.agentId || '-' }}</b>
                    <span class="dim mono">{{ s.model || '-' }}</span>
                  </div>
                </td>
                <td class="mono dot-path" :title="s.dir">{{ s.dir || '-' }}</td>
                <td>
                  <span class="badge" :class="s.turnCount ? 'ok' : ''">{{ s.turnCount || 0 }}</span>
                </td>
                <td class="dim">{{ duration(s) }}</td>
                <td>
                  <span v-if="s.alive" class="badge warn">运行中</span>
                  <span v-else-if="s.endedAt" class="badge" :class="s.exitCode === 0 ? 'ok' : 'fail'">
                    {{ s.exitCode === 0 ? '已结束' : '退出 ' + s.exitCode }}
                  </span>
                  <span v-else class="badge">未知</span>
                </td>
                <td>
                  <button class="btn ghost sm" @click="resume(s)" :disabled="resuming === s.id">
                    {{ resuming === s.id ? '…' : (s.alive ? '继续' : '续接') }}
                  </button>
                </td>
              </tr>
              <!-- 展开：问题 + 反馈结果 -->
              <tr v-if="openTurns[s.id]" class="turns-row">
                <td></td>
                <td colspan="7">
                  <div v-if="turnsLoading[s.id]" class="dim turns-empty">加载中…</div>
                  <div v-else-if="!(turns[s.id] || []).length" class="dim turns-empty">
                    这个会话还没有记录到问答轮次（终端里输入问题并回车后就会记录）。
                  </div>
                  <div v-else class="turns">
                    <div v-for="t in turns[s.id]" :key="t.id" class="turn">
                      <div class="turn-head">
                        <span class="seq">#{{ t.seq }}</span>
                        <span class="dim mono">{{ fmtTime(t.startedAt) }}</span>
                        <span v-if="t.detached" class="badge warn" title="客户端掉线期间由服务端完成">掉线完成</span>
                        <span v-if="t.status === 'interrupted'" class="badge fail">中断</span>
                      </div>
                      <div class="q"><span class="tag">问</span><pre>{{ t.question || '(空)' }}</pre></div>
                      <div class="a"><span class="tag ok">答</span><pre>{{ t.answer || '(无输出)' }}</pre></div>
                    </div>
                  </div>
                </td>
              </tr>
            </template>
            <tr v-if="!sessions.length">
              <td colspan="8" class="empty">暂无会话记录。打开一个终端后就会记录在这里。</td>
            </tr>
          </tbody>
        </table>
      </div>

      <div class="pager">
        <button class="btn ghost sm" :disabled="offset === 0" @click="prev">上一页</button>
        <span class="dim">第 {{ page }} / {{ pages }} 页</span>
        <button class="btn ghost sm" :disabled="offset + limit >= total" @click="next">下一页</button>
      </div>
    </div>

    <!-- 系统状态 -->
    <div v-else class="pane">
      <div v-if="sys" class="cards">
        <div class="card">
          <div class="k">版本</div>
          <div class="v">{{ sys.version?.version || '-' }}</div>
          <div class="s">commit {{ (sys.version?.commit || '-').slice(0, 8) }} · {{ sys.version?.go }}</div>
        </div>
        <div class="card">
          <div class="k">运行时长</div>
          <div class="v">{{ fmtUptime(sys.version?.uptimeS) }}</div>
          <div class="s">启动于 {{ fmtTime(sys.version?.startedAt) }}</div>
        </div>
        <div class="card">
          <div class="k">数据库</div>
          <div class="v">{{ sys.db?.enabled ? 'SQLite 已启用' : '未启用' }}</div>
          <div class="s">
            schema v{{ sys.db?.schemaVersion ?? '-' }} · {{ fmtBytes(sys.db?.sizeBytes || 0) }}
          </div>
        </div>
        <div class="card">
          <div class="k">就绪状态</div>
          <div class="v" :class="{ good: sys.ready?.ready, bad: !sys.ready?.ready }">
            {{ sys.ready?.ready ? '就绪' : '未就绪' }}
          </div>
          <div class="s">DB / Agent / 网关三项检查</div>
        </div>
      </div>

      <div v-if="sys?.db?.counts" class="counts">
        <div v-for="(n, k) in sys.db.counts" :key="k" class="count-item">
          <span class="dim">{{ tableName(k) }}</span><b>{{ n }}</b>
        </div>
      </div>

      <div v-if="sys?.ready?.checks" class="checks">
        <div v-for="(c, k) in sys.ready.checks" :key="k" class="check-row">
          <span class="dot" :class="{ good: c.ok, bad: !c.ok }"></span>
          <b>{{ k }}</b>
          <span class="dim">{{ JSON.stringify(c) }}</span>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup>
import { computed, onMounted, ref } from 'vue'
import { api } from '../api'
import { state } from '../store'
import { toast, confirmBox } from '../ui/feedback'

const sub = ref('audit')
const loading = ref(false)
const rows = ref([])
const sessions = ref([])
const actions = ref([])
const total = ref(0)
const offset = ref(0)
const limit = 50
const agents = computed(() => state.agents || [])
const sys = ref(null)

const f = ref({ q: '', action: '', result: '', range: 'today', from: '', to: '' })
const sf = ref({ q: '', agentId: '' })

// 会话轮次（问题 + 反馈结果）
const openTurns = ref({})
const turns = ref({})
const turnsLoading = ref({})
const resuming = ref('')
const rotating = ref(false)
const daysInfo = ref(null)

const page = computed(() => Math.floor(offset.value / limit) + 1)
const pages = computed(() => Math.max(1, Math.ceil(total.value / limit)))

function switchTo(name) {
  sub.value = name
  offset.value = 0
  reload()
}

async function reload() {
  loading.value = true
  try {
    if (sub.value === 'audit') {
      const q = { limit, offset: offset.value }
      if (f.value.q) q.q = f.value.q
      if (f.value.action) q.action = f.value.action
      if (f.value.result) q.result = f.value.result
      // 日期范围：默认只查当天；自定义/多天时带上 from/to
      const rng = resolveRange()
      if (rng.from) q.from = rng.from
      if (rng.to) q.to = rng.to
      const r = await api.audit(q)
      rows.value = r.items || []
      total.value = r.total || 0
      if (!actions.value.length) {
        const a = await api.auditActions()
        actions.value = a.items || []
      }
      if (!daysInfo.value) {
        daysInfo.value = await api.auditDays().catch(() => null)
      }
    } else if (sub.value === 'sessions') {
      const q = { limit, offset: offset.value, withTurns: 1 }
      if (sf.value.q) q.q = sf.value.q
      if (sf.value.agentId) q.agentId = sf.value.agentId
      const r = await api.sessions(q)
      sessions.value = r.items || []
      total.value = r.total || 0
    } else {
      const [version, ready, db] = await Promise.all([
        api.version().catch(() => null),
        api.ready().catch(() => null),
        api.dbStats().catch(() => null)
      ])
      sys.value = { version, ready, db }
    }
  } catch (e) {
    toast('加载失败：' + e.message, 'error')
  } finally {
    loading.value = false
  }
}

function prev() { offset.value = Math.max(0, offset.value - limit); reload() }
function next() { offset.value += limit; reload() }

// ---------- 日期范围 ----------

// 本地日期 → YYYY-MM-DD
function ymd(d) {
  const p = (n) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())}`
}

// 把选择的范围换算成 from/to（后端按 UTC 日期归档，这里用本地日期近似，
// 边界差一天不会漏数据 —— 后端的 range 查询会同时查库与归档）。
function resolveRange() {
  const today = new Date()
  const r = f.value.range
  if (r === 'today') return { from: ymd(today), to: ymd(today) }
  if (r === 'yesterday') {
    const y = new Date(today.getTime() - 86400000)
    return { from: ymd(y), to: ymd(y) }
  }
  if (r === '7d' || r === '15d') {
    const days = r === '7d' ? 7 : 15
    const s = new Date(today.getTime() - (days - 1) * 86400000)
    return { from: ymd(s), to: ymd(today) }
  }
  if (r === 'custom') return { from: f.value.from, to: f.value.to }
  return { from: '', to: '' }
}

const rangeHint = computed(() => {
  const r = resolveRange()
  if (!r.from) return ''
  if (r.from === r.to) return r.from
  return r.from + ' ~ ' + r.to
})

function onRangeChange() {
  if (f.value.range === 'custom') {
    if (!f.value.from) f.value.from = resolveRange().from || ymd(new Date())
    if (!f.value.to) f.value.to = ymd(new Date())
  }
  offset.value = 0
  reload()
}

// 立即归档：把今天之前的记录搬进 logs/，并清理超过 15 天的文件
async function rotate() {
  rotating.value = true
  try {
    const r = await api.auditRotate()
    toast(`已归档 ${r.moved} 条到 logs/，清理 ${r.removedFiles} 个过期文件（保留 ${r.retentionDays} 天）`)
    daysInfo.value = null
    reload()
  } catch (e) {
    toast('归档失败：' + e.message, 'error')
  } finally {
    rotating.value = false
  }
}

// ---------- 会话轮次（问题 + 反馈结果） ----------

async function toggleTurns(s) {
  const id = s.id
  if (openTurns.value[id]) {
    openTurns.value[id] = false
    return
  }
  openTurns.value[id] = true
  if (turns.value[id]) return // 已加载过
  turnsLoading.value[id] = true
  try {
    const r = await api.sessionTurns(id, { limit: 200 })
    turns.value[id] = r.items || []
  } catch (e) {
    toast('读取轮次失败：' + e.message, 'error')
    turns.value[id] = []
  } finally {
    turnsLoading.value[id] = false
  }
}

// 续接会话：服务端还活着就重新打开该终端的 WebSocket（断线不丢）；
// 已结束则给出该 Agent 自己的续接命令提示。
async function resume(s) {
  resuming.value = s.id
  try {
    const r = await api.sessionResume(s.id)
    if (r.alive) {
      // 交给工作台打开该会话（终端按 id 复用，直接附加即可）
      window.dispatchEvent(new CustomEvent('fusionagent:open-terminal', {
        detail: { id: s.id, dir: s.dir, agentId: s.agentId, title: s.title || s.id }
      }))
      toast('已重新附加到该会话（服务端仍在运行）')
    } else {
      const tip = r.resumeHint || '该会话已结束，可在工作台新建终端继续'
      const last = r.lastTurn
      const msg = last
        ? `会话已结束。\n\n上一轮问题：${(last.question || '').slice(0, 120)}\n\n续接方式：${tip}`
        : `会话已结束。\n\n续接方式：${tip}`
      await confirmBox({ title: '续接会话', message: msg, confirmText: '知道了', cancelText: '关闭' })
    }
  } catch (e) {
    toast('续接失败：' + e.message, 'error')
  } finally {
    resuming.value = ''
  }
}

async function purge() {
  const ok = await confirmBox({
    title: '清理审计日志',
    message: '将删除 30 天前的审计记录，此操作不可撤销。确定继续？',
    confirmText: '清理',
    danger: true
  })
  if (!ok) return
  try {
    const r = await api.purgeAudit(30)
    toast(`已清理 ${r.deleted} 条`)
    reload()
  } catch (e) {
    toast('清理失败：' + e.message, 'error')
  }
}

function exportCsv() {
  if (!rows.value.length) { toast('没有可导出的记录', 'info'); return }
  const head = ['时间', '动作', '目标', '明细', '操作者', '来源', '结果']
  const lines = [head.join(',')]
  for (const e of rows.value) {
    lines.push([e.ts, e.action, e.target, e.detail, e.actor, e.ip, e.result]
      .map(v => '"' + String(v ?? '').replace(/"/g, '""') + '"').join(','))
  }
  const blob = new Blob(['\ufeff' + lines.join('\n')], { type: 'text/csv;charset=utf-8' })
  const url = URL.createObjectURL(blob)
  const a = document.createElement('a')
  a.href = url
  a.download = 'audit-' + new Date().toISOString().slice(0, 19).replace(/[:T]/g, '') + '.csv'
  a.click()
  URL.revokeObjectURL(url)
  toast(`已导出 ${rows.value.length} 条记录`)
}

function fmtTime(s) {
  if (!s) return '-'
  const d = new Date(s)
  if (Number.isNaN(d.getTime())) return s
  const p = n => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())} ${p(d.getHours())}:${p(d.getMinutes())}:${p(d.getSeconds())}`
}

function resultText(r) {
  return r === 'ok' ? '成功' : r === 'fail' ? '失败' : r === 'warn' ? '警告' : r
}

function duration(s) {
  if (!s.startedAt) return '-'
  const a = new Date(s.startedAt).getTime()
  const b = s.endedAt ? new Date(s.endedAt).getTime() : Date.now()
  const sec = Math.max(0, Math.round((b - a) / 1000))
  if (sec < 60) return sec + ' 秒'
  if (sec < 3600) return Math.floor(sec / 60) + ' 分 ' + (sec % 60) + ' 秒'
  return Math.floor(sec / 3600) + ' 时 ' + Math.floor((sec % 3600) / 60) + ' 分'
}

function fmtBytes(n) {
  n = Number(n || 0)
  if (n < 1024) return n + ' B'
  if (n < 1024 * 1024) return (n / 1024).toFixed(1) + ' KB'
  return (n / 1024 / 1024).toFixed(1) + ' MB'
}

function fmtUptime(sec) {
  sec = Number(sec || 0)
  if (sec < 60) return sec + ' 秒'
  if (sec < 3600) return Math.floor(sec / 60) + ' 分钟'
  if (sec < 86400) return Math.floor(sec / 3600) + ' 小时 ' + Math.floor((sec % 3600) / 60) + ' 分'
  return Math.floor(sec / 86400) + ' 天 ' + Math.floor((sec % 86400) / 3600) + ' 小时'
}

function tableName(k) {
  return { audit_log: '审计记录', terminal_sessions: '终端会话', users: '账号', auth_sessions: '登录态', agent_versions: 'Agent 版本' }[k] || k
}

onMounted(reload)
</script>

<style scoped>
.audit { flex: 1; display: flex; flex-direction: column; overflow: hidden; padding: 14px 18px; gap: 12px; }
.head { display: flex; align-items: center; gap: 14px; }
.tabs { display: flex; gap: 4px; }
.tab {
  background: transparent; border: 1px solid transparent; color: var(--text-dim);
  padding: 6px 13px; border-radius: 7px; font-size: 12.5px;
}
.tab.on { color: var(--accent); background: rgba(79,140,255,.12); border-color: rgba(79,140,255,.3); }
.actions { margin-left: auto; display: flex; align-items: center; gap: 10px; }
.total { font-size: 11.5px; color: var(--text-dim); }
.pane { flex: 1; display: flex; flex-direction: column; gap: 10px; overflow: hidden; }
.filters { display: flex; gap: 8px; align-items: center; flex-wrap: wrap; }
/* 日期范围行 */
.date-row { margin-bottom: 10px; padding-bottom: 10px; border-bottom: 1px dashed var(--border); }
.date-row .lbl { font-size: 12px; color: var(--text-dim); }
.date-row .range-hint { font-size: 12px; margin-left: 4px; }
/* 会话轮次展开 */
.chev {
  background: none; border: none; color: var(--text-dim); cursor: pointer;
  font-size: 12px; padding: 2px 4px; transition: transform .15s;
}
.chev.open { transform: rotate(90deg); color: var(--accent); }
.row-open { background: rgba(79,140,255,.06); }
.turns-row td { background: #0c1017; padding: 10px 14px 14px; }
.turns-empty { font-size: 12px; padding: 6px 0; }
.turns { display: flex; flex-direction: column; gap: 12px; }
.turn { border-left: 2px solid var(--border); padding-left: 12px; }
.turn-head { display: flex; align-items: center; gap: 8px; margin-bottom: 6px; font-size: 11.5px; }
.turn-head .seq { color: var(--accent); font-weight: 600; }
.turn .q, .turn .a { display: flex; gap: 8px; align-items: flex-start; margin-top: 4px; }
.turn .tag {
  flex: 0 0 auto; font-size: 10.5px; padding: 1px 6px; border-radius: 4px;
  border: 1px solid var(--border); color: var(--text-dim);
}
.turn .tag.ok { color: #7ee0a0; border-color: rgba(126,224,160,.5); }
.turn pre {
  margin: 0; white-space: pre-wrap; word-break: break-word;
  font-size: 12px; line-height: 1.55; color: var(--text);
  font-family: inherit; max-height: 220px; overflow: auto;
}
.filters input, .filters select {
  background: #0b0f16; border: 1px solid var(--border); border-radius: 7px;
  padding: 6px 10px; color: var(--text); font-size: 12.5px; outline: none;
}
.filters input { min-width: 240px; }
.table-wrap { flex: 1; overflow: auto; border: 1px solid var(--border); border-radius: 10px; }
table { width: 100%; border-collapse: collapse; font-size: 12px; }
thead th {
  position: sticky; top: 0; background: #141922; color: var(--text-dim);
  text-align: left; padding: 8px 10px; font-weight: 500; border-bottom: 1px solid var(--border);
}
tbody td { padding: 7px 10px; border-bottom: 1px solid rgba(255,255,255,.045); vertical-align: top; }
tbody tr:hover { background: rgba(79,140,255,.06); }
.mono { font-family: Consolas, "Cascadia Mono", monospace; font-size: 11.5px; }
.dim { color: var(--text-dim); }
.act { background: rgba(79,140,255,.12); color: #9ec1ff; padding: 1px 6px; border-radius: 4px; font-size: 11px; }
.detail { max-width: 520px; word-break: break-all; }
.target { color: var(--text); margin-right: 8px; }
.detail .dim { font-size: 11px; }
.badge { font-size: 11px; padding: 1px 7px; border-radius: 10px; }
.badge.ok { background: rgba(46,160,67,.16); color: #56d364; }
.badge.fail { background: rgba(248,81,73,.16); color: #ff7b72; }
.badge.warn { background: rgba(210,153,34,.16); color: var(--amber); }
.empty { text-align: center; color: var(--text-dim); padding: 34px 12px; }
.pager { display: flex; align-items: center; gap: 10px; }
.pager .spacer { flex: 1; }
.agent-cell { display: flex; flex-direction: column; gap: 2px; }
.dot-path { max-width: 340px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.cards { display: grid; grid-template-columns: repeat(auto-fit, minmax(190px, 1fr)); gap: 12px; }
.card { background: var(--bg-panel); border: 1px solid var(--border); border-radius: 10px; padding: 14px 16px; }
.card .k { font-size: 11.5px; color: var(--text-dim); }
.card .v { font-size: 18px; font-weight: 600; margin: 6px 0 3px; }
.card .v.good { color: #56d364; }
.card .v.bad { color: var(--red); }
.card .s { font-size: 11px; color: #6b7280; }
.counts { display: flex; gap: 18px; flex-wrap: wrap; padding: 6px 2px; }
.count-item { display: flex; flex-direction: column; gap: 2px; font-size: 12px; }
.count-item b { font-size: 16px; }
.checks { display: flex; flex-direction: column; gap: 6px; }
.check-row { display: flex; align-items: center; gap: 9px; font-size: 12px; }
.check-row .dot { width: 8px; height: 8px; border-radius: 50%; background: var(--red); }
.check-row .dot.good { background: var(--green); }
</style>