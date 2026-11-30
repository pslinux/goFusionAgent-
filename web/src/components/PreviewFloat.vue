<template>
  <Teleport to="body">
    <div v-if="open" class="pf-mask">
      <div class="pf-win" :style="{ left: pos.x + 'px', top: pos.y + 'px', width: size.w + 'px', height: size.h + 'px' }">
        <div class="pf-head" @mousedown.prevent="startDrag">
          <span class="pf-ico"><Icon name="file-text" :size="14" /></span>
          <span class="pf-title" :title="file?.path || ''">{{ file ? file.name : '（未选择文件）' }}</span>
          <button class="pf-btn" title="在侧边栏打开（关闭浮窗）" data-testid="pf-dock"
                  @mousedown.stop @click="$emit('dock')">⇲ 回到侧栏</button>
          <button class="pf-btn" title="关闭浮窗（Esc）" data-testid="pf-close"
                  @mousedown.stop @click="$emit('close')">×</button>
        </div>
        <div class="pf-body">
          <!-- 复用同一个预览组件（embedded）：README / md 渲染、表格、图片、文件树都不会走样 -->
          <FilePreview embedded @dock-float="$emit('dock')" />
        </div>
        <div class="pf-grip" title="拖动调整大小" @mousedown.prevent="startResize"></div>
      </div>
    </div>
  </Teleport>
</template>

<script setup>
// 预览浮窗（v3.3.0，用户右键菜单里的「在浮窗中打开」）。
//
// 为什么是应用内浮窗而不是 window.open：
//   - 独立窗口是新的浏览上下文，登录态与自定义事件（生成物变化、焦点刷新）
//     都不会带过去，用户会觉得「浮窗里的内容不会更新」；
//   - 这个功能的主要用途是「边跑 Agent 边看报告」，需要能盖在终端之上，
//     而 window.open 在受管浏览器里常被拦截。
//
// 位置与大小刻意不持久化：它承担「临时放大看一眼」的语义，
// 记住位置反而会让下次打开落在想不到的地方。
import { onBeforeUnmount, reactive, ref, watch } from 'vue'
import { state } from '../store'
import FilePreview from './FilePreview.vue'
import Icon from './Icon.vue'

const props = defineProps({
  open: { type: Boolean, default: false }
})
const emit = defineEmits(['close', 'dock'])

const file = ref(null)
const size = reactive({ w: 780, h: 620 })
const pos = reactive({ x: 0, y: 0 })
const placed = ref(false)

watch(() => props.open, (v) => {
  file.value = state.selectedFile || null
  if (v) placeOnce()
}, { immediate: true })
// 浮窗打开期间切换文件也要跟上（用户在左侧点了别的文件）
watch(() => state.selectedFile?.path, () => {
  if (props.open) file.value = state.selectedFile || null
})

// 首次打开时放在「不挡左侧目录树」的位置：用户还可能在里面继续选文件。
function placeOnce() {
  if (placed.value) return
  placed.value = true
  const vw = window.innerWidth || 1440
  const vh = window.innerHeight || 900
  size.w = Math.min(820, Math.max(420, vw - 420))
  size.h = Math.min(700, Math.max(320, vh - 140))
  pos.x = Math.max(16, Math.round((vw - size.w) / 2))
  pos.y = Math.max(48, Math.round((vh - size.h) / 3))
}

let dragging = false
function startDrag(e) {
  dragging = true
  const sx = e.clientX
  const sy = e.clientY
  const ox = pos.x
  const oy = pos.y
  const onMove = (ev) => {
    if (!dragging) return
    // 允许拖出一点边，但不允许整个窗口消失（拖丢了就再也找不回来）
    pos.x = Math.max(-size.w + 140, Math.min(window.innerWidth - 140, ox + ev.clientX - sx))
    pos.y = Math.max(0, Math.min(window.innerHeight - 44, oy + ev.clientY - sy))
  }
  const onUp = () => {
    dragging = false
    window.removeEventListener('mousemove', onMove)
    window.removeEventListener('mouseup', onUp)
  }
  window.addEventListener('mousemove', onMove)
  window.addEventListener('mouseup', onUp)
}

function startResize(e) {
  const sx = e.clientX
  const sy = e.clientY
  const ow = size.w
  const oh = size.h
  const onMove = (ev) => {
    size.w = Math.max(380, Math.min(window.innerWidth - 20, ow + ev.clientX - sx))
    size.h = Math.max(260, Math.min(window.innerHeight - 20, oh + ev.clientY - sy))
  }
  const onUp = () => {
    window.removeEventListener('mousemove', onMove)
    window.removeEventListener('mouseup', onUp)
  }
  window.addEventListener('mousemove', onMove)
  window.addEventListener('mouseup', onUp)
}

// Esc 关浮窗（与终端全屏同一习惯）。
// 用捕获阶段并 stopPropagation：否则会连带触发终端的 Esc（退出全屏）。
function onKey(e) {
  if (!props.open || e.key !== 'Escape') return
  e.preventDefault()
  e.stopPropagation()
  emit('close')
}
window.addEventListener('keydown', onKey, true)
onBeforeUnmount(() => window.removeEventListener('keydown', onKey, true))
</script>

<style scoped>
/* 遮罩本身不接收点击：浮窗是「非模态」的，
   否则用户没法边看浮窗边在左侧点别的文件。 */
.pf-mask { position: fixed; inset: 0; z-index: 9000; pointer-events: none; }
.pf-win {
  pointer-events: auto; position: absolute; display: flex; flex-direction: column;
  background: var(--bg-panel); border: 1px solid var(--border-strong, var(--border));
  border-radius: 10px; box-shadow: 0 24px 64px rgba(0,0,0,.62);
  overflow: hidden; min-width: 380px; min-height: 260px;
}
.pf-head {
  display: flex; align-items: center; gap: 7px; padding: 7px 9px;
  background: var(--bg-sidebar); border-bottom: 1px solid var(--border);
  cursor: move; user-select: none;
}
.pf-ico { font-size: 12px; }
.pf-title {
  flex: 1; font-size: 12px; color: var(--text);
  overflow: hidden; text-overflow: ellipsis; white-space: nowrap;
}
.pf-btn {
  background: transparent; border: 1px solid var(--border); color: var(--text-dim);
  border-radius: 6px; font-size: 11px; padding: 2px 8px; cursor: pointer; flex-shrink: 0;
}
.pf-btn:hover { color: var(--accent); border-color: var(--accent); }
.pf-body { flex: 1; display: flex; min-height: 0; }
.pf-grip {
  position: absolute; right: 0; bottom: 0; width: 16px; height: 16px;
  cursor: nwse-resize;
  background: linear-gradient(135deg, transparent 46%, var(--border) 50%, var(--border) 62%, transparent 66%);
}
</style>