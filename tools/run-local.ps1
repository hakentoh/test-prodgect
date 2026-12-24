param(
    # RF4 Hub（客户端工具）检出目录。默认取本仓库的同级目录。
    [string]$RF4HubRepo = '',
    # 组装出的可运行目录。默认 dist\rf4hub-local。
    [string]$OutDir = '',
    # 端口偏移：每个监听端口加上这个值，0 = 用 config.example.yaml 的默认端口。
    # 想和已运行的服务并存时用（例如 2000 → 443 变 2443），避免抢端口。
    [int]$PortOffset = 0,
    # 跳过编译：不跑 RF4 Hub 打包、不调 go，复用本仓库 bin\ 和已有 RF4 Hub 发布包。
    [switch]$NoBuild,
    # 组装完成后直接启动控制中心。
    [switch]$Run
)

# 把本仓库（服务端）与 RF4 Hub（客户端工具）拼成一个可本地完整运行的目录。
#
# 为什么需要这一步：两个仓库各自只产出一半，单独拿任何一个都跑不起来。
#   - 本仓库 build.ps1 只产 seed/gameserver/gateway/admin，没有 launcher.exe；
#   - RF4 Hub 桌面包内含 launcher.exe/join.exe/join-config-key.exe，同时提供统一入口；
#   - 官方发布包会把 RF4 Hub 的兼容组件嵌进 rf4ss 包（tools/stage_rf4hub_compatibility.py），
#     本脚本复用同一条装配路径与同一个布局，不另造一套。
#
# 产物布局（与官方完整包一致）：
#   <OutDir>\bin\seed.exe gameserver.exe gateway.exe admin.exe
#   <OutDir>\bin\launcher.exe join.exe join-config-key.exe join.json
#   <OutDir>\config.yaml data\ logs\ server_data\ certs\join-config.key
#
# 装完之后运行 <OutDir>\bin\launcher.exe，或本脚本加 -Run。
$ErrorActionPreference = 'Stop'

$root = Split-Path $PSScriptRoot -Parent
Set-Location $root
. (Join-Path $PSScriptRoot 'guard-dirs.ps1')

function Write-Step([string]$text) { Write-Host ''; Write-Host "== $text ==" -ForegroundColor Cyan }
function Write-OK([string]$text) { Write-Host "   $text" -ForegroundColor Green }
function Write-Warn([string]$text) { Write-Host "   $text" -ForegroundColor Yellow }
function Fail([string]$text) {
    Write-Host ''
    Write-Host "[失败] $text" -ForegroundColor Red
    exit 1
}

if (-not $RF4HubRepo) { $RF4HubRepo = Join-Path (Split-Path $root -Parent) 'RF4_HUB' }
$RF4HubRepo = [IO.Path]::GetFullPath($RF4HubRepo)
if (-not (Test-Path -LiteralPath (Join-Path $RF4HubRepo 'RF4Hub.slnx'))) {
    Fail "找不到 RF4 Hub 检出：$RF4HubRepo（用 -RF4HubRepo 指定 RF4 Hub 目录）"
}
if (-not $OutDir) { $OutDir = Join-Path $root 'dist\rf4hub-local' }
$OutDir = [IO.Path]::GetFullPath($OutDir)

# 下面会用 -Clean 递归删除 $OutDir，误填路径就会删掉仓库或 RF4 Hub 检出。
try {
    $OutDir = Assert-SafeOutputDir -Path $OutDir -Label '输出目录' -WillDelete `
        -ProtectedRoots @($root, $RF4HubRepo, (Split-Path $root -Parent)) `
        -AllowedRoots @((Join-Path $root 'dist'))
} catch {
    Fail ("$($_.Exception.Message)`n  清理只允许发生在 <仓库>\dist 之下；要装到别处请直接调用 package-server.ps1 且不要加 -Clean。")
}

# Go 缓存可能不可写（有的机器把 GOCACHE 指到受限路径），go build 会在写
# stat cache 时报 Access is denied，错误却指向源码文件，看起来像源码权限问题。
# 构建前先探一次，不可写就换到 dist\.gocache（dist/ 已被 .gitignore 排除）。
function Test-DirWritable([string]$dir) {
    if (-not $dir) { return $false }
    try {
        New-Item -ItemType Directory -Force -Path $dir -ErrorAction Stop | Out-Null
        $probe = Join-Path $dir ('.probe-' + [Guid]::NewGuid().ToString('N'))
        Set-Content -LiteralPath $probe -Value 'x' -ErrorAction Stop
        Remove-Item -LiteralPath $probe -Force -ErrorAction SilentlyContinue
        return $true
    } catch { return $false }
}

Write-Step '环境'
Write-OK "rf4ss     $root"
Write-OK "RF4 Hub      $RF4HubRepo"
Write-OK "输出目录  $OutDir"
if (-not $NoBuild) {
    if (-not (Get-Command go -ErrorAction SilentlyContinue)) { Fail '找不到 go 命令（或加 -NoBuild 复用两份检出的 bin\）' }
    Write-OK "go        $((& go version))"

    $currentCache = (& go env GOCACHE) 2>$null
    if (-not (Test-DirWritable $currentCache)) {
        $fallback = Join-Path $root 'dist\.gocache'
        if (-not (Test-DirWritable $fallback)) { Fail "GOCACHE 不可写，且无法创建 $fallback" }
        $env:GOCACHE = $fallback
        Write-Warn "原 GOCACHE 不可写（$currentCache），已改用 $fallback"
    }
}

$rf4hubZip = Join-Path $RF4HubRepo 'dist\RF4Hub-Compatibility-Latest.zip'

# ---- 1. RF4 Hub 客户端包 ----
Write-Step '准备 RF4 Hub 客户端包'
if ($NoBuild) {
    # -NoBuild 承诺「不编译任何东西」：不要求 go、不重跑 RF4 Hub 打包、不重新编译服务端。
    # 没有 zip 时直接报错，不去猜 bin\ 和旧 zip 哪个是对的（旧 zip 会把旧客户端装进来）。
    Write-Warn '按 -NoBuild 跳过构建，复用现有 RF4 Hub 包'
    if (-not (Test-Path -LiteralPath $rf4hubZip)) {
        Fail "缺少 RF4 Hub 包：$rf4hubZip（-NoBuild 不会重新生成；去掉 -NoBuild 或先跑 RF4 Hub 的 scripts\build-compatibility.ps1 -Zip）"
    }
} else {
    & pwsh.exe -NoProfile -ExecutionPolicy Bypass -File (Join-Path $RF4HubRepo 'scripts\build-compatibility.ps1') -SkipTests -Zip
    if ($LASTEXITCODE -ne 0) { Fail 'RF4 Hub 打包失败' }
    if (-not (Test-Path -LiteralPath $rf4hubZip)) { Fail "RF4 Hub 打包后仍缺少 $rf4hubZip" }
}
# ---- 2. 服务端 + RF4 Hub 装进同一个目录 ----
Write-Step '装配完整包（package-server.ps1 -RF4HubZip）'
$packageArgs = @('-OutDir', $OutDir, '-Clean', '-RF4HubZip', $rf4hubZip)
if ($NoBuild) { $packageArgs += '-NoBuild' }
& pwsh.exe -NoProfile -ExecutionPolicy Bypass -File (Join-Path $root 'tools\package-server.ps1') @packageArgs
if ($LASTEXITCODE -ne 0) { Fail '装配失败' }

foreach ($rel in @('bin\seed.exe', 'bin\gameserver.exe', 'bin\gateway.exe', 'bin\admin.exe',
                   'bin\launcher.exe', 'bin\join.exe', 'server_data\static.sqlite3')) {
    if (-not (Test-Path -LiteralPath (Join-Path $OutDir $rel))) { Fail "装配结果缺少 $rel" }
}
Write-OK '布局正确（服务端和客户端都在 bin\）'

# ---- 3. 本地 config.yaml ----
Write-Step '生成本地 config.yaml'
# 从模板派生并替换三个占位密钥：占位值也能启动，但启动日志会持续告警，
# 而且隧道 psk 两边必须一致，否则 gateway 连不上 gameserver 的内部隧道。
$cfg = Get-Content -LiteralPath (Join-Path $OutDir 'config.example.yaml') -Raw -Encoding UTF8
$cfg = $cfg -replace 'replace-with-shared-random-secret', 'local-dev-tunnel-psk'
$cfg = $cfg -replace 'replace-with-long-random-secret', 'local-dev-jwt-secret'
$cfg = $cfg -replace 'replace-with-strong-password', 'admin123'

if ($PortOffset -ne 0) {
    $map = [ordered]@{
        'login_addr: ":443"'                  = "login_addr: `"127.0.0.1:$((443 + $PortOffset))`""
        'login_compat_addr: "127.0.0.1:7515"' = "login_compat_addr: `"127.0.0.1:$((7515 + $PortOffset))`""
        'realtime_addr: ":9341"'              = "realtime_addr: `"127.0.0.1:$((9341 + $PortOffset))`""
        'advertise_port: 9341'                = "advertise_port: $((9341 + $PortOffset))"
        'addr: "127.0.0.1:9401"'              = "addr: `"127.0.0.1:$((9401 + $PortOffset))`""
        'obs_addr: ":9501"'                   = "obs_addr: `"127.0.0.1:$((9501 + $PortOffset))`""
        'obs_addr: ":9502"'                   = "obs_addr: `"127.0.0.1:$((9502 + $PortOffset))`""
        'obs_addr: ":9503"'                   = "obs_addr: `"127.0.0.1:$((9503 + $PortOffset))`""
        'http_addr: "127.0.0.1:8080"'         = "http_addr: `"127.0.0.1:$((8080 + $PortOffset))`""
    }
    foreach ($k in $map.Keys) { $cfg = $cfg.Replace($k, $map[$k]) }
    Write-Warn "端口已平移 +$PortOffset（控制中心用 -panel-addr 单独指定）"
}
[IO.File]::WriteAllText((Join-Path $OutDir 'config.yaml'), $cfg, (New-Object System.Text.UTF8Encoding($false)))
Write-OK 'config.yaml'

# ---- 4. seed（幂等建库）----
Write-Step '初始化数据库（seed）'
Push-Location $OutDir
try {
    $seedOut = & (Join-Path $OutDir 'bin\seed.exe') -config config.yaml 2>&1
    if ($LASTEXITCODE -ne 0) {
        $seedOut | ForEach-Object { Write-Host "   $_" }
        Fail "seed 失败（exit $LASTEXITCODE）"
    }
    Write-OK (($seedOut | Select-Object -Last 1) -join '')
} finally {
    Pop-Location
}

# ---- 5. bin\join.json ----
Write-Step '生成 bin\join.json'
# config_url 必须指向真实网关端口，config_key 必须与网关签名私钥对应；
# 两者对不上时 join 会报「签名密钥标识与信任公钥不匹配」，且不会自动改正。
$loginAddr = ':443'
foreach ($line in (Get-Content -LiteralPath (Join-Path $OutDir 'config.yaml') -Encoding UTF8)) {
    if ($line -match '^\s*login_addr:\s*"?([^"#]+)"?') { $loginAddr = $Matches[1].Trim() }
}
$loginPort = 443
if ($loginAddr -match ':(\d+)$') { $loginPort = [int]$Matches[1] }
$pub = (& (Join-Path $OutDir 'bin\join-config-key.exe') -key (Join-Path $OutDir 'certs\join-config.key')).Trim()
if (-not $pub) { Fail '读取 join-config 公钥失败' }
$joinCfg = [ordered]@{
    config_url = "https://127.0.0.1:$loginPort/.well-known/rf4-join.json"
    config_key = $pub
    cert       = 'server.crt'
    region     = 'CN'
}
[IO.File]::WriteAllText(
    (Join-Path $OutDir 'bin\join.json'),
    ($joinCfg | ConvertTo-Json),
    (New-Object System.Text.UTF8Encoding($false))
)
Write-OK "config_url = $($joinCfg.config_url)"
Write-OK "config_key = $pub"

$panelPort = 9500 + $PortOffset
Write-Step '完成'
Write-Host ''
Write-Host "  $OutDir" -ForegroundColor White
Write-Host ''
Write-Host '  控制中心（进程监督 + 管理后台代理）：' -ForegroundColor Gray
if ($PortOffset -ne 0) {
    Write-Host "    $OutDir\bin\launcher.exe -panel-addr 127.0.0.1:$panelPort" -ForegroundColor Gray
} else {
    Write-Host "    $OutDir\bin\launcher.exe" -ForegroundColor Gray
}
Write-Host "    http://127.0.0.1:$panelPort" -ForegroundColor Gray
Write-Host ''
Write-Host '  加入服务器（首次需要管理员权限改 hosts 和装证书）：' -ForegroundColor Gray
Write-Host "    $OutDir\bin\join.exe" -ForegroundColor Gray
Write-Host ''
Write-Host '  管理后台：admin / admin123（改 config.yaml 的 admin.* 生效）' -ForegroundColor Gray
Write-Host ''

if ($Run) {
    Write-Step "启动控制中心 http://127.0.0.1:$panelPort"
    $launcherArgs = @()
    if ($PortOffset -ne 0) { $launcherArgs = @('-panel-addr', "127.0.0.1:$panelPort") }
    Start-Process -FilePath (Join-Path $OutDir 'bin\launcher.exe') -WorkingDirectory $OutDir -ArgumentList $launcherArgs
    Write-OK '已启动'
}
