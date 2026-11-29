<template>
  <aside class="preview" :class="{ collapsed: collapsed && !embedded, embedded }"
         :style="{ width: embedded ? '100%' : (collapsed ? '34px' : previewWidth + 'px') }">
    <!-- 左侧拖拽条：内容一行可能很长（日志、表格），固定宽度不够看。
         浮窗里宽度由窗口决定，不显示拖拽条。 -->
    <div v-if="!collapsed && !embedded" class="pv-resizer" title="拖动调整预览宽度（双击恢复默认）"
         @mousedown.prevent="startResize" @dblclick="resetWidth"></div>

    <!-- 折叠态：只留一条竖向工具轨（浮窗里不折叠） -->
    <div v-if="collapsed && !embedded" class="pv-rail">
      <button class="rail-btn" title="展开预览" @click="collapsed = false">«</button>
      <button class="rail-btn" title="刷新（重新读取文件与目录）" @click="refreshAll"><Icon name="refresh" :size="14" /></button>
      <button class="rail-btn" title="外部打开" @click="openExternal()"><Icon name="arrow-up-right" :size="14" /></button>
      <button class="rail-btn" title="浮窗查看" @click="$emit('float')"><Icon name="columns" :size="14" /></button>
    </div>

    <template v-else>
      <div class="pv-head">
        <span class="pv-title">预览</span>
        <span class="pv-sub" :title="file?.path || ''">{{ file ? file.name : '（未选择文件）' }}</span>
        <button class="icon-btn" :title="wide ? '恢复默认宽度' : '加宽（内容一行较长）'"
                @click="toggleWide"><Icon :name="wide ? 'panel-collapse' : 'panel-expand'" :size="14" /></button>
        <button class="icon-btn" title="刷新：重新读取文件内容与目录树" :disabled="refreshing"
                data-testid="pv-refresh" @click="refreshAll"><Icon v-if="!refreshing" name="refresh" :size="14" /><span v-else>…</span></button>
        <button v-if="!embedded" class="icon-btn" title="在浮窗中打开（可拖动、可缩放）"
                data-testid="pv-float" @click="$emit('float')"><Icon name="columns" :size="14" /></button>
        <button class="icon-btn" title="收起预览" @click="collapsed = true">»</button>
      </div>

      <!-- 未选文件且没在浏览目录：不留白板，直接引导用户下一步做什么 -->
      <div v-if="!file && !browsingDir" class="pv-body scroll">
        <div class="pv-empty">
          <p class="big">右侧显示左侧选中的文件</p>
          <p>在左侧目录树里点一个文件（md / txt / 代码 / csv / xlsx / docx / 图片），这里就会显示它的内容。</p>
          <ul class="pv-tips">
            <li><b>Markdown</b> — 按文档渲染，可切到源码</li>
            <li><b>表格</b> — csv / xlsx 显示成表格，首行冻结</li>
            <li><b>Word</b> — .docx 显示标题 / 段落 / 表格</li>
            <li><b>图片</b> — png / jpg / gif / webp 直接显示</li>
            <li><b>.doc / .xls / .pdf</b> — 二进制旧格式，用「外部打开」</li>
          </ul>
          <p class="dim">也可以直接在下面的「所在目录」树里点文件夹浏览内容。</p>
        </div>
      </div>

      <template v-else>
        <!-- 元信息：文件从哪来、多大、什么时候改的。浏览文件夹时显示目录信息 -->
        <div class="pv-meta">
          <template v-if="browsingDir">
            <span class="chip kind"><Icon name="folder" :size="12" /> 文件夹</span>
            <span class="dim" :title="browsingDir">{{ shortDir(browsingDir) }}</span>
            <span class="dim">{{ dirEntries.length }} 项</span>
            <span class="spacer"></span>
            <button class="mini-act" title="在文件夹显示" @click="revealPath(browsingDir)">在文件夹显示</button>
          </template>
          <template v-else>
            <span class="chip kind">{{ kindLabel }}</span>
            <span class="dim">{{ fmtBytes(file?.size) }}</span>
            <span class="dim">{{ fmtTime(file?.mtime) }}</span>
          </template>
        </div>

        <!-- 操作条：只在看文件时出现（文件夹没有「打开方式」可选） -->
        <div v-if="file && !browsingDir" class="pv-ops">
          <div v-if="canToggleSource" class="seg">
            <button :class="['seg-btn', view === 'render' && 'on']" @click="setView('render')">渲染</button>
            <button :class="['seg-btn', view === 'source' && 'on']" @click="setView('source')">源码</button>
          </div>
          <div class="ow-wrap">
            <select v-model="appId" class="ow-sel" :disabled="opening || !apps.length"
                    data-testid="pv-openwith" :title="currentAppTitle">
              <option v-for="a in apps" :key="a.id" :value="a.id" :disabled="!a.available">
                {{ a.name }}{{ a.available ? '' : '（未安装）' }}
              </option>
              <option v-if="!apps.length" :value="DEFAULT_APP">系统默认应用</option>
            </select>
            <button class="btn sm" :disabled="opening" data-testid="pv-open"
                    :title="'用「' + currentAppName + '」打开 ' + (file?.name || '')"
                    @click="openExternal()">{{ opening ? '打开中…' : '外部打开' }}</button>
          </div>
          <span class="spacer"></span>

          <!-- 字号（v4.1.4）：－ 值 ＋ 三件套，比下拉/滑块更快——
               读文档时高频动作是「小一点/大一点」，不需要精确到某个数字。
               双击中间的数字回到默认 12.5，避免用户忘了自己调过。 -->
          <div v-if="canZoom" class="zoom" data-testid="pv-zoom">
            <button class="zoom-btn" :disabled="fontSize <= FS_MIN"
                    title="缩小字号（Ctrl+滚轮也行）" data-testid="pv-zoom-out"
                    @click="bumpFont(-FS_STEP)"><Icon name="minus" :size="12" /></button>
            <button class="zoom-val" :title="`当前 ${fontSize}px，点击恢复默认 ${FS_DEFAULT}px`"
                    data-testid="pv-zoom-val" @click="resetFontSize">{{ fontSize }}</button>
            <button class="zoom-btn" :disabled="fontSize >= FS_MAX"
                    title="放大字号（Ctrl+滚轮也行）" data-testid="pv-zoom-in"
                    @click="bumpFont(FS_STEP)"><Icon name="plus" :size="12" /></button>
            <button class="zoom-btn zoom-fit" :class="{ on: fitWidth }"
                    :title="fitWidth ? '当前：适应宽度（自动缩字号）；点此改为固定字号' : '当前：固定字号；点此适应宽度'"
                    data-testid="pv-fit" @click="toggleFit">
              <Icon name="columns" :size="12" />
            </button>
          </div>

          <div class="more-wrap">
            <button class="btn ghost sm" title="更多操作（打开方式 / 显示 / 另存为）"
                    data-testid="pv-more" @click="moreOpen = !moreOpen"><Icon name="more" :size="14" /></button>
            <div v-if="moreOpen" class="more-mask" @click="moreOpen = false" @contextmenu.prevent="moreOpen = false"></div>
            <div v-if="moreOpen" class="more-menu">
              <div class="ctx-item" @click="act('dock')">在侧边栏打开</div>
              <div class="ctx-item" @click="act('float')">在浮窗中打开</div>
              <div class="ctx-item" @click="act('reveal')">在文件夹显示</div>
              <div class="ctx-item" @click="act('openDefault')">用默认应用打开</div>
              <div class="ctx-sep"></div>
              <div class="ctx-item" @click="act('copyPath')">复制文件路径</div>
              <div class="ctx-item" @click="act('download')">另存为…</div>
            </div>
          </div>
        </div>

        <!-- 内容 -->
        <div class="pv-body scroll" :style="bodyStyle" @wheel="onBodyWheel">
          <!-- 浏览文件夹：优先级**高于**文件预览。
               用户点了树里的目录，就是想看这层内容；此时哪怕还残留着上个文件的选中态，
               也应该显示目录列表 —— 否则「点文件夹没反应」（实测反馈）。
               另外这也让「未选文件时先浏览目录」天然成立。 -->
          <div v-if="browsingDir">
            <p class="pv-note">
              <Icon name="folder-open" :size="14" /> {{ shortDir(browsingDir) }}
              <span class="dim">（{{ dirEntries.length }} 项 · 点下面的条目直接预览）</span>
            </p>
            <div v-if="dirEntries.length">
              <div v-for="n in dirEntries" :key="n.path" class="pt-flat"
                   :title="n.path" @click="pickNode(n)" @contextmenu.prevent="openMenu($event, n)">
                <span class="pt-flat-ico"><Icon :name="iconFor(n)" :size="14" /></span>
                <span class="pt-flat-name">{{ n.name }}</span>
                <span class="pt-flat-dir">{{ n.isDir ? '文件夹' : fmtBytes(n.size) }}</span>
              </div>
            </div>
            <div v-else class="pv-empty">
              <template v-if="treeLoading[browsingDir]">读取中…</template>
              <template v-else-if="treeError[browsingDir]">
                <span class="bad">{{ treeError[browsingDir] }}</span>
                <button class="btn ghost sm" @click="reloadTree(browsingDir)">重试</button>
              </template>
              <template v-else>这个文件夹是空的。</template>
            </div>
          </div>

          <div v-else-if="loading" class="pv-empty">读取中…</div>
          <div v-else-if="err" class="pv-empty bad">{{ err }}</div>

          <!-- 说明型结果：legacy / binary / 图片元信息 -->
          <template v-else-if="result && result.note && !result.content && !hasTable && !hasBlocks">
            <div class="pv-empty">
              <p class="bad">{{ result.note }}</p>
              <button class="btn ghost sm" @click="openExternal()">用外部应用打开</button>
            </div>
          </template>

          <!-- 图片 -->
          <div v-else-if="result && result.kind === 'image'" class="pv-img">
            <img :src="rawUrl" :alt="file?.name || ''" @error="imgErr = true" />
            <p v-if="imgErr" class="pv-empty bad">图片无法显示（可能已损坏或格式不被浏览器支持）</p>
          </div>

          <!-- csv -->
          <div v-else-if="result && result.kind === 'csv'">
            <p v-if="result.note" class="pv-note">{{ result.note }}</p>
            <div class="tbl-wrap">
              <table class="pv-table">
                <thead>
                  <tr><th v-for="(_, i) in maxCols" :key="i">{{ colName(i) }}</th></tr>
                </thead>
                <tbody>
                  <tr v-for="(row, ri) in result.rows" :key="ri">
                    <td v-for="(cell, ci) in padRow(row)" :key="ci" :class="{ head: ri === 0 }">{{ cell }}</td>
                  </tr>
                </tbody>
              </table>
            </div>
          </div>

          <!-- xlsx -->
          <div v-else-if="result && result.kind === 'sheet'">
            <div v-if="result.sheets.length > 1" class="tabs">
              <button v-for="(s, i) in result.sheets" :key="s.name"
                      :class="['tab-btn', i === sheetIdx && 'on']" @click="sheetIdx = i">{{ s.name }}</button>
            </div>
            <template v-if="currentSheet">
              <p class="pv-note">
                工作表「{{ currentSheet.name }}」· {{ currentSheet.totalRows }} 行 × {{ currentSheet.totalCols }} 列
                <span v-if="currentSheet.truncated">（只显示前 {{ currentSheet.rows.length }} 行 / {{ maxSheetCols }} 列）</span>
              </p>
              <div class="tbl-wrap">
                <table class="pv-table">
                  <thead>
                    <tr><th v-for="(_, i) in maxSheetCols" :key="i">{{ colName(i) }}</th></tr>
                  </thead>
                  <tbody>
                    <tr v-for="(row, ri) in currentSheet.rows" :key="ri">
                      <td v-for="(cell, ci) in padSheetRow(row)" :key="ci" :class="{ head: ri === 0 }">{{ cell }}</td>
                    </tr>
                  </tbody>
                </table>
              </div>
            </template>
          </div>

          <!-- docx -->
          <div v-else-if="result && result.kind === 'doc'" class="pv-doc">
            <template v-for="(b, i) in result.blocks" :key="i">
              <component :is="'h' + Math.min(6, Math.max(2, (b.level || 1) + 1))"
                         v-if="b.type === 'heading'">{{ b.text }}</component>
              <p v-else-if="b.type === 'p'">{{ b.text }}</p>
              <div v-else-if="b.type === 'table'" class="tbl-wrap">
                <table class="pv-table">
                  <tbody>
                    <tr v-for="(row, ri) in b.rows" :key="ri">
                      <td v-for="(cell, ci) in row" :key="ci" :class="{ head: ri === 0 }">{{ cell }}</td>
                    </tr>
                  </tbody>
                </table>
              </div>
            </template>
            <p v-if="!result.blocks.length" class="pv-empty">这份文档里没有可显示的正文。</p>
          </div>

          <!-- markdown / 文本 / 代码 -->
          <template v-else-if="result">
            <p v-if="result.encoding && result.encoding !== 'UTF-8'" class="pv-note warn">{{ result.encoding }}</p>
            <div v-if="result.kind === 'markdown' && view === 'render'" class="pv-md">
              <MarkdownMessage :text="result.content || ''" />
            </div>
            <pre v-else class="pv-txt" :style="fitStyle">{{ result.content || '（空文件）' }}</pre>
          </template>
        </div>
      </template>
      <!-- 所在目录文件树（用户需求「增加一个文件树，显示当前文件所在文件目录」） -->
      <div class="pv-tree" :class="{ closed: !treeOpen }" :style="{ '--tree-h': treeHeight + '%' }">
        <!-- 上边缘可拖拽：树太矮时用户能自己拉高（高度记忆在 localStorage） -->
        <div v-if="treeOpen" class="pv-tree-grip" title="拖动调整目录树高度（双击恢复默认）"
             @mousedown.prevent="startTreeResize" @dblclick="resetTreeHeight"></div>
        <div class="pv-tree-head" @click="treeOpen = !treeOpen">
          <span class="chev" :class="{ open: treeOpen }"><Icon name="chevron-right" :size="12" /></span>
          <span>所在目录</span>
          <span class="pv-tree-count">{{ treeItems.length }}</span>
          <span class="spacer"></span>
          <button class="mini-act" title="刷新目录" :disabled="treeBusy"
                  @click.stop="reloadTree(treeRoot)"><Icon name="refresh" :size="12" /></button>
          <button class="mini-act" title="全部折叠" @click.stop="collapseAll">折叠</button>
        </div>
        <div v-show="treeOpen" class="pv-tree-body">
          <!-- 搜索：与左侧目录树同一套语义（过滤已加载的层级） -->
          <div class="pv-tree-search">
            <span class="sch-ico"><Icon name="search" :size="12" /></span>
            <input v-model="treeQuery" class="sch-inp" placeholder="在已加载的目录里查找…"
                   data-testid="pv-tree-search" />
            <button v-if="treeQuery" class="sch-x" title="清除" @click="treeQuery = ''">×</button>
          </div>
          <div v-if="treeQuery" class="pv-tree-hit">
            {{ treeHits.length }} 项匹配
            <button v-if="treeHits.length" class="mini-act" @click="jumpFirstHit">跳到第一个</button>
          </div>
          <!-- 搜索结果：扁平列表，命中项可直接点开 -->
          <template v-if="treeQuery">
            <div v-for="n in treeHits" :key="n.path" class="pt-flat"
                 :class="{ on: n.path === file?.path }" :title="n.path"
                 @click="pickNode(n)" @contextmenu.prevent="openMenu($event, n)">
              <span class="pt-flat-ico"><Icon :name="iconFor(n)" :size="14" /></span>
              <span class="pt-flat-name">{{ n.name }}</span>
              <span class="pt-flat-dir">{{ shortDir(n.dir) }}</span>
            </div>
            <div v-if="!treeHits.length" class="pv-tree-empty">
              没有匹配「{{ treeQuery }}」的项
              <span class="dim">（只会搜已展开过的目录）</span>
            </div>
          </template>
          <PreviewTree v-else-if="treeRoot" :dir="treeRoot" :ctx="treeCtx" />
          <div v-else class="pv-tree-empty">还没有打开任何目录</div>
        </div>
      </div>
    </template>

    <!-- 右键菜单：文件树 / 操作条共用一套（六项与 DeepSeek Harness 对齐） -->
    <div v-if="menu.show" class="ctx-mask" @click="closeMenu" @contextmenu.prevent="closeMenu">
      <div class="ctx" :style="{ left: menu.x + 'px', top: menu.y + 'px' }">
        <template v-if="menu.node && menu.node.isDir">
          <div class="ctx-item" @click="act('setRoot')">设为文件树根目录</div>
          <div class="ctx-item" @click="act('openDirExternal')">在文件夹显示</div>
          <div class="ctx-sep"></div>
          <div class="ctx-item" @click="act('copyPath')">复制目录路径</div>
        </template>
        <template v-else>
          <div class="ctx-item" @click="act('dock')">在侧边栏打开</div>
          <div class="ctx-item" @click="act('float')">在浮窗中打开</div>
          <div class="ctx-item" @click="act('reveal')">在文件夹显示</div>
          <div class="ctx-item" @click="act('openDefault')">用默认应用打开</div>
          <div class="ctx-sep"></div>
          <div class="ctx-item" @click="act('copyPath')">复制文件路径</div>
          <div class="ctx-item" @click="act('download')">另存为…</div>
        </template>
      </div>
    </div>
  </aside>
</template>

<script setup>
import { computed, nextTick, onBeforeUnmount, reactive, ref, watch } from 'vue'
import { state, selectFile } from '../store'
import { toast } from '../ui/feedback'
import { fileApi } from '../api/file'
import PreviewTree from './PreviewTree.vue'
import Icon from './Icon.vue'
import { iconFor } from '../ui/fileIcon'
import MarkdownMessage from './MarkdownMessage.js'

const emit = defineEmits(['float', 'dock-float'])

// embedded=true 表示「被嵌在浮窗里」：宽度交给容器、不显示拖拽条与收起按钮。
// 同一个组件两处复用（侧边栏 / 浮窗），避免两份渲染逻辑走样。
defineProps({
  embedded: { type: Boolean, default: false }
})

// 文件预览面板（v3.3.0）。
//
// 三处新增能力都来自用户原话：
//   1. 「右侧预览文件-增加下拉条选择哪些应用软件打开这个对应文件」→ 打开方式下拉；
//   2. 「右侧面板-再增加1个刷新按钮，方便更新最新文档」→ 头部 ↻（同时刷内容与目录）；
//   3. 「增加1个文件树；显示当前文件所在文件目录」→ 底部「所在目录」树，
//      右键六项（侧边栏 / 浮窗 / 文件夹显示 / 默认应用 / 复制路径 / 另存为）。
//
// 与左侧目录树的界限：左侧是工作区导航（切目录、绑定、开终端）；
// 这里是「在同一目录里换一个文件看」，点一下只换选中文件，不动工作区。
const WIDTH_KEY = 'fusionagent.filepreview.width'
const FIT_KEY = 'fusionagent.filepreview.fit'
const VIEW_KEY = 'fusionagent.filepreview.view'
const TREE_KEY = 'fusionagent.filepreview.tree'
const DEFAULT_W = 460
const WIDE_W = 780
const MIN_W = 280
const MAX_W = 1100
const DEFAULT_APP = 'default'

const collapsed = ref(false)
const loading = ref(false)
const opening = ref(false)
const refreshing = ref(false)
const err = ref('')
const imgErr = ref(false)
const result = ref(null)
const sheetIdx = ref(0)
const previewWidth = ref(readWidth())
const view = ref(readView())
const fitWidth = ref(readFit())

const file = computed(() => state.selectedFile)
const wide = computed(() => previewWidth.value >= WIDE_W - 20)
const rawUrl = computed(() => fileApi.rawUrl(file.value?.path || ''))

// ---------- 宽度 ----------
function readWidth() {
  const n = Number(localStorage.getItem(WIDTH_KEY))
  if (!Number.isFinite(n) || n < MIN_W || n > MAX_W) return DEFAULT_W
  return n
}
function saveWidth() {
  try { localStorage.setItem(WIDTH_KEY, String(previewWidth.value)) } catch (e) { /* ignore */ }
  // 宽度变了终端需要重新测量，否则右侧会被裁掉一截
  window.dispatchEvent(new Event('resize'))
}
let resizing = false
function startResize(e) {
  resizing = true
  const startX = e.clientX
  const startW = previewWidth.value
  const onMove = (ev) => {
    if (!resizing) return
    previewWidth.value = Math.max(MIN_W, Math.min(MAX_W, Math.round(startW + (startX - ev.clientX))))
  }
  const onUp = () => {
    resizing = false
    window.removeEventListener('mousemove', onMove)
    window.removeEventListener('mouseup', onUp)
    saveWidth()
  }
  window.addEventListener('mousemove', onMove)
  window.addEventListener('mouseup', onUp)
}
function toggleWide() {
  previewWidth.value = wide.value ? DEFAULT_W : WIDE_W
  saveWidth()
}
function resetWidth() {
  previewWidth.value = DEFAULT_W
  saveWidth()
}

// ---------- 字号（v4.1.4） ----------
// 与 fitWidth 的联动是本功能的关键：
//   fitWidth 开 → font-size 由「最长行 ÷ 可用宽度」算出（会自动变很小），
//   此时手动字号被完全覆盖。用户按 ＋/－ 若不同步关掉 fitWidth，
//   表现就是「点了没反应」——这是实现时真踩到的问题。
const FS_KEY = 'fusionagent.filepreview.fontSize'
const FS_MIN = 10
const FS_MAX = 24
const FS_DEFAULT = 12.5
const FS_STEP = 1

function readFontSize() {
  try {
    const n = Number(localStorage.getItem(FS_KEY))
    if (Number.isFinite(n) && n >= FS_MIN && n <= FS_MAX) return n
  } catch (e) { /* 隐私模式 */ }
  return FS_DEFAULT
}
const fontSize = ref(readFontSize())

function setFontSize(n) {
  // 0.5px 步进：12.5 是默认值，整数步进会让默认值无法表示回原样
  const v = Math.round(Math.min(FS_MAX, Math.max(FS_MIN, n)) * 2) / 2
  fontSize.value = v
  try { localStorage.setItem(FS_KEY, String(v)) } catch (e) { /* ignore */ }
  if (fitWidth.value) setFit(false)
}
function bumpFont(delta) { setFontSize(fontSize.value + delta) }
function resetFontSize() { setFontSize(FS_DEFAULT) }

// 哪些类型支持缩放：图片没有字号；二进制/未知类型走「说明型结果」，也没有字号。
const canZoom = computed(() => {
  const k = result.value?.kind
  return k === 'markdown' || k === 'text' || k === 'code' ||
    k === 'csv' || k === 'sheet' || k === 'doc' || k === 'legacy'
})

// bodyStyle 同时承载语义：--pv-fs 给 CSS 用，内联 font-size 给 fitStyle 覆盖用
const bodyStyle = computed(() => ({ '--pv-fs': fontSize.value + 'px' }))

// Ctrl+滚轮缩放：阅读文档时最自然的手势（浏览器、编辑器、PDF 阅读器都这样）。
// 为什么必须 preventDefault：不拦的话浏览器会整页缩放，用户看到的是
// 「界面全变大了」而不是「文档字号变大了」，完全不是他要的效果。
// 为什么绑定在 .pv-body 上而不是 window：只有鼠标在正文区时才该缩放，
// 在终端/目录树上按 Ctrl+滚轮不应该改走预览字号。
function onBodyWheel(e) {
  if (!e.ctrlKey || !canZoom.value) return
  e.preventDefault()
  bumpFont(e.deltaY < 0 ? FS_STEP : -FS_STEP)
}

// ---------- 目录树高度 ----------
//
// 为什么要可调：树默认只占 42%，一个真实项目的根目录动辄几十项，
// 结果「树里再套一层小滚动」，用户得在很窄的条里翻——这就是「滚动条要优化」的另一半。
// 拖一下就能把树拉高，比再给一个「全屏」按钮更直接。
const TREE_H_KEY = 'fusionagent.filepreview.treeh'
const TREE_H_DEFAULT = 42
const TREE_H_MIN = 18
const TREE_H_MAX = 80

const treeHeight = ref(readTreeHeight())
function readTreeHeight() {
  const n = Number(localStorage.getItem(TREE_H_KEY))
  if (!Number.isFinite(n) || n < TREE_H_MIN || n > TREE_H_MAX) return TREE_H_DEFAULT
  return n
}
function saveTreeHeight() {
  try { localStorage.setItem(TREE_H_KEY, String(treeHeight.value)) } catch (e) { /* ignore */ }
}
function resetTreeHeight() {
  treeHeight.value = TREE_H_DEFAULT
  saveTreeHeight()
}
function startTreeResize(e) {
  // 以「拖拽起点时树的高度」为基准做增量，而不是每帧按绝对值算：
  // 绝对值写法在快速拖动时会跳（实测）。
  const panel = e.currentTarget.closest('.preview')
  const panelH = panel ? panel.getBoundingClientRect().height : window.innerHeight
  const startY = e.clientY
  const startH = treeHeight.value
  const onMove = (ev) => {
    const deltaPct = ((startY - ev.clientY) / Math.max(1, panelH)) * 100
    treeHeight.value = Math.round(
      Math.max(TREE_H_MIN, Math.min(TREE_H_MAX, startH + deltaPct))
    )
  }
  const onUp = () => {
    window.removeEventListener('mousemove', onMove)
    window.removeEventListener('mouseup', onUp)
    saveTreeHeight()
  }
  window.addEventListener('mousemove', onMove)
  window.addEventListener('mouseup', onUp)
}

// ---------- 视图 ----------
function readView() {
  try {
    const v = localStorage.getItem(VIEW_KEY)
    return v === 'source' ? 'source' : 'render'
  } catch (e) { return 'render' }
}
function setView(v) {
  view.value = v
  try { localStorage.setItem(VIEW_KEY, v) } catch (e) { /* ignore */ }
}
function readFit() {
  try { return localStorage.getItem(FIT_KEY) !== '0' } catch (e) { return true }
}
// setFit：切换「适应宽度」。关闭时清掉内联 font-size，让 --pv-fs 生效。
function setFit(on) {
  fitWidth.value = !!on
  try { localStorage.setItem(FIT_KEY, on ? '1' : '0') } catch (e) { /* ignore */ }
}
function toggleFit() { setFit(!fitWidth.value) }

const canToggleSource = computed(() => result.value?.kind === 'markdown')
const hasTable = computed(() => result.value?.kind === 'csv' || result.value?.kind === 'sheet')
const hasBlocks = computed(() => (result.value?.blocks || []).length > 0)

// ---------- 适应宽度 ----------
const longestCols = computed(() => {
  const text = result.value?.content
  if (!text) return 0
  let max = 0
  for (const l of text.split('\n')) {
    let w = 0
    for (const ch of l) w += wideChar(ch) ? 2 : 1
    if (w > max) max = w
    if (max > 400) return 400
  }
  return max
})
const fitStyle = computed(() => {
  if (!fitWidth.value) return {}
  const cols = longestCols.value
  if (!cols) return {}
  const avail = Math.max(120, previewWidth.value - 34)
  // 「适应宽度」= 自动缩到一个不横向滚动的字号。
  // 它与手动字号的关系：fit 只管**上限**——算出比用户设定还大的字号时，
  // 仍用用户的设定值，避免「调大字号后 fit 把它按回 12px」。
  // 下限 7px 是历史行为（极长的单行日志不至于完全看不清）。
  const auto = Math.min(12, Math.max(7, avail / (cols * 0.6)))
  const size = Math.min(auto, fontSize.value)
  return { fontSize: size.toFixed(2) + 'px' }
})
function wideChar(ch) {
  const c = ch.codePointAt(0)
  return (c >= 0x1100 && c <= 0x115f) || (c >= 0x2e80 && c <= 0x303e) ||
    (c >= 0x3041 && c <= 0x33ff) || (c >= 0x3400 && c <= 0x4dbf) ||
    (c >= 0x4e00 && c <= 0x9fff) || (c >= 0xa000 && c <= 0xa4cf) ||
    (c >= 0xac00 && c <= 0xd7a3) || (c >= 0xf900 && c <= 0xfaff) ||
    (c >= 0xfe30 && c <= 0xfe6f) || (c >= 0xff00 && c <= 0xff60) ||
    (c >= 0xffe0 && c <= 0xffe6) || (c >= 0x1f300 && c <= 0x1f64f) ||
    (c >= 0x1f900 && c <= 0x1f9ff) || (c >= 0x20000 && c <= 0x3fffd)
}

// ---------- 元信息 ----------
const KIND_LABEL = {
  markdown: 'Markdown', text: '文本', code: '代码', csv: 'CSV', sheet: 'Excel',
  doc: 'Word', image: '图片', binary: '二进制', legacy: '旧格式'
}
const kindLabel = computed(() => {
  const k = result.value?.kind
  const label = KIND_LABEL[k] || k || '文件'
  const ext = (file.value?.ext || '').replace('.', '').toUpperCase()
  if (!ext || ext === label.toUpperCase()) return label
  return label + ' · ' + ext
})
const currentSheet = computed(() => result.value?.sheets?.[sheetIdx.value] || null)
const maxCols = computed(() => {
  const rows = result.value?.rows || []
  return Math.min(40, Math.max(1, ...rows.map(r => r.length)))
})
const maxSheetCols = computed(() => {
  const rows = currentSheet.value?.rows || []
  return Math.max(1, ...rows.map(r => r.length))
})
function padRow(row) {
  const n = maxCols.value
  const out = row.slice(0, n)
  while (out.length < n) out.push('')
  return out
}
function padSheetRow(row) {
  const n = maxSheetCols.value
  const out = row.slice(0, n)
  while (out.length < n) out.push('')
  return out
}
function colName(i) {
  let n = i + 1
  let s = ''
  while (n > 0) {
    const r = (n - 1) % 26
    s = String.fromCharCode(65 + r) + s
    n = Math.floor((n - 1) / 26)
  }
  return s
}
function fmtBytes(n) {
  n = Number(n || 0)
  if (n < 1024) return n + ' B'
  if (n < 1024 * 1024) return (n / 1024).toFixed(1) + ' KB'
  return (n / 1024 / 1024).toFixed(1) + ' MB'
}
function fmtTime(s) {
  if (!s) return ''
  const d = new Date(s)
  if (Number.isNaN(d.getTime())) return ''
  const p = (x) => String(x).padStart(2, '0')
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())} ${p(d.getHours())}:${p(d.getMinutes())}`
}

// ---------- 读取 ----------
async function reload() {
  const f = file.value
  if (!f) { result.value = null; err.value = ''; return }
  loading.value = true
  err.value = ''
  imgErr.value = false
  try {
    const r = await fileApi.preview(f.path)
    result.value = r.result
    sheetIdx.value = 0
  } catch (e) {
    err.value = e.message
    result.value = null
  } finally {
    loading.value = false
  }
}

// ---------- 打开方式（用户需求：下拉选择应用） ----------
const apps = ref([])
const appId = ref(DEFAULT_APP)
const appsFor = ref('')

const currentAppName = computed(() => {
  const a = apps.value.find(x => x.id === appId.value)
  return a ? a.name : '系统默认应用'
})
const currentAppTitle = computed(() => {
  const a = apps.value.find(x => x.id === appId.value)
  if (!a) return '选择用哪个程序打开这个文件'
  if (!a.available) return a.note || '该程序当前不可用'
  if (a.source === 'scan') return a.name
  return a.note || ('来源：' + (a.source === 'builtin' ? '系统默认' : a.source))
})

// 记住「按扩展名选过的程序」：同一类文件不必每次重选。
const APP_KEY = 'fusionagent.preview.app'
function readSavedApp(ext) {
  try { return localStorage.getItem(APP_KEY + (ext || '')) || '' } catch (e) { return '' }
}
watch(appId, (v) => {
  try { localStorage.setItem(APP_KEY + (file.value?.ext || ''), v) } catch (e) { /* ignore */ }
})

async function loadApps() {
  const f = file.value
  if (!f) { apps.value = []; return }
  if (appsFor.value === f.path) return
  appsFor.value = f.path
  try {
    const r = await fileApi.openWith(f.path)
    const list = (r.apps || []).filter(a => a.id === DEFAULT_APP || a.available)
    apps.value = list.length ? list : [{ id: DEFAULT_APP, name: '系统默认应用', available: true }]
    const saved = readSavedApp(f.ext)
    appId.value = apps.value.some(a => a.id === saved) ? saved : DEFAULT_APP
  } catch (e) {
    // 候选拉不到不影响「默认打开」：下拉只保留一项。
    apps.value = [{ id: DEFAULT_APP, name: '系统默认应用', available: true }]
    appId.value = DEFAULT_APP
  }
}

async function openExternal(forceId) {
  const f = file.value
  if (!f || opening.value) return
  const id = forceId || appId.value
  opening.value = true
  try {
    const r = await fileApi.open(f.path, id === DEFAULT_APP ? '' : id)
    toast('已用「' + (r.appName || currentAppName.value) + '」打开：' + f.name)
  } catch (e) {
    toast('打开失败：' + e.message, 'error', 5200)
  } finally {
    opening.value = false
  }
}

// ---------- 刷新（用户需求：再增加 1 个刷新按钮） ----------
async function refreshAll() {
  if (refreshing.value) return
  refreshing.value = true
  try {
    // 两件事都要做：文件内容可能被 Agent 重写，目录里可能多出新文件。
    await reload()
    appsFor.value = '' // 候选也重取：用户可能刚装了软件
    await loadApps()
    if (treeRoot.value) await reloadTree(treeRoot.value)
    await expandAncestors(file.value?.path)
    toast('已刷新：文件内容与目录树', 'info', 1600)
  } finally {
    refreshing.value = false
  }
}

// ---------- 所在目录文件树 ----------
const treeOpen = ref(readTreeOpen())
const treeRoot = ref('')
const treeMap = reactive({})      // dir -> nodes[]
const treeLoading = reactive({})   // dir -> true
const treeError = reactive({})     // dir -> message
const treeExpanded = reactive({})  // dir -> bool
const treeBusy = computed(() => Object.keys(treeLoading).length > 0)
const treeItems = computed(() => (treeRoot.value ? treeMap[treeRoot.value] || [] : []))

function readTreeOpen() {
  try { return localStorage.getItem(TREE_KEY) !== '0' } catch (e) { return true }
}
watch(treeOpen, (v) => {
  try { localStorage.setItem(TREE_KEY, v ? '1' : '0') } catch (e) { /* ignore */ }
})

function normPath(p) {
  return String(p || '').replace(/\\/g, '/').replace(/\/+$/, '').toLowerCase()
}
function dirOf(p) {
  const s = String(p || '')
  const i = Math.max(s.lastIndexOf('/'), s.lastIndexOf('\\'))
  return i > 0 ? s.slice(0, i) : s
}

async function loadTree(dir) {
  if (!dir || treeLoading[dir]) return
  treeLoading[dir] = true
  delete treeError[dir]
  try {
    const r = await fileApi.tree(dir)
    treeMap[dir] = r.items || []
  } catch (e) {
    treeMap[dir] = treeMap[dir] || []
    treeError[dir] = e.message
  } finally {
    delete treeLoading[dir]
  }
}

async function reloadTree(dir) {
  if (!dir) return
  delete treeMap[dir]
  await loadTree(dir)
}

// expandAncestors 让当前文件在树里可见（文件树的「自动定位」）。
//
// 只沿着「根 → 目标目录」的路径逐层展开，不做全量遍历：
// 展开 20 个兄弟目录既慢又会把用户的浏览位置冲掉。
async function expandAncestors(target) {
  const root = treeRoot.value
  if (!root || !target) return
  const nRoot = normPath(root)
  const nParent = normPath(dirOf(target))
  if (!(nParent === nRoot || nParent.startsWith(nRoot + '/'))) return
  let acc = root
  treeExpanded[acc] = true
  await loadTree(acc)
  const rel = nParent.slice(nRoot.length).replace(/^\/+/, '')
  for (const part of rel ? rel.split('/') : []) {
    const kids = treeMap[acc] || []
    const hit = kids.find(k => k.isDir && normPath(k.name) === part)
    if (!hit) return
    acc = hit.path
    treeExpanded[acc] = true
    await loadTree(acc)
  }
}

// 文件树的根 = **当前文件所在目录**（用户需求「显示当前文件所在文件目录」）。
//
// 例外只有一种：用户右键「设为文件树根目录」显式指定过根（manualRoot），
// 那时不跟着文件跳——否则用户刚把根设到大目录，点一个子目录里的文件就被拽走了。
// 一旦点开不在该根之下的文件，说明用户在换项目，自动解除手动根。
const manualRoot = ref(false)

watch(() => file.value?.path, async (p) => {
  if (!p) return
  const dir = dirOf(p)
  if (!dir) return
  const nDir = normPath(dir)
  const nRoot = normPath(treeRoot.value)
  const underManual = manualRoot.value && treeRoot.value && (nDir === nRoot || nDir.startsWith(nRoot + '/'))
  if (!manualRoot.value || !underManual) {
    if (manualRoot.value) manualRoot.value = false
    if (treeRoot.value !== dir) {
      treeRoot.value = dir
      for (const k of Object.keys(treeExpanded)) delete treeExpanded[k]
      delete treeMap[dir]
    }
  }
  treeExpanded[treeRoot.value] = true
  await loadTree(treeRoot.value)
  await expandAncestors(p)
}, { immediate: true })

// 没有任何选中文件时，树也要有根 —— 否则右侧永远是「还没有打开任何目录」。
//
// 用户反馈「右侧的目录树文件夹预览没有实现」，实测第一现场就是这个：
// 面板刚打开 / 用户还没点文件时 file=null，上面的 watch 直接 return，
// treeRoot 保持空串 → 树区只剩一句提示。而目录树本该是「随时可用」的导航。
//
// 兜底用 `state.currentDir`（store 里唯一跨组件共享的「我在哪」）。
// 不猜盘符根：把整块 D:\ 展开一次要几秒，且对用户没有意义。
watch(
  () => [file.value?.path, state.currentDir],
  async () => {
    if (file.value?.path) return                            // 有文件时由上面的 watch 负责
    if (treeRoot.value && treeMap[treeRoot.value]) return    // 已经有根且加载过
    const fallback = state.currentDir || ''
    if (!fallback) return
    if (treeRoot.value !== fallback) {
      treeRoot.value = fallback
      for (const k of Object.keys(treeExpanded)) delete treeExpanded[k]
    }
    treeExpanded[fallback] = true
    await loadTree(fallback)
  },
  { immediate: true }
)

// browsingDir：右侧正在「浏览」的文件夹。
//
// 用户原话是「右侧的增加目录树文件夹预览没有实现」——实测发现树本身是好的，
// 但**点文件夹只是展开、正文区完全没反应**，看起来就像没实现。
// 所以这里补上「点文件夹 = 在正文区列出它的内容」这一层，
// 并允许在**没有选中任何文件**时也先浏览目录（否则右侧永远只有一句空态提示）。
const browsingDir = ref('')
const dirEntries = computed(() => (browsingDir.value ? treeMap[browsingDir.value] || [] : []))

// ---------- 文件树 ctx（传给递归组件） ----------
const treeCtx = {
  loading: treeLoading,
  error: treeError,
  items: (dir) => treeMap[dir] || [],
  isOpen: (dir) => !!treeExpanded[dir],
  toggle: async (dir) => {
    treeExpanded[dir] = !treeExpanded[dir]
    if (treeExpanded[dir]) await loadTree(dir)
  },
  reload: reloadTree,
  pick: pickNode,
  open: openDir,
  menu: openMenu,
  selectedPath: computed(() => file.value?.path || ''),
  // isBrowsing 必须是**函数**而不是 computed 值。
  // 踩过的坑：模板里写 `dir === ctx.browsingPath` 比较的是一个 ref 对象，
  // 恒为 false（高亮永远不出现）；写 `.value` 能work但模板里访问 ref 内部结构很脏。
  // 与 ctx.isOpen 保持同一种形态：子组件一律通过函数问「现在是什么状态」。
  isBrowsing: (dir) => !!dir && dir === browsingDir.value
}


// openDir：点树里的目录 = 展开它 + 把正文区切到「浏览这个文件夹」。
// 与 pickNode(文件) 对称：一个看文件内容，一个看目录内容。
async function openDir(dir) {
  if (!dir) return
  if (!treeExpanded[dir]) {
    treeExpanded[dir] = true
    await loadTree(dir)
  }
  browsingDir.value = dir
}

function pickNode(n) {
  if (!n) return
  if (n.isDir) {
    // 点文件夹 = 浏览（不再只是展开）。展开由 openDir 负责，两者一起做：
    // 用户点一下目录，既想看它下面有什么，也想看这层里都有哪些文件。
    openDir(n.path)
    return
  }
  // 与左侧点文件同一条路径：只换选中文件，不动当前工作目录。
  browsingDir.value = ''
  selectFile({
    path: n.path, name: n.name, dir: dirOf(n.path),
    size: n.size, mtime: n.mtime, ext: n.ext, kind: n.kind, isDir: false
  })
}

// revealPath：正文区「浏览文件夹」时的「在文件夹显示」。
// 与右键菜单的 reveal 同一接口，但那边依赖 menu.node，这里直接吃路径。
async function revealPath(p) {
  if (!p) return
  try {
    const r = await fileApi.reveal(p)
    toast('已在文件夹中显示：' + (r.dir || p))
  } catch (e) {
    toast('打开文件夹失败：' + e.message, 'error', 4800)
  }
}

// shortDir：把绝对路径压成「…/末两级」。
//
// 这个函数原本只在模板里被引用、从未定义 —— 表现是整块预览面板渲染崩掉
// （`TypeError: shortDir is not a function`），而且因为它在模板表达式里，
// Vue 只往控制台打一行红字，页面上看不出哪里错。
// 用 page.on('pageerror') / console 才抓到。补上后同时给「命中列表」与「文件夹标题」用。
function shortDir(p) {
  const s = String(p || '').replace(/\\/g, '/')
  const parts = s.split('/').filter(Boolean)
  if (parts.length <= 2) return s || '（未知目录）'
  return '…/' + parts.slice(-2).join('/')
}

// iconOf：按文件类别给图标。
//
// 同一轮里第二个「模板引用了但组件没定义」的函数（`TypeError: iconOf is not a function`）。
// 这两个都是「浏览文件夹」新增正文列表时用到的：列表要显示图标，
// 而这段模板原来只存在于「搜索结果」分支里 —— 那条分支以前从没人走到过，
// 所以函数缺失一直没暴露。**新增一条渲染分支时，要把该分支用到的所有 helper 一起补齐。**
const FILE_ICON = {
  // 已迁移到 ui/fileIcon.js 的统一映射，这里保留空表仅为向后兼容（勿再填）
}
function iconOf(n) {
  return iconFor(n)
}

function collapseTree() {
  // 折叠到「当前文件所在目录」这一层：用户点折叠是想缩小范围，不是清空上下文。
  const keep = normPath(dirOf(file.value?.path || ''))
  for (const k of Object.keys(treeExpanded)) {
    treeExpanded[k] = normPath(k) === keep
  }
  if (treeRoot.value) treeExpanded[treeRoot.value] = true
}

// collapseAll 收起除根以外的所有层（DeepSeek Harness 的「全部折叠」语义）。
function collapseAll() {
  for (const k of Object.keys(treeExpanded)) {
    treeExpanded[k] = normPath(k) === normPath(treeRoot.value)
  }
}

// 搜索：过滤「已加载」的层级。
//
// 为什么不做全盘递归搜索：那会把整个磁盘读一遍（可能几十万文件），
// 与「快速在当前项目里找一个文件」的诉求不成比例。
// 与左侧目录树的行为保持一致：先展开过的才可搜。
const treeQuery = ref('')
const treeHits = computed(() => {
  const kw = treeQuery.value.trim().toLowerCase()
  if (!kw) return []
  const out = []
  const walk = (dir) => {
    for (const n of treeMap[dir] || []) {
      if ((n.name || '').toLowerCase().includes(kw)) {
        out.push({ ...n, dir })
      }
      if (n.isDir && treeMap[n.path]) walk(n.path)
    }
  }
  walk(treeRoot.value)
  return out.slice(0, 200)
})

async function jumpFirstHit() {
  const first = treeHits.value[0]
  if (!first) return
  if (first.isDir) {
    await treeCtx.toggle(first.path)
    treeExpanded[first.path] = true
    await loadTree(first.path)
    return
  }
  pickNode(first)
}

// ---------- 右键菜单 ----------
const menu = reactive({ show: false, x: 0, y: 0, node: null })
const moreOpen = ref(false)

function openMenu(e, node) {
  menu.show = true
  menu.node = node || null
  // 菜单可能比视口还靠下（节点在树底部时），先按可用空间收敛坐标，
  // 否则用户点不到最后几项（实测：E2E 报 element is outside of the viewport）。
  const MENU_W = 196
  const MENU_H = 216
  const vw = window.innerWidth || 1440
  const vh = window.innerHeight || 900
  menu.x = Math.max(4, Math.min(e.clientX, vw - MENU_W - 4))
  menu.y = Math.max(4, Math.min(e.clientY, vh - MENU_H - 4))
}
function closeMenu() { menu.show = false }

// act 是右键菜单与「⋯」菜单的公共动作入口。
//
// 「在侧边栏打开 / 在浮窗中打开」的语义差异只体现在容器上：
// 前者确保面板可见（可能之前被收起），后者把同一个文件放到可拖动的浮窗里。
async function act(kind) {
  const node = menu.node
  closeMenu()
  moreOpen.value = false
  // 右键的是别的文件时，先切过去——否则「另存为」会存成当前打开的那个，属于错认。
  if (node && !node.isDir && node.path && node.path !== file.value?.path) {
    pickNode(node)
    await nextTick()
    await reload()
  }
  switch (kind) {
    case 'dock':
      emit('dock-float')
      collapsed.value = false
      return
    case 'float':
      emit('float')
      return
    case 'setRoot': {
      if (!node || !node.isDir) return
      treeRoot.value = node.path
      manualRoot.value = true
      await loadTree(node.path)
      treeExpanded[node.path] = true
      toast('文件树根已设为：' + node.path, 'info', 2400)
      return
    }
    case 'reveal': {
      const p = (node && node.path) || file.value?.path
      if (!p) return
      try {
        const r = await fileApi.reveal(p)
        toast('已在文件夹中显示：' + (r.dir || p))
      } catch (e) {
        toast('打开文件夹失败：' + e.message, 'error', 4800)
      }
      return
    }
    case 'openDirExternal': {
      if (!node || !node.isDir) return
      try {
        await fileApi.reveal(node.path)
        toast('已打开目录：' + node.path)
      } catch (e) {
        toast('打开目录失败：' + e.message, 'error', 4800)
      }
      return
    }
    case 'openDefault':
      await openExternal(DEFAULT_APP)
      return
    case 'copyPath': {
      const p = (node && node.path) || file.value?.path
      if (!p) return
      navigator.clipboard.writeText(p)
        .then(() => toast('已复制路径'))
        .catch(() => toast('复制失败：浏览器拒绝剪贴板访问', 'error'))
      return
    }
    case 'download': {
      const p = (node && node.path) || file.value?.path
      if (!p) return
      // 用 <a download> 让浏览器走「另存为」：同源 cookie 会随请求带上，
      // 不经过 fetch 也就不会把大文件塞进内存。
      const a = document.createElement('a')
      a.href = fileApi.downloadUrl(p)
      a.download = (node && node.name) || file.value?.name || 'download'
      document.body.appendChild(a)
      a.click()
      a.remove()
      toast('已开始下载：' + a.download, 'info', 2400)
      return
    }
    default:
      return
  }
}

// ---------- 刷新触发 ----------
// 选中文件变化 → 重读内容 + 重取打开方式。immediate 让刷新页面后恢复上次文件。
watch(() => [file.value?.path, state.fileVersion], () => { reload(); loadApps() }, { immediate: true })

// 生成物变化（Agent 写了文件）→ 目录里可能多了东西，重读当前层。
function onArtifacts() {
  if (treeRoot.value) reloadTree(treeRoot.value)
}
// 窗口重新获得焦点：文件可能被外部程序改过（编辑器保存、外部 CLI 写入）。
// 只在窗口聚焦时做，不轮询——文件不是流。
function onFocus() {
  if (file.value) reload()
  if (treeRoot.value) reloadTree(treeRoot.value)
}
window.addEventListener('fusionagent:artifacts-changed', onArtifacts)
window.addEventListener('focus', onFocus)

// Ctrl+Shift+R：刷新预览（避免和浏览器刷新 Ctrl+R 冲突）
function onKey(e) {
  if (e.ctrlKey && e.shiftKey && (e.key === 'R' || e.key === 'r')) {
    e.preventDefault()
    refreshAll()
  }
}
window.addEventListener('keydown', onKey, true)

onBeforeUnmount(() => {
  window.removeEventListener('fusionagent:artifacts-changed', onArtifacts)
  window.removeEventListener('focus', onFocus)
  window.removeEventListener('keydown', onKey, true)
})

defineExpose({ reload, refreshAll })
</script>

<style scoped>
.preview {
  flex-shrink: 0; display: flex; flex-direction: column; position: relative;
  border-left: 1px solid var(--border); background: var(--bg-panel); min-height: 0;
}
/* 拖拽条：贴在左边缘，鼠标变成横向缩放 */
.pv-resizer {
  position: absolute; left: -2px; top: 0; bottom: 0; width: 5px;
  cursor: col-resize; z-index: 5;
}
.pv-resizer:hover { background: rgba(79,140,255,.35); }
.preview.collapsed { width: 34px; }
.pv-rail { display: flex; flex-direction: column; gap: 4px; padding: 6px 3px; }
.rail-btn {
  width: 26px; height: 26px; border: 1px solid var(--border); border-radius: 6px;
  background: transparent; color: var(--text-dim); cursor: pointer; font-size: 12px;
}
.rail-btn:hover { color: var(--accent); border-color: var(--accent); }

.pv-head { display: flex; align-items: center; gap: 6px; padding: 7px 8px; border-bottom: 1px solid var(--border); }
.pv-title { font-size: 11.5px; color: var(--text-dim); letter-spacing: .5px; flex-shrink: 0; }
.pv-sub { flex: 1; font-size: 11.5px; color: var(--text); overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.icon-btn {
  background: transparent; border: 1px solid var(--border); color: var(--text-dim);
  border-radius: 6px; width: 22px; height: 22px; line-height: 1; font-size: 12px; cursor: pointer;
  flex-shrink: 0;
}
.icon-btn:hover:not(:disabled) { border-color: var(--accent); color: var(--accent); }
.icon-btn:disabled { opacity: .45; }

.pv-meta { display: flex; align-items: center; gap: 6px; flex-wrap: wrap; padding: 6px 8px; border-bottom: 1px solid var(--border); }
.chip {
  font-size: 10px; border: 1px solid var(--border); border-radius: 10px;
  padding: 0 6px; color: var(--text-dim); white-space: nowrap;
}
.chip.kind { color: var(--accent); border-color: rgba(79,140,255,.45); }
.dim { font-size: 10.5px; color: var(--text-mute); }
.trunc { color: var(--amber); cursor: help; }

/* 操作条：打开方式下拉 + 打开 + 更多 */
.pv-ops { display: flex; align-items: center; gap: 6px; padding: 6px 8px; border-bottom: 1px solid var(--border); }
/* ---------- 字号控件（v4.1.4） ----------
   － 值 ＋ 合成一个整体（共用边框），视觉上是一件事，不是三个按钮。
   数值区固定宽度 + tabular-nums：调字号时数字不能左右跳，
   否则每按一次眼睛都要重新找位置。 */
.zoom {
  display: inline-flex; align-items: center; flex-shrink: 0;
  border: 1px solid var(--border); border-radius: 6px; overflow: hidden;
  background: #0e1116;
}
.zoom-btn {
  display: inline-flex; align-items: center; justify-content: center;
  width: 24px; height: 24px; padding: 0;
  background: none; border: 0; color: var(--text-dim); cursor: pointer;
}
.zoom-btn:hover:not(:disabled) { background: rgba(255,255,255,.07); color: var(--text); }
.zoom-btn:disabled { opacity: .35; cursor: default; }
.zoom-val {
  min-width: 30px; height: 24px; padding: 0 2px;
  background: none; border: 0; border-left: 1px solid var(--border); border-right: 1px solid var(--border);
  color: var(--text); font-size: 11px; cursor: pointer;
  font-variant-numeric: tabular-nums; text-align: center;
}
.zoom-val:hover { background: rgba(255,255,255,.07); }
.zoom-fit { width: 22px; border-left: 1px solid var(--border); }
.zoom-fit.on { color: var(--accent); background: rgba(79,140,255,.14); }

/* 窄容器防御：面板宽度上限受 MIN_W 保护（约 460px），
   但用户在浮窗里可以把它拉得更窄，或系统缩放 200% 时等效宽度减半。
   此时优先保住「字号控件」与「更多」——它们是当前操作；
   打开方式下拉可以收缩（它有 title，内容不全也能用）。 */
.ow-wrap { min-width: 0; flex: 0 1 auto; }
.ow-wrap .ow-sel { min-width: 0; max-width: 100%; }
.zoom { flex-shrink: 0; }
.more-wrap { flex-shrink: 0; }
@media (max-width: 480px) {
  /* 极窄时把「渲染/源码」分段按钮也压掉文字，只留可点区域 */
  .pv-ops .seg { flex-shrink: 0; }
  .zoom-val { min-width: 26px; }
}
.pv-ops .spacer { flex: 1; }
.ow-wrap { display: flex; align-items: center; gap: 5px; min-width: 0; margin-left: 4px; }
.seg { display: flex; border: 1px solid var(--border); border-radius: 6px; overflow: hidden; flex-shrink: 0; }
.seg-btn {
  background: transparent; border: none; color: var(--text-dim);
  font-size: 11px; padding: 3px 9px; cursor: pointer;
}
.seg-btn.on { background: rgba(79,140,255,.16); color: var(--accent); }
.ow-sel {
  max-width: 178px; background: #0b0f16; border: 1px solid var(--border); border-radius: 6px;
  color: var(--text); font-size: 11.5px; padding: 3px 6px;
}
.ow-sel:hover:not(:disabled) { border-color: var(--accent); }
.ow-sel:disabled { opacity: .55; }
.more-wrap { position: relative; }
.more-mask { position: fixed; inset: 0; z-index: 8000; }
.more-menu {
  position: absolute; right: 0; top: 26px; z-index: 8010; min-width: 172px;
  background: #1b2130; border: 1px solid var(--border); border-radius: 8px; padding: 5px;
  box-shadow: 0 12px 32px rgba(0,0,0,.55);
}

.pv-body { flex: 1; overflow: auto; padding: 8px 10px; min-height: 0; }
/* 字号基准：正文的字号都由 --pv-fs 派生（见下方 .pv-md / .pv-txt / .pv-doc）。
   为什么用 CSS 变量而不是给每个类算内联 style：
     · 标题有 4~5 个层级，逐个算 px 会在「调字号」时漏掉某一层（实测漏过 h4）；
     · 用 em 派生，改一个变量整块内容等比缩放，标题层级关系天然保持。
   变量挂在 .pv-body 上：工具条（.pv-ops）不该跟着变大，它属于控件层。 */
.pv-body { --pv-fs: 12.5px; }
.pv-empty { font-size: 12px; color: var(--text-mute); line-height: 1.9; padding: 10px 2px; }
.pv-empty.bad { color: var(--red); }
.pv-empty .big { font-size: 13px; color: var(--text); margin-bottom: 6px; }
.pv-tips { margin: 12px 0 0 18px; display: flex; flex-direction: column; gap: 5px; font-size: 11.5px; }
.pv-tips b { color: var(--text); }
.pv-note { font-size: 11px; color: var(--text-mute); line-height: 1.7; margin: 0 0 8px; }
.pv-note.warn { color: var(--amber); }

/* 终端/日志/代码：一行就是一屏宽，超出横向滚（与真实终端一致） */
.pv-txt {
  font-size: var(--pv-fs);
  margin: 0;
  /* 首选包含 CJK 等宽的字体（Sarasa = 中英文严格 2:1），
   * 否则中文宽度不是英文的整数倍，中文表格/边框会整体错位。 */
  font-family: "Sarasa Mono SC", "Sarasa Term SC", "Cascadia Mono", Consolas,
    "Microsoft YaHei Mono", "Noto Sans Mono CJK SC", monospace;
  font-size: 12px;
  line-height: 1.55;
  white-space: pre;
  word-break: normal;
  overflow-wrap: normal;
  tab-size: 4;
  color: var(--text);
  font-variant-ligatures: none;
  font-variant-east-asian: full-width;
  text-rendering: optimizeSpeed;
}
.pv-md { font-size: var(--pv-fs); line-height: 1.75; }
.pv-md :deep(h2) { font-size: 1.28em; margin: 12px 0 6px; }
.pv-md :deep(h3) { font-size: 1.12em; margin: 10px 0 5px; }
.pv-md :deep(h4) { font-size: 1.04em; margin: 9px 0 4px; }
.pv-md :deep(p) { margin: 6px 0; }
.pv-md :deep(ul), .pv-md :deep(ol) { margin: 6px 0 6px 20px; }
.pv-md :deep(li) { margin: 3px 0; }
.pv-md :deep(pre.md-code) {
  background: #0b0d11; border: 1px solid var(--border); border-radius: 6px;
  padding: 8px 10px; overflow-x: auto; margin: 8px 0;
}
.pv-md :deep(pre.md-code code) { background: none; border: none; padding: 0; font-size: 0.92em; }
.pv-md :deep(blockquote) {
  border-left: 3px solid var(--border-strong); padding: 2px 0 2px 10px;
  color: var(--text-dim); margin: 8px 0;
}
.pv-md :deep(table.md-table) { border-collapse: collapse; margin: 8px 0; font-size: 0.92em; }
.pv-md :deep(table.md-table th), .pv-md :deep(table.md-table td) {
  border: 1px solid var(--border); padding: 4px 8px;
}
.pv-md :deep(table.md-table th) { background: rgba(255,255,255,.04); }

.pv-img { display: flex; flex-direction: column; align-items: center; gap: 8px; padding: 6px 0; }
.pv-img img {
  max-width: 100%; max-height: 70vh; object-fit: contain;
  background: #0b0d11; border: 1px solid var(--border); border-radius: 6px;
}

/* 表格：首行冻结 + 单元格不换行（换行会让「一行数据」变成多行，难以对齐阅读） */
.tbl-wrap { overflow: auto; border: 1px solid var(--border); border-radius: 6px; max-height: 100%; }
.pv-table { border-collapse: separate; border-spacing: 0; font-size: 0.92em; width: max-content; min-width: 100%; }
.pv-table th {
  position: sticky; top: 0; z-index: 1;
  background: #1a1f28; color: var(--text-dim); font-weight: 500;
  border-right: 1px solid var(--border); border-bottom: 1px solid var(--border);
  padding: 3px 8px; font-size: 10px; text-align: left;
}
.pv-table td {
  border-right: 1px solid var(--border); border-bottom: 1px solid var(--border);
  padding: 3px 8px; white-space: pre; color: var(--text); max-width: 460px;
  overflow: hidden; text-overflow: ellipsis;
}
.pv-table tr:last-child td { border-bottom: none; }
.pv-table td.head { background: rgba(79,140,255,.10); font-weight: 600; }
.pv-table td:hover { background: rgba(79,140,255,.06); }

.tabs { display: flex; gap: 4px; flex-wrap: wrap; margin-bottom: 8px; }
.tab-btn {
  background: transparent; border: 1px solid var(--border); color: var(--text-dim);
  border-radius: 6px; padding: 3px 9px; font-size: 11px;
}
.tab-btn.on { color: var(--accent); border-color: rgba(79,140,255,.55); background: rgba(79,140,255,.12); }

/* docx */
.pv-doc { font-size: var(--pv-fs); line-height: 1.8; }
.pv-doc :deep(h2) { font-size: 1.28em; margin: 12px 0 6px; }
.pv-doc :deep(h3) { font-size: 1.12em; margin: 10px 0 5px; }
.pv-doc :deep(h4) { font-size: 1.04em; margin: 9px 0 4px; }
.pv-doc :deep(h5) { font-size: 1em; margin: 8px 0 4px; color: var(--text-dim); }
.pv-doc p { margin: 6px 0; white-space: pre-wrap; }
.pv-doc .tbl-wrap { margin: 8px 0; }

/* 所在目录文件树
 *
 * 高度：默认 42%，但用户抱怨「树太矮、里面还得再套一层滚动」，
 * 所以给一个可拖拽的分隔条（.pv-tree-grip），并把上限放到 75%。
 * 未选文件时树可以占更多（正文只有一句空态提示，没必要占着）。
 */
.pv-tree {
  flex-shrink: 0; border-top: 1px solid var(--border);
  display: flex; flex-direction: column;
  height: var(--tree-h, 42%); min-height: 96px;
  max-height: 80%;
}
.pv-tree.closed { height: auto; max-height: none; }
/* 拖拽条：上边缘那 5px，鼠标变成 ns-resize */
.pv-tree-grip {
  height: 5px; margin-top: -1px; cursor: ns-resize; flex-shrink: 0;
  background: transparent; position: relative;
}
.pv-tree-grip::after {
  content: ''; position: absolute; left: 50%; top: 2px;
  width: 34px; height: 2px; margin-left: -17px; border-radius: 1px;
  background: rgba(255,255,255,.12);
}
.pv-tree-grip:hover::after { background: var(--accent); }
.pv-tree-head {
  display: flex; align-items: center; gap: 5px; padding: 5px 8px;
  font-size: 11px; color: var(--text-dim); cursor: pointer; user-select: none;
}
.pv-tree-head:hover { color: var(--text); background: rgba(255,255,255,.03); }
.pv-tree-head .chev { width: 9px; display: inline-flex; align-items: center; justify-content: center; }
/* chevron 旋转：闭合指向右，展开转 90° 朝下（与目录树同一套语义） */
.pv-tree-head .chev .ico-svg { transition: transform .15s ease; }
.pv-tree-head .chev.open .ico-svg { transform: rotate(90deg); }
@media (prefers-reduced-motion: reduce) {
  .pv-tree-head .chev .ico-svg { transition: none; }
}
.pv-tree-head .spacer { flex: 1; }
.pv-tree-count { font-size: 9.5px; background: rgba(255,255,255,.06); border-radius: 8px; padding: 0 5px; }
.mini-act {
  background: none; border: 1px solid transparent; color: var(--text-mute);
  font-size: 10px; padding: 0 5px; border-radius: 4px; cursor: pointer;
}
.mini-act:hover:not(:disabled) { color: var(--accent); border-color: var(--border); }
.mini-act:disabled { opacity: .45; }
.pv-tree-body { flex: 1; overflow: auto; padding: 0 4px 6px; min-height: 0; }
.pv-tree-empty { padding: 8px; color: var(--text-mute); font-size: 11px; }

/* 文件树内的搜索（与左侧目录树同一套交互：输入即过滤已加载层级） */
.pv-tree-search {
  display: flex; align-items: center; gap: 4px; padding: 3px 6px 4px;
  position: sticky; top: 0; background: var(--bg-panel); z-index: 1;
}
.sch-ico { font-size: 10px; opacity: .7; }
.sch-inp {
  flex: 1; min-width: 0; background: #0b0f16; border: 1px solid var(--border);
  border-radius: 5px; color: var(--text); font-size: 11px; padding: 2px 6px;
}
.sch-inp:focus { outline: none; border-color: var(--accent); }
.sch-x { background: none; border: none; color: var(--text-mute); font-size: 12px; cursor: pointer; padding: 0 2px; }
.sch-x:hover { color: var(--red); }
.pv-tree-hit {
  display: flex; align-items: center; gap: 6px; font-size: 10.5px;
  color: var(--text-mute); padding: 0 8px 3px;
}
.pt-flat {
  display: flex; align-items: center; gap: 5px; padding: 3px 8px;
  border-radius: 4px; cursor: pointer; font-size: 11.5px; color: var(--text-dim);
}
.pt-flat:hover { background: rgba(255,255,255,.05); color: var(--text); }
.pt-flat.on { background: rgba(79,140,255,.15); color: var(--accent); }
.pt-flat-ico { font-size: 11px; }
.pt-flat-name { overflow: hidden; text-overflow: ellipsis; }
.pt-flat-dir { margin-left: auto; font-size: 9.5px; color: var(--text-mute); }

/* 菜单（右键 + ⋯ 共用样式） */
.ctx-mask { position: fixed; inset: 0; z-index: 8400; }
.ctx {
  position: absolute; background: #1b2130; border: 1px solid var(--border); border-radius: 8px;
  padding: 5px; min-width: 176px; box-shadow: 0 12px 32px rgba(0,0,0,.55);
}
.ctx-item { padding: 6px 9px; font-size: 12px; border-radius: 5px; cursor: pointer; color: var(--text); }
.ctx-item:hover { background: rgba(79,140,255,.16); color: var(--accent); }
.ctx-sep { height: 1px; background: var(--border); margin: 4px 2px; }
</style>