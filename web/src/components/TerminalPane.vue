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

    <!-- 路径点击菜单（v4.1.3）：终端里的路径点一下，选在哪看。
         为什么给菜单而不是直接打开：三个去向都是合理需求——
         侧栏（边写代码边看文档）、浮窗（要大面积读）、外部应用（要看渲染效果/编辑）。
         默认「侧栏预览」并记住上次选择，高频路径只需一次点击。 -->
    <div v-if="pathMenu.show" class="path-mask" @click="closePathMenu" @contextmenu.prevent="closePathMenu"></div>
    <div v-if="pathMenu.show" class="path-menu" :style="{ left: pathMenu.x + 'px', top: pathMenu.y + 'px' }"
         @click.stop>
      <div class="pm-head" :title="pathMenu.item.path">
        <Icon :name="iconFor({ kind: pathMenu.item.kind, ext: pathMenu.item.ext, name: pathMenu.item.name })" :size="14" />
        <span class="pm-name">{{ pathMenu.item.name }}</span>
        <span class="pm-meta">{{ fmtBytes(pathMenu.item.size) }}</span>
      </div>
      <div class="pm-sub" :title="pathMenu.item.path">{{ pathMenu.item.path }}</div>
      <div class="pm-sep"></div>
      <button class="pm-item" data-testid="pm-dock" @click="openPath('dock')">
        <Icon name="panel-right" :size="14" /> 在右侧预览<span class="pm-hint">侧栏</span>
      </button>
      <button class="pm-item" data-testid="pm-float" @click="openPath('float')">
        <Icon name="columns" :size="14" /> 在浮窗中打开
      </button>
      <button class="pm-item" data-testid="pm-external" @click="openPath('external')">
        <Icon name="external-link" :size="14" /> 用外部应用打开
      </button>
      <div class="pm-sep"></div>
      <button class="pm-item" @click="copyPath">
        <Icon name="copy" :size="14" /> 复制路径
      </button>
    </div>
  </div>
</template>

<script setup>
import { ref, onMounted, onBeforeUnmount, watch, nextTick } from 'vue'
import { Terminal } from '@xterm/xterm'
import { FitAddon } from '@xterm/addon-fit'
import '@xterm/xterm/css/xterm.css'
import { setTabStatus, selectFile } from '../store'
import { toast } from '../ui/feedback'
import { attachPathLinks } from '../ui/terminalLinks'
import { iconFor } from '../ui/fileIcon'
import { fmtBytes } from '../ui/fileSort'
import { fileApi } from '../api/file'
import Icon from './Icon.vue'

const props = defineProps({
  tab: { type: Object, required: true },
  active: { type: Boolean, default: false }
})
const emit = defineEmits(['restart', 'export', 'open-preview'])

// ---------- 终端里的可点击路径（v4.1.3） ----------
const pathMenu = ref({ show: false, x: 0, y: 0, item: {} })
// 记住上次选的去向：连续看多个文件时不用每次重新选
const OPEN_MODE_KEY = 'fusionagent.terminal.openMode'
let pathLinks = null

function rememberMode(mode) {
  try { localStorage.setItem(OPEN_MODE_KEY, mode) } catch { /* 隐私模式 */ }
}

function onPathClick(item, event) {
  // 菜单出现在鼠标位置，但要做边界收敛，否则贴右/贴底时会被裁掉
  const pad = 10
  const W = 250
  const H = 210
  let x = (event && event.clientX ? event.clientX : 120) + 6
  let y = (event && event.clientY ? event.clientY : 120) + 6
  if (x + W > window.innerWidth - pad) x = window.innerWidth - W - pad
  if (y + H > window.innerHeight - pad) y = window.innerHeight - H - pad
  pathMenu.value = { show: true, x: Math.max(pad, x), y: Math.max(pad, y), item }
}

function closePathMenu() {
  pathMenu.value = { ...pathMenu.value, show: false }
}

function openPath(mode) {
  const item = pathMenu.value.item
  closePathMenu()
  if (!item || !item.path) return
  rememberMode(mode)
  if (mode === 'external') {
    fileApi.open(item.path).catch(e => toast('打开失败：' + e.message, 'error', 4500))
    return
  }
  // dock / float：交给父组件决定容器（Workbench 持有预览面板与浮窗状态）
  selectFile({
    name: item.name,
    path: item.path,
    isDir: false,
    size: item.size,
    mtime: item.mtime,
    ext: item.ext,
    kind: item.kind,
    line: item.line,
    col: item.col
  })
  emit('open-preview', { mode, item })
  toast(mode === 'float' ? '已在浮窗打开' : '已在右侧预览打开', 'info', 1600)
}

function copyPath() {
  const p = pathMenu.value.item?.path
  closePathMenu()
  if (!p) return
  navigator.clipboard.writeText(p)
    .then(() => toast('已复制路径'))
    .catch(() => toast('复制失败：浏览器拒绝剪贴板访问', 'error'))
}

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
defineExpose({
  readAll,
  // writeTestLine 仅供 E2E 使用：直接把一段文本写进终端缓冲。
  //
  // 为什么需要它：验证「终端里的路径可点」必须让缓冲里出现一行确定的文本，
  // 但用键盘输入不可靠——Agent 模式下输入会被当成工具调用并被确认卡片拦住，
  // 纯 Shell 模式下又受 shell 提示符/回显/编码影响。
  // 这个方法只写缓冲（等价于程序输出），不碰 PTY，因此与运行环境无关。
  //
  // 安全性：它不做任何特权操作，只是 term.write；生产代码不会调用它。
  writeTestLine(text) {
    if (term && typeof text === 'string') term.writeln(text)
  }
})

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

  // 路径链接必须在 term.open 之后注册：xterm 需要渲染器已就绪才能算坐标。
  // getDir 用函数而不是值：用户可以在这个 Tab 里 cd 到别处（终端自己改 cwd），
  // 虽然我们拿不到实时 cwd，但用「开 Tab 时的目录」比用浏览器位置准得多。
  pathLinks = attachPathLinks(term, {
    getDir: () => props.tab.dir || '',
    onOpen: onPathClick
  })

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
  if (pathLinks) { try { pathLinks.dispose() } catch { /* ignore */ } }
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

/* ---------- 路径点击菜单（v4.1.3） ---------- */
/* 遮罩透明但必须存在：点外部关闭菜单，且要挡住 xterm 的选区事件 */
.path-mask { position: fixed; inset: 0; z-index: 60; background: transparent; }
.path-menu {
  position: fixed; z-index: 61; width: 250px;
  background: #12161d; border: 1px solid var(--border); border-radius: 8px;
  box-shadow: 0 12px 30px rgba(0,0,0,.55); padding: 5px;
  font-size: 12px; color: var(--text-dim);
}
.pm-head {
  display: flex; align-items: center; gap: 6px;
  padding: 6px 7px 3px; color: var(--text); font-weight: 500;
}
.pm-name { flex: 1; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.pm-meta { font-size: 10px; color: var(--text-mute); font-variant-numeric: tabular-nums; flex-shrink: 0; }
.pm-sub {
  padding: 0 7px 6px; font-size: 10px; color: var(--text-mute);
  overflow: hidden; text-overflow: ellipsis; white-space: nowrap; direction: rtl; text-align: left;
}
.pm-sep { height: 1px; background: var(--border); margin: 4px 2px; }
.pm-item {
  display: flex; align-items: center; gap: 8px; width: 100%;
  background: none; border: 0; color: var(--text-dim);
  font-size: 12px; padding: 7px 8px; border-radius: 5px;
  cursor: pointer; text-align: left;
}
.pm-item:hover { background: rgba(255,255,255,.06); color: var(--text); }
.pm-hint {
  margin-left: auto; font-size: 9.5px; color: var(--text-mute);
  border: 1px solid var(--border); border-radius: 3px; padding: 0 4px;
}
</style>
