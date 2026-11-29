<template>
  <div class="tb-node">
    <!-- 目录行。
         skipSelf 只在根节点上用：根的「名字 / 计数 / 折叠 / 刷新」已经由侧栏的
         tree-root 标题行承担，树体里再画一遍就成了同一个目录在同一屏出现两次
         （还让「第一个箭头」变成根的箭头 —— 测试与用户都会点错）。 -->
    <div v-if="!skipSelf" class="tree-item tb-dir"
         :class="{ selected: dir.path === ctx.currentDir, bound: dir.agentId, active: dir.path === ctx.cursorPath }"
         :style="{ paddingLeft: 8 + depth * 14 + 'px' }"
         :title="dir.path"
         data-testid="tree-dir"
         :data-depth="depth"
         @click="ctx.onDirClick(dir)"
         @contextmenu.prevent="ctx.onMenu($event, dir.path)"
         @dblclick.stop="ctx.onDirDblClick(dir)">
      <!-- 展开箭头：内联 SVG，不用 ▸/▾ 字符。
           为什么不用字符（三条都是实感）：
             ① 字重不一致：▾ 在该字体里明显比 ▸ 重，展开态看着「更黑」；
             ② 无法平滑过渡：字符没有中间态，只能瞬切；
             ③ 宽度依赖字体：不同机器上 ▸/▾ 的 advance width 不同，
                12px 固定槽里会左右漂 0.5~1px，整列图标看着不齐。
           SVG 用 10×10 固定盒 + 只做 90 度旋转，两端形状完全对称。 -->
      <button v-if="hasKids" class="chev-btn tb-chev"
              :class="{ open }"
              :title="open ? '折叠' : '展开'"
              :aria-expanded="open ? 'true' : 'false'"
              data-testid="tree-chev"
              @click.stop="ctx.toggle(dir.path)">
        <svg class="chev-svg" viewBox="0 0 10 10" aria-hidden="true" focusable="false">
          <path d="M3.2 1.6 L6.9 5 L3.2 8.4" fill="none"
                stroke="currentColor" stroke-width="1.6"
                stroke-linecap="round" stroke-linejoin="round" />
        </svg>
      </button>
      <!-- 占位必须与按钮等宽（14px 宽 + 1px margin-right = 15px）：
           否则「没有子目录的节点」与「有子目录的节点」图标列会差 15px，
           整个树看着像被啃掉一块。 -->
      <span v-else class="chev-space"></span>
      <span class="ico">{{ dir.agentIcon || '📁' }}</span>
      <span class="nm">{{ dir.name }}</span>
      <span v-if="dir.agentId" class="tag">{{ dir.agent || dir.agentId }}</span>
      <span v-if="loadingThis" class="mini-spin">…</span>
    </div>

    <template v-if="open">
      <div v-if="errThis" class="tb-err" :style="{ paddingLeft: 22 + depth * 14 + 'px' }"
           @click.stop="ctx.reload(dir.path)">
        {{ errThis }}（点此重试）
      </div>
      <!-- 子目录（递归） -->
      <TreeBranch v-for="d in subDirs" :key="d.path" :dir="d" :depth="depth + 1" :ctx="ctx" />
      <!-- 文件（与目录同层，这就是「完全树形」的关键：不再分两个列表） -->
      <div v-for="f in files" :key="f.path" class="tree-item tb-file file-item"
           :class="{ selected: f.path === ctx.selectedPath }"
           :style="{ paddingLeft: 8 + (depth + 1) * 14 + 'px' }"
           :title="f.path + '  ·  ' + (f.size != null ? ctx.fmtBytes(f.size) : '')"
           data-testid="tree-file"
           @click.stop="ctx.onFileClick(f)"
           @contextmenu.prevent="ctx.onFileMenu($event, f)">
        <span class="chev-space"></span>
        <span class="ico">{{ ctx.fileIcon(f) }}</span>
        <span class="nm">{{ f.name }}</span>
        <span class="file-size">{{ ctx.fmtBytes(f.size) }}</span>
      </div>
      <div v-if="!kids.length && !ctx.loading[dir.path]" class="tb-empty"
           :style="{ paddingLeft: 22 + (depth + 1) * 14 + 'px' }">
        （空目录）
      </div>
    </template>
  </div>
</template>

<script setup>
// 左侧目录树的**递归**节点（v3.6.0）。
//
// 为什么必须递归：旧实现把「子目录」写死成两层（root 的 children + grandchildren），
// 文件又是另一个平铺分组。深层目录根本点不到，用户只能靠路径框手输。
// 这里每个目录自己渲染一层，展开状态由 ctx 持有（跨层级共享），
// 于是「无限层 + 文件与目录同层」天然成立。
//
// 三种点击语义（与文件管理器一致）：
//   - 点目录名：设为当前目录（右侧预览/终端以它为准）
//   - 点目录箭头：只展开/折叠，不改变当前目录（避免「想看一眼就跳走了」）
//   - 双击目录名：展开并进入（老习惯）
import { computed } from 'vue'

const props = defineProps({
  dir: { type: Object, required: true },
  depth: { type: Number, default: 0 },
  ctx: { type: Object, required: true },
  // 根节点不画自己那一行（标题行已经代表它了），但仍要渲染它的子项。
  skipSelf: { type: Boolean, default: false }
})

const kids = computed(() => props.ctx.items(props.dir.path))
const subDirs = computed(() => kids.value.filter(k => k.isDir))
const files = computed(() => kids.value.filter(k => !k.isDir))
// 未加载过时乐观显示箭头：目录通常有子项，先给箭头比「点了才发现有」好
const hasKids = computed(() => {
  if (props.ctx.loaded(props.dir.path)) return kids.value.some(k => k.isDir)
  return true
})
// 是否展开：必须走 ctx 的响应式 getter。
//
// 踩过的坑：如果写成 `props.ctx.isOpen(path)` 这类**普通函数**调用，
// 模板只会在组件重渲染时才重新求值，而 ctx 里的 reactive 变更
// 并不会触发这个子组件更新 —— 表现就是「点了箭头没反应」。
const open = computed(() => props.ctx.isOpen(props.dir.path))
const loadingThis = computed(() => !!props.ctx.loading[props.dir.path])
const errThis = computed(() => props.ctx.error[props.dir.path] || '')
</script>

<style scoped>
.tb-dir { font-weight: 500; }
.tb-file { color: var(--text-dim); }
.tb-file .ico { opacity: .9; }
.tb-chev {
  flex-shrink: 0;
  display: inline-flex; align-items: center; justify-content: center;
  width: 14px; height: 14px; padding: 0; margin-right: 1px;
  background: none; border: 0; border-radius: 3px;
  color: var(--text-dim);
  cursor: pointer;
  position: relative;
  transition: color .12s ease, background-color .12s ease;
}
/* 透明伪元素把可点区域扩到 22×22，但**不占布局**：
   树是密集列表，真做 22px 盒子会把行高与缩进全推开；
   伪元素只在命中测试（hit-test）里生效，视觉与栅格一点不变。
   为什么需要：14×14 对鼠标偏小，「点了箭头没反应」多半是没点中。 */
.tb-chev::before {
  content: '';
  position: absolute; left: 50%; top: 50%;
  width: 22px; height: 22px;
  transform: translate(-50%, -50%);
}
/* 竖向留白让 14px 的可点区域在 20px 行高里不显拥挤，同时给 hover 一点边界 */
.tb-chev:hover { color: var(--accent); background: rgba(79, 140, 255, .12); }
.tb-chev:focus-visible { outline: 1px solid var(--accent); outline-offset: 1px; }
.chev-svg {
  width: 10px; height: 10px; display: block;
  /* 只旋转，不改字形：闭合 →(0deg) 展开 ↓(90deg) 的旋转中心正好在路径中段 */
  transform: rotate(0deg);
  transform-origin: 50% 50%;
  transition: transform .15s ease;
}
.tb-chev.open .chev-svg { transform: rotate(90deg); }
/* 与 .tb-chev 等宽：14px + 1px margin-right，保证无子项的目录/文件行图标列不偏移 */
.chev-space { width: 14px; margin-right: 1px; flex-shrink: 0; display: inline-block; }
/* 系统要求减弱动效时直接瞬切，不做旋转 */
@media (prefers-reduced-motion: reduce) {
  .chev-svg { transition: none; }
  .tb-chev { transition: none; }
}
.tb-err { color: var(--red); font-size: 10.5px; padding: 2px 6px; cursor: pointer; }
.tb-empty { color: var(--text-mute); font-size: 10.5px; padding: 2px 6px; }
</style>