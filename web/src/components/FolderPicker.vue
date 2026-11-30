<template>
  <div class="fd-mask" @click.self="cancel" @contextmenu.prevent="cancel">
    <div class="fd" @click.stop role="dialog" aria-modal="true">
      <!-- 标题栏 -->
      <div class="fd-head">
        <span class="fd-title">{{ title }}</span>
        <button class="fd-x" title="关闭（Esc）" @click="cancel">×</button>
      </div>

      <!-- 工具条：上级 / 刷新 / 路径 / 新建文件夹 -->
      <div class="fd-tools">
        <button class="fd-tbtn" title="上级目录" :disabled="!canGoUp" @click="goUp"><Icon name="arrow-up" :size="14" /></button>
        <button class="fd-tbtn" title="刷新" :disabled="loading" @click="load(cur)">{{ loading ? '…' : '↻' }}</button>
        <button class="fd-tbtn" title="新建文件夹" @click="startMkdir" :disabled="mkdirMode">＋ 新建文件夹</button>
        <input ref="pathEl" v-model="pathInput" class="fd-path" spellcheck="false"
               placeholder="直接输入路径后回车" @keyup.enter="goTyped" />
      </div>

      <!-- 快捷位置 -->
      <div class="fd-roots">
        <span class="fd-root" v-for="r in roots" :key="r.path" :title="r.path" @click="load(r.path)">
          {{ r.name }}
        </span>
      </div>

      <!-- 主体：左侧树 + 右侧目录列表 -->
      <div class="fd-body">
        <!-- 左侧：已展开的层级（面包屑式） -->
        <div class="fd-crumbs" :title="cur">
          <template v-for="(c, i) in crumbList" :key="i">
            <span class="fd-crumb" :class="{ leaf: i === crumbList.length - 1 }" @click="load(c.path)">
              {{ c.name }}
            </span>
            <span v-if="i < crumbList.length - 1" class="fd-sep">›</span>
          </template>
        </div>

        <!-- 目录列表 -->
        <div class="fd-list scroll" ref="listEl">
          <div v-if="loading" class="fd-hint">读取中…</div>
          <template v-else>
            <div v-for="d in dirs" :key="d.path" class="fd-item"
                 :class="{ on: d.path === selected, parent: d.isParent }"
                 :title="d.path"
                 @click="pick(d)" @dblclick="enter(d)">
              <span class="fd-ico"><Icon :name="d.isParent ? 'arrow-up' : 'folder'" :size="14" /></span>
              <span class="fd-name">{{ d.name }}</span>
            </div>
            <div v-if="!dirs.length" class="fd-hint">此目录下没有子文件夹</div>
          </template>
        </div>

        <!-- 新建文件夹行 -->
        <div v-if="mkdirMode" class="fd-mkdir">
          <input ref="mkdirEl" v-model="mkdirName" class="fd-mkdir-input"
                 placeholder="新文件夹名称" @keyup.enter="confirmMkdir" @keyup.esc="cancelMkdir" />
          <button class="btn sm" :disabled="!mkdirName.trim()" @click="confirmMkdir">创建</button>
          <button class="btn ghost sm" @click="cancelMkdir">取消</button>
        </div>
      </div>

      <!-- 底栏：选中路径 + 名称 + 确定 -->
      <div class="fd-foot">
        <div class="fd-sel">
          <span class="fd-sel-label">已选</span>
          <span class="fd-sel-path" :title="selected">{{ selected || '（请选择文件夹）' }}</span>
        </div>
        <div class="fd-name-row">
          <span class="fd-sel-label">名称</span>
          <input v-model="nameInput" class="fd-ws-name" :placeholder="baseName(selected) || '工作区名称'" />
        </div>
        <div class="fd-actions">
          <span v-if="error" class="fd-err">{{ error }}</span>
          <button class="btn ghost" @click="cancel">取消</button>
          <button class="btn" :disabled="!selected" @click="confirm">确定</button>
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
  // 初始路径：不传则用主目录
  start: { type: String, default: '' },
  // 是否要求填写工作区名称
  withName: { type: Boolean, default: true }
})
const emit = defineEmits(['pick', 'close'])

const cur = ref('')
const dirs = ref([])
const roots = ref([])
const loading = ref(false)
const selected = ref('')
const nameInput = ref('')
const error = ref('')
const pathInput = ref('')
const pathEl = ref(null)
const listEl = ref(null)
const mkdirMode = ref(false)
const mkdirName = ref('')
const mkdirEl = ref(null)

const baseName = (p) => {
  if (!p) return ''
  const parts = String(p).split(/[\\/]/).filter(Boolean)
  return parts[parts.length - 1] || p
}

const crumbList = computed(() => {
  const p = cur.value
  if (!p) return []
  const isWin = p.includes('\\')
  const parts = p.split(/[\\/]/).filter(Boolean)
  const out = []
  let acc = isWin ? '' : '/'
  parts.forEach((part, i) => {
    acc = isWin
      ? (i === 0 ? part + '\\' : acc.replace(/[\\/]$/, '') + '\\' + part)
      : (acc === '/' ? '/' + part : acc + '/' + part)
    out.push({ name: part, path: acc })
  })
  // 层级很深时折叠中间部分，保留首 + 末两级
  if (out.length > 4) {
    return [out[0], { name: '…', path: out[Math.max(1, out.length - 3)].path }, ...out.slice(-2)]
  }
  return out
})

const canGoUp = computed(() => {
  if (!cur.value) return false
  const parts = cur.value.split(/[\\/]/).filter(Boolean)
  return parts.length > 0
})

async function load(dir) {
  loading.value = true
  error.value = ''
  try {
    const res = await api.tree(dir)
    cur.value = res.current || dir
    pathInput.value = cur.value
    const list = (res.items || []).filter(i => i.isDir)
      .sort((a, b) => a.name.localeCompare(b.name))
    // 末尾追加「上一级」伪条目，方便逐层退回
    const parent = parentOf(cur.value)
    const parentItem = parent && parent !== cur.value
      ? [{ name: '..（上一级）', path: parent, isParent: true, isDir: true }]
      : []
    dirs.value = [...parentItem, ...list]
    // 切换目录后，选中项必须跟到新目录。
    // 之前用 `if (!selected.value)` 只在首次赋值，导致「上级」后高亮仍停在旧目录，
    // 看起来像上级按钮失效。
    selected.value = cur.value
    if (props.withName) nameInput.value = baseName(cur.value)
  } catch (e) {
    error.value = '读取失败：' + e.message
    if (!dirs.value.length) dirs.value = []
  } finally {
    loading.value = false
  }
}

// parentOf 返回上级目录。
// 注意：不能用 lastIndexOf 的最大值直接截断 —— 需要先去掉尾部分隔符，
// 再找最后一个分隔符；否则 "D:\a\b" 与 "D:\a\b\" 会得到不同结果。
function parentOf(p) {
  if (!p) return ''
  let norm = p.replace(/[\\/]+$/, '')
  if (!norm) return ''
  // 盘符根（D:\ 或 D:）与 Unix 根没有上级
  if (/^[A-Za-z]:$/.test(norm)) return ''
  if (norm === '/') return ''
  const idx = Math.max(norm.lastIndexOf('\\'), norm.lastIndexOf('/'))
  if (idx < 0) return ''
  // 回到盘符根时保留 "D:\" 形式，避免变成 "D:"
  if (idx === 2 && /^[A-Za-z]/.test(norm)) {
    return norm.slice(0, 2) + (norm.includes('\\') ? '\\' : '/')
  }
  if (idx === 0) return '/'
  return norm.slice(0, idx)
}

function goUp() {
  const p = parentOf(cur.value)
  if (p && p !== cur.value) load(p)
}

// 上一级伪条目用统一实现，避免和按钮行为不一致
const parentItemPath = computed(() => parentOf(cur.value))

function goTyped() {
  const v = pathInput.value.trim()
  if (!v) return
  load(v)
}

function pick(d) {
  selected.value = d.path
  if (props.withName && !nameInput.value.trim()) nameInput.value = baseName(d.path)
}

async function enter(d) {
  if (d.isParent) { load(d.path); return }
  selected.value = d.path
  await load(d.path)
  if (props.withName) nameInput.value = baseName(d.path)
  nextTick(() => { if (listEl.value) listEl.value.scrollTop = 0 })
}

function startMkdir() {
  mkdirMode.value = true
  mkdirName.value = ''
  nextTick(() => { if (mkdirEl.value) mkdirEl.value.focus() })
}

function cancelMkdir() {
  mkdirMode.value = false
  mkdirName.value = ''
}

async function confirmMkdir() {
  const n = mkdirName.value.trim()
  if (!n) return
  // 前端无法直接建目录（沙箱/权限不可控），这里通过后端 tree 的写接口不可用时，
  // 退化为「把路径改为 当前/新名」，让用户自行在系统里创建后再选；
  // 若后端支持 mkdir（见 /api/fs/mkdir）则直接创建。
  const target = joinPath(cur.value, n)
  try {
    await api.mkdir(target)
    cancelMkdir()
    await load(cur.value)
    selected.value = target
    if (props.withName) nameInput.value = n
  } catch (e) {
    error.value = '创建失败：' + e.message
  }
}

function joinPath(a, b) {
  if (!a) return b
  const sep = a.includes('\\') ? '\\' : '/'
  return a.replace(/[\\/]+$/, '') + sep + b
}

function confirm() {
  if (!selected.value) return
  emit('pick', {
    path: selected.value,
    name: (nameInput.value || '').trim() || baseName(selected.value)
  })
}

function cancel() {
  emit('close')
}

function onKey(e) {
  if (e.key === 'Escape') {
    e.stopPropagation()
    if (mkdirMode.value) cancelMkdir()
    else cancel()
  }
  if (e.key === 'Enter' && (e.ctrlKey || e.metaKey)) confirm()
}

onMounted(async () => {
  window.addEventListener('keydown', onKey, true)
  try { roots.value = (await api.roots()).roots || [] } catch (e) { roots.value = [] }
  const start = props.start || roots.value[0]?.path || ''
  await load(start)
  if (props.withName) nameInput.value = ''
  nextTick(() => { if (pathEl.value) pathEl.value.blur() })
})

onBeforeUnmount(() => {
  window.removeEventListener('keydown', onKey, true)
})
</script>

<style scoped>
.fd-mask {
  position: fixed; inset: 0; background: rgba(4,6,10,.66);
  display: flex; align-items: center; justify-content: center; z-index: 9500;
}
.fd {
  width: min(760px, 92vw); height: min(560px, 86vh);
  background: var(--bg-panel); border: 1px solid var(--border); border-radius: 11px;
  box-shadow: 0 24px 64px rgba(0,0,0,.65);
  display: flex; flex-direction: column; overflow: hidden;
}
.fd-head {
  display: flex; align-items: center; gap: 10px; padding: 12px 14px;
  border-bottom: 1px solid var(--border);
}
.fd-title { font-size: 13.5px; font-weight: 600; flex: 1; }
.fd-x { background: none; border: none; color: var(--text-dim); font-size: 17px; line-height: 1; padding: 0 4px; }
.fd-x:hover { color: var(--red); }

.fd-tools { display: flex; align-items: center; gap: 6px; padding: 9px 12px; border-bottom: 1px solid var(--border); }
.fd-tbtn {
  background: #0e1116; border: 1px solid var(--border); color: var(--text-dim);
  border-radius: 6px; font-size: 11.5px; padding: 5px 9px; white-space: nowrap;
}
.fd-tbtn:hover:not(:disabled) { color: var(--accent); border-color: var(--accent); }
.fd-tbtn:disabled { opacity: .45; }
.fd-path { flex: 1; min-width: 0; font-size: 12px; padding: 5px 9px; }

.fd-roots { display: flex; flex-wrap: wrap; gap: 5px; padding: 8px 12px; border-bottom: 1px solid var(--border); }
.fd-root {
  font-size: 10.5px; color: var(--text-dim); border: 1px solid var(--border);
  border-radius: 11px; padding: 2px 9px; cursor: pointer; max-width: 220px;
  overflow: hidden; text-overflow: ellipsis; white-space: nowrap;
}
.fd-root:hover { color: var(--accent); border-color: var(--accent); }

.fd-body { flex: 1; display: flex; flex-direction: column; min-height: 0; }
.fd-crumbs {
  display: flex; align-items: center; gap: 2px; padding: 8px 12px 4px;
  font-size: 11px; color: var(--text-dim); overflow-x: auto; white-space: nowrap;
}
.fd-crumb { cursor: pointer; padding: 1px 4px; border-radius: 3px; }
.fd-crumb:hover { color: var(--accent); background: rgba(79,140,255,.1); }
.fd-crumb.leaf { color: var(--text); font-weight: 500; }
.fd-sep { opacity: .5; }

.fd-list { flex: 1; overflow-y: auto; padding: 4px 8px 8px; }
.fd-item {
  display: flex; align-items: center; gap: 8px; padding: 7px 10px;
  border-radius: 6px; cursor: pointer; font-size: 12.5px;
}
.fd-item:hover { background: rgba(255,255,255,.05); }
.fd-item.on { background: rgba(79,140,255,.16); color: var(--accent); }
.fd-item.parent { color: var(--text-dim); font-style: italic; }
.fd-ico { font-size: 13px; }
.fd-name { flex: 1; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.fd-hint { color: var(--text-dim); font-size: 12px; text-align: center; padding: 18px; }

.fd-mkdir {
  display: flex; gap: 6px; align-items: center; padding: 8px 12px;
  border-top: 1px solid var(--border); background: #12151c;
}
.fd-mkdir-input { flex: 1; font-size: 12px; padding: 5px 9px; }

.fd-foot { border-top: 1px solid var(--border); padding: 10px 12px; display: flex; flex-direction: column; gap: 8px; }
.fd-sel { display: flex; gap: 8px; align-items: baseline; font-size: 11.5px; }
.fd-sel-label { color: var(--text-dim); flex-shrink: 0; }
.fd-sel-path { color: var(--text); word-break: break-all; font-family: Consolas, monospace; font-size: 11px; }
.fd-name-row { display: flex; gap: 8px; align-items: center; font-size: 11.5px; }
.fd-ws-name { flex: 1; font-size: 12px; padding: 5px 9px; }
.fd-actions { display: flex; justify-content: flex-end; gap: 8px; align-items: center; }
.fd-err { margin-right: auto; color: var(--red); font-size: 11.5px; }
</style>