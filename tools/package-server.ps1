# 一键打包服务端：编译 gateway.exe / gameserver.exe / admin.exe 三个服务端程序。
#
# 与 build.ps1 的区别：
#   build.ps1 构建仓库内的服务端命令；
#   本脚本还附带部署所需的配置、静态库、开发启动脚本和构建清单。
#   两者都产出 gateway + gameserver + admin + seed，并把版本号/构建时间/提交号编进二进制。
#
# 本脚本生成的是“仅服务端”开发包，不包含 RF4 Hub launcher/join，
# 不能替代 GitHub Release/Preview 生成的 Windows 完整玩家包。
#
# 用法：
#   powershell -NoProfile -ExecutionPolicy Bypass -File tools/package-server.ps1
#   可选参数：
#     -OutDir     输出目录（默认 dist\server-<版本>）
#     -Zip        额外打成一个 zip
#     -Clean      先清空输出目录
#     -NoVendor   不复制 server_data（静态库约 19MB，不需要时跳过）
#     -NoBuild    不编译，直接复用本仓库 bin\ 里已有的服务端程序。
#                 从干净环境只准备了 bin\ 的机器（没有 Go 工具链）靠这个参数装配。
#     -RF4HubZip    可选：把这份 RF4 Hub 客户端发布包（zip）嵌进产物，得到「解压即用」的完整包。
#                 不指定时产物只有服务端，用户还需自行取得 RF4 Hub 的 launcher.exe 才能用控制中心。
#                 这是两个仓库之间唯一的衔接点；嵌什么由调用方指定，本脚本不联网、不猜版本。
param(
    [string]$OutDir = '',
    [switch]$Zip,
    [switch]$Clean,
    [switch]$NoVendor,
    [switch]$NoBuild,
    [string]$RF4HubZip = ''
)

$ErrorActionPreference = 'Stop'
$root = Split-Path $PSScriptRoot -Parent
Set-Location $root
. (Join-Path $PSScriptRoot 'guard-dirs.ps1')

function Write-Step([string]$text) {
    Write-Host ''
    Write-Host "== $text ==" -ForegroundColor Cyan
}
function Write-OK([string]$text) { Write-Host "   $text" -ForegroundColor Green }
function Write-Warn([string]$text) { Write-Host "   $text" -ForegroundColor Yellow }
function Fail([string]$text) {
    Write-Host ''
    Write-Host "[失败] $text" -ForegroundColor Red
    exit 1
}

# ---- 构建标识（与 build.ps1 / Makefile 保持同一套 ldflags）----
$version  = Get-Date -Format 'yyyyMMddHHmmss'
$buildTs  = (Get-Date).ToUniversalTime().ToString('yyyyMMddHHmmss')
$sourceDir = $root -replace '\\', '/'
$commit = 'unknown'
try {
    $sha = (& git rev-parse --short HEAD 2>$null | Select-Object -First 1)
    if ($LASTEXITCODE -eq 0 -and $sha) { $commit = ([string]$sha).Trim() }
} catch { }

$ldflags = "-s -w -X 'rf4server/internal/buildinfo.Version=$version'" +
           " -X 'rf4server/internal/buildinfo.BuildTs=$buildTs'" +
           " -X 'rf4server/internal/buildinfo.GitCommit=$commit'" +
           " -X 'rf4server/internal/buildinfo.SourceDir=$sourceDir'"

if (-not $OutDir) { $OutDir = Join-Path $root "dist\server-$version" }
if (-not [IO.Path]::IsPathRooted($OutDir)) { $OutDir = Join-Path $root $OutDir }

# 输出目录会被 Remove-Item -Recurse 清空，先挡掉会连累仓库/RF4 Hub 检出的路径。
try {
    $OutDir = Assert-SafeOutputDir -Path $OutDir -Label '输出目录' -WillDelete:$Clean `
        -ProtectedRoots @($root, (Split-Path $root -Parent)) -AllowedRoots @((Join-Path $root 'dist'))
} catch {
    Write-Host ''
    Write-Host "[失败] $($_.Exception.Message)" -ForegroundColor Red
    Write-Host '  清理只允许发生在 <仓库>\dist 之下；确实要装到别处时不要加 -Clean。' -ForegroundColor Yellow
    exit 1
}

# A reused bin directory might come from an unrelated checkout.
$compatPath = Join-Path $OutDir 'rf4ss-compatibility.json'
if ($NoBuild -and !$Clean -and (Test-Path -LiteralPath $compatPath)) {
    Fail 'Choose a clean output directory for -NoBuild to avoid reusing stale compatibility metadata.'
}

Write-Step '打包信息'
Write-OK "版本      $version"
Write-OK "构建时间  $buildTs (UTC)"
Write-OK "提交      $commit"
Write-OK "输出目录  $OutDir"

$binDir = Join-Path $root 'bin'
if (-not $NoBuild) {
    if (-not (Get-Command go -ErrorAction SilentlyContinue)) { Fail '找不到 go 命令。' }
    Write-OK "Go        $((& go version))"
} else {
    # -NoBuild 的语义就是「一个字节都不编译」：不检查 go、也不再看源码。
    Write-OK '按 -NoBuild 跳过编译，复用 bin\'
}

if ($Clean -and (Test-Path -LiteralPath $OutDir)) {
    Write-Step '清理输出目录'
    Remove-Item -LiteralPath $OutDir -Recurse -Force
    Write-OK '已清空'
}
New-Item -ItemType Directory -Force -Path $OutDir | Out-Null
$binOut = Join-Path $OutDir 'bin'
New-Item -ItemType Directory -Force -Path $binOut | Out-Null

# ---- 服务端程序 ----
$targets = @('gateway', 'gameserver', 'admin')
$built = @{}
if ($NoBuild) {
    Write-Step '复用 bin\ 里的程序'
    foreach ($name in $targets + @('seed')) {
        $source = Join-Path $binDir "$name.exe"
        if (-not (Test-Path -LiteralPath $source)) {
            Fail "缺少 $source，无法 -NoBuild 装配（先跑 build.ps1，或去掉 -NoBuild）"
        }
        $destination = Join-Path $binOut "$name.exe"
        Copy-Item -LiteralPath $source -Destination $destination -Force
        $hash = (Get-FileHash -LiteralPath $destination -Algorithm SHA256).Hash.ToLower()
        $size = (Get-Item -LiteralPath $destination).Length
        if ($targets -contains $name) {
            $built[$name] = [pscustomobject]@{ Name = "$name.exe"; Hash = $hash; Size = $size }
        }
        Write-OK ("{0,-16} {1,12:N0} 字节  sha256 {2}..." -f "$name.exe", $size, $hash.Substring(0, 16))
    }
} else {
    Write-Step '编译'
    # 顺序有意义：gateway 与 gameserver 是常驻服务，admin 是管理后台。
    # 三者都编进同一份 ldflags，保证面板/日志里显示的身份一致。
    foreach ($name in $targets) {
        $out = Join-Path $binOut "$name.exe"
        & go build -trimpath -ldflags $ldflags -o $out "./cmd/$name"
        if ($LASTEXITCODE -ne 0) { Fail "编译 $name 失败（exit $LASTEXITCODE）" }
        $hash = (Get-FileHash -LiteralPath $out -Algorithm SHA256).Hash.ToLower()
        $size = (Get-Item -LiteralPath $out).Length
        $built[$name] = [pscustomobject]@{ Name = "$name.exe"; Hash = $hash; Size = $size }
        Write-OK ("{0,-16} {1,12:N0} 字节  sha256 {2}..." -f "$name.exe", $size, $hash.Substring(0, 16))
    }
}

# ---- 附带运行所需文件 ----
Write-Step '附带运行文件'

# seed 是初始化工具（首次建库、导入静态配置），部署包必须带上。
$seedOut = Join-Path $binOut 'seed.exe'
if (-not $NoBuild) {
    & go build -trimpath -ldflags $ldflags -o $seedOut ./cmd/seed
    if ($LASTEXITCODE -ne 0) { Fail "编译 seed 失败（exit $LASTEXITCODE）" }
}
$seedHash = (Get-FileHash -LiteralPath $seedOut -Algorithm SHA256).Hash.ToLower()
Write-OK ("{0,-16} {1,12:N0} 字节  sha256 {2}..." -f 'seed.exe', (Get-Item $seedOut).Length, $seedHash.Substring(0, 16))

# 配置模板：没有 config.yaml 时可直接改名使用。
$cfgExample = Join-Path $root 'config.example.yaml'
if (Test-Path -LiteralPath $cfgExample) {
    Copy-Item -LiteralPath $cfgExample -Destination (Join-Path $OutDir 'config.example.yaml') -Force
    Write-OK 'config.example.yaml'
} else {
    Write-Warn '未找到 config.example.yaml，跳过'
}

# 静态配置库：gateway/gameserver 都要 ATTACH 它，缺了起不来。
if (-not $NoVendor) {
    $staticDir = Join-Path $root 'server_data'
    if (Test-Path -LiteralPath $staticDir) {
        $staticOut = Join-Path $OutDir 'server_data'
        New-Item -ItemType Directory -Force -Path $staticOut | Out-Null
        Copy-Item -Path (Join-Path $staticDir '*') -Destination $staticOut -Recurse -Force
        $bytes = (Get-ChildItem $staticOut -Recurse -File | Measure-Object Length -Sum).Sum
        Write-OK ('server_data\        {0,12:N0} 字节' -f $bytes)
    } else {
        Write-Warn '未找到 server_data/，跳过（部署时会因静态库缺失起不来）'
    }
} else {
    Write-Warn '按 -NoVendor 跳过 server_data'
}

# 开发启动脚本：放进 tools/，与源码仓库布局保持一致。
$toolsOut = Join-Path $OutDir 'tools'
New-Item -ItemType Directory -Force -Path $toolsOut | Out-Null
$starter = Join-Path $root 'tools\start-server.ps1'
if (Test-Path -LiteralPath $starter) {
    Copy-Item -LiteralPath $starter -Destination (Join-Path $toolsOut 'start-server.ps1') -Force
    Write-OK 'tools\start-server.ps1'
}
$starterCmd = Join-Path $root '开发启动服务端.cmd'
if (Test-Path -LiteralPath $starterCmd) {
    Copy-Item -LiteralPath $starterCmd -Destination (Join-Path $OutDir '开发启动服务端.cmd') -Force
    Write-OK '开发启动服务端.cmd'
}

# ---- 构建清单 ----
Write-Step '写构建清单'
$manifest = [ordered]@{
    schema      = 1
    version     = $version
    build_ts    = $buildTs
    git_commit  = $commit
    source_dir  = $sourceDir
    built_at    = (Get-Date).ToString('o')
    # 复用 bin\ 时二进制不是本次源码编出来的，必须写清来源，
    # 否则面板显示的版本/提交号会冒充这次构建（见 docs/release.md「源码构建」）。
    build_mode  = if ($NoBuild) { 'reuse-bin' } else { 'source' }
    reused_bin  = if ($NoBuild) { $binDir } else { $null }
    binaries    = @(
        foreach ($name in $targets) {
            [ordered]@{ name = "bin/$($built[$name].Name)"; bytes = $built[$name].Size; sha256 = $built[$name].Hash }
        }
        [ordered]@{ name = 'bin/seed.exe'; bytes = (Get-Item $seedOut).Length; sha256 = $seedHash }
    )
}
$manifestPath = Join-Path $OutDir 'build-manifest.json'
$manifest | ConvertTo-Json -Depth 5 | Set-Content -LiteralPath $manifestPath -Encoding UTF8
Write-OK 'build-manifest.json'

if (!$NoBuild) {
    $compatibility = Get-Content (Join-Path $root 'internal/buildinfo/host.json') -Raw | ConvertFrom-Json
    $compatibility | Add-Member -NotePropertyMembers @{version=$version; commit=$commit; channel='local'}
    $compatibility | ConvertTo-Json -Depth 5 | Set-Content -LiteralPath $compatPath -Encoding UTF8
    Write-OK 'rf4ss-compatibility.json'
}

# ---- 可选：嵌入 RF4 Hub 客户端（两个仓库的唯一衔接点）----
# 只做一次 zip 内 → 产物目录的文件搬运，不联网、不改 RF4 Hub 的目录结构：
# stage_rf4hub_compatibility.py 已经定义了「哪些文件属于客户端、放在哪个位置」以及
# join.json 的公钥派生与签名，这里直接复用，避免第二套口径。
if ($RF4HubZip) {
    Write-Step 'embed RF4 Hub client'
    $rf4hubFull = if ([IO.Path]::IsPathRooted($RF4HubZip)) { $RF4HubZip } else { Join-Path $root $RF4HubZip }
    if (-not (Test-Path -LiteralPath $rf4hubFull)) {
        Fail "RF4 Hub package not found: $rf4hubFull"
    }
    if (-not (Get-Command python -ErrorAction SilentlyContinue)) {
        Fail 'embedding RF4 Hub needs python (tools/stage_rf4hub_compatibility.py)'
    }
    & python (Join-Path $root 'tools\stage_rf4hub_compatibility.py') --local $rf4hubFull $OutDir
    if ($LASTEXITCODE -ne 0) { Fail "embed RF4 Hub failed (exit $LASTEXITCODE)" }
    Write-OK 'RF4 Hub client embedded (launcher.exe / join.exe / join-config-key.exe / bin\join.json)'
}

# ---- 可选打包 ----
if ($Zip) {
    Write-Step '打包 zip'
    $zipPath = "$OutDir.zip"
    if (Test-Path -LiteralPath $zipPath) { Remove-Item -LiteralPath $zipPath -Force }
    Compress-Archive -Path $OutDir -DestinationPath $zipPath -CompressionLevel Optimal
    $zipHash = (Get-FileHash -LiteralPath $zipPath -Algorithm SHA256).Hash.ToLower()
    $zipSize = (Get-Item -LiteralPath $zipPath).Length
    Write-OK ("{0}  {1:N0} 字节  sha256 {2}" -f (Split-Path $zipPath -Leaf), $zipSize, $zipHash)
}

Write-Step '完成'
Write-Host ''
Write-Host "  产物目录  $OutDir" -ForegroundColor White
Write-Host "  服务端程序 bin\gateway.exe / bin\gameserver.exe / bin\admin.exe / bin\seed.exe" -ForegroundColor Gray
Write-Host '  这是仅服务端开发包；完整 Windows 玩家包只由 GitHub Release/Preview 生成。' -ForegroundColor Yellow
Write-Host ''
Write-Host '  部署到目标机器后：' -ForegroundColor Gray
Write-Host '    1) 复制 config.example.yaml 为 config.yaml，替换 psk / jwt_secret / password 等占位值' -ForegroundColor Gray
Write-Host '    2) 运行 开发启动服务端.cmd；首次启动会自动执行 seed 并打开独立管理后台 127.0.0.1:8080' -ForegroundColor Gray
