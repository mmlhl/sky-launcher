$ErrorActionPreference = "Stop"
$RepoRoot = (Resolve-Path (Join-Path $PSScriptRoot "..")).Path
Push-Location $RepoRoot

$prevCgo = $env:CGO_ENABLED
$env:CGO_ENABLED = "0"
try {
    go run ./scripts/docgen
    if ($LASTEXITCODE -ne 0) { throw "docgen 执行失败" }
} finally {
    $env:CGO_ENABLED = $prevCgo
    Pop-Location
}
