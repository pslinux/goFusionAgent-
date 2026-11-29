# 融合Agent 跨平台发布脚本（Windows PowerShell）
#
# 用法：
#   powershell -NoProfile -File scripts/release.ps1                 # 默认取源码 Version（当前 4.1.1）
#   powershell -NoProfile -File scripts/release.ps1 -Version 2.0.1
#   powershell -NoProfile -File scripts/release.ps1 -SkipWeb        # 跳过前端构建
#
# 产物：
#   dist/release/fusionagent-<ver>-windows-amd64.zip
#   dist/release/fusionagent-<ver>-linux-amd64.tar.gz
#   dist/release/fusionagent-<ver>-linux-arm64.tar.gz
#   dist/release/SHA256SUMS.txt
#
# 说明：SQLite 使用纯 Go 驱动 modernc.org/sqlite，因此 CGO_ENABLED=0 即可交叉编译，
#       不需要在 Windows 上安装 C 工具链或 Linux 交叉编译器。

param(
  [string]$Version = "",
  [switch]$SkipWeb,
  [switch]$SkipTests
)

$ErrorActionPreference = "Stop"
$root = Split-Path -Parent $PSScriptRoot
Set-Location $root

# 版本号默认取源码里的 internal/api.Version，避免脚本默认值与实际产品版本漂移
if (-not $Version) {
  $src = Get-Content "internal/api/server.go" -Raw
  if ($src -match 'Version\s*=\s*"([0-9][^"]*)"') { $Version = $Matches[1] }
  else { throw "无法从 internal/api/server.go 读取 Version，请用 -Version 指定" }
}

Write-Host "== 融合Agent 发布 v$Version ==" -ForegroundColor Cyan

# 1) 前端构建
if (-not $SkipWeb) {
  Write-Host "[1/5] 构建前端…" -ForegroundColor Yellow
  Push-Location web
  if (-not (Test-Path node_modules)) { npm install }
  npm run build
  Pop-Location
} else {
  Write-Host "[1/5] 跳过前端构建" -ForegroundColor DarkGray
}

# 2) 测试（默认执行，可用 -SkipTests 跳过）
if (-not $SkipTests) {
  Write-Host "[2/5] 运行单元测试…" -ForegroundColor Yellow
  go test ./... -count=1
} else {
  Write-Host "[2/5] 跳过测试" -ForegroundColor DarkGray
}

# 3) 产物目录
$outDir = Join-Path $root "dist/release"
if (Test-Path $outDir) { Remove-Item $outDir -Recurse -Force }
New-Item -ItemType Directory -Force -Path $outDir | Out-Null

$commit = "unknown"
try { $commit = (git rev-parse --short HEAD 2>$null) } catch { }
if (-not $commit) { $commit = "nogit" }
$date = (Get-Date).ToUniversalTime().ToString("yyyy-MM-ddTHH:mm:ssZ")

$ldflags = "-s -w -X fusionagent/internal/api.Version=$Version -X fusionagent/internal/api.Commit=$commit"

$targets = @(
  @{ os = "windows"; arch = "amd64"; ext = ".exe"; kind = "zip" },
  @{ os = "linux"; arch = "amd64"; ext = ""; kind = "tar" },
  @{ os = "linux"; arch = "arm64"; ext = ""; kind = "tar" }
)

Write-Host "[3/5] 交叉编译…" -ForegroundColor Yellow
foreach ($t in $targets) {
  $binName = "fusionagent$($t.ext)"
  $stage = Join-Path $outDir "stage-$($t.os)-$($t.arch)"
  New-Item -ItemType Directory -Force -Path $stage | Out-Null

  $env:CGO_ENABLED = "0"
  $env:GOOS = $t.os
  $env:GOARCH = $t.arch
  go build -trimpath -ldflags $ldflags -o (Join-Path $stage $binName) ./cmd/server
  if ($LASTEXITCODE -ne 0) { throw "编译 $($t.os)/$($t.arch) 失败" }

  # 随包附带：**脱敏**配置样例、前端产物、文档
  # 注意：绝不能打包用户真实的 config/config.json —— 里面含 API Key。
  # 这里生成一份干净模板：清空所有 apiKey、只留一个占位提供方。
  $sample = [ordered]@{
    gateway = [ordered]@{
      mode      = "unified"
      default   = "my-provider"
      localUrl  = "http://127.0.0.1:8890"
      token     = "fusion-local"
      injectEnv = $true
      providers = @(
        [ordered]@{
          id        = "my-provider"
          name      = "我的上游（请填写）"
          baseUrl   = "https://api.example.com/v1"
          apiKey    = ""
          models    = @("your-model-name")
          enabled   = $true
          priority  = 0
          custom    = $true
          protocol  = "both"
          authStyle = "auto"
          headers   = @{}
        }
      )
    }
    agents         = @()
    tree           = @()
    shell          = ""
    listen         = "127.0.0.1:8890"
    webDist        = "web-dist"
    exportsDir     = "exports"
    dataDir        = "data"
    defaultAgentId = "fusion"
    auth           = [ordered]@{
      # 打开页面首先需要登录（默认），初始管理员 admin / Admin123，首次登录强制改密。
      enabled             = $true
      localBypass         = $false
      sessionHours        = 72
      totpRequired        = $false
      issuer              = "融合Agent"
      loginPromptMigrated = $true
    }
    # 配置结构版本必须等于 internal/config.CurrentVersion（当前 9）。
    # 写小了会怎样：程序仍能启动（Normalize 会把 version 抬到 9），
    # 但**每次启动都会重跑 v8/v9 迁移**（keepAlive 被强制打开、inspector 被强制打开），
    # 用户关掉的功能下次又被打开 —— 这正是「我设置了却总是变回去」的成因。
    # 所以这里不能凭记忆写，必须和常量对齐（doc-numbers 已把两边列入核对）。
    version        = 9
  }
  # 用 UTF-8 无 BOM 写出：Windows PowerShell 的 -Encoding UTF8 会加 BOM，
  # 而 Go 的 JSON 解析会因 BOM 报 "invalid character '\ufeff'"。
  $utf8NoBom = New-Object System.Text.UTF8Encoding($false)
  [System.IO.File]::WriteAllText((Join-Path $stage "config.json"),
    ($sample | ConvertTo-Json -Depth 8), $utf8NoBom)

  if (Test-Path "web/dist") {
    Copy-Item "web/dist" (Join-Path $stage "web-dist") -Recurse -Force
  }
  Copy-Item "docs/部署.md" (Join-Path $stage "DEPLOY.md") -ErrorAction SilentlyContinue
  Copy-Item "README.md" (Join-Path $stage "README.md") -ErrorAction SilentlyContinue

  # 启动脚本：让用户解压即可运行（路径全部相对当前目录）
  if ($t.os -eq "windows") {
    # 用英文注释：cmd 按系统代码页解析批处理，中文注释在非 936 环境会变乱码
    $bat = @"
@echo off
REM FusionAgent v$Version ($($t.arch))
REM On first run it creates data\fusionagent.db and prints the initial admin password.
chcp 65001 >nul
"%~dp0fusionagent.exe" -config config.json -web web-dist
pause
"@
    $bat | Set-Content (Join-Path $stage "start.bat") -Encoding ASCII
  } else {
    $sh = @"
#!/bin/sh
# 融合Agent v$Version ($($t.arch))
cd "`$(dirname "`$0")"
exec ./fusionagent -config config.json -web web-dist "`$@"
"@
    $sh | Set-Content (Join-Path $stage "start.sh") -Encoding UTF8 -NoNewline
  }

  $name = "fusionagent-$Version-$($t.os)-$($t.arch)"
  if ($t.kind -eq "zip") {
    $zip = Join-Path $outDir "$name.zip"
    # 刚编译出的 exe 可能被杀毒软件短暂占用，重试几次
    $tries = 0
    while ($true) {
      try {
        Compress-Archive -Path (Join-Path $stage "*") -DestinationPath $zip -Force -ErrorAction Stop
        break
      } catch {
        $tries++
        if ($tries -ge 5) { throw }
        Write-Host "  … 打包被占用，1 秒后重试 ($tries/5)" -ForegroundColor DarkYellow
        Start-Sleep -Seconds 1
      }
    }
    Write-Host "  ✓ $name.zip" -ForegroundColor Green
  } else {
    # 用 node 打 tar.gz：Windows 自带 bsdtar 不认 --mode，会产出 666/777，
    # Linux 解压后可执行位丢失（./fusionagent Permission denied）。见 pack-tarball.mjs
    $tgz = Join-Path $outDir "$name.tar.gz"
    if (Test-Path $tgz) { Remove-Item $tgz -Force }
    node scripts/pack-tarball.mjs $stage $tgz
    if ($LASTEXITCODE -ne 0 -or -not (Test-Path $tgz)) { throw "tar.gz 打包失败：$name" }
    Write-Host "  ✓ $name.tar.gz" -ForegroundColor Green
  }
  Remove-Item $stage -Recurse -Force
}

# 4) 校验和
Write-Host "[4/5] 生成 SHA256 校验和…" -ForegroundColor Yellow
$sums = @()
Get-ChildItem $outDir -File | Where-Object { $_.Name -ne "SHA256SUMS.txt" } | ForEach-Object {
  $h = (Get-FileHash $_.FullName -Algorithm SHA256).Hash.ToLower()
  $sums += "$h  $($_.Name)"
}
# 同样必须无 BOM 且用 LF：`sha256sum -c` 遇到 BOM 会把文件名读成 "﻿xxx"（报 FAILED），
# 遇到 CRLF 在某些 busybox 版本上也会把 \r 当成文件名的一部分。
$utf8NoBomSums = New-Object System.Text.UTF8Encoding($false)
$sumText = (($sums -join "`n") + "`n") -replace "`r`n", "`n"
[System.IO.File]::WriteAllText((Join-Path $outDir "SHA256SUMS.txt"), $sumText, $utf8NoBomSums)

# 5) 版本清单
$manifest = @{
  product   = "fusionagent"
  version   = $Version
  commit    = $commit
  builtAt   = $date
  goVersion = (go version)
  artifacts = (Get-ChildItem $outDir -File | Select-Object -ExpandProperty Name)
} | ConvertTo-Json -Depth 4
# 必须无 BOM：PowerShell 5.1 的 `-Encoding UTF8` 会写 BOM，
# 而任何用 JSON.parse / Go json.Unmarshal 读它的工具都会因 BOM 报
# `Unexpected token ''` / `invalid character '\ufeff'`。
# 实测：生成的 RELEASE-NOTES 生成器就被这个 BOM 卡住过一次。
$utf8NoBomManifest = New-Object System.Text.UTF8Encoding($false)
[System.IO.File]::WriteAllText((Join-Path $outDir "release.json"), $manifest, $utf8NoBomManifest)

Write-Host "[5/5] 完成！产物目录：$outDir" -ForegroundColor Cyan
Get-ChildItem $outDir -File | Format-Table Name, @{n = "Size"; e = { "{0:N1} MB" -f ($_.Length / 1MB) } }

# 退出码必须显式给 0：npm/go 会往 stderr 写警告（chunk 体积提示等），
# PowerShell 把原生命令的 stderr 记成 ErrorRecord，$? 变 false → 脚本以 1 退出，
# 自动化流水线会把「打包成功」判成失败。
exit 0