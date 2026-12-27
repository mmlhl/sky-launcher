param(
    [ValidateSet("pre-commit", "pre-push", "full")]
    [string]$Mode = "full"
)

$ErrorActionPreference = "Stop"
$RepoRoot = (Resolve-Path (Join-Path $PSScriptRoot "..")).Path
Push-Location $RepoRoot

$failures = New-Object System.Collections.Generic.List[string]
$warnings = New-Object System.Collections.Generic.List[string]

function Add-Failure([string]$msg) { $failures.Add($msg) }
function Add-Warning([string]$msg) { $warnings.Add($msg) }

try {
    Write-Host "== Sky Launcher 仓库治理门禁 ($Mode) ==" -ForegroundColor Cyan

    # 1. AI 文档与敏感文件防入库门禁
    $forbiddenPathPatterns = @(
        '^AGENTS\.md$',
        '^CLAUDE\.md$',
        '^\.ai/',
        '^\.local/',
        '^build/',
        '^internal/ui/dist/(?!\.gitkeep$)',
        '\.(exe|dll|log|jsonl|har|pcap|pcapng|key|pem|p12|pfx)$',
        '(^|/)\.env(\.|$)'
    )

    $tracked = @(git ls-files 2>$null)
    $staged = @(git diff --cached --name-only 2>$null)
    $candidates = @($tracked + $staged | Where-Object { $_ } | Sort-Object -Unique)

    foreach ($p in $candidates) {
        $norm = $p -replace '\\', '/'
        foreach ($pat in $forbiddenPathPatterns) {
            if ($norm -match $pat) {
                Add-Failure "[防泄露] 禁止纳入 Git 追踪或暂存: $norm (命中规则: $pat)"
            }
        }
    }

    # 内容敏感词扫描（覆盖已追踪/已暂存文本文件；若尚未首次提交则额外扫描公开工作区源码）
    $scanList = New-Object System.Collections.Generic.List[string]
    foreach ($p in $candidates) { $scanList.Add(($p -replace '\\', '/')) }
    if ($candidates.Count -eq 0) {
        Get-ChildItem -Recurse -File | ForEach-Object {
            $rel = $_.FullName.Substring($RepoRoot.Length + 1) -replace '\\', '/'
            if ($rel -notmatch '^(\.git|\.ai|\.local|build|web/node_modules)/' -and $rel -notmatch '^(AGENTS|CLAUDE)\.md$') {
                $scanList.Add($rel)
            }
        }
    }

    $secretRules = @(
        @{ Name = "JWT 明文"; Regex = 'eyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\.' },
        @{ Name = "个人用户目录路径"; Regex = 'C:\\Users\\[^\\\s]+' },
        @{ Name = "本机实验/游戏绝对路径"; Regex = '(D:\\SteamLibrary|E:\\skytest)' }
    )
    foreach ($rel in ($scanList | Sort-Object -Unique)) {
        if ($rel -eq 'scripts/check-repo.ps1' -or $rel -eq 'internal/ui/dist/.gitkeep') { continue }
        $full = Join-Path $RepoRoot $rel
        if (-not (Test-Path $full -PathType Leaf)) { continue }
        if ($rel -match '\.(png|jpg|jpeg|ico|woff2?|ttf|exe|dll)$') { continue }
        $raw = Get-Content -Path $full -Raw -ErrorAction SilentlyContinue
        if ([string]::IsNullOrEmpty($raw)) { continue }
        foreach ($rule in $secretRules) {
            if ($raw -match $rule.Regex) {
                Add-Failure "[防泄露] $rel 疑似包含 $($rule.Name)"
            }
        }
    }

    # 2. 根目录与 cmd/ 卫生门禁
    Get-ChildItem -Path $RepoRoot -File | Where-Object { $_.Extension -in '.exe', '.dll' } | ForEach-Object {
        Add-Failure "[仓库卫生] 仓库根目录禁止放置二进制文件: $($_.Name)（请放入 build/ 或 .local/sandbox/）"
    }
    $cmdDir = Join-Path $RepoRoot "cmd"
    if (Test-Path $cmdDir) {
        Get-ChildItem -Path $cmdDir -Directory | Where-Object { $_.Name -ne "sky-launcher" } | ForEach-Object {
            Add-Failure "[仓库卫生] cmd/ 下禁止新增非正式入口目录: cmd/$($_.Name)（实验探针请放入 .local/sandbox/）"
        }
    }

    # 3. 架构单向依赖（DAG）门禁
    $prevCgo = $env:CGO_ENABLED
    $env:CGO_ENABLED = "0"
    try {
        $goJson = go list -json ./internal/...
        if ($LASTEXITCODE -ne 0) {
            Add-Failure "[架构检查] go list 执行失败 (exit code: $LASTEXITCODE)"
        } else {
            $rawText = ($goJson -join "`n").Trim()
            $firstBrace = $rawText.IndexOf('{')
            if ($firstBrace -gt 0) { $rawText = $rawText.Substring($firstBrace) }
            $pkgBlocks = $rawText -split '(?m)^\}\s*\{'
            $pkgs = @()
            for ($i = 0; $i -lt $pkgBlocks.Count; $i++) {
                $blk = $pkgBlocks[$i].Trim()
                if (-not $blk.StartsWith('{')) { $blk = '{' + $blk }
                if (-not $blk.EndsWith('}')) { $blk = $blk + '}' }
                $pkgs += ($blk | ConvertFrom-Json)
            }

            foreach ($pkg in $pkgs) {
                $ip = [string]$pkg.ImportPath
                $imps = @($pkg.Imports | Where-Object { $_ -like 'sky-launcher/internal/*' })
                foreach ($imp in $imps) {
                    if ($ip -eq 'sky-launcher/internal/platform/win' -or $ip -eq 'sky-launcher/internal/i18n') {
                        Add-Failure "[架构红线] $ip 禁止反向依赖任何内部包: $imp"
                    }
                    elseif ($ip -eq 'sky-launcher/internal/tunnel' -and $imp -match '^sky-launcher/internal/(core|auth|runtime|ui|feature)(/|$)') {
                        Add-Failure "[架构红线] $ip 禁止依赖上层或同级域包: $imp"
                    }
                    elseif ($ip -eq 'sky-launcher/internal/auth' -and $imp -match '^sky-launcher/internal/(core|runtime|ui|feature)(/|$)') {
                        Add-Failure "[架构红线] $ip 禁止依赖 $imp"
                    }
                    elseif ($ip -eq 'sky-launcher/internal/runtime' -and $imp -match '^sky-launcher/internal/(core|auth|ui|feature)(/|$)') {
                        Add-Failure "[架构红线] $ip 禁止依赖 $imp"
                    }
                    elseif ($ip -eq 'sky-launcher/internal/ui' -and $imp -match '^sky-launcher/internal/(core|feature)(/|$)') {
                        Add-Failure "[架构红线] $ip 禁止依赖 $imp"
                    }
                    elseif ($ip -like 'sky-launcher/internal/feature/*') {
                        $selfFeat = $ip
                        if ($imp -match '^sky-launcher/internal/(core|ui)(/|$)' -or ($imp -like 'sky-launcher/internal/feature/*' -and $imp -ne $selfFeat)) {
                            Add-Failure "[架构红线] 可选特性 $ip 禁止耦合 $imp"
                        }
                    }
                }
            }
        }
    } finally {
        $env:CGO_ENABLED = $prevCgo
    }

    # 4. 单文件可读性提醒（仅作温和提示，不阻断构建与提交）
    Get-ChildItem -Path (Join-Path $RepoRoot "cmd"), (Join-Path $RepoRoot "internal") -Recurse -Filter *.go -ErrorAction SilentlyContinue | ForEach-Object {
        $lines = (Get-Content $_.FullName).Count
        $rel = $_.FullName.Substring($RepoRoot.Length + 1) -replace '\\', '/'
        if ($lines -gt 800) {
            Add-Warning "[可读性提醒] $rel 共 $lines 行，建议检查是否按职责分段或拆出独立子模块（不阻断提交）"
        }
    }
    $webSrc = Join-Path $RepoRoot "web\src"
    if (Test-Path $webSrc) {
        Get-ChildItem -Path $webSrc -Recurse -Include *.vue,*.ts -ErrorAction SilentlyContinue | ForEach-Object {
            $lines = (Get-Content $_.FullName).Count
            $rel = $_.FullName.Substring($RepoRoot.Length + 1) -replace '\\', '/'
            if ($lines -gt 1000) {
                Add-Warning "[可读性提醒] $rel 共 $lines 行，建议检查是否具备清晰的区块注释或可自然拆分（不阻断提交）"
            }
        }
    }

    # 5. 多语言（i18n）键集一致性门禁
    function Get-FlatJsonKeys([object]$Obj, [string]$Prefix = "") {
        $keys = New-Object System.Collections.Generic.List[string]
        if ($null -eq $Obj) { return $keys }
        foreach ($prop in $Obj.PSObject.Properties) {
            $k = if ($Prefix) { "$Prefix.$($prop.Name)" } else { $prop.Name }
            if ($prop.Value -is [System.Management.Automation.PSCustomObject]) {
                foreach ($sub in (Get-FlatJsonKeys $prop.Value $k)) { $keys.Add($sub) }
            } else {
                $keys.Add($k)
            }
        }
        return $keys
    }

    foreach ($localeDir in @(
        (Join-Path $RepoRoot "internal\i18n\locales"),
        (Join-Path $RepoRoot "web\src\i18n\locales")
    )) {
        if (-not (Test-Path $localeDir)) { continue }
        $baseFile = Join-Path $localeDir "zh-CN.json"
        if (-not (Test-Path $baseFile)) {
            Add-Failure "[多语言红线] 缺少基准语言文件: $baseFile"
            continue
        }
        $baseKeys = @(Get-FlatJsonKeys (Get-Content $baseFile -Raw | ConvertFrom-Json))
        Get-ChildItem -Path $localeDir -Filter *.json | Where-Object { $_.Name -ne "zh-CN.json" } | ForEach-Object {
            $curKeys = @(Get-FlatJsonKeys (Get-Content $_.FullName -Raw | ConvertFrom-Json))
            $missing = @($baseKeys | Where-Object { $_ -notin $curKeys })
            $extra = @($curKeys | Where-Object { $_ -notin $baseKeys })
            if ($missing.Count -gt 0) {
                Add-Failure "[多语言红线] $($_.Name) 缺少键: $($missing -join ', ')"
            }
            if ($extra.Count -gt 0) {
                Add-Failure "[多语言红线] $($_.Name) 存在多余键: $($extra -join ', ')"
            }
        }
    }

    # 6. 构建、单测与索引新鲜度门禁（pre-push 与 full 模式执行）
    if ($Mode -in 'pre-push', 'full') {
        $mapPath = Join-Path $RepoRoot ".ai\index\00-repo-map.md"
        if (-not (Test-Path $mapPath)) {
            Add-Warning "[索引提醒] 未找到 .ai/index/00-repo-map.md，请运行 scripts/gen-docs.ps1 生成分块索引"
        } else {
            $mapTime = (Get-Item $mapPath).LastWriteTimeUtc
            $newer = Get-ChildItem -Path (Join-Path $RepoRoot "cmd"), (Join-Path $RepoRoot "internal"), (Join-Path $RepoRoot "web\src") -Recurse -Include *.go,*.ts,*.vue -ErrorAction SilentlyContinue |
                Where-Object { $_.Name -notlike "*_test.go" -and $_.LastWriteTimeUtc -gt $mapTime } | Select-Object -First 1
            if ($newer) {
                Add-Warning "[索引提醒] 源码已更新（如 $($newer.Name)），建议运行 scripts/gen-docs.ps1 刷新 .ai/index/"
            }
        }
        $prevCgo2 = $env:CGO_ENABLED
        $env:CGO_ENABLED = "0"
        try {
            Write-Host "-> 运行 CGO_ENABLED=0 go test -count=1 ./..." -ForegroundColor Gray
            $testOut = go test -count=1 ./... 2>&1
            if ($LASTEXITCODE -ne 0) {
                Add-Failure "[单测失败] go test 未通过:`n$($testOut -join "`n")"
            }
        } finally {
            $env:CGO_ENABLED = $prevCgo2
        }

        if (Test-Path (Join-Path $RepoRoot "web\node_modules")) {
            Write-Host "-> 运行前端类型检查 npm --prefix web run typecheck" -ForegroundColor Gray
            $tsOut = npm --prefix web run typecheck 2>&1
            if ($LASTEXITCODE -ne 0) {
                Add-Failure "[前端类型检查失败]`n$($tsOut -join "`n")"
            }
        }
    }

    foreach ($w in $warnings) { Write-Host $w -ForegroundColor Yellow }
    if ($failures.Count -gt 0) {
        foreach ($f in $failures) { Write-Host $f -ForegroundColor Red }
        exit 1
    }
    Write-Host "全部门禁通过。" -ForegroundColor Green
    exit 0
} finally {
    Pop-Location
}
