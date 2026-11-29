<template>
  <div class="tb-node">
    <!-- 目录行。
         skipSelf 只在根节点上用：根的「名字 / 计数 / 折叠 / 刷新」已经由侧栏的
         tree-root 标题行承担，树体里再画一遍就成了同一个目录在同一屏出现两次
         （还让「第一个箭头」变成根的箭头 —— 测试与用户都会点错）。 -->
    <div v-if="!skipSelf" class="tree-item tb-dir"
         :class="{ selected: dir.path === ctx.currentDir, bound: dir.agentId, active: dir.path === ctx.cursorPath }"
         :style="{ paddingLeft: 8 + depth * 14 + 'px' }"
         :title="dirTitle"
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
      <span class="ico"><Icon name="folder" :size="14" /></span>
      <!-- 名称 + 元信息分两行：单行里「名字 · 大小 · 时间」挤在一起时，
           长文件名会把大小顶成省略号，或者反过来把名字压成两三个字。
           v4.1.2 起默认两行（名称一行、元信息一行），列宽不够时才折叠回单行。 -->
      <span class="nm-wrap">
        <span class="nm">{{ dir.name }}</span>
        <span v-if="ctx.showMeta" class="meta">
          <!-- 时间在前、Agent 标签在后：时间对所有目录都有，标签只对已绑定的有。
               反过来会把时间挤出可视区——长 Agent 名（「Fusion Agent（自带）」）
               会把后面的元素顶没，实测整行只剩标签、一个时间都看不到。 -->
          <span class="mt">{{ ctx.fmtListTime(dir.dirMtime || dir.mtime) }}</span>
          <span v-if="dir.agentId" class="tag" :title="'已绑定：' + (dir.agent || dir.agentId)">
            {{ agentShort }}
          </span>
        </span>
      </span>
      <span v-if="loadingThis" class="mini-spin">…</span>
      <!-- 大小列独立成格：tabular-nums + 固定宽度，让整列数字右对齐。
           挤在名称后面时，每行的小数点位置都不一样，扫读很不舒服。
           目录不显示 0 B（会被误读成空目录），统一给破折号。 -->
      <span class="col-size" :title="dirSizeTitle">{{ ctx.fmtBytes(0, true) }}</span>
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
           :title="fileTitle(f)"
           data-testid="tree-file"
           @click.stop="ctx.onFileClick(f)"
           @contextmenu.prevent="ctx.onFileMenu($event, f)">
        <span class="chev-space"></span>
        <span class="ico">{{ ctx.fileIcon(f) }}</span>
        <span class="nm-wrap">
          <span class="nm">{{ f.name }}</span>
          <span v-if="ctx.showMeta" class="meta">
            <span class="mt">{{ ctx.fmtListTime(f.mtime) }}</span>
          </span>
        </span>
        <span class="col-size">{{ ctx.fmtBytes(f.size) }}</span>
      </div>
      <div v-if="!kids.length && !ctx.loading[dir.path]" class="tb-empty"
           :style="{ paddingLeft: 22 + (depth + 1) * 14 + 'px' }">
        （空目录）
      </div>
    </template>
  </div>
</template>

<script setup>
// 左侧目录树的**递归**节点（v3.6.0，v4.1.2 加列对齐与元信息行）。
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
import Icon from './Icon.vue'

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

// 目录行提示：路径 + 修改时间 + 创建时间（不在列表里显示全量，避免挤爆）
const dirTitle = computed(() => {
  const parts = [props.dir.path]
  const mt = props.ctx.fmtFullTime(props.dir.dirMtime || props.dir.mtime)
  if (mt) parts.push('修改：' + mt)
  const ct = props.ctx.fmtFullTime(props.dir.ctime)
  if (ct && props.ctx.ctimeIsReal(props.dir)) parts.push('创建：' + ct)
  if (props.dir.agentId) parts.push('已绑定：' + (props.dir.agent || props.dir.agentId))
  return parts.join('  ·  ')
})
const dirSizeTitle = computed(() => (props.dir.agentId ? '目录（已绑定 Agent）' : '目录'))

// 标签文字要短：「Fusion Agent（自带）」有 15 字宽，塞在时间旁边会把时间挤没。
// 这里只取「括号/空格之前的第一段」并截断，完整名放进 title。
// 为什么不干脆不显示：目录绑定关系是这棵树的核心信息（决定在这里开终端跑哪个 Agent），
// 隐藏掉用户就分不清哪些目录已经配好了。
const agentShort = computed(() => {
  const raw = String(props.dir.agent || props.dir.agentId || '')
  const head = raw.split(/[（(\s]/)[0] || raw
  return head.length > 6 ? head.slice(0, 6) + '…' : head
})

// 文件行提示：路径 + 大小 + 修改 / 创建时间
function fileTitle(f) {
  const parts = [f.path]
  if (f.size != null) parts.push(props.ctx.fmtBytes(f.size))
  const mt = props.ctx.fmtFullTime(f.mtime)
  if (mt) parts.push('修改：' + mt)
  const ct = props.ctx.fmtFullTime(f.ctime)
  if (ct && props.ctx.ctimeIsReal(f)) parts.push('创建：' + ct)
  return parts.join('  ·  ')
}
</script>

<style scoped>
/* ---------- 行布局（必须在**本组件**里定义） ----------
   踩过的坑（这是「文件名与大小太紧」的真正根因）：
   .tree-item 的 display:flex / gap / padding 原本只写在 DirectoryTree.vue 的
   <style scoped> 里。scoped 样式**不跨组件生效**——TreeBranch 渲染出来的行
   拿到的是自己的 data-v 哈希，匹配不到父组件的规则，于是这些行一直是
   display:block，图标、名称、大小三个 inline 元素首尾相接挤成一团，
   大小列还被压到 10px 宽。
   诊断方式：getComputedStyle(row).display === 'block' 就说明布局没生效。 */
.tree-item {
  display: flex; align-items: center; gap: 5px;
  padding: 4px 8px; border-radius: 5px;
  cursor: pointer; font-size: 12.5px; position: relative;
}
/* 图标要对齐**名称那一行**，不是整行中心。
   行内是「名称 + 元信息」两行（高约 31px），如果按 align-items:center 对齐，
   图标会落在两行中间，与文件名视觉上差 6px —— 看起来像图标飘着。
   修法：图标自己 self-align:flex-start 并加一点上偏移，
   与 .nm 的 line-height 对齐（1.35 × 12.5px ≈ 17px，图标 14px，留 1.5px 让它居中）。 */
.tree-item > .ico {
  align-self: flex-start;
  margin-top: 1.5px;
  display: inline-flex; align-items: center; justify-content: center;
}
/* 同理：chevron 与大小列也要对齐名称行 */
.tree-item > .chev-btn,
.tree-item > .chev-space { align-self: flex-start; margin-top: 1px; }
.tree-item > .col-size { align-self: flex-start; margin-top: 1px; }
.tree-item:hover { background: rgba(255,255,255,.05); }
.tree-item.selected { background: rgba(79,140,255,.15); color: var(--accent); }
.tree-item.selected::before {
  content: ''; position: absolute; left: 0; top: 3px; bottom: 3px; width: 2px;
  background: var(--accent); border-radius: 2px;
}
.tree-item .ico { font-size: 12px; flex-shrink: 0; }

.tb-dir { font-weight: 500; }
.tree-item.bound .nm { color: var(--text); }
.tb-file { color: var(--text-dim); }
.file-item { font-size: 12px; color: var(--text-dim); }
.file-item .ico { font-size: 11.5px; opacity: .9; }
.file-item.selected { color: var(--accent); }
.tree-item .tag {
  font-size: 9px; background: rgba(79,140,255,.16); color: var(--accent);
  padding: 1px 5px; border-radius: 4px;
  flex-shrink: 1; min-width: 0; max-width: 6.5em;
  overflow: hidden; text-overflow: ellipsis; white-space: nowrap;
}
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

/* ---------- 名称 + 元信息（v4.1.2） ---------- */
/* nm-wrap 吃掉剩余宽度并允许收缩：min-width:0 是关键，
   否则 flex 子项的最小内容宽度会把大小列挤出可视区（长文件名的经典坑）。
   width:100% 也必需：列方向 flex 容器的宽度若由内容决定，
   子项 .nm 的右边缘会落在文字末尾而不是单元格末尾，量出来就是负间距。 */
.nm-wrap {
  flex: 1 1 0%; min-width: 0; width: 100%; overflow: hidden;
  display: flex; flex-direction: column; gap: 1px;
}
/* flex:1 1 0 而不是默认的「块级子项按内容宽」：
   列方向 flex 容器里，子项默认 align-items:stretch 在**交叉轴**（水平）上拉伸，
   但只要父级自身宽度由内容决定，这里就会按文字宽度算，导致名称右边缘
   越过大小列（实测 gap=-255px）。显式给 0 基准 + 100% 宽度双保险。 */
.nm-wrap .nm {
  flex: 0 0 auto;
  width: 100%;
  overflow: hidden; text-overflow: ellipsis; white-space: nowrap;
  line-height: 1.35;
}
.nm-wrap .meta {
  display: flex; align-items: center; gap: 5px;
  font-size: 10px; color: var(--text-mute); line-height: 1.2;
  overflow: hidden; min-width: 0;
  width: 100%;
}
/* 时间不能被标签挤掉：flex-shrink:0 且先排在前面。
   标签允许收缩 + 省略号，长 Agent 名只会把自己截短。 */
.nm-wrap .meta .mt {
  font-variant-numeric: tabular-nums; flex-shrink: 0;
}
.nm-wrap .meta .tag {
  flex-shrink: 1; min-width: 0; max-width: 6.5em;
  overflow: hidden; text-overflow: ellipsis; white-space: nowrap;
}
/* 大小列：固定宽度 + 右对齐 + 等宽数字。
   固定宽度是为了让「512 B / 2 KB / 3.0 MB」右边缘对齐，
   而不是每行跟着字数左右浮动。单位用 em，跟着字号缩放。 */
.col-size {
  flex: 0 0 auto; width: 4.6em; text-align: right;
  font-size: 10px; color: #5b6474;
  font-variant-numeric: tabular-nums;
  white-space: nowrap; overflow: hidden;
}
</style>