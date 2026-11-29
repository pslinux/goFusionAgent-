<template>
  <div class="pt-node">
    <!-- 目录行：chevron / 图标 / 名称 / 条目数 / 刷新
         点击语义（与左侧树一致）：
           - 点箭头 → 只展开/折叠，不改右侧正文
           - 点目录名 → 展开 + 在正文区**浏览这个文件夹**（用户要的「文件夹预览」）
           - 右键 → 设为文件树根 / 在文件夹显示 / 复制路径 -->
    <div class="pt-row dir" :style="{ paddingLeft: 4 + depth * 12 + 'px' }"
         :class="{ browsing: ctx.isBrowsing(dir) }"
         :title="dir" @click="ctx.open(dir)" @contextmenu.prevent="ctx.menu($event, dirNode)">
      <span class="pt-chev" :class="{ off: !ctx.isOpen(dir), open: ctx.isOpen(dir) }"
            role="button" tabindex="0" :aria-expanded="ctx.isOpen(dir) ? 'true' : 'false'"
            @click.stop="ctx.toggle(dir)"
            @keydown.enter.stop="ctx.toggle(dir)"
            @keydown.space.prevent.stop="ctx.toggle(dir)">
        <span v-if="ctx.loading[dir]" class="spin">·</span>
        <svg v-else class="chev-svg" viewBox="0 0 10 10" aria-hidden="true" focusable="false">
          <path d="M3.2 1.6 L6.9 5 L3.2 8.4" fill="none"
                stroke="currentColor" stroke-width="1.6"
                stroke-linecap="round" stroke-linejoin="round" />
        </svg>
      </span>
      <span class="pt-ico"><Icon name="folder" :size="12" /></span>
      <span class="pt-name">{{ baseName(dir) || dir }}</span>
      <span class="pt-count">{{ kids.length }}</span>
      <button class="pt-act" title="刷新此目录" @click.stop="ctx.reload(dir)"><Icon name="refresh" :size="12" /></button>
    </div>

    <template v-if="ctx.isOpen(dir)">
      <div v-if="ctx.error[dir]" class="pt-err" @click.stop="ctx.reload(dir)">
        {{ ctx.error[dir] }}（点此重试）
      </div>
      <!-- 子目录递归 -->
      <PreviewTree v-for="d in subDirs" :key="d.path" :dir="d.path" :depth="depth + 1" :ctx="ctx" />
      <!-- 文件 -->
      <div v-for="f in files" :key="f.path" class="pt-row file"
           :class="{ on: f.path === ctx.selectedPath }"
           :style="{ paddingLeft: 4 + (depth + 1) * 12 + 'px' }"
           :title="f.path + '  ·  ' + sizeOf(f)"
           @click.stop="ctx.pick(f)" @contextmenu.prevent="ctx.menu($event, f)">
        <span class="pt-chev space"></span>
        <span class="pt-ico"><Icon :name="iconOf(f)" :size="12" /></span>
        <span class="pt-name">{{ f.name }}</span>
        <span class="pt-size">{{ sizeOf(f) }}</span>
      </div>
      <div v-if="!kids.length && !ctx.loading[dir]" class="pt-empty"
           :style="{ paddingLeft: 4 + (depth + 1) * 12 + 'px' }">
        （空目录）
      </div>
    </template>
  </div>
</template>

<script setup>
// 预览面板里的「所在目录」文件树（v3.3.0）。
//
// 递归组件：每个目录自己渲染一层，展开状态由父组件（ctx）持有，
// 这样「自动定位到当前文件」「全部折叠」「搜索后还原」都能从外部驱动，
// 不会因为组件重建而丢掉已加载的层级。
//
// 能力对齐 DeepSeek Harness 的目录树：逐层展开、延迟加载、文件图标与大小、
// 右键菜单、刷新单层、自动展开到当前文件、搜索过滤（扁平列表在父组件里）。
import { computed } from 'vue'
import Icon from './Icon.vue'
import { iconFor } from '../ui/fileIcon'
import { fmtBytes } from '../ui/fileSort'

const props = defineProps({
  dir: { type: String, required: true },
  depth: { type: Number, default: 0 },
  ctx: { type: Object, required: true }
})

const kids = computed(() => props.ctx.items(props.dir))
const subDirs = computed(() => kids.value.filter(k => k.isDir))
const files = computed(() => kids.value.filter(k => !k.isDir))

// 目录节点也要能进右键菜单，所以补一个与文件同形状的对象。
const dirNode = computed(() => ({
  name: baseName(props.dir) || props.dir,
  path: props.dir,
  isDir: true,
  kind: 'dir',
  ext: ''
}))

function baseName(p) {
  const parts = String(p || '').split(/[\\/]/).filter(Boolean)
  return parts[parts.length - 1] || p
}

// 图标映射统一在 ui/fileIcon.js：右侧树与左侧树、预览正文必须同一套
function iconOf(f) {
  return iconFor(f)
}

// 复用共享实现：这里原来自己拼了一份，与左侧树精度不同
// （左侧 3.0 MB / 这里 3.0 MB 恰好一致，但 999 B 与 1 KB 的边界会差一个单位）
function sizeOf(f) {
  return fmtBytes(f.size)
}
</script>

<style scoped>
.pt-node { font-size: 11.5px; }
.pt-row {
  display: flex; align-items: center; gap: 4px; padding: 2px 6px 2px 4px;
  border-radius: 4px; cursor: pointer; color: var(--text-dim); white-space: nowrap;
}
.pt-row:hover { background: rgba(255,255,255,.05); color: var(--text); }
.pt-row.file.on { background: rgba(79,140,255,.15); color: var(--accent); }
.pt-row.dir { font-weight: 600; color: var(--text); }
/* 正在正文区浏览的目录：给一层浅底，让用户知道「右边这屏是哪个文件夹的」 */
.pt-row.dir.browsing { background: rgba(79,140,255,.12); color: var(--accent); }
.pt-chev {
  /* 与左侧树同一套视觉：10×10 SVG、0.15s 旋转、14px 点击盒。
     字符箭头（原 ▸/▾）在 8px 字号下几乎糊成一团，且 ▾ 比 ▸ 明显更黑。 */
  width: 14px; height: 14px; flex-shrink: 0;
  display: inline-flex; align-items: center; justify-content: center;
  border-radius: 3px;
  transition: color .12s ease, background-color .12s ease;
}
.pt-chev:hover { color: var(--accent); background: rgba(79, 140, 255, .12); }
.pt-chev.space { display: inline-flex; }
.pt-chev .spin { font-size: 10px; opacity: .6; }
.pt-chev .chev-svg {
  width: 9px; height: 9px; display: block;
  transform: rotate(0deg); transform-origin: 50% 50%;
  transition: transform .15s ease;
}
.pt-chev.open .chev-svg { transform: rotate(90deg); }
@media (prefers-reduced-motion: reduce) {
  .pt-chev .chev-svg { transition: none; }
}
.pt-ico { font-size: 11px; flex-shrink: 0; }
.pt-name { overflow: hidden; text-overflow: ellipsis; }
.pt-count { margin-left: auto; font-size: 9px; color: var(--text-mute); flex-shrink: 0; }
.pt-size { margin-left: auto; font-size: 9px; color: var(--text-mute); flex-shrink: 0; }
.pt-act {
  opacity: 0; background: none; border: none; color: var(--text-mute);
  font-size: 10px; padding: 0 2px; cursor: pointer; flex-shrink: 0;
}
.pt-row:hover .pt-act { opacity: 1; }
.pt-act:hover { color: var(--accent); }
.pt-empty { color: var(--text-mute); font-size: 10.5px; padding: 2px 6px; }
.pt-err { color: var(--red); font-size: 10.5px; padding: 2px 6px; cursor: pointer; }
</style>