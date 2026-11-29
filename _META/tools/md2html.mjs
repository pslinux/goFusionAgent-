// md2html.mjs —— 把项目内的轻量 Markdown 文档渲染为 md / txt / html 三份
// 用法：node _META/tools/md2html.mjs docs/需求.md docs/过程.md ...
// 支持：H1-H3、段落、无序/有序列表、表格、围栏代码块、引用、分隔线、行内 code/bold/link
import { readFileSync, writeFileSync } from 'node:fs'
import { basename, dirname, join } from 'node:path'

const CSS = `
  :root { --bg:#0f1115; --panel:#171a21; --border:#262b36; --text:#e6e8ee; --dim:#8b93a7; --accent:#4f8cff; }
  * { box-sizing:border-box; }
  body { margin:0; background:var(--bg); color:var(--text); font-family:-apple-system,"Segoe UI","Microsoft YaHei",sans-serif; line-height:1.7; }
  .wrap { max-width:900px; margin:0 auto; padding:40px 28px 80px; }
  h1 { color:var(--accent); border-bottom:2px solid var(--border); padding-bottom:10px; }
  h2 { color:#7fb0ff; border-left:4px solid var(--accent); padding-left:10px; margin-top:36px; }
  h3 { color:#a9c8ff; }
  code { background:#0b0d11; border:1px solid var(--border); border-radius:4px; padding:1px 6px; font-size:.9em; color:#9ece6a; }
  pre { background:#0b0d11; border:1px solid var(--border); border-radius:8px; padding:16px; overflow-x:auto; color:#9ece6a; }
  table { border-collapse:collapse; width:100%; margin:16px 0; font-size:14px; }
  th, td { border:1px solid var(--border); padding:8px 12px; text-align:left; }
  th { background:var(--panel); color:#a9c8ff; }
  ul, ol { padding-left:22px; }
  blockquote { border-left:3px solid var(--accent); margin:16px 0; padding:6px 16px; background:#12151c; color:var(--dim); }
`

function escapeHtml(s) {
  return s.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;')
}

function inline(text) {
  let out = escapeHtml(text)
  out = out.replace(/`([^`]+)`/g, '<code>$1</code>')
  out = out.replace(/\*\*([^*]+)\*\*/g, '<strong>$1</strong>')
  out = out.replace(/\[([^\]]+)\]\(([^)]+)\)/g, '<a href="$2">$1</a>')
  return out
}

function isTableSep(line) {
  return /^\s*\|?[\s:|-]+\|[\s:|-]*$/.test(line) && line.includes('-')
}

function splitRow(line) {
  return line.trim().replace(/^\|/, '').replace(/\|$/, '').split('|').map(c => c.trim())
}

function convert(md) {
  const lines = md.replace(/\r\n/g, '\n').split('\n')
  const html = []
  let i = 0
  while (i < lines.length) {
    const line = lines[i]

    if (/^```/.test(line)) {
      const lang = line.slice(3).trim()
      const buf = []
      i++
      while (i < lines.length && !/^```/.test(lines[i])) buf.push(lines[i++])
      i++
      html.push(`<pre${lang ? ` data-lang="${escapeHtml(lang)}"` : ''}>${escapeHtml(buf.join('\n'))}</pre>`)
      continue
    }

    if (/^#\s+/.test(line)) { html.push(`<h1>${inline(line.replace(/^#\s+/, ''))}</h1>`); i++; continue }
    if (/^##\s+/.test(line)) { html.push(`<h2>${inline(line.replace(/^##\s+/, ''))}</h2>`); i++; continue }
    if (/^###\s+/.test(line)) { html.push(`<h3>${inline(line.replace(/^###\s+/, ''))}</h3>`); i++; continue }

    if (/^---+\s*$/.test(line)) { html.push('<hr />'); i++; continue }

    if (/^>\s?/.test(line)) {
      const buf = []
      while (i < lines.length && /^>\s?/.test(lines[i])) buf.push(lines[i++].replace(/^>\s?/, ''))
      html.push(`<blockquote>${buf.map(l => inline(l)).join('<br />')}</blockquote>`)
      continue
    }

    if (/^\|/.test(line) && i + 1 < lines.length && isTableSep(lines[i + 1])) {
      const head = splitRow(line)
      i += 2
      const rows = []
      while (i < lines.length && /^\|/.test(lines[i])) rows.push(splitRow(lines[i++]))
      html.push('<table>')
      html.push('<thead><tr>' + head.map(h => `<th>${inline(h)}</th>`).join('') + '</tr></thead>')
      html.push('<tbody>' + rows.map(r => '<tr>' + r.map(c => `<td>${inline(c)}</td>`).join('') + '</tr>').join('') + '</tbody>')
      html.push('</table>')
      continue
    }

    if (/^\s*-\s+/.test(line)) {
      const buf = []
      while (i < lines.length && /^\s*-\s+/.test(lines[i])) buf.push(lines[i++].replace(/^\s*-\s+/, ''))
      html.push('<ul>' + buf.map(l => `<li>${inline(l)}</li>`).join('') + '</ul>')
      continue
    }

    if (/^\s*\d+\.\s+/.test(line)) {
      const buf = []
      while (i < lines.length && /^\s*\d+\.\s+/.test(lines[i])) buf.push(lines[i++].replace(/^\s*\d+\.\s+/, ''))
      html.push('<ol>' + buf.map(l => `<li>${inline(l)}</li>`).join('') + '</ol>')
      continue
    }

    if (line.trim() === '') { i++; continue }

    const buf = []
    while (i < lines.length && lines[i].trim() !== '' && !/^(#{1,3}\s|```|>\s?|\||\s*[-\d])/.test(lines[i])) {
      buf.push(lines[i++])
    }
    if (buf.length) html.push(`<p>${inline(buf.join(' '))}</p>`)
    else { i++ }
  }
  return html.join('\n')
}

const files = process.argv.slice(2)
if (files.length === 0) {
  console.error('用法: node md2html.mjs <a.md> [b.md ...]')
  process.exit(1)
}

for (const file of files) {
  const md = readFileSync(file, 'utf8')
  const titleMatch = md.match(/^#\s+(.+)$/m)
  const title = titleMatch ? titleMatch[1].trim() : basename(file, '.md')
  const metaMatch = md.match(/^>\s*\*\*TASK-ID\*\*：([^｜\n]+)｜\s*\*\*DOC-ID\*\*：([^｜\n]+)｜\s*\*\*版本\*\*：([^｜\n]+)/m)
  const meta = metaMatch
    ? `${metaMatch[1].trim()} ｜ ${metaMatch[2].trim()} ｜ ${metaMatch[3].trim()} ｜ 2026-11-14`
    : ''

  const body = convert(md)
  const html = `<!DOCTYPE html>
<html lang="zh-CN">
<head>
<meta charset="UTF-8" />
<meta name="viewport" content="width=device-width, initial-scale=1.0" />
<title>${escapeHtml(title)}</title>
<style>${CSS}</style>
</head>
<body>
<div class="wrap">
${meta ? `<div class="meta" style="color:var(--dim);font-size:14px;margin-bottom:24px">${escapeHtml(meta)}</div>\n` : ''}${body}
</div>
</body>
</html>
`
  const dir = dirname(file)
  const base = basename(file, '.md')
  writeFileSync(join(dir, base + '.txt'), md, 'utf8')
  writeFileSync(join(dir, base + '.html'), html, 'utf8')
  console.log(`✓ ${base}: md → txt/html`)
}
