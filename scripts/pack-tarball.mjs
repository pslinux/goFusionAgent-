#!/usr/bin/env node
// 打包 tar.gz（可执行位可控，不依赖平台 tar 实现）
//
// 为什么需要它：Windows 自带 bsdtar（libarchive）不认 --mode，打出的 tar 里
// 所有文件都是 666 / 777 —— Linux 用户解压后 fusionagent / start.sh 没有执行位，
// 直接 `./fusionagent` 会 Permission denied；而 zip -r / Compress-Archive 在
// Windows 上也无法记录 Unix 权限位。
//
// 用法：node scripts/pack-tarball.mjs <stagingDir> <out.tar.gz>
//
// 规则：目录 0755；文件默认 0644；可执行（fusionagent、*.sh）0755。
// 归属固定 0:0，时间戳取源文件 mtime，同输入两次打包字节一致。

import { createGzip } from 'node:zlib'
import { createWriteStream, createReadStream, readdirSync, statSync } from 'node:fs'
import { join, basename, posix } from 'node:path'
import { once } from 'node:events'

const [, , srcDir, outFile] = process.argv
if (!srcDir || !outFile) {
  console.error('用法: node scripts/pack-tarball.mjs <stagingDir> <out.tar.gz>')
  process.exit(2)
}

const isExec = (rel, st) => st.isDirectory() || basename(rel) === 'fusionagent' || rel.endsWith('.sh')

function walk(dir, prefix = '') {
  const out = []
  for (const name of readdirSync(dir).sort()) {
    const abs = join(dir, name)
    const rel = prefix ? `${prefix}/${name}` : name
    const st = statSync(abs)
    out.push({ abs, rel, st })
    if (st.isDirectory()) out.push(...walk(abs, rel))
  }
  return out
}

const entries = walk(srcDir)

const octal = (n, len) => n.toString(8).padStart(len - 1, '0') + '\0'

function header(rel, st) {
  if (rel.length > 99) throw new Error(`路径过长（>99 字节），需 PAX 扩展头: ${rel}`)
  const buf = Buffer.alloc(512)
  const dir = st.isDirectory()
  const mode = dir ? 0o755 : isExec(rel, st) ? 0o755 : 0o644
  const size = dir ? 0 : st.size
  buf.write(rel, 0, 100, 'utf8')
  buf.write(octal(mode, 8), 100, 8, 'ascii')
  buf.write(octal(0, 8), 108, 8, 'ascii') // uid
  buf.write(octal(0, 8), 116, 8, 'ascii') // gid
  buf.write(octal(size, 12), 124, 12, 'ascii')
  buf.write(octal(Math.floor(st.mtimeMs / 1000), 12), 136, 12, 'ascii')
  buf.write('        ', 148, 8, 'ascii') // 校验和先填空格
  buf.write(dir ? '5' : '0', 156, 1, 'ascii')
  buf.write('ustar\0' + '00', 257, 8, 'ascii')
  buf.write('root', 265, 32, 'ascii')
  buf.write('root', 297, 32, 'ascii')
  let sum = 0
  for (const b of buf) sum += b
  buf.write(octal(sum, 7) + ' ', 148, 8, 'ascii')
  return { buf, dir, size }
}

const gz = createGzip({ level: 9 })
const out = createWriteStream(outFile)
gz.pipe(out)
const finished = once(out, 'finish')

const write = async (b) => { if (!gz.write(b)) await once(gz, 'drain') }

for (const { abs, rel, st } of entries) {
  const { buf, dir, size } = header(rel, st)
  await write(buf)
  if (!dir && size > 0) {
    const chunks = []
    for await (const c of createReadStream(abs)) chunks.push(c)
    await write(Buffer.concat(chunks))
    const pad = (512 - (size % 512)) % 512
    if (pad) await write(Buffer.alloc(pad))
  }
}

await write(Buffer.alloc(1024)) // 结束标记
gz.end()
await finished

const files = entries.filter((e) => !e.st.isDirectory()).length
console.log(`  tar.gz: ${outFile}  (${entries.length} 条目 / ${files} 文件)`)