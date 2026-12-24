# 递归删除输出目录前的守卫。
#
# 为什么需要：tools/package-server.ps1 -Clean 会对整个输出目录执行
# Remove-Item -Recurse -Force，tools/run-local.ps1 又无条件传 -Clean。
# 路径误填（仓库根、RF4HUB 检出、盘符根、仓库父目录）一次就会删掉用户数据，
# 且 PowerShell 不会二次确认。两个脚本共用这一份判定，避免规则分叉。
#
# 判定顺序，任一命中即抛错：
#   1. 空路径、或文件系统根（E:\、/）
#   2. 目录与受保护目录（本仓库、RF4HUB 检出）相同
#   3. 目录是受保护目录的上级（删它等于删仓库）
#   4. 目录落在受保护目录内部，但不在允许的子目录里（默认只允许 <repo>\dist）

function Get-NormalizedDirPath([string]$Path) {
    $full = [IO.Path]::GetFullPath($Path)
    $driveRoot = [IO.Path]::GetPathRoot($full)
    if ($full.Length -gt $driveRoot.Length) {
        $full = $full.TrimEnd('\', '/')
    }
    return $full
}

# Path 是否等于 Container 或位于其下（Windows 路径大小写不敏感）。
function Test-PathInside([string]$Path, [string]$Container) {
    if ([string]::Equals($Path, $Container, [StringComparison]::OrdinalIgnoreCase)) { return $true }
    $sep = [IO.Path]::DirectorySeparatorChar
    return $Path.StartsWith($Container + $sep, [StringComparison]::OrdinalIgnoreCase)
}

function Assert-NoReparsePoint {
    param(
        [Parameter(Mandatory)][string]$Path,
        [Parameter(Mandatory)][string]$Container,
        [string]$Label = '输出目录'
    )

    if ([Environment]::OSVersion.Platform -ne [PlatformID]::Win32NT) { return }

    $full = Get-NormalizedDirPath $Path
    $base = Get-NormalizedDirPath $Container
    $relative = $full.Substring($base.Length).TrimStart('\', '/')
    $parts = if ($relative) { $relative -split '[\\/]+' } else { @() }
    $cursor = $base

    foreach ($part in @('') + $parts) {
        if ($part) { $cursor = Join-Path $cursor $part }
        if (-not (Test-Path -LiteralPath $cursor)) { return }
        $item = Get-Item -LiteralPath $cursor -Force
        if (($item.Attributes -band [IO.FileAttributes]::ReparsePoint) -ne 0) {
            throw "$Label 的现有路径包含 reparse point：$cursor"
        }
    }
}

function Assert-SafeOutputDir {
    [CmdletBinding()]
    param(
        [Parameter(Mandatory)][string]$Path,
        # 绝不能被删除的目录（本仓库、RF4HUB 检出等）。
        [Parameter(Mandatory)][string[]]$ProtectedRoots,
        # 受保护目录内部仍允许落在其中的子目录，通常是 <repo>\dist。
        [string[]]$AllowedRoots = @(),
        # 调用方要递归清空这个目录。为真时只接受 AllowedRoots 之下的路径，
        # 免得不带 -Clean 的普通输出被误当成"可以随便填"。
        [switch]$WillDelete,
        [string]$Label = '输出目录'
    )

    if ([string]::IsNullOrWhiteSpace($Path)) {
        throw "$Label 为空"
    }
    $full = Get-NormalizedDirPath $Path
    $driveRoot = [IO.Path]::GetPathRoot($full)
    if ([string]::Equals($full, $driveRoot, [StringComparison]::OrdinalIgnoreCase)) {
        throw "$Label 不能是文件系统根：$full"
    }

    foreach ($item in $ProtectedRoots) {
        if ([string]::IsNullOrWhiteSpace($item)) { continue }
        $protected = Get-NormalizedDirPath $item

        if (Test-PathInside $full $protected) {
            $allowed = $false
            foreach ($ok in $AllowedRoots) {
                if ([string]::IsNullOrWhiteSpace($ok)) { continue }
                if (Test-PathInside $full (Get-NormalizedDirPath $ok)) { $allowed = $true; break }
            }
            if (-not $allowed) {
                throw "$Label 落在受保护目录内：$full（只允许 $($AllowedRoots -join '、') 之下）"
            }
        }

        if (Test-PathInside $protected $full) {
            throw "$Label 是受保护目录的上级：$full 包含 $protected"
        }
    }

    if ($WillDelete) {
        $insideAllowed = $false
        $matchedAllowedRoot = $null
        foreach ($ok in $AllowedRoots) {
            if ([string]::IsNullOrWhiteSpace($ok)) { continue }
            $allowedRoot = Get-NormalizedDirPath $ok
            if (Test-PathInside $full $allowedRoot) {
                $insideAllowed = $true
                $matchedAllowedRoot = $allowedRoot
                break
            }
        }
        if (-not $insideAllowed) {
            throw "$Label 不在允许清理的目录内：$full（-Clean 只允许 $($AllowedRoots -join '、') 之下）"
        }
        Assert-NoReparsePoint -Path $full -Container $matchedAllowedRoot -Label $Label
    }

    return $full
}
