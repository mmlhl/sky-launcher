$ErrorActionPreference = "Stop"
$RepoRoot = (Resolve-Path (Join-Path $PSScriptRoot "..")).Path
Push-Location $RepoRoot

try {
    git config core.hooksPath scripts/hooks
    if ($LASTEXITCODE -ne 0) { throw "设置 core.hooksPath 失败" }

    $excludePath = Join-Path $RepoRoot ".git\info\exclude"
    $markerStart = "# >>> sky-launcher local-only AI & sandbox (DO NOT REMOVE) >>>"
    $markerEnd = "# <<< sky-launcher local-only AI & sandbox <<<"
    $block = @"
$markerStart
/AGENTS.md
/CLAUDE.md
/.ai/
/.local/
/build/
*.exe
*.dll
*.log
.env
.env.*
*.jsonl
$markerEnd
"@

    $existing = ""
    if (Test-Path $excludePath) {
        $existing = Get-Content -Path $excludePath -Raw
    }
    if ($existing -notlike "*$markerStart*") {
        $sep = if ($existing -and -not $existing.EndsWith("`n")) { "`n" } else { "" }
        Add-Content -Path $excludePath -Value ($sep + $block) -Encoding UTF8
        Write-Host "已写入 .git/info/exclude 本地二级屏蔽规则。" -ForegroundColor Green
    } else {
        Write-Host ".git/info/exclude 已包含本地屏蔽规则。" -ForegroundColor Gray
    }
    Write-Host "Git 钩子安装完成 (core.hooksPath = scripts/hooks)。" -ForegroundColor Green
} finally {
    Pop-Location
}
