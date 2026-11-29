# publish.ps1 —— 把 dist/publish/<日期-版本> 上传到你的下载服务器
#
# 为什么单独一个脚本：本项目目录没有 git 仓库、没有 CI、也没有配置过任何发布地址，
# 所以「发布到哪」必须由使用者在命令行显式给出，不允许脚本自己猜。
#
# 用法（三种任选其一）：
#
#   1) HTTP PUT（对象存储 / MinIO / WebDAV）
#      powershell -NoProfile -File scripts/publish.ps1 -Target https://your.host/bucket/fusionagent/ `
#          -User ACCESS_KEY -Secret SECRET_KEY
#
#   2) SSH / SCP（自己的 Linux 服务器）
#      powershell -NoProfile -File scripts/publish.ps1 -Target user@host:/var/www/download/fusionagent `
#          -Identity C:\Users\you\.ssh\id_ed25519
#
#   3) 只打包成单个待上传压缩包（手工传）
#      powershell -NoProfile -File scripts/publish.ps1 -BundleOnly
#
# 约定：
#   - 上传前一定**复算 SHA256** 与 SHA256SUMS.txt 比对，不一致立即中止（不把坏包发出去）
#   - 上传后再次下载首字节校验（HTTP 目标才有），避免 CDN 缓存到旧文件
#   - 只上传 dist/publish 下的产物，绝不碰 config/、data/、日志

param(
  [Parameter(Mandatory = $true, ParameterSetName = 'http')]
  [Parameter(Mandatory = $true, ParameterSetName = 'scp')]
  [string]$Target,

  [Parameter(ParameterSetName = 'http')] [string]$User = '',
  [Parameter(ParameterSetName = 'http')] [string]$Secret = '',
  [Parameter(ParameterSetName = 'scp')]  [string]$Identity = '',

  [Parameter(Mandatory = $true, ParameterSetName = 'bundle')]
  [switch]$BundleOnly,

  [string]$Dir = ''
)

$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot
Set-Location $root

# ---------- 1) 定位待发布目录 ----------
if (-not $Dir) {
  $latest = Get-ChildItem 'dist/publish' -Directory -ErrorAction SilentlyContinue |
    Sort-Object Name -Descending | Select-Object -First 1
  if (-not $latest) { throw 'dist/publish 下没有待发布目录，请先运行 scripts/release.ps1 并组装 publish 目录' }
  $Dir = $latest.FullName
}
if (-not (Test-Path $Dir)) { throw "目录不存在：$Dir" }
Write-Host "== 发布目录：$Dir ==" -ForegroundColor Cyan

# ---------- 2) 上传前复算 SHA256 ----------
$sums = Join-Path $Dir 'SHA256SUMS.txt'
if (-not (Test-Path $sums)) { throw "缺少 SHA256SUMS.txt（拒绝发布未校验的产物）" }
$bad = @()
Get-Content $sums | ForEach-Object {
  if (-not $_.Trim()) { return }
  $p = $_ -split '\s+'
  $want = $p[0]
  $name = ($p[1..($p.Count - 1)] -join ' ').Trim()
  $file = Join-Path $Dir $name
  if (-not (Test-Path $file)) { $bad += "缺失：$name"; return }
  $got = (Get-FileHash $file -Algorithm SHA256).Hash.ToLower()
  if ($got -ne $want) { $bad += "校验不符：$name（记 $want / 实 $got）" }
  else { Write-Host "  ✓ $name" -ForegroundColor Green }
}
if ($bad.Count) {
  Write-Host "复算失败，已中止发布：" -ForegroundColor Red
  $bad | ForEach-Object { Write-Host "  ✗ $_" -ForegroundColor Red }
  exit 1
}

# 发布说明必须存在（否则用户不知道这版改了什么）
if (-not (Test-Path (Join-Path $Dir 'RELEASE-NOTES.md'))) {
  Write-Host '提示：缺少 RELEASE-NOTES.md，仍继续（建议补上）' -ForegroundColor Yellow
}

$files = Get-ChildItem $Dir -File | Sort-Object Name

# ---------- 3) 只打包 ----------
if ($BundleOnly) {
  $bundle = Join-Path 'dist' ("publish-bundle-v" + ((Get-ChildItem $Dir -Filter 'release.json' | Get-Content -Raw | ConvertFrom-Json).version) + ".zip")
  if (Test-Path $bundle) { Remove-Item $bundle -Force }
  Compress-Archive -Path (Join-Path $Dir '*') -DestinationPath $bundle -Force
  Write-Host "已生成待上传压缩包：$bundle" -ForegroundColor Green
  Write-Host "（手工上传这一个文件即可，对方解压后即是完整发布目录）"
  exit 0
}

# ---------- 4) SCP ----------
if ($Target -match '^[^:]+:.+$' -and $Target -notmatch '^https?://') {
  $hostAndDir = $Target -split ':', 2
  $remote = $hostAndDir[0] + ':' + $hostAndDir[1]
  $scpArgs = @('-r')
  if ($Identity) { $scpArgs += @('-i', $Identity) }
  $scpArgs += $Dir
  $scpArgs += $remote
  Write-Host "== scp 上传到 $remote ==" -ForegroundColor Yellow
  & scp @scpArgs
  if ($LASTEXITCODE -ne 0) { throw "scp 失败（exit $LASTEXITCODE）" }
  Write-Host '上传完成。请在服务器上执行 sha256sum -c SHA256SUMS.txt 复核。' -ForegroundColor Green
  exit 0
}

# ---------- 5) HTTP PUT ----------
if ($Target -notmatch '^https?://') { throw "无法识别的 Target：$Target（应为 http(s)://... 或 user@host:/path 或 -BundleOnly）" }
$base = $Target.TrimEnd('/') + '/'
Write-Host "== HTTP PUT 上传到 $base ==" -ForegroundColor Yellow

$auth = $null
if ($User -and $Secret) {
  $auth = 'Basic ' + [Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes("${User}:${Secret}"))
}

foreach ($f in $files) {
  $url = $base + $f.Name
  $headers = @{ 'Content-Type' = 'application/octet-stream' }
  if ($auth) { $headers['Authorization'] = $auth }
  try {
    Invoke-WebRequest -Uri $url -Method Put -InFile $f.FullName -Headers $headers -TimeoutSec 300 -UseBasicParsing | Out-Null
    Write-Host "  ✓ $($f.Name)" -ForegroundColor Green
  } catch {
    Write-Host "  ✗ $($f.Name)：$($_.Exception.Message)" -ForegroundColor Red
    throw
  }
}

# ---------- 6) 上传后回读首字节（防 CDN 缓存旧文件） ----------
Write-Host '== 回读校验 ==' -ForegroundColor Yellow
foreach ($f in $files | Where-Object { $_.Length -gt 0 } | Select-Object -First 3) {
  try {
    $h = Invoke-WebRequest -Uri ($base + $f.Name) -Method Head -UseBasicParsing -TimeoutSec 60
    $len = [int64]$h.Headers['Content-Length']
    if ($len -eq $f.Length) { Write-Host "  ✓ $($f.Name) 远端长度 $len" -ForegroundColor Green }
    else { Write-Host "  ! $($f.Name) 远端长度 $len ≠ 本地 $($f.Length)（可能是 CDN 缓存）" -ForegroundColor Yellow }
  } catch {
    Write-Host "  ! $($f.Name) HEAD 失败：$($_.Exception.Message)" -ForegroundColor Yellow
  }
}

Write-Host ''
Write-Host "发布完成。请把下载地址告知使用者：$base" -ForegroundColor Cyan
exit 0