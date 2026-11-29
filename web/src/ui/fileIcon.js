// 文件类型 → 线性图标名（供 Icon.vue 使用）。
//
// 为什么要有这一层而不是在组件里 if/else：
//   目录树、预览面板、搜索结果、生成物抽屉四处都要同一套映射，
//   分散写必然出现「同一个 .md 在左边是文档图标、右边是代码图标」。
//
// 设计原则（对齐 DeepSeek Harness）：只用 6 个图标就够——
//   folder / file / file-text / file-code / file-table / file-image / file-archive
// 宁可少而准，也不要按扩展名堆几十个图标：图标多了用户反而要靠颜色区分，
// 而单色图标体系里颜色只用于表达状态。

const KIND_TO_ICON = {
  markdown: 'file-text',
  text: 'file-text',
  code: 'file-code',
  csv: 'file-table',
  sheet: 'file-table',
  doc: 'file-text',
  image: 'file-image',
  binary: 'file-archive',
  legacy: 'file'
}

// 扩展名兜底：后端 kind 偶尔为空（老接口/新后缀），按扩展名补。
const EXT_TO_KIND = {
  md: 'markdown', markdown: 'markdown', mdx: 'markdown',
  txt: 'text', log: 'text', ini: 'text', cfg: 'text', conf: 'text', env: 'text',
  json: 'code', jsonc: 'code', json5: 'code', yaml: 'code', yml: 'code', toml: 'code',
  go: 'code', js: 'code', mjs: 'code', cjs: 'code', ts: 'code', tsx: 'code', jsx: 'code',
  vue: 'code', svelte: 'code', py: 'code', rs: 'code', java: 'code', kt: 'code',
  c: 'code', h: 'code', cc: 'code', cpp: 'code', hpp: 'code', cs: 'code',
  sh: 'code', bash: 'code', zsh: 'code', ps1: 'code', bat: 'code', cmd: 'code',
  sql: 'code', html: 'code', htm: 'code', css: 'code', scss: 'code', less: 'code',
  csv: 'csv', tsv: 'csv',
  xls: 'sheet', xlsx: 'sheet', xlsm: 'sheet', ods: 'sheet',
  doc: 'doc', docx: 'doc', rtf: 'doc', odt: 'doc', pdf: 'doc',
  png: 'image', jpg: 'image', jpeg: 'image', gif: 'image', webp: 'image',
  svg: 'image', bmp: 'image', ico: 'image', avif: 'image',
  zip: 'binary', gz: 'binary', tar: 'binary', tgz: 'binary', rar: 'binary',
  '7z': 'binary', xz: 'binary', bz2: 'binary', exe: 'binary', dll: 'binary',
  db: 'binary', sqlite: 'binary', wasm: 'binary', bin: 'binary'
}

/**
 * 取某个节点的图标名。
 * @param {{isDir?:boolean, kind?:string, ext?:string, name?:string}} node
 * @returns {string} Icon.vue 认识的图标名
 */
export function iconFor(node) {
  if (!node) return 'file'
  if (node.isDir) return 'folder'

  const kind = String(node.kind || '').toLowerCase()
  if (kind && KIND_TO_ICON[kind]) return KIND_TO_ICON[kind]

  // kind 缺失或未知 → 按扩展名推
  let ext = String(node.ext || '').toLowerCase().replace(/^\./, '')
  if (!ext && node.name) {
    const i = String(node.name).lastIndexOf('.')
    if (i > 0 && i < node.name.length - 1) ext = node.name.slice(i + 1).toLowerCase()
  }
  const k = EXT_TO_KIND[ext]
  if (k && KIND_TO_ICON[k]) return KIND_TO_ICON[k]

  // 无扩展名的常见文本文件
  const base = String(node.name || '').toLowerCase()
  if (/^(readme|license|licence|notice|changelog|authors|contributing|makefile|dockerfile|procfile)$/.test(base)) {
    return 'file-text'
  }
  if (/^\.(gitignore|gitattributes|editorconfig|npmrc|nvmrc|prettierrc|eslintrc)$/.test(base)) {
    return 'file-text'
  }
  return 'file'
}

/** 类型 → 中文标签（用于 title 与「类型」列） */
export function kindLabel(node) {
  if (!node) return ''
  if (node.isDir) return '文件夹'
  const kind = String(node.kind || '').toLowerCase()
  const map = {
    markdown: 'Markdown', text: '文本', code: '代码', csv: 'CSV',
    sheet: '表格', doc: '文档', image: '图片', binary: '二进制', legacy: '旧格式'
  }
  if (map[kind]) return map[kind]
  const ext = String(node.ext || '').toLowerCase().replace(/^\./, '')
  return ext ? ext.toUpperCase() : '文件'
}

/** 排序用的「类型」值：同 kind 聚在一起，再按扩展名细分 */
export function typeSortKey(node) {
  if (!node) return ''
  if (node.isDir) return ''
  const kind = String(node.kind || '').toLowerCase()
  const ext = String(node.ext || '').toLowerCase().replace(/^\./, '')
  return (kind || 'zz') + '/' + (ext || 'zz')
}