param(
    [switch]$SkipWeb,
    [switch]$SkipTests,
    [string]$Version = "",
    [string]$Build = ""
)

$ErrorActionPreference = "Stop"
$RepoRoot = (Resolve-Path (Join-Path $PSScriptRoot "..")).Path
Push-Location $RepoRoot

try {
    $distDir = Join-Path $RepoRoot "internal\ui\dist"
    if (-not (Test-Path $distDir)) { New-Item -ItemType Directory -Path $distDir -Force | Out-Null }

    if (-not $SkipWeb) {
        Write-Host "== 1. 构建前端资源 ==" -ForegroundColor Cyan
        if (-not (Test-Path (Join-Path $RepoRoot "web\node_modules"))) {
            npm --prefix web ci
            if ($LASTEXITCODE -ne 0) { throw "npm ci 失败" }
        }
        npm --prefix web run build
        if ($LASTEXITCODE -ne 0) { throw "前端构建失败" }
    }

    $gitkeep = Join-Path $distDir ".gitkeep"
    if (-not (Test-Path $gitkeep)) { New-Item -ItemType File -Path $gitkeep -Force | Out-Null }

    if (-not $SkipTests) {
        Write-Host "== 2. 执行仓库门禁 ==" -ForegroundColor Cyan
        & (Join-Path $PSScriptRoot "check-repo.ps1") -Mode full
        if ($LASTEXITCODE -ne 0) { throw "仓库门禁未通过" }
    }

    Write-Host "== 3. 编译 Go GUI 可执行文件 ==" -ForegroundColor Cyan
    $buildDir = Join-Path $RepoRoot "build"
    if (-not (Test-Path $buildDir)) { New-Item -ItemType Directory -Path $buildDir -Force | Out-Null }

    $prevCgo = $env:CGO_ENABLED
    $env:CGO_ENABLED = "0"
    try {
        $outExe = Join-Path $buildDir "sky-launcher.exe"
        $bt = (Get-Date).ToUniversalTime().ToString("yyyy-MM-ddTHH:mmZ")
        $ld = "-s -w -H=windowsgui -X sky-launcher/internal/core.BuildTime=$bt"
        if (-not [string]::IsNullOrWhiteSpace($Version)) {
            $ld += " -X sky-launcher/internal/core.Version=$($Version.Trim().TrimStart('v'))"
        }
        if (-not [string]::IsNullOrWhiteSpace($Build)) {
            $ld += " -X sky-launcher/internal/core.Build=$($Build.Trim())"
        }
        go build -trimpath -ldflags $ld -o $outExe ./cmd/sky-launcher
        if ($LASTEXITCODE -ne 0) { throw "go build 失败" }
        Write-Host "构建完成: $outExe" -ForegroundColor Green
    } finally {
        $env:CGO_ENABLED = $prevCgo
    }
} finally {
    Pop-Location
}
