# docfp.ps1 —— 计算/回填文档内容指纹（FP-xxxxxx）
# 规则：先把正文中的 FP-xxxxxx 归一化为 "FP-" 再算 SHA-256 取前 6 位，
#       因此指纹可重复校验（写入指纹不会改变指纹本身）。
# 用法：
#   powershell -File _META/tools/docfp.ps1 docs/需求.md docs/过程.md
#   powershell -File _META/tools/docfp.ps1 -Check docs/需求.md ...
param(
    [Parameter(ValueFromRemainingArguments = $true)]
    [string[]]$Files,
    [switch]$Check
)

$utf8 = New-Object System.Text.UTF8Encoding($false)

function Get-Fingerprint([string]$text) {
    $canon = [regex]::Replace($text, 'FP-[0-9a-fA-F]{6}', 'FP-')
    $sha = [System.Security.Cryptography.SHA256]::Create()
    try {
        $hash = $sha.ComputeHash([System.Text.Encoding]::UTF8.GetBytes($canon))
        $hex = -join ($hash[0..2] | ForEach-Object { $_.ToString('x2') })
        return "FP-$hex"
    } finally {
        $sha.Dispose()
    }
}

if (-not $Files -or $Files.Count -eq 0) {
    Write-Error '用法: docfp.ps1 [-Check] <file...>'
    exit 1
}

$failed = 0
# 展开通配符：调用方写 docs/*.md 时，powershell -File 不会替你 glob（原版直接把字面量
# 交给 Resolve-Path，报 "The given path's format is not supported"，还会把空文本的
# 指纹 FP-e3b0c4 当成结果报出来 —— 检查清单里的那条命令自己跑不通）。
$expanded = New-Object System.Collections.Generic.List[string]
foreach ($f in $Files) {
    if ($f -match '[\*\?]') {
        $hit = @(Get-ChildItem -Path $f -File -ErrorAction SilentlyContinue)
        if ($hit.Count -eq 0) {
            Write-Host ("X {0}  未匹配到文件" -f $f) -ForegroundColor Red
            $failed++
            continue
        }
        foreach ($h in $hit) { $expanded.Add($h.FullName) }
    } else {
        $expanded.Add($f)
    }
}

foreach ($f in $expanded) {
    $path = (Resolve-Path $f).Path
    $raw = [System.IO.File]::ReadAllText($path, [System.Text.Encoding]::UTF8)
    $fp = Get-Fingerprint $raw

    if ($Check) {
        $m = [regex]::Match($raw, 'FP-[0-9a-fA-F]{6}')
        $current = if ($m.Success) { $m.Value } else { '(none)' }
        if ($current -ne $fp) {
            Write-Host ("✗ {0}  记录={1}  实际={2}" -f $f, $current, $fp) -ForegroundColor Red
            $failed++
        } else {
            Write-Host ("✓ {0}  {1}" -f $f, $fp) -ForegroundColor Green
        }
        continue
    }

    $updated = [regex]::Replace($raw, 'FP-[0-9a-fA-F]{6}', $fp)
    if ($updated -ne $raw) {
        [System.IO.File]::WriteAllText($path, $updated, $utf8)
    }
    Write-Host ("✓ {0}  {1}" -f $f, $fp)
}

if ($failed -gt 0) { exit 1 }
