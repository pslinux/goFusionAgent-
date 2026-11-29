// 极简 Markdown 渲染（不引第三方依赖，保持打包体积与 CSP 简单）。
//
// 支持：围栏代码块、行内代码、标题、粗斜体、链接、无序/有序列表、引用、分隔线。
// 所有输入先做 HTML 转义，避免模型输出里的 <script> 被执行。

function esc(s) {
  return String(s)
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;')
}

function inline(s) {
  let out = esc(s)
  // 行内代码优先（防止内部内容再被替换）
  const codes = []
  out = out.replace(/`([^`]+)`/g, (m, code) => {
    codes.push(code)
    return `\u0000${codes.length - 1}\u0000`
  })
  out = out
    .replace(/\*\*([^*]+)\*\*/g, '<strong>$1</strong>')
    .replace(/(^|[^*])\*([^*\n]+)\*/g, '$1<em>$2</em>')
    .replace(/~~([^~]+)~~/g, '<del>$1</del>')
  // 链接：只允许 http(s)，其它一律当纯文本
  out = out.replace(/\[([^\]]+)\]\((https?:\/\/[^\s)]+)\)/g,
    '<a href="$2" target="_blank" rel="noreferrer noopener">$1</a>')
  out = out.replace(/\u0000(\d+)\u0000/g, (m, i) => `<code>${esc(codes[Number(i)])}</code>`)
  return out
}

// renderMarkdown 返回可直接 v-html 的字符串（已转义）。
export function renderMarkdown(src) {
  const text = String(src || '').replace(/\r\n/g, '\n')
  const lines = text.split('\n')
  const out = []
  let i = 0
  let listType = ''
  const closeList = () => {
    if (listType) {
      out.push(`</${listType}>`)
      listType = ''
    }
  }

  while (i < lines.length) {
    const line = lines[i]

    // 围栏代码块
    const fence = line.match(/^\s*```([\w.+-]*)\s*$/)
    if (fence) {
      closeList()
      const lang = fence[1] || ''
      const buf = []
      i++
      while (i < lines.length && !/^\s*```\s*$/.test(lines[i])) {
        buf.push(lines[i])
        i++
      }
      i++ // 跳过结束围栏
      out.push(
        `<pre class="md-code"${lang ? ` data-lang="${esc(lang)}"` : ''}><code>${esc(buf.join('\n'))}</code></pre>`
      )
      continue
    }

    // 表格（简单两行式）
    if (/^\s*\|.*\|\s*$/.test(line) && i + 1 < lines.length && /^\s*\|[\s:|-]+\|\s*$/.test(lines[i + 1])) {
      closeList()
      const header = line.split('|').slice(1, -1).map((c) => c.trim())
      i += 2
      const rows = []
      while (i < lines.length && /^\s*\|.*\|\s*$/.test(lines[i])) {
        rows.push(lines[i].split('|').slice(1, -1).map((c) => c.trim()))
        i++
      }
      out.push('<table class="md-table"><thead><tr>' +
        header.map((h) => `<th>${inline(h)}</th>`).join('') + '</tr></thead><tbody>' +
        rows.map((r) => '<tr>' + r.map((c) => `<td>${inline(c)}</td>`).join('') + '</tr>').join('') +
        '</tbody></table>')
      continue
    }

    // 标题
    const h = line.match(/^(#{1,4})\s+(.*)$/)
    if (h) {
      closeList()
      const lvl = h[1].length + 1 // 聊天里 # 从 h2 起更合适
      out.push(`<h${lvl}>${inline(h[2])}</h${lvl}>`)
      i++
      continue
    }

    // 分隔线
    if (/^\s*([-*_])\1{2,}\s*$/.test(line)) {
      closeList()
      out.push('<hr>')
      i++
      continue
    }

    // 引用
    if (/^\s*>\s?/.test(line)) {
      closeList()
      const buf = []
      while (i < lines.length && /^\s*>\s?/.test(lines[i])) {
        buf.push(lines[i].replace(/^\s*>\s?/, ''))
        i++
      }
      out.push(`<blockquote>${inline(buf.join('\n')).replace(/\n/g, '<br>')}</blockquote>`)
      continue
    }

    // 列表
    const ul = line.match(/^\s*[-*+]\s+(.*)$/)
    const ol = line.match(/^\s*\d+[.)]\s+(.*)$/)
    if (ul || ol) {
      const want = ul ? 'ul' : 'ol'
      if (listType !== want) {
        closeList()
        out.push(`<${want}>`)
        listType = want
      }
      out.push(`<li>${inline((ul || ol)[1])}</li>`)
      i++
      continue
    }

    if (line.trim() === '') {
      closeList()
      i++
      continue
    }

    // 段落
    closeList()
    out.push(`<p>${inline(line)}</p>`)
    i++
  }
  closeList()
  return out.join('\n')
}

// plain 把 Markdown 粗略压成一行纯文本（用于表格/标题摘要）。
export function plain(src) {
  return String(src || '')
    .replace(/```[\s\S]*?```/g, '（代码）')
    .replace(/[#>*`_~]/g, '')
    .replace(/\[([^\]]+)\]\([^)]*\)/g, '$1')
    .replace(/\s+/g, ' ')
    .trim()
}

export default renderMarkdown