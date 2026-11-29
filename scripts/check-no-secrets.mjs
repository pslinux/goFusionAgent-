// 入库前敏感内容门禁：扫**已 staged** 的文件，命中则退出码 1。
//
// 为什么不做成「扫描全仓库」：`.gitignore` 负责挡住不该进的文件，这道门禁负责挡住
// 「本该进的文件里带了不该带的值」——比如测试里贴了真实 Key、文档里写死了内网地址。
//
// 用法：
//   node scripts/check-no-secrets.mjs            # 扫 staged（pre-commit 用）
//   node scripts/check-no-secrets.mjs --all      # 扫全部已跟踪文件
//   node scripts/check-no-secrets.mjs --fix-hint # 只打印修法
import { execFileSync } from 'node:child_process'
import { readFileSync } from 'node:fs'

const ALL = process.argv.includes('--all')

// 只扫文本类文件；二进制（图片/压缩包/DB）跳过
const TEXT_EXT = /\.(go|mjs|cjs|js|ts|vue|json|jsonl|ya?ml|toml|md|txt|html|css|scss|sh|bash|ps1|bat|cmd|py|rs|java|kt|sql|env|example|cfg|ini|gitignore|gitattributes)$/i

// 规则分两档：
//   error —— 一定是事故（真实密钥、口令哈希、明文私钥）
//   warn  —— 可能是事故（内网地址、个人绝对路径），先提示，人工确认
const RULES = [
  { name: 'API Key (sk-)', re: /\bsk-[A-Za-z0-9_-]{20,}\b/, level: 'error' },
  { name: 'GitHub Token', re: /\b(ghp_[A-Za-z0-9]{30,}|github_pat_[A-Za-z0-9_]{30,})\b/, level: 'error' },
  { name: 'Slack Token', re: /\bxox[baprs]-[A-Za-z0-9-]{10,}\b/, level: 'error' },
  { name: 'AWS Access Key', re: /\bAKIA[0-9A-Z]{16}\b/, level: 'error' },
  { name: 'Google API Key', re: /\bAIza[0-9A-Za-z_-]{35}\b/, level: 'error' },
  { name: 'JWT', re: /\beyJ[A-Za-z0-9_-]{20,}\.[A-Za-z0-9_-]{20,}\.[A-Za-z0-9_-]{10,}\b/, level: 'error' },
  { name: 'bcrypt 哈希', re: /\$2[aby]\$\d{2}\$[./A-Za-z0-9]{53}/, level: 'error' },
  { name: '私钥块', re: /-----BEGIN (RSA |EC |OPENSSH |PGP )?PRIVATE KEY-----/, level: 'error' },
  { name: '明文口令赋值', re: /(password|passwd|pwd)\s*[:=]\s*["'][^"'\s]{6,}["']/i, level: 'warn' },
  { name: '明文密钥赋值', re: /(api[_-]?key|secret|access[_-]?token)\s*[:=]\s*["'][A-Za-z0-9_\-]{16,}["']/i, level: 'error' },
  { name: '内网地址', re: /\b(?:10\.\d{1,3}|192\.168|172\.(?:1[6-9]|2\d|3[01]))\.\d{1,3}\.\d{1,3}\b/, level: 'warn' },
  { name: '个人绝对路径', re: /[A-Za-z]:\\Users\\[A-Za-z0-9._-]+|\/home\/[A-Za-z0-9._-]+\//, level: 'warn' },
  { name: '本地模型权重引用', re: /\.(gguf|safetensors|ckpt|onnx)\b/i, level: 'warn' },
]

// 允许的例外：占位值、公开测试向量、文档声明的默认值、测试里故意输错的口令
const ALLOW = [
  /sk-<redacted>/i,
  // 测试里常用的假 Key：看名字就知道不是真的
  /sk-(xxx|test|fake|dummy|example|your|placeholder|upstream-secret|SECRET-MUST-NOT-LEAK|leak-test)/i,
  // RFC 6238 附录 B 的公开测试向量（Base32 of "12345678901234567890"），谁都可以用
  /GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ/,
  /RFC\s*6238/i,
  /12345678901234567890/,
  // README 声明的默认管理员密码，必须公开（首次登录强制改密）
  /(password|pwd)\s*[:=]\s*["'](Admin123|changeme|your-password|<[^>]+>)["']/i,
  /Admin123/,
  // E2E / 单元测试里故意输错的口令与临时口令（本地测试账号，非真实凭据）
  /definitely-wrong|wrong-password|__wrong__|TempPass!|E2eNewPass!|Forgot!Pass|NewPass123/,
  /password:\s*'12345678'/,
  /newPassword:\s*'12345678'/,
  // 测试夹具里的假路径：用户名是单字母占位
  /[A-Za-z]:\\Users\\u\\/,
  /[A-Za-z]:\\Users\\you\\/,
  /\/home\/u\//,
  /\/home\/user\//,
  /example\.(com|org|net|invalid)/i,
  /upstream\.example/i,
  /127\.0\.0\.1|0\.0\.0\.0|localhost/i,
  // 单元测试用的内网地址（不指向任何真实主机）
  /192\.168\.1\.5/i,
  /\$2[aby]\$10\$<redacted>/,
]

const files = ALL
  ? execFileSync('git', ['ls-files'], { encoding: 'utf8' }).split('\n').filter(Boolean)
  : execFileSync('git', ['diff', '--cached', '--name-only', '--diff-filter=ACM'], { encoding: 'utf8' })
      .split('\n').filter(Boolean)

const results = []
for (const f of files) {
  if (!TEXT_EXT.test(f)) continue
  let text
  try { text = readFileSync(f, 'utf8') } catch { continue }
  const lines = text.split(/\r?\n/)
  lines.forEach((line, i) => {
    // 注释行只保留「真实密钥形状」的判定：注释里写 secret="12345678901234567890"
    // 是在说明规则，不是在配置口令。用注释豁免泛化的赋值规则，避免噪声掩埋真问题。
    const isComment = /^\s*(\/\/|#|\*|<!--|--|\/\*)/.test(line)
    if (ALLOW.some(re => re.test(line))) return
    for (const r of RULES) {
      // 泛化的赋值规则（warn 档）不判注释；硬凭据（error 档）注释里也照抓
      if (isComment && r.level === 'warn') continue
      if (r.re.test(line)) results.push({ file: f, line: i + 1, rule: r.name, level: r.level })
    }
  })
}

const errors = results.filter(r => r.level === 'error')
const warns = results.filter(r => r.level === 'warn')

if (!results.length) {
  console.log(`✓ 未检出敏感内容（扫描 ${files.length} 个文件）`)
  process.exit(0)
}

const show = (list, label) => {
  if (!list.length) return
  console.log(`\n${label}：`)
  // 按文件聚合，避免同一文件刷屏
  const byFile = new Map()
  for (const r of list) {
    if (!byFile.has(r.file)) byFile.set(r.file, [])
    byFile.get(r.file).push(r)
  }
  for (const [file, items] of byFile) {
    console.log(`  ${file}`)
    for (const it of items.slice(0, 5)) console.log(`    第 ${it.line} 行  ${it.rule}`)
    if (items.length > 5) console.log(`    … 另 ${items.length - 5} 处`)
  }
}

show(errors, '✗ 必须处理（疑似真实凭据）')
show(warns, '⚠ 请人工确认（可能是占位值）')

console.log('\n修法：')
console.log('  · 真实密钥 → 换成占位符或从环境变量读取')
console.log('  · 内网地址 → 换成 https://api.example.com/v1')
console.log('  · 个人路径 → 换成相对路径或环境变量')
console.log('  · 如果确认是误报，把该行加入脚本顶部的 ALLOW 列表')

process.exit(errors.length ? 1 : 0)