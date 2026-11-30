<template>
  <!--
    工作区目录选择器（对齐 deepseek-harness 的 Miller 布局）。

    为什么整体重写（而不是在旧版上调样式）：
    旧版把「路径/面包屑/快捷位置/上级/刷新/新建」堆成 5 层，四处都能改变当前目录，
    而且用一个 **window 捕获阶段** 的 Esc 监听收尾 —— 焦点在哪儿都会响应，
    用户按一次 Esc 经常连带关掉背后的面板。这就是「混乱」的来源，不是样式问题。

    这一版的取舍：
      · 位置区只有一条路径输入 + 一条面包屑 + 一条快捷位置，各司其职，
        且只有「回车」才会跳转（输入过程中绝不悄悄换目录）；
      · 键盘焦点只有一个落点（列表用 roving tabindex），Tab 在弹窗内循环，
        关闭时把焦点还给打开它的按钮；
      · Esc 分层：先关「新建文件夹」，再退出输入框，最后才关弹窗 —— 一次一键，不连坐。
  -->
  <div class="fd-mask" @click.self="cancel" @contextmenu.prevent.self="cancel">
    <div ref="rootEl" class="fd" role="dialog" aria-modal="true" :aria-label="title"
         tabindex="-1" @keydown="onDialogKeydown">
      <!-- 标题行：只有标题与关闭。其余动作都在下面按语义分组。 -->
      <div class="fd-head">
        <span class="fd-title">{{ title }}</span>
        <button class="fd-x" title="关闭（Esc）" aria-label="关闭" @click="cancel">×</button>
      </div>

      <!-- 位置行：上级 / 刷新 / 可编辑路径 / 新建文件夹 -->
      <div class="fd-tools">
        <button class="fd-tbtn" title="上级目录" aria-label="上级目录"
                :disabled="!canGoUp" @click="goUp"><Icon name="arrow-up" :size="14" /></button>
        <button class="fd-tbtn" title="刷新" aria-label="刷新"
                :disabled="loading" @click="navigate(cur, { force: true })">
          <Icon :name="loading ? 'loader' : 'refresh'" :size="14" />
        </button>
        <span class="fd-loc">
          <Icon name="folder-open" :size="14" class="fd-loc-ico" />
          <input ref="pathEl" v-model="pathInput" class="fd-path" spellcheck="false"
                 aria-label="当前路径：输入绝对路径后回车跳转"
                 placeholder="输入绝对路径后回车，如 D:\coding\myproj"
                 @keydown.enter.prevent="submitPath"
                 @keydown.esc.prevent.stop="restorePath" />
        </span>
        <button class="fd-tbtn" title="新建文件夹"
                :disabled="loading || creating" @click="openMkdir">＋ 新建文件夹</button>
      </div>

      <!-- 面包屑：只读的位置信息 + 一键回上层。点击即跳，不需要先选中。 -->
      <div class="fd-crumbs" :title="cur">
        <template v-for="(c, i) in crumbs" :key="c.path">
          <span v-if="i > 0" class="fd-sep">›</span>
          <span class="fd-crumb" :class="{ leaf: i === crumbs.length - 1 }"
                @click="navigate(c.path)">{{ c.name }}</span>
        </template>
      </div>

      <!-- 快捷位置：跨盘切换的唯一入口（面包屑只能在本盘祖先链里走） -->
      <div class="fd-roots">
        <span class="fd-root" v-for="r in roots" :key="r.path" :title="r.path"
              @click="navigate(r.path)">{{ r.name }}</span>
      </div>

      <!-- 主体：Miller 分栏。没选中任何行时是整栏一层；选中后左层 + 子层。 -->
      <div class="fd-body">
        <div class="fd-miller">
          <div class="fd-col" role="listbox" aria-label="当前层的文件夹">
            <div v-for="(d, i) in visibleEntries" :key="d.path"
                 class="fd-item" role="option"
                 :class="{ on: d.path === selected, cur: i === cursor }"
                 :aria-selected="d.path === selected"
                 :tabindex="tabIndexFor(i)"
                 :title="d.path"
                 @click="choose(i)"
                 @dblclick="enter(d)"
                 @keydown="onRowKey($event, i, d)">
              <span class="fd-ico"><Icon :name="d.path === selected ? 'folder-open' : 'folder'" :size="14" /></span>
              <span class="fd-name">{{ d.name }}</span>
              <Icon v-if="d.path === selected" name="chevron-right" :size="12" class="fd-chev" />
            </div>
            <div v-if="!visibleEntries.length && !loading" class="fd-hint">此目录下没有子文件夹</div>
          </div>

          <span v-if="twoPane" class="fd-divider" aria-hidden="true"></span>

          <div v-if="twoPane" class="fd-col fd-col-sub" role="listbox" aria-label="选中文件夹的子目录">
            <button v-for="c in visibleChildren" :key="c.path" type="button"
                    class="fd-item" role="option" :aria-selected="false"
                    :title="c.path" @click="advance(c)">
              <span class="fd-ico"><Icon name="folder" :size="14" /></span>
              <span class="fd-name">{{ c.name }}</span>
              <Icon name="chevron-right" :size="12" class="fd-chev" />
            </button>
            <div v-if="childLoading" class="fd-hint">读取中…</div>
            <div v-else-if="!visibleChildren.length" class="fd-hint">此目录下没有子文件夹</div>
          </div>
        </div>

        <!-- 状态区固定在最底部：加载/截断/错误各自占一行，不挤动分栏高度 -->
        <div class="fd-status">
          <span v-if="truncated" class="fd-note" role="status">条目较多，仅显示前 1000 个文件夹</span>
          <!-- 起点目录失效时的说明：不回退就会停在错误页，而静默回退到主目录
               又会让用户不知道「为什么我跑到 C 盘了」。所以回退 + 明确说明。 -->
          <span v-if="fallbackNote" class="fd-note" role="status">{{ fallbackNote }}</span>
          <span v-if="error" class="fd-err" role="alert">{{ error }}</span>
        </div>
      </div>

      <!-- 底栏：目标路径 / 名称 / 键盘提示 / 动作 -->
      <div class="fd-foot">
        <div class="fd-sel">
          <span class="fd-sel-label">已选</span>
          <span class="fd-sel-path" :title="targetPath">{{ targetPath || '（请选择文件夹）' }}</span>
        </div>
        <div v-if="withName" class="fd-name-row">
          <span class="fd-sel-label">名称</span>
          <input v-model="nameInput" class="fd-ws-name"
                 :placeholder="basename(targetPath) || '工作区名称'"
                 @input="nameTouched = true" />
        </div>
        <div class="fd-actions">
          <span class="fd-keys">↑↓ 移动 · Enter 选中 · → 进入 · ⌫ 上级</span>
          <button type="button" class="fd-toggle" :aria-pressed="showHidden"
                  @click="toggleHidden">显示隐藏项<Icon v-if="showHidden" name="check" :size="12" /></button>
          <button type="button" class="btn ghost" @click="cancel">取消</button>
          <button type="button" class="btn" :disabled="!targetPath || loading" @click="confirm">确定</button>
        </div>
      </div>

      <!-- 新建文件夹：嵌套一层弹窗，自己的焦点、自己的 Esc，绝不透传到外层 -->
      <div v-if="mkdirOpen" class="fd-sub-mask" @click.self="closeMkdir">
        <div class="fd-sub" role="dialog" aria-modal="true" aria-label="新建文件夹"
             @keydown.stop="onMkdirKeydown">
          <div class="fd-sub-title">新建文件夹</div>
          <p class="fd-sub-in">位置：{{ targetPath }}</p>
          <input ref="mkdirEl" v-model="mkdirName" class="fd-mkdir-input" data-modal-autofocus
                 placeholder="新文件夹名称"
                 aria-label="新文件夹名称"
                 :disabled="creating"
                 @keydown.enter.prevent="confirmMkdir"
                 @keydown.esc.prevent.stop="closeMkdir" />
          <div v-if="mkdirError" class="fd-err" role="alert">{{ mkdirError }}</div>
          <div class="fd-sub-actions">
            <button type="button" class="btn ghost" :disabled="creating" @click="closeMkdir">取消</button>
            <button type="button" class="btn" :disabled="creating || !mkdirName.trim()"
                    @click="confirmMkdir">{{ creating ? '创建中…' : '创建' }}</button>
          </div>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup>
import { computed, nextTick, onBeforeUnmount, onMounted, ref } from 'vue'
import { api } from '../api'
import Icon from './Icon.vue'

const props = defineProps({
  title: { type: String, default: '选择文件夹' },
  // 初始路径：不传则后端用主目录
  start: { type: String, default: '' },
  // 是否要求填写工作区名称
  withName: { type: Boolean, default: true }
})
const emit = defineEmits(['pick', 'close'])

// ---------- 状态 ----------
const rootEl = ref(null)
const pathEl = ref(null)
const mkdirEl = ref(null)

const cur = ref('')                 // 当前层（服务器规范化后的路径）
const entries = ref([])             // 当前层的子目录
const crumbs = ref([])              // 根 → 当前层，末项是 cur
const sep = ref('/')
const truncated = ref(false)

const selected = ref('')            // 右栏是谁的子目录；空 = 单栏
const childEntries = ref([])
const childLoading = ref(false)

const cursor = ref(-1)              // roving tabindex 的落点（-1 = 没有）
const showHidden = ref(false)
const roots = ref([])

const loading = ref(false)
const error = ref('')
const fallbackNote = ref('')
const pathInput = ref('')

const nameInput = ref('')
const nameTouched = ref(false)

const mkdirOpen = ref(false)
const mkdirName = ref('')
const creating = ref(false)
const mkdirError = ref('')

// 请求序号：任何一次跳转都让在途请求作废。
// 没有它的话「快速连点两下」会按网络返回顺序落地，界面停在哪一层取决于运气。
let seq = 0
let childSeq = 0
let controller = null

// ---------- 派生态 ----------
const basename = (p) => {
  if (!p) return ''
  const parts = String(p).split(/[\\/]/).filter(Boolean)
  return parts[parts.length - 1] || p
}

const visibleEntries = computed(() => filterEntries(entries.value))
const visibleChildren = computed(() => filterEntries(childEntries.value))

// 隐藏项默认不显示；但**已选中的那一行永远保留**。
// 否则用户在「显示隐藏项」开着时选中 .git，关掉开关后选中行消失，
// 右栏还在、左栏却找不到它锚定的行 —— 视觉上就是「界面坏了」。
function filterEntries(list) {
  if (showHidden.value) return list
  return list.filter(d => !d.hidden || d.path === selected.value)
}

const twoPane = computed(() => !!selected.value)
const canGoUp = computed(() => crumbs.value.length > 1)
const targetPath = computed(() => selected.value || cur.value)

// roving tabindex 的落点：**任何时刻都必须有且只有一行 tabindex=0**。
//
// 为什么不能简单地用 `i === cursor`：cursor 初值是 -1（用户还没按方向键），
// 那样整列没有任何一行可 Tab 到，键盘用户根本进不去这个列表 ——
// 焦点只能停在弹窗容器上，看起来就像「列表不能操作」。
// 所以 cursor 为 -1 时把可 Tab 的位置让给第一行，视觉上不画焦点环
// （焦点环只跟 .cur 走），职责各归各的。
function tabIndexFor(i) {
  const at = cursor.value < 0 ? 0 : cursor.value
  return i === at ? 0 : -1
}

// ---------- 读取 ----------
async function navigate(path, opts = {}) {
  const token = ++seq
  if (controller) controller.abort()
  const ac = new AbortController()
  controller = ac
  loading.value = true
  if (opts.clearError !== false) error.value = ''

  try {
    const res = await api.browse(path, ac.signal)
    // 双重判定：序号变了（更新的意图）或本次被中止，结果都该丢弃。
    // 只判其中一个不够 —— 中止后 seq 也可能相等（refresh 同一路径）。
    if (token !== seq || ac.signal.aborted) return

    cur.value = res.path
    entries.value = res.entries || []
    crumbs.value = res.ancestors || []
    sep.value = res.separator || (String(res.path).includes('\\') ? '\\' : '/')
    truncated.value = !!res.truncated

    // 跳转即清空「选中的子层」：新层是新位置，保留上一层的选中项会让
    // 右栏显示一个与本层无关的目录内容。
    selected.value = ''
    childEntries.value = []
    cursor.value = -1

    // 输入框正在被编辑时不覆盖：用户正在打字，加载结果不该把光标位置顶掉。
    if (document.activeElement !== pathEl.value) pathInput.value = res.path

    if (props.withName && !nameTouched.value) nameInput.value = basename(res.path)
  } catch (e) {
    if (token !== seq || ac.signal.aborted) return
    error.value = '读取失败：' + e.message
  } finally {
    if (token === seq) loading.value = false
  }
}

async function loadChildren(path) {
  const token = ++childSeq
  childEntries.value = []
  childLoading.value = true
  try {
    const res = await api.browse(path)
    if (token !== childSeq) return
    childEntries.value = res.entries || []
  } catch (e) {
    if (token !== childSeq) return
    // 子层读不到时退回单栏：留着空的右栏比退回去更像故障。
    selected.value = ''
    error.value = '读取失败：' + e.message
  } finally {
    if (token === childSeq) childLoading.value = false
  }
}

// ---------- 交互 ----------
function choose(i) {
  const d = visibleEntries.value[i]
  if (!d) return
  cursor.value = i
  if (selected.value === d.path) return   // 同一行重复单击不再发请求
  selected.value = d.path
  loadChildren(d.path)
  if (props.withName && !nameTouched.value) nameInput.value = d.name
}

function enter(d) {
  if (!d) return
  navigate(d.path)
}

function advance(c) {
  if (!c) return
  navigate(c.path)
}

function goUp() {
  const parent = crumbs.value[crumbs.value.length - 2]
  if (parent) navigate(parent.path)
}

function submitPath() {
  const v = pathInput.value.trim()
  if (!v) { restorePath(); return }
  navigate(v)
}

// Esc 在路径框里只做「撤销这次编辑」，不关弹窗。
// 输入错误路径后按 Esc 应该回到原来那层，而不是把整个选择器关掉重来。
function restorePath() {
  pathInput.value = cur.value
  error.value = ''
}

function toggleHidden() {
  showHidden.value = !showHidden.value
  // 可见集合变了，旧的 cursor 下标可能指到别的行（甚至越界）。清掉更安全。
  cursor.value = -1
}

function confirm() {
  const p = targetPath.value
  if (!p) return
  emit('pick', {
    path: p,
    name: (nameInput.value || '').trim() || basename(p)
  })
}

function cancel() {
  emit('close')
}

// ---------- 新建文件夹 ----------
function openMkdir() {
  if (!cur.value) return
  mkdirOpen.value = true
  mkdirName.value = ''
  mkdirError.value = ''
  nextTick(() => mkdirEl.value?.focus())
}

function closeMkdir() {
  if (creating.value) return
  mkdirOpen.value = false
  mkdirName.value = ''
  mkdirError.value = ''
  nextTick(() => rootEl.value?.focus())
}

function joinPath(a, b) {
  if (!a) return b
  return a.replace(/[\\/]+$/, '') + (a.includes('\\') ? '\\' : '/') + b
}

async function confirmMkdir() {
  const n = mkdirName.value.trim()
  if (!n || creating.value) return
  // 名称里不能带分隔符：单层创建是接口契约，带分隔符直接会被父目录校验拒绝，
  // 在界面上先挡掉能给出更准确的提示。
  if (/[\\/]/.test(n)) { mkdirError.value = '名称不能包含路径分隔符'; return }

  creating.value = true
  mkdirError.value = ''
  const target = joinPath(targetPath.value, n)
  try {
    await api.mkdir(target)
    creating.value = false
    mkdirOpen.value = false
    // 建完把视图落到新目录上：用户的下一步几乎总是「就用这个新文件夹」。
    await navigate(cur.value)
    selected.value = target
    cursor.value = visibleEntries.value.findIndex(d => d.path === target)
    await loadChildren(target)
    if (props.withName && !nameTouched.value) nameInput.value = n
    nextTick(() => rootEl.value?.focus())
  } catch (e) {
    creating.value = false
    mkdirError.value = e.message
  }
}

// ---------- 键盘 ----------
// 所有按键都挂在弹窗根节点上，不用 window 监听：
// window 捕获阶段会先于任何元素响应，焦点在别处时也会吃掉 Esc，
// 那正是旧版「按 Esc 连带关掉背后面板」的原因。
function onDialogKeydown(e) {
  if (e.key === 'Tab') { trapTab(e); return }
  if (mkdirOpen.value) return          // 子弹窗自己的 keydown 已 stop

  if (e.key === 'Escape') {
    e.preventDefault()
    cancel()
    return
  }
  if (e.key === 'Backspace') {
    // 只在焦点不在输入框时把 ⌫ 当「上级」，否则用户删字符会莫名跳目录。
    if (e.target === pathEl.value) return
    e.preventDefault()
    goUp()
    return
  }
  // 列表内的方向键由行自己处理（它知道自己是第几行）
}

// Tab 必须在弹窗内循环：弹窗后面的侧栏、终端依然在 DOM 里，
// 不设边界的话焦点会跑到看不见的地方，用户以为「键盘失灵」。
function trapTab(e) {
  const nodes = rootEl.value?.querySelectorAll(
    'button, input, [tabindex]:not([tabindex="-1"]), a[href]'
  )
  if (!nodes || !nodes.length) return
  const list = Array.from(nodes).filter(n => !n.disabled && n.offsetParent !== null)
  if (!list.length) return
  const first = list[0]
  const last = list[list.length - 1]
  if (e.shiftKey && document.activeElement === first) { e.preventDefault(); last.focus() }
  else if (!e.shiftKey && document.activeElement === last) { e.preventDefault(); first.focus() }
}

function onRowKey(e, i, d) {
  if (e.key === 'ArrowDown') {
    e.preventDefault()
    moveCursor(i + 1)
  } else if (e.key === 'ArrowUp') {
    e.preventDefault()
    moveCursor(i - 1)
  } else if (e.key === 'Home') {
    e.preventDefault()
    moveCursor(0)
  } else if (e.key === 'End') {
    e.preventDefault()
    moveCursor(visibleEntries.value.length - 1)
  } else if (e.key === 'Enter' || e.key === ' ') {
    e.preventDefault()
    choose(i)
  } else if (e.key === 'ArrowRight') {
    e.preventDefault()
    enter(d)
  } else if (e.key === 'ArrowLeft') {
    e.preventDefault()
    goUp()
  }
}

// 移动 cursor 并**把真实焦点带过去**。
// 只改样式不搬焦点，屏幕阅读器会念错行，键盘用户也看不到自己在哪。
function moveCursor(next) {
  const max = visibleEntries.value.length - 1
  if (max < 0) return
  const idx = Math.min(Math.max(next, 0), max)
  cursor.value = idx
  nextTick(() => {
    const col = rootEl.value?.querySelector('.fd-col')
    const rows = col?.querySelectorAll('.fd-item')
    rows?.[idx]?.focus()
  })
}

function onMkdirKeydown(e) {
  // 子弹窗只拦 Esc（输入框自己也在 @keydown 上拦了一次，
  // 这里兜住「焦点跑到按钮上再按 Esc」的情况）。
  if (e.key === 'Escape' && !creating.value) {
    e.preventDefault()
    closeMkdir()
  }
}

// ---------- 生命周期 ----------
let restoreFocusTo = null

onMounted(async () => {
  // 记住打开它的按钮：关闭后焦点要还回去，否则键盘用户会掉到 body，
  // 下一次 Tab 从页面最顶端重新开始 —— 这就是「焦点混乱」最典型的表现。
  restoreFocusTo = document.activeElement
  try { roots.value = (await api.roots()).roots || [] } catch { roots.value = [] }

  await navigate(props.start || '')
  // 起点不可用（工作区被删、盘符变了、权限变了）时退到主目录。
  // 但**不能静默退**：不说原因的话，用户只会看到「我的目录变成了 C:\Users\...」，
  // 以为选择器跳错了地方。所以保留失败原因 + 一句明确的回退说明。
  if (!cur.value) {
    const failed = error.value
    await navigate('', { clearError: true })
    if (cur.value) {
      fallbackNote.value = '原路径不可用，已切换到主目录'
      error.value = failed
    }
  }
  nextTick(() => rootEl.value?.focus())
})

onBeforeUnmount(() => {
  if (controller) controller.abort()
  if (restoreFocusTo && typeof restoreFocusTo.focus === 'function') {
    restoreFocusTo.focus()
  }
})
</script>

<style scoped>
.fd-mask {
  position: fixed; inset: 0; background: rgba(4,6,10,.66);
  display: flex; align-items: center; justify-content: center;
  z-index: 9500; padding: 16px;
}
.fd {
  width: min(720px, 100%); height: min(540px, calc(100vh - 32px));
  background: var(--bg-panel); border: 1px solid var(--border); border-radius: 11px;
  box-shadow: 0 24px 64px rgba(0,0,0,.65);
  display: flex; flex-direction: column; overflow: hidden;
  /* 弹窗自己接焦点（tabindex=-1），不要在获得焦点时画一个默认外框 */
  outline: none;
}

/* ---------- 标题 ---------- */
.fd-head { display: flex; align-items: center; gap: 10px; padding: 12px 14px 10px; }
.fd-title { font-size: 13.5px; font-weight: 600; flex: 1; }
.fd-x {
  background: none; border: none; color: var(--text-dim);
  font-size: 18px; line-height: 1; padding: 0 4px; border-radius: 4px;
}
.fd-x:hover { color: var(--red); }

/* ---------- 位置行 ---------- */
.fd-tools {
  display: flex; align-items: center; gap: 6px;
  padding: 0 14px 8px;
}
.fd-tbtn {
  background: #0e1116; border: 1px solid var(--border); color: var(--text-dim);
  border-radius: 6px; font-size: 11.5px; padding: 5px 9px; white-space: nowrap;
  display: inline-flex; align-items: center; gap: 4px;
}
.fd-tbtn:hover:not(:disabled) { color: var(--accent); border-color: var(--accent); }
.fd-tbtn:disabled { opacity: .45; cursor: not-allowed; }

/* 路径框就是一整条「地址栏」：图标 + 输入，视觉上明确它是可编辑的 */
.fd-loc {
  flex: 1; min-width: 0; display: flex; align-items: center; gap: 6px;
  background: #0e1116; border: 1px solid var(--border); border-radius: 6px;
  padding: 0 8px; height: 28px;
}
.fd-loc:focus-within { border-color: var(--accent); box-shadow: 0 0 0 3px rgba(79,140,255,.12); }
.fd-loc-ico { color: var(--text-dim); flex: none; }
.fd-path {
  flex: 1; min-width: 0; border: none; background: transparent; padding: 0;
  font-size: 12px; font-family: Consolas, "Cascadia Mono", monospace;
  color: var(--text);
}
.fd-path:focus { box-shadow: none; }

/* ---------- 面包屑 ---------- */
.fd-crumbs {
  display: flex; align-items: center; gap: 2px;
  padding: 0 14px 6px; font-size: 11px; color: var(--text-dim);
  overflow-x: auto; white-space: nowrap; scrollbar-width: none;
}
.fd-crumbs::-webkit-scrollbar { height: 0; }
.fd-crumb { cursor: pointer; padding: 1px 4px; border-radius: 3px; }
.fd-crumb:hover { color: var(--accent); background: rgba(79,140,255,.1); }
.fd-crumb.leaf { color: var(--text); font-weight: 500; }
.fd-sep { opacity: .5; }

/* ---------- 快捷位置 ---------- */
.fd-roots {
  display: flex; gap: 5px; padding: 0 14px 8px;
  overflow-x: auto; white-space: nowrap; scrollbar-width: none;
  border-bottom: 1px solid var(--border);
}
.fd-roots::-webkit-scrollbar { height: 0; }
.fd-root {
  flex: none; font-size: 10.5px; color: var(--text-dim);
  border: 1px solid var(--border); border-radius: 11px; padding: 2px 9px;
  cursor: pointer; max-width: 200px; overflow: hidden; text-overflow: ellipsis;
}
.fd-root:hover { color: var(--accent); border-color: var(--accent); }

/* ---------- 分栏 ---------- */
.fd-body { flex: 1; display: flex; flex-direction: column; min-height: 0; }
.fd-miller {
  flex: 1; display: flex; align-items: stretch; min-height: 0;
  gap: 10px; padding: 10px 14px 4px; overflow-x: auto;
}
.fd-col {
  flex: 1 1 0; min-width: 240px; overflow-y: auto;
  display: flex; flex-direction: column; gap: 2px; padding-right: 6px;
}
.fd-divider { flex: none; width: 1px; background: var(--border); }

.fd-item {
  width: 100%; display: flex; align-items: center; gap: 7px;
  padding: 6px 8px; border: none; border-radius: 6px;
  background: transparent; color: var(--text);
  font-size: 12.5px; text-align: left; cursor: pointer;
}
.fd-item:hover { background: rgba(255,255,255,.05); }
.fd-item.on { background: rgba(79,140,255,.14); color: var(--accent); }
/* 焦点环与选中是两个独立信号：
   · .cur = 键盘落点（描边）
   · .on  = 右栏锚点（填充）
   混用一套样式时，用户分不清「我正在哪一行」和「我选中了哪一行」。 */
.fd-item.cur { outline: 2px solid rgba(79,140,255,.75); outline-offset: -2px; }
.fd-ico { flex: none; display: inline-flex; }
.fd-name { flex: 1; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.fd-chev { flex: none; opacity: .55; }
.fd-hint { color: var(--text-dim); font-size: 12px; padding: 14px 8px; }

.fd-status { flex: none; display: flex; flex-direction: column; gap: 2px; padding: 0 14px; }
.fd-note { color: var(--text-dim); font-size: 11px; }
.fd-err { color: var(--red); font-size: 11.5px; word-break: break-all; }

/* ---------- 底栏 ---------- */
.fd-foot {
  flex: none; border-top: 1px solid var(--border);
  padding: 10px 14px 12px; display: flex; flex-direction: column; gap: 8px;
}
.fd-sel { display: flex; gap: 8px; align-items: baseline; font-size: 11.5px; min-width: 0; }
.fd-sel-label { color: var(--text-dim); flex-shrink: 0; }
.fd-sel-path {
  color: var(--text); font-family: Consolas, "Cascadia Mono", monospace; font-size: 11px;
  word-break: break-all;
}
.fd-name-row { display: flex; gap: 8px; align-items: center; font-size: 11.5px; }
.fd-ws-name { flex: 1; font-size: 12px; padding: 5px 9px; }
.fd-actions { display: flex; align-items: center; gap: 8px; }
.fd-keys { margin-right: auto; color: var(--text-mute); font-size: 10.5px; }
.fd-toggle {
  display: inline-flex; align-items: center; gap: 4px;
  background: none; border: none; padding: 0;
  color: var(--text-dim); font-size: 11.5px; white-space: nowrap;
}
.fd-toggle:hover { color: var(--text); }
.fd-toggle[aria-pressed="true"] { color: var(--accent); }

/* ---------- 新建文件夹（嵌套） ---------- */
.fd-sub-mask {
  position: absolute; inset: 0; background: rgba(4,6,10,.55);
  display: flex; align-items: center; justify-content: center; padding: 16px;
}
.fd-sub {
  width: min(380px, 100%);
  background: var(--bg-panel); border: 1px solid var(--border); border-radius: 10px;
  box-shadow: 0 18px 48px rgba(0,0,0,.7);
  padding: 16px 16px 14px; display: flex; flex-direction: column; gap: 10px;
}
.fd-sub-title { font-size: 13px; font-weight: 600; }
.fd-sub-in { font-size: 11.5px; color: var(--text-dim); word-break: break-all; }
.fd-mkdir-input { font-size: 12.5px; padding: 7px 9px; }
.fd-sub-actions { display: flex; justify-content: flex-end; gap: 8px; }
</style>