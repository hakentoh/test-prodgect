# 一键启动服务端：按依赖顺序直跑 seed → gameserver → gateway → admin。
#
# 本脚本不依赖 RF4HUB launcher，默认在当前控制台窗口内启动并守护各进程
# （日志仍写入 logs/），全部就绪后自动打开默认浏览器访问管理后台。
#
# 此脚本仅供源码开发者使用，玩家请从 RF4 Hub 启动。
#
# 用法：
#   powershell -NoProfile -ExecutionPolicy Bypass -File tools/start-server.ps1
#   可选参数：
#     -ConfigPath       配置文件（默认 config.yaml）
#     -BinDir           二进制目录（默认 bin）
#     -NoSeed           跳过初始化（库里已有数据、只想快点起服务时用）
#     -Build            先跑 build.ps1 再启动
#     -NoBrowser        启动后不自动打开管理后台页面
#     -LAN              自动尝试为本机防火墙添加局域网内网入站放行规则（需管理员权限）
#     -SeparateWindows  为每个服务单独开控制台窗口（默认全部在当前窗口内运行）
#     -NoWindow         兼容旧参数（当前默认已不开新窗口）
#     -OpenAdmin        兼容旧参数（当前默认已自动打开管理后台）
#
# Ctrl+C 或关闭本窗口会按「admin → gateway → gameserver」的逆序优雅关闭全部子进程。
param(
    [string]$ConfigPath = 'config.yaml',
    [string]$BinDir = 'bin',
    [switch]$NoSeed,
    [switch]$Build,
    [switch]$NoWindow,
    [switch]$OpenAdmin,
    [switch]$NoBrowser,
    [switch]$LAN,
    [switch]$SeparateWindows
)

$ErrorActionPreference = 'Stop'
$root = Split-Path $PSScriptRoot -Parent
Set-Location $root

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

# ---- 0. 前置检查 ----
Write-Step '检查环境'

$configFull = if ([IO.Path]::IsPathRooted($ConfigPath)) { $ConfigPath } else { Join-Path $root $ConfigPath }
if (-not (Test-Path -LiteralPath $configFull)) {
    # config.yaml 被 .gitignore 排除，新克隆的仓库只有 config.example.yaml。
    $example = Join-Path $root 'config.example.yaml'
    if (Test-Path -LiteralPath $example) {
        Write-Warn "找不到 $ConfigPath，从 config.example.yaml 复制一份"
        Copy-Item -LiteralPath $example -Destination $configFull -Force
        Write-Warn '已生成 config.yaml；正式使用前请替换其中的 psk / jwt_secret / password 等占位值。'
    } else {
        Fail "找不到配置文件：$configFull，也没有 config.example.yaml 可复制。"
    }
}
Write-OK "配置：$configFull"

# 读配置里的监听地址，用来做就绪探测（只做极简解析，避免引入 YAML 依赖）。
function Read-ConfigValues([string]$path) {
    $vals = @{}
    $section = ''
    foreach ($line in (Get-Content -LiteralPath $path -Encoding UTF8)) {
        if ($line -match '^([A-Za-z0-9_]+):') {
            $section = $matches[1]
            continue
        }
        if ($line -match '^\s+([A-Za-z0-9_]+):\s*(.*)$') {
            $key = $matches[1]
            $value = $matches[2].Trim()
            # 去掉行内注释与引号。
            $value = ($value -replace '\s+#.*$', '').Trim()
            if ($value -match "^'(.*)'$" -or $value -match '^"(.*)"$') { $value = $matches[1] }
            $vals["$section.$key"] = $value
        }
    }
    return $vals
}
$cfg = Read-ConfigValues $configFull

# ":9502" / "127.0.0.1:9502" → 9502
function Port-Of([string]$addr, [int]$fallback) {
    if ($addr -match ':(\d+)$') { return [int]$matches[1] }
    return $fallback
}
$gwObsPort = Port-Of $cfg['gateway.obs_addr'] 9501
$gsObsPort = Port-Of $cfg['game.obs_addr'] 9502
$admObsPort = Port-Of $cfg['admin.obs_addr'] 9503
$tunnelAddr = $cfg['game.tunnel.addr']
if (-not $tunnelAddr) { $tunnelAddr = $cfg['gateway.tunnel.addr'] }
$tunnelPort = Port-Of $tunnelAddr 9401
$adminHTTP = $cfg['admin.http_addr']
if (-not $adminHTTP) { $adminHTTP = '127.0.0.1:8080' }
$adminPort = Port-Of $adminHTTP 8080
$loginAddr = $cfg['gateway.login_addr']
if (-not $loginAddr) { $loginAddr = ':443' }
$loginPort = Port-Of $loginAddr 443
$realtimeAddr = $cfg['gateway.realtime_addr']
if (-not $realtimeAddr) { $realtimeAddr = ':9341' }
$realtimePort = Port-Of $realtimeAddr 9341

function Get-LocalLANIPs {
    $candidates = @()
    try {
        $ifaces = [System.Net.NetworkInformation.NetworkInterface]::GetAllNetworkInterfaces()
        foreach ($iface in $ifaces) {
            if ($iface.OperationalStatus -ne [System.Net.NetworkInformation.OperationalStatus]::Up) { continue }
            if ($iface.NetworkInterfaceType -eq [System.Net.NetworkInformation.NetworkInterfaceType]::Loopback -or
                $iface.NetworkInterfaceType -eq [System.Net.NetworkInformation.NetworkInterfaceType]::Tunnel) { continue }
            foreach ($ua in $iface.GetIPProperties().UnicastAddresses) {
                $ip = $ua.Address
                if ($ip.AddressFamily -ne [System.Net.Sockets.AddressFamily]::InterNetwork) { continue }
                $b = $ip.GetAddressBytes()
                $rank = -1
                if ($b[0] -eq 192 -and $b[1] -eq 168) { $rank = 0 }
                elseif ($b[0] -eq 10) { $rank = 1 }
                elseif ($b[0] -eq 172 -and $b[1] -ge 16 -and $b[1] -le 31) { $rank = 2 }
                if ($rank -ge 0) {
                    $candidates += [pscustomobject]@{ Rank = $rank; IP = $ip.ToString() }
                }
            }
        }
    } catch { }
    return @($candidates | Sort-Object Rank, IP -Unique | ForEach-Object { $_.IP })
}

function Ensure-LANFirewallRules([int]$loginPort, [int]$realtimePort) {
    $identity = [Security.Principal.WindowsIdentity]::GetCurrent()
    $principal = [Security.Principal.WindowsPrincipal]$identity
    if (-not $principal.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)) {
        Write-Warn "当前非管理员权限，无法自动配置防火墙；若同局域网好友连不上，请以管理员身份运行一次：开发启动服务端.cmd -LAN"
        return
    }
    $rules = @(
        @{ Name = 'RF4-Gateway-Login-LAN'; Port = $loginPort; Display = 'RF4 开源版服务端 HTTPS 登录 (仅局域网)' },
        @{ Name = 'RF4-Gateway-Realtime-LAN'; Port = $realtimePort; Display = 'RF4 开源版服务端 Realtime (仅局域网)' }
    )
    foreach ($rule in $rules) {
        try {
            $existing = Get-NetFirewallRule -Name $rule.Name -ErrorAction SilentlyContinue
            if ($null -eq $existing) {
                New-NetFirewallRule -Name $rule.Name -DisplayName $rule.Display -Direction Inbound -Action Allow -Protocol TCP -LocalPort $rule.Port -RemoteAddress LocalSubnet -Profile Private,Domain | Out-Null
                Write-OK "已添加局域网防火墙放行规则：$($rule.Name) (TCP $($rule.Port), 仅限 LocalSubnet)"
            } else {
                Write-OK "局域网防火墙规则已存在：$($rule.Name) (TCP $($rule.Port))"
            }
        } catch {
            Write-Warn "配置防火墙规则 $($rule.Name) 失败：$($_.Exception.Message)"
        }
    }
}

Write-OK "观测端口：gateway=$gwObsPort gameserver=$gsObsPort admin=$admObsPort"

# 端口占用检查：占着就直接报出来，别等进程起来才报 bind 失败。
$busy = @()
foreach ($p in @($gwObsPort, $gsObsPort, $admObsPort, $tunnelPort, $adminPort)) {
    $conn = Get-NetTCPConnection -LocalPort $p -State Listen -ErrorAction SilentlyContinue
    if ($conn) { $busy += "$p (PID $($conn[0].OwningProcess))" }
}
if ($busy.Count -gt 0) {
    Fail ("以下端口已被占用，请先停掉占用进程：`n  " + ($busy -join "`n  "))
}
Write-OK '端口空闲'

# ---- 1. 构建 ----
$binFull = if ([IO.Path]::IsPathRooted($BinDir)) { $BinDir } else { Join-Path $root $BinDir }
$needBuild = $Build.IsPresent
foreach ($name in @('gateway', 'gameserver', 'admin', 'seed')) {
    if (-not (Test-Path -LiteralPath (Join-Path $binFull "$name.exe"))) { $needBuild = $true }
}
if ($needBuild) {
    if (-not (Get-Command go -ErrorAction SilentlyContinue)) {
        Fail '缺少服务端二进制，且找不到 go 命令。请安装 Go 1.27.3+ 并加入 PATH。'
    }
    Write-OK "Go: $((& go version))"
    Write-Step '构建（bin/）'
    & powershell.exe -NoProfile -ExecutionPolicy Bypass -File (Join-Path $root 'build.ps1')
    if ($LASTEXITCODE -ne 0) { Fail "build.ps1 失败（exit $LASTEXITCODE）" }
    Write-OK '构建完成'
} else {
    Write-OK '复用已有 bin/（加 -Build 可强制重建）'
}

$exes = @{}
foreach ($name in @('gateway', 'gameserver', 'admin', 'seed')) {
    $p = Join-Path $binFull "$name.exe"
    if (-not (Test-Path -LiteralPath $p)) { Fail "缺少 $p，请先跑一次带 -Build 的启动或直接跑 build.ps1" }
    $exes[$name] = $p
}

# ---- 2. 准备目录 ----
$logDir = Join-Path $root 'logs'
New-Item -ItemType Directory -Force -Path $logDir | Out-Null
$dataDir = Join-Path $root 'data'
New-Item -ItemType Directory -Force -Path $dataDir | Out-Null
$certDir = Join-Path $root 'certs'
New-Item -ItemType Directory -Force -Path $certDir | Out-Null

# ---- 3. 初始化数据库 ----
if (-not $NoSeed) {
    Write-Step '初始化数据库（幂等）'
    & $exes['seed'] -config $configFull
    if ($LASTEXITCODE -ne 0) { Fail "seed 失败（exit $LASTEXITCODE）" }
    Write-OK 'seed 完成'
} else {
    Write-OK '跳过 seed（-NoSeed）'
}

# ---- 4. 按序拉起进程 ----
$started = [System.Collections.Generic.List[object]]::new()

function Start-Service-Proc([string]$name, [string]$exe, [string]$logName) {
    $outLog = Join-Path $logDir "$logName.log"
    $errLog = Join-Path $logDir "$logName.err.log"
    $args = @('-config', $configFull)
    if ($SeparateWindows -and -not $NoWindow) {
        # 可选：独立控制台窗口，关掉窗口等于杀掉该进程。
        $proc = Start-Process -FilePath $exe -ArgumentList $args -PassThru `
            -RedirectStandardOutput $outLog -RedirectStandardError $errLog
    } else {
        # 默认在当前控制台内运行：不开额外子窗口，日志写入 logs/。
        $proc = Start-Process -FilePath $exe -ArgumentList $args -PassThru -NoNewWindow `
            -RedirectStandardOutput $outLog -RedirectStandardError $errLog
    }
    $started.Add([pscustomobject]@{ Name = $name; Proc = $proc; OutLog = $outLog; ErrLog = $errLog })
    return $proc
}

function Wait-Ready([string]$name, [int]$port, [int]$timeoutSec = 30) {
    $deadline = (Get-Date).AddSeconds($timeoutSec)
    $url = "http://127.0.0.1:$port/readyz"
    while ((Get-Date) -lt $deadline) {
        $entry = $started | Where-Object { $_.Name -eq $name }
        if ($entry -and $entry.Proc.HasExited) {
            $tail = ''
            if (Test-Path $entry.ErrLog) {
                $tail = (Get-Content $entry.ErrLog -Tail 20 -ErrorAction SilentlyContinue) -join "`n"
            }
            if (-not $tail -and (Test-Path $entry.OutLog)) {
                $tail = (Get-Content $entry.OutLog -Tail 20 -ErrorAction SilentlyContinue) -join "`n"
            }
            Fail "$name 启动后退出了（exit $($entry.Proc.ExitCode)）。日志：`n$tail"
        }
        try {
            $r = Invoke-WebRequest -Uri $url -UseBasicParsing -TimeoutSec 2 -ErrorAction Stop
            if ([int]$r.StatusCode -eq 200) { return $true }
        } catch { }
        Start-Sleep -Milliseconds 300
    }
    return $false
}

try {
    # gameserver 必须先起：它是隧道服务端，gateway 要连它的 9401。
    Write-Step '启动 gameserver'
    $gs = Start-Service-Proc 'gameserver' $exes['gameserver'] 'gameserver'
    if (-not (Wait-Ready 'gameserver' $gsObsPort)) {
        Fail "gameserver 在 30 秒内未就绪（观测口 $gsObsPort/readyz）。日志：$logDir\gameserver.log"
    }
    Write-OK "gameserver 就绪（PID $($gs.Id)）"

    Write-Step '启动 gateway'
    $gw = Start-Service-Proc 'gateway' $exes['gateway'] 'gateway'
    if (-not (Wait-Ready 'gateway' $gwObsPort)) {
        Fail "gateway 在 30 秒内未就绪（观测口 $gwObsPort/readyz）。日志：$logDir\gateway.log"
    }
    Write-OK "gateway 就绪（PID $($gw.Id)）"

    Write-Step '启动 admin（管理后台）'
    $adm = Start-Service-Proc 'admin' $exes['admin'] 'admin'
    if (-not (Wait-Ready 'admin' $admObsPort)) {
        Fail "admin 在 30 秒内未就绪（观测口 $admObsPort/readyz）。日志：$logDir\admin.log"
    }
    Write-OK "admin 就绪（PID $($adm.Id)）"

    # ---- 5. 汇总 ----
    if ($LAN) {
        Ensure-LANFirewallRules -loginPort $loginPort -realtimePort $realtimePort
    }
    $lanIPs = @(Get-LocalLANIPs)
    if ($adminHTTP -match '^(?::|0\.0\.0\.0:|\[::\]:)(\d+)$') {
        $adminURL = "http://127.0.0.1:$($matches[1])/"
    } else {
        $adminURL = "http://$adminHTTP/"
    }
    Write-Step '全部就绪'
    Write-Host ''
    Write-Host "  管理后台    $adminURL" -ForegroundColor White
    Write-Host "  本机连接    127.0.0.1:$loginPort（启动器选「本地」模式）" -ForegroundColor White
    if ($lanIPs.Count -gt 0) {
        $lanExtra = ''
        if ($lanIPs.Count -gt 1) { $lanExtra = "（其他内网 IP：" + (($lanIPs | Select-Object -Skip 1) -join ', ') + '）' }
        Write-Host "  局域网连接  $($lanIPs[0]):$loginPort（同局域网好友在启动器选「局域网」模式填入此地址）$lanExtra" -ForegroundColor Cyan
        Write-Host "  个人中心    https://127.0.0.1:$loginPort/portal/  |  https://$($lanIPs[0]):$loginPort/portal/" -ForegroundColor Gray
    } else {
        Write-Host "  局域网连接  未检测到局域网内网 IPv4（仅限本机游玩）" -ForegroundColor Yellow
        Write-Host "  个人中心    https://127.0.0.1:$loginPort/portal/ （经 gateway HTTPS）" -ForegroundColor Gray
    }
    Write-Host "  实时端口    TCP $realtimePort（局域网联机需本机防火墙放行 TCP $loginPort 与 $realtimePort，仅限局域网内网访问）" -ForegroundColor Gray
    if ($loginAddr -match '^127\.0\.0\.1:' -or $realtimeAddr -match '^127\.0\.0\.1:') {
        Write-Warn "当前 config.yaml 仅监听 127.0.0.1；若需局域网好友连入，请将 login_addr/realtime_addr 保持为 :$loginPort / :$realtimePort"
    }
    Write-Host ''
    Write-Host "  日志目录    $logDir" -ForegroundColor Gray
    Write-Host "  进程        gameserver=$($gs.Id)  gateway=$($gw.Id)  admin=$($adm.Id)" -ForegroundColor Gray
    Write-Host ''
    Write-Host '  按 Ctrl+C 或直接关闭本窗口停止全部服务。' -ForegroundColor Yellow

    if (-not $NoBrowser) {
        Write-OK "正在打开浏览器：$adminURL"
        try {
            Start-Process $adminURL
        } catch {
            Write-Warn "自动打开浏览器失败，请手动访问 $adminURL（$($_.Exception.Message)）"
        }
    }

    # ---- 6. 守护：任一进程退出就收尾 ----
    # 用一个简单的轮询代替 Wait-Process 多路等待（PowerShell 5.1 没有 wait -n）。
    while ($true) {
        foreach ($e in @($started)) {
            if ($e.Proc.HasExited) {
                Write-Host ''
                Write-Warn "$($e.Name) 已退出（exit $($e.Proc.ExitCode)），正在停止其余服务"
                throw "__STOP_ALL__"
            }
        }
        Start-Sleep -Milliseconds 800
    }
} catch {
    if ($_.Exception.Message -ne '__STOP_ALL__') { throw }
} finally {
    if ($started.Count -gt 0) {
        Write-Step '停止服务'
        # 逆序关闭：admin → gateway → gameserver（先断接入，再断主服）。
        $reverse = @($started)
        [array]::Reverse($reverse)
        foreach ($e in $reverse) {
            if (-not $e.Proc.HasExited) {
                Write-Host "   停止 $($e.Name)（PID $($e.Proc.Id)）..."
                try { Stop-Process -Id $e.Proc.Id -Force -ErrorAction Stop } catch { }
                try { $e.Proc.WaitForExit(5000) | Out-Null } catch { }
            }
        }
        Write-OK '全部已停止'
    }
}
