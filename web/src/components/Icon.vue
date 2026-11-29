<template>
  <!--
    统一线性图标（单色 / 24×24 网格 / stroke 1.5）。
    为什么不用 emoji：
      · emoji 是彩色位图，跟深色主题打架，且每个平台字形不同（Windows/macOS 看起来是两套 UI）；
      · 同一行里 📁📝📊🔍 五种颜色，视觉噪声比信息还多；
      · 无法跟随主题色（选中态要变蓝，emoji 变不了）。
    DeepSeek Harness 的做法就是「一套单色线性图标 + currentColor」，
    这里照做：所有图标继承字号与颜色，选中/悬停自动跟随。

    用法：<Icon name="folder" />  <Icon name="file" :size="14" />
  -->
  <svg class="ico-svg" :width="size" :height="size" viewBox="0 0 24 24"
       fill="none" stroke="currentColor" :stroke-width="stroke"
       stroke-linecap="round" stroke-linejoin="round" aria-hidden="true" focusable="false">
    <path v-for="(d, i) in paths" :key="i" :d="d" />
    <circle v-for="(c, i) in circles" :key="'c' + i" :cx="c[0]" :cy="c[1]" :r="c[2]" />
  </svg>
</template>

<script setup>
import { computed } from 'vue'

const props = defineProps({
  name: { type: String, required: true },
  size: { type: [Number, String], default: 15 },
  // 1.5 与主流线性图标集（lucide / feather）默认一致；
  // 小尺寸（12~13px）用 1.6 略粗一点才不会糊。
  stroke: { type: [Number, String], default: 1.5 }
})

// 每个图标只存 path 数据，不存 viewBox 之外的东西——这样尺寸/颜色统一由外层控制。
const PATHS = {
  // ---- 文件系统 ----
  folder: ['M3 7.5A2.5 2.5 0 0 1 5.5 5h3.2a2 2 0 0 1 1.5.7l.9 1.1a2 2 0 0 0 1.5.7h5.9A2.5 2.5 0 0 1 21 10v7.5A2.5 2.5 0 0 1 18.5 20h-13A2.5 2.5 0 0 1 3 17.5v-10Z'],
  'folder-open': [
    'M3 17.5V7.5A2.5 2.5 0 0 1 5.5 5h3.2a2 2 0 0 1 1.5.7l.9 1.1a2 2 0 0 0 1.5.7h5.9A2.5 2.5 0 0 1 21 10v1',
    'M3 17.5 5.4 11h15.1L18 17.9a2.5 2.5 0 0 1-2.3 1.6H5.5A2.5 2.5 0 0 1 3 17.5Z'
  ],
  file: ['M7 3h6.5L19 8.5V19a2 2 0 0 1-2 2H7a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2Z', 'M13.5 3v5.5H19'],
  'file-text': [
    'M7 3h6.5L19 8.5V19a2 2 0 0 1-2 2H7a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2Z',
    'M13.5 3v5.5H19',
    'M8.5 13h7',
    'M8.5 16.5h5'
  ],
  'file-code': [
    'M7 3h6.5L19 8.5V19a2 2 0 0 1-2 2H7a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2Z',
    'M13.5 3v5.5H19',
    'M10.5 12.5 8.5 15l2 2.5',
    'M14.5 12.5 16.5 15l-2 2.5'
  ],
  'file-table': [
    'M7 3h6.5L19 8.5V19a2 2 0 0 1-2 2H7a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2Z',
    'M13.5 3v5.5H19',
    'M8 12.5h8',
    'M8 16.5h8',
    'M12 12.5v7'
  ],
  'file-image': [
    'M7 3h6.5L19 8.5V19a2 2 0 0 1-2 2H7a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2Z',
    'M13.5 3v5.5H19',
    'M8 17l2.8-3.2a1.4 1.4 0 0 1 2.1 0L16 17'
  ],
  'file-archive': [
    'M7 3h6.5L19 8.5V19a2 2 0 0 1-2 2H7a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2Z',
    'M13.5 3v5.5H19',
    'M10 7.5h2',
    'M10 10.5h2'
  ],

  // ---- 操作 ----
  'chevron-right': ['M9.5 6.5 15 12l-5.5 5.5'],
  'chevron-down': ['M6.5 9.5 12 15l5.5-5.5'],
  'chevron-up': ['M6.5 14.5 12 9l5.5 5.5'],
  'chevron-left': ['M14.5 6.5 9 12l5.5 5.5'],
  // 实心三角形：用于「欢迎/说明」里的行内提示，不用 emoji
  triangle: ['M9 6.5v11l8-5.5-8-5.5Z'],
  'arrow-up': ['M12 19V5', 'M6 11l6-6 6 6'],
  'arrow-up-right': ['M7 17 17 7', 'M9 7h8v8'],
  'arrow-down': ['M12 5v14', 'M18 13l-6 6-6-6'],
  // 展开/收起面板（工作台右侧、「显示更多」统一用它，不用 ⇥⇤）
  'panel-expand': ['M4 5.5h16v13H4z', 'M13 5.5v13', 'M6.5 12h4', 'M8.5 10l2 2-2 2'],
  'panel-collapse': ['M4 5.5h16v13H4z', 'M13 5.5v13', 'M15.5 12h-4', 'M13.5 10l-2 2 2 2'],
  'folder-plus': ['M3 7.5A2.5 2.5 0 0 1 5.5 5h3.2a2 2 0 0 1 1.5.7l.9 1.1a2 2 0 0 0 1.5.7h5.9A2.5 2.5 0 0 1 21 10v7.5A2.5 2.5 0 0 1 18.5 20h-13A2.5 2.5 0 0 1 3 17.5v-10Z', 'M12 12v5', 'M9.5 14.5h5'],
  monitor: ['M4 5.5h16v10H4z', 'M9 19.5h6', 'M12 15.5v4'],
  cpu: ['M8 8h8v8H8z', 'M4 10h2', 'M4 14h2', 'M18 10h2', 'M18 14h2', 'M10 4v2', 'M14 4v2', 'M10 18v2', 'M14 18v2'],
  loader: ['M12 3v3', 'M12 18v3', 'M3 12h3', 'M18 12h3', 'M5.6 5.6l2.1 2.1', 'M16.3 16.3l2.1 2.1', 'M18.4 5.6l-2.1 2.1', 'M7.7 16.3l-2.1 2.1'],
  refresh: ['M20 12a8 8 0 1 1-2.4-5.7', 'M20 4v4.5h-4.5'],
  copy: ['M9 9h9a1.5 1.5 0 0 1 1.5 1.5v9A1.5 1.5 0 0 1 18 21H9a1.5 1.5 0 0 1-1.5-1.5v-9A1.5 1.5 0 0 1 9 9Z', 'M6 15H5a1.5 1.5 0 0 1-1.5-1.5v-9A1.5 1.5 0 0 1 5 3h9A1.5 1.5 0 0 1 15.5 4.5V5'],
  search: ['M11 4.5a6.5 6.5 0 1 0 0 13 6.5 6.5 0 0 0 0-13Z', 'M16 16l4 4'],
  more: ['M6 12h.01', 'M12 12h.01', 'M18 12h.01'],
  close: ['M6.5 6.5l11 11', 'M17.5 6.5l-11 11'],
  minus: ['M6 12h12'],
  plus: ['M12 6v12', 'M6 12h12'],
  check: ['M5 12.5l4.5 4.5L19 7.5'],
  'external-link': ['M14 4h6v6', 'M20 4l-8.5 8.5', 'M18 14v4.5A1.5 1.5 0 0 1 16.5 20h-11A1.5 1.5 0 0 1 4 18.5v-11A1.5 1.5 0 0 1 5.5 6H10'],
  download: ['M12 4v10', 'M8 10.5l4 4 4-4', 'M5 19.5h14'],
  eye: ['M2.5 12S6 6.5 12 6.5 21.5 12 21.5 12S18 17.5 12 17.5 2.5 12 2.5 12Z', 'M12 9.5a2.5 2.5 0 1 0 0 5 2.5 2.5 0 0 0 0-5Z'],
  'panel-right': ['M4 5.5h16v13H4z', 'M14.5 5.5v13'],
  columns: ['M4 5.5h16v13H4z', 'M10 5.5v13'],
  sort: ['M7 5v14', 'M4 8l3-3 3 3', 'M17 19V5', 'M14 16l3 3 3-3'],
  link: ['M10 13.5a3.5 3.5 0 0 0 5 0l2.5-2.5a3.54 3.54 0 0 0-5-5L11 7.5', 'M14 10.5a3.5 3.5 0 0 0-5 0L6.5 13a3.54 3.54 0 0 0 5 5L13 16.5'],
  terminal: ['M4 5.5h16v13H4z', 'M7.5 10l2.5 2-2.5 2', 'M12.5 14.5h4'],
  play: ['M8 5.5v13l10-6.5-10-6.5Z'],
  stop: ['M7 7h10v10H7z'],
  settings: ['M12 9a3 3 0 1 0 0 6 3 3 0 0 0 0-6Z', 'M19.4 14.5a1.6 1.6 0 0 0 .3 1.8l.1.1a2 2 0 1 1-2.8 2.8l-.1-.1a1.6 1.6 0 0 0-2.7 1.1v.3a2 2 0 1 1-4 0v-.2a1.6 1.6 0 0 0-2.8-1.1l-.1.1a2 2 0 1 1-2.8-2.8l.1-.1a1.6 1.6 0 0 0-1.1-2.7H3a2 2 0 1 1 0-4h.2a1.6 1.6 0 0 0 1.1-2.8l-.1-.1a2 2 0 1 1 2.8-2.8l.1.1a1.6 1.6 0 0 0 2.7-1.1V3a2 2 0 1 1 4 0v.2a1.6 1.6 0 0 0 2.8 1.1l.1-.1a2 2 0 1 1 2.8 2.8l-.1.1a1.6 1.6 0 0 0 1.1 2.7H21a2 2 0 1 1 0 4h-.2a1.6 1.6 0 0 0-1.4 1.7Z'],

  // ---- 状态 ----
  info: ['M12 4.5a7.5 7.5 0 1 0 0 15 7.5 7.5 0 0 0 0-15Z', 'M12 11v5', 'M12 8h.01'],
  warning: ['M12 4.5 21 19.5H3L12 4.5Z', 'M12 10v4', 'M12 17h.01'],
  error: ['M12 4.5a7.5 7.5 0 1 0 0 15 7.5 7.5 0 0 0 0-15Z', 'M9.5 9.5l5 5', 'M14.5 9.5l-5 5'],
  dot: ['M12 10.5a1.5 1.5 0 1 0 0 3 1.5 1.5 0 0 0 0-3Z']
}

const CIRCLES = {
  // 需要圆形的图标单独放，避免用 arc 近似（小尺寸下会看得出多边形）
}

const paths = computed(() => PATHS[props.name] || PATHS.file)
const circles = computed(() => CIRCLES[props.name] || [])
</script>

<style scoped>
.ico-svg {
  display: inline-block;
  vertical-align: -0.15em;
  flex-shrink: 0;
  /* 不设 transition：图标跟随父级 color，父级切换颜色即可 */
}
</style>