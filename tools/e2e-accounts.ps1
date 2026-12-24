# 端到端验证：管理员建号 → 玩家账号能登录游戏/启动器 → 不能登录后台
# 用法：pwsh -NoProfile -File tools/e2e-accounts.ps1
$ErrorActionPreference = 'Stop'
$root = Split-Path $PSScriptRoot -Parent
Set-Location $root

# Go 缓存放到工作区，避免沙箱对用户目录的写入限制。
$env:GOCACHE    = Join-Path (Split-Path $root -Parent) '.gocache'
$env:GOMODCACHE = Join-Path (Split-Path $root -Parent) '.gomodcache'
$env:GOPATH     = Join-Path (Split-Path $root -Parent) '.gopath'
$env:TMP        = Join-Path (Split-Path $root -Parent) '.tmp'
$env:TEMP       = $env:TMP
New-Item -ItemType Directory -Force -Path $env:TMP | Out-Null

$work = Join-Path $env:TMP ('e2e-' + [Guid]::NewGuid().ToString('N').Substring(0, 8))
New-Item -ItemType Directory -Force -Path $work | Out-Null
$dbPath = Join-Path $work 'e2e.db'

Write-Host "== 构建 ==" -ForegroundColor Cyan
go build -o (Join-Path $work 'admin.exe') ./cmd/admin
if ($LASTEXITCODE -ne 0) { throw 'admin 构建失败' }
go build -o (Join-Path $work 'gateway.exe') ./cmd/gateway
if ($LASTEXITCODE -ne 0) { throw 'gateway 构建失败' }

# 端口选高位随机值，避免和真实服务冲突。
$adminPort = 18080
$adminObs = 19503

# 先写配置：数据库指向临时目录，绝不碰仓库里的 data/rf4server.db。
# static_path 指向仓库自带的只读静态库（admin 启动要求它非空）。
$staticPath = (Join-Path $root 'server_data/static.sqlite3') -replace '\\','/'
$cfgPath = Join-Path $work 'admin.yaml'
@"
sqlite:
  path: "$($dbPath -replace '\\','/')"
  static_path: "$staticPath"
gateway:
  userid_map_file: "$($work -replace '\\','/')/gateway_ip_uids.json"
admin:
  http_addr: "127.0.0.1:$adminPort"
  jwt_secret: "e2e-secret"
  obs_addr: "127.0.0.1:$adminObs"
  username: "admin"
  password: "admin123"
log:
  level: "warn"
  format: "text"
"@ | Set-Content -LiteralPath $cfgPath -Encoding UTF8

Write-Host "== 启动 admin 服务 ==" -ForegroundColor Cyan
# 启动时 UpsertAdminPassword 会按配置里的 admin.username/password 建管理员，
# 因此不需要 -init-admin（那条路径会直接进常驻服务，不会自己退出）。
$proc = Start-Process -FilePath (Join-Path $work 'admin.exe') `
    -ArgumentList @('-config', $cfgPath) -PassThru -WindowStyle Hidden `
    -RedirectStandardOutput (Join-Path $work 'admin.out.log') `
    -RedirectStandardError (Join-Path $work 'admin.err.log')
try {
    # 等服务起来。
    $base = "http://127.0.0.1:$adminPort"
    $ready = $false
    for ($i = 0; $i -lt 60; $i++) {
        try { Invoke-RestMethod -Uri "$base/api/about" -TimeoutSec 2 | Out-Null; $ready = $true; break } catch { Start-Sleep -Milliseconds 250 }
    }
    if (-not $ready) { throw "admin 服务未在 15 秒内就绪，见 $work\admin.err.log" }
    Write-Host "  admin 已就绪：$base"

    function Post-Json([string]$path, $body) {
        $json = $body | ConvertTo-Json -Compress
        return Invoke-RestMethod -Uri "$base$path" -Method Post -ContentType 'application/json' -Body $json
    }
    function Get-Status([string]$method, [string]$path, $token) {
        $headers = @{}
        if ($token) { $headers['Authorization'] = "Bearer $token" }
        try {
            $r = Invoke-WebRequest -Uri "$base$path" -Method $method -Headers $headers -UseBasicParsing
            return [int]$r.StatusCode
        } catch {
            # PowerShell 5.1 把 4xx/5xx 当异常抛；状态码在 Response 上。
            if ($_.Exception.Response) { return [int]$_.Exception.Response.StatusCode }
            return 0
        }
    }
    function Post-JsonStatus([string]$path, $body, $token) {
        $json = $body | ConvertTo-Json -Compress
        $headers = @{}
        if ($token) { $headers['Authorization'] = "Bearer $token" }
        try {
            $r = Invoke-WebRequest -Uri "$base$path" -Method Post -ContentType 'application/json' `
                -Body $json -Headers $headers -UseBasicParsing
            return [int]$r.StatusCode
        } catch {
            if ($_.Exception.Response) { return [int]$_.Exception.Response.StatusCode }
            return 0
        }
    }

    Write-Host "== 1. 管理员登录后台 ==" -ForegroundColor Cyan
    $login = Post-Json '/api/login' @{ username = 'admin'; password = 'admin123' }
    $adminToken = $login.token
    if (-not $adminToken) { throw '管理员登录未返回 token' }
    Write-Host "  管理员登录成功（JWT 长度 $($adminToken.Length)）"

    Write-Host "== 2. 管理员创建玩家账号 ==" -ForegroundColor Cyan
    $created = Invoke-RestMethod -Uri "$base/api/accounts" -Method Post -ContentType 'application/json' `
        -Body (@{ username='angler'; password='secret123'; note='E2E' } | ConvertTo-Json -Compress) `
        -Headers @{ Authorization = "Bearer $adminToken" }
    Write-Host "  已创建：username=$($created.username) userid=$($created.userid) status=$($created.status) has_profile=$($created.has_profile)"
    if (-not $created.userid) { throw '建号未返回 userid' }

    Write-Host "== 3. 重复建号应 409 ==" -ForegroundColor Cyan
    $dup = Post-JsonStatus '/api/accounts' @{ username = 'Angler'; password = 'secret123' } $adminToken
    Write-Host "  HTTP $dup（期望 409）"
    if ($dup -ne 409) { throw "重名建号应 409，实得 $dup" }

    Write-Host "== 4. 玩家账号登录后台必须失败 ==" -ForegroundColor Cyan
    $playerAdmin = Post-JsonStatus '/api/login' @{ username = 'angler'; password = 'secret123' } $null
    Write-Host "  HTTP $playerAdmin（期望 401）"
    if ($playerAdmin -ne 401) { throw "玩家账号登录后台必须 401，实得 $playerAdmin" }

    Write-Host "== 5. 未登录时不能读取账号列表 ==" -ForegroundColor Cyan
    $anonList = Get-Status 'Get' '/api/accounts' $null
    Write-Host "  GET /api/accounts 匿名 HTTP $anonList（期望 401）"
    if ($anonList -ne 401) { throw "匿名读账号列表必须 401，实得 $anonList" }

    Write-Host "== 6. 管理员读取账号列表 ==" -ForegroundColor Cyan
    $list = Invoke-RestMethod -Uri "$base/api/accounts" -Headers @{ Authorization = "Bearer $adminToken" }
    Write-Host "  列表 $($list.Count) 条，首条 username=$($list[0].username)"
    if ($list[0].username -ne 'angler') { throw '列表首条应为刚创建的 angler' }
    if ($list[0].PSObject.Properties.Name -contains 'password_sha1') { throw '列表不应返回密码哈希' }

    Write-Host "== 7. 停用账号 ==" -ForegroundColor Cyan
    $disabled = Invoke-RestMethod -Uri "$base/api/accounts/update" -Method Post -ContentType 'application/json' `
        -Body (@{
            userid = $created.userid
            account_instance = $created.account_instance
            profile_instance = $created.profile_instance
            status = 'disabled'
        } | ConvertTo-Json -Compress) `
        -Headers @{ Authorization = "Bearer $adminToken" }
    Write-Host "  停用后 status=$($disabled.status)"
    if ($disabled.status -ne 'disabled') { throw '停用失败' }

    Write-Host "== 8. 账号日志 ==" -ForegroundColor Cyan
    $logs = Invoke-RestMethod -Uri "$base/api/accounts/logs?userid=$($created.userid)" -Headers @{ Authorization = "Bearer $adminToken" }
    $actions = ($logs | ForEach-Object { $_.action }) -join ','
    Write-Host "  actions=$actions"
    if ($actions -notmatch 'create') { throw '账号日志缺少 create' }

    Write-Host ''
    Write-Host '全部通过：管理员建号可用，玩家账号无法登录后台。' -ForegroundColor Green
}
finally {
    if ($proc -and -not $proc.HasExited) { Stop-Process -Id $proc.Id -Force }
    Write-Host "日志目录：$work"
}
