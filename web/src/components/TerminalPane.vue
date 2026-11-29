<template>
  <div class="pane">
    <div ref="termEl" class="term-wrap"></div>

    <!-- 连接状态条：重连中/已断开时给出明确反馈，避免用户以为终端卡死 -->
    <div v-if="connState !== 'open'" class="conn" :class="connState">
      <span class="dot"></span>
      <span v-if="connState === 'connecting'">正在连接会话…</span>
      <span v-else-if="connState === 'reconnecting'">
        连接已断开，{{
          retryIn > 0 ? retryIn + ' 秒后重试' : '正在重连'
        }}（会话仍保留在服务端）
        <button class="link" @click="reconnectNow">立即重试</button>
      </span>
      <span v-else-if="connState === 'failed'">连接失败：{{ error || '未知原因' }}</span>
    </div>

    <div v-if="error && connState === 'open'" class="err">{{ error }}</div>

    <div v-if="exited" class="exited">
      <span class="exit-text">进程已退出（code {{ exitCode }}）</span>
      <button class="btn sm" @click="$emit('restart', tab)">重新启动</button>
      <button class="btn ghost sm" @click="clearScreen">清屏</button>
      <button class="btn ghost sm" @click="copyAll">复制输出</button>
      <button class="btn ghost sm" @click="$emit('export', tab)">导出…</button>
    </div>
  </div>
</template>

<script setup>
import { ref, onMounted, onBeforeUnmount, watch, nextTick } from 'vue'
import { Terminal } from '@xterm/xterm'
import { FitAddon } from '@xterm/addon-fit'
import '@xterm/xterm/css/xterm.css'
import { setTabStatus } from '../store'
import { toast } from '../ui/feedback'

const props = defineProps({
  tab: { type: Object, required: true },
  active: { type: Boolean, default: false }
})
defineEmits(['restart', 'export'])

const termEl = ref(null)
const error = ref('')
const exited = ref(false)
const exitCode = ref(0)
const connState = ref('connecting')
const retryIn = ref(0)

let term = null
let fit = null
let ws = null
let ro = null
let disposed = false
let retry = 0
let retryTimer = null
let resizeTimer = null
let countdownTimer = null
let connectedOnce = false
let lastSize = { cols: 0, rows: 0 }

function wsUrl() {
  const proto = location.protocol === 'https:' ? 'wss' : 'ws'
  const q = new URLSearchParams({
    dir: props.tab.dir || '',
    agentId: props.tab.agentId || '',
    model: props.tab.model || '',
    cols: String(lastSize.cols || 120),
    rows: String(lastSize.rows || 32)
  })
  return proto + '://' + location.host + '/api/terminal/' + encodeURIComponent(props.tab.id) + '?' + q.toString()
}

function connect() {
  if (disposed) return
  clearRetryCountdown()
  connState.value = retry === 0 ? 'connecting' : 'reconnecting'
  try {
    ws = new WebSocket(wsUrl())
  } catch (e) {
    error.value = '无法建立 WebSocket: ' + e.message
    connState.value = 'failed'
    return
  }

  ws.onopen = () => {
    retry = 0
    error.value = ''
    connState.value = 'open'
    retryIn.value = 0
    clearRetryCountdown()
    // 重连时清空本地缓冲，服务端会回放完整历史，避免重复叠加
    if (connectedOnce && term) term.reset()
    connectedOnce = true
    sendResize()
  }

  ws.onmessage = (ev) => {
    let msg
    try { msg = JSON.parse(ev.data) } catch (e) { return }
    switch (msg.type) {
      case 'output':
        if (term) term.write(msg.data)
        break
      case 'banner':
        if (term) term.writeln('')
        if (term) term.writeln(msg.data || '')
        break
      case 'status': {
        const isExit = msg.data === 'exited'
        exited.value = isExit
        exitCode.value = msg.code || 0
        setTabStatus(props.tab.id, isExit ? 'exited' : 'running', msg.code || 0)
        break
      }
      case 'error':
        error.value = msg.data || '终端错误'
        break
      default:
        break
    }
  }

  ws.onclose = () => {
    if (disposed) return
    connState.value = 'reconnecting'
    // 会话在服务端保留，指数退避重连即可恢复
    const delay = Math.min(8000, 400 * Math.pow(2, retry++))
    retryIn.value = Math.ceil(delay / 1000)
    clearRetryCountdown()
    countdownTimer = setInterval(() => {
      if (retryIn.value > 1) retryIn.value -= 1
    }, 1000)
    retryTimer = setTimeout(() => {
      clearRetryCountdown()
      connect()
    }, delay)
  }

  ws.onerror = () => { /* 交给 onclose 处理 */ }
}

function clearRetryCountdown() {
  if (countdownTimer) { clearInterval(countdownTimer); countdownTimer = null }
}

// 立即重试：跳过退避等待
function reconnectNow() {
  if (retryTimer) { clearTimeout(retryTimer); retryTimer = null }
  clearRetryCountdown()
  retry = 0
  retryIn.value = 0
  if (ws) { try { ws.close() } catch (e) { /* ignore */ } }
  connect()
}

// 复制已输出内容，便于把报错贴给别人排查
function copyAll() {
  const text = readAll()
  if (!text) { toast('当前终端还没有可复制的输出', 'info'); return }
  navigator.clipboard.writeText(text)
    .then(() => toast('已复制终端输出'))
    .catch(() => toast('复制失败：浏览器拒绝了剪贴板访问', 'error'))
}

// readAll 读出整个回滚缓冲（xterm 已经处理过 ANSI，translateToString 只留文本）。
// 导出功能复用它，保证「看到的」与「导出的」一致。
function readAll() {
  let text = ''
  try {
    const buf = term && term.buffer && term.buffer.active
    if (buf) {
      const lines = []
      for (let i = 0; i < buf.length; i++) {
        const line = buf.getLine(i)
        if (line) lines.push(line.translateToString(true))
      }
      text = lines.join('\n').replace(/\s+$/, '')
    }
  } catch (e) { /* 终端未就绪 */ }
  return text
}

// 暴露给父组件（Workbench 的导出功能需要读取每个 Tab 的输出）
defineExpose({ readAll })

function sendRaw(obj) {
  if (ws && ws.readyState === WebSocket.OPEN) {
    ws.send(JSON.stringify(obj))
  }
}

function sendResize() {
  if (!fit || !term) return
  let dims = null
  try { dims = fit.proposeDimensions() } catch (e) { dims = null }
  const cols = (dims && dims.cols) || term.cols || 0
  const rows = (dims && dims.rows) || term.rows || 0
  if (!cols || !rows) return
  if (cols === lastSize.cols && rows === lastSize.rows) return
  lastSize = { cols, rows }
  sendRaw({ type: 'resize', cols, rows })
}

function fitNow() {
  try { fit.fit() } catch (e) { /* 容器不可见时忽略 */ }
  sendResize()
}

function clearScreen() {
  if (term) { term.reset(); term.clear() }
}

function focus() {
  nextTick(() => { try { if (term) term.focus() } catch (e) {} })
}

onMounted(() => {
  term = new Terminal({
    cursorBlink: true,
    fontSize: 13,
    fontFamily: 'Consolas, "Cascadia Mono", "Courier New", monospace',
    scrollback: 8000,
    allowProposedApi: true,
    theme: {
      background: '#0b0d11',
      foreground: '#e6e8ee',
      cursor: '#4f8cff',
      selectionBackground: 'rgba(79,140,255,0.3)'
    }
  })
  fit = new FitAddon()
  term.loadAddon(fit)
  term.open(termEl.value)
  fitNow()

  term.onData(data => sendRaw({ type: 'input', data }))

  connect()

  ro = new ResizeObserver(() => {
    clearTimeout(resizeTimer)
    resizeTimer = setTimeout(fitNow, 80)
  })
  if (termEl.value) ro.observe(termEl.value)

  if (props.active) focus()
})

onBeforeUnmount(() => {
  disposed = true
  if (retryTimer) clearTimeout(retryTimer)
  if (resizeTimer) clearTimeout(resizeTimer)
  clearRetryCountdown()
  if (ro) { try { ro.disconnect() } catch (e) {} }
  if (ws) { try { ws.close() } catch (e) {} }
  if (term) { try { term.dispose() } catch (e) {} }
})

watch(() => props.active, (on) => { if (on) { fitNow(); focus() } })
watch(() => props.tab.id, () => {
  exited.value = false
  error.value = ''
  if (term) term.reset()
  if (ws) { try { ws.close() } catch (e) {} }
  connectedOnce = false
  connect()
})
</script>

<style scoped>
.pane { position: absolute; inset: 0; }
.term-wrap { position: absolute; inset: 0; padding: 4px 6px; }
.err { position: absolute; top: 8px; right: 12px; color: var(--red); font-size: 12px; background: rgba(0,0,0,.6); padding: 4px 8px; border-radius: 4px; max-width: 60%; }
.exited {
  position: absolute; left: 50%; bottom: 18px; transform: translateX(-50%);
  display: flex; align-items: center; gap: 10px;
  background: rgba(20,22,28,.96); border: 1px solid var(--border);
  color: var(--text-dim); font-size: 12px; padding: 8px 12px; border-radius: 8px;
  box-shadow: 0 8px 26px rgba(0,0,0,.5);
}
.exit-text { color: var(--amber); }

/* 连接状态条：放在顶部，不遮挡终端输出 */
.conn {
  position: absolute; top: 0; left: 0; right: 0;
  display: flex; align-items: center; gap: 8px;
  font-size: 12px; padding: 5px 12px;
  background: rgba(210,153,34,.14); color: var(--amber);
  border-bottom: 1px solid rgba(210,153,34,.35);
  backdrop-filter: blur(2px);
}
.conn .dot { width: 7px; height: 7px; border-radius: 50%; background: currentColor; animation: pulse 1.1s infinite; flex-shrink: 0; }
.conn.failed { background: rgba(248,81,73,.14); color: var(--red); border-bottom-color: rgba(248,81,73,.4); }
.conn .link { background: none; border: none; color: var(--accent); text-decoration: underline; font-size: 12px; padding: 0 2px; }
@keyframes pulse { 0%,100% { opacity: 1 } 50% { opacity: .35 } }
</style>
