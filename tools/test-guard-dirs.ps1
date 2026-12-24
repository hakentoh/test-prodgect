$ErrorActionPreference = 'Stop'

. (Join-Path $PSScriptRoot 'guard-dirs.ps1')

function Assert-Rejected {
    param(
        [Parameter(Mandatory)][scriptblock]$Action,
        [Parameter(Mandatory)][string]$Name
    )

    try {
        & $Action
    } catch {
        Write-Host "PASS $Name"
        return
    }
    throw "Expected rejection: $Name"
}

$tempRoot = [IO.Path]::GetTempPath()
$base = Join-Path $tempRoot ('rf4-guard-test-' + [Guid]::NewGuid().ToString('N'))
$repo = Join-Path $base 'repo'
$dist = Join-Path $repo 'dist'
$protected = Join-Path $repo 'protected'

try {
    New-Item -ItemType Directory -Force -Path $dist, $protected | Out-Null

    Assert-Rejected -Name 'filesystem root' -Action {
        Assert-SafeOutputDir -Path ([IO.Path]::GetPathRoot($base)) -ProtectedRoots @($repo) `
            -AllowedRoots @($dist) -WillDelete | Out-Null
    }
    Assert-Rejected -Name 'repository root' -Action {
        Assert-SafeOutputDir -Path $repo -ProtectedRoots @($repo) `
            -AllowedRoots @($dist) -WillDelete | Out-Null
    }
    Assert-Rejected -Name 'dist sibling prefix' -Action {
        Assert-SafeOutputDir -Path ($dist + '-other') -ProtectedRoots @($repo) `
            -AllowedRoots @($dist) -WillDelete | Out-Null
    }

    $valid = Join-Path $dist 'build'
    $accepted = Assert-SafeOutputDir -Path $valid -ProtectedRoots @($repo) `
        -AllowedRoots @($dist) -WillDelete
    if ($accepted -ne $valid) { throw "Unexpected normalized path: $accepted" }
    Write-Host 'PASS valid dist path'

    if ([Environment]::OSVersion.Platform -eq [PlatformID]::Win32NT) {
        $link = Join-Path $dist 'link'
        $victim = Join-Path $protected 'victim'
        New-Item -ItemType Directory -Force -Path $victim | Out-Null
        New-Item -ItemType Junction -Path $link -Target $protected | Out-Null

        Assert-Rejected -Name 'junction ancestor' -Action {
            Assert-SafeOutputDir -Path (Join-Path $link 'victim') -ProtectedRoots @($repo) `
                -AllowedRoots @($dist) -WillDelete | Out-Null
        }
    }

    Write-Host 'guard-dirs: all checks passed'
} finally {
    if (Test-Path -LiteralPath $base) {
        $resolved = (Resolve-Path -LiteralPath $base).Path
        $tempResolved = (Resolve-Path -LiteralPath $tempRoot).Path
        if (-not $resolved.StartsWith($tempResolved, [StringComparison]::OrdinalIgnoreCase)) {
            throw "Unexpected cleanup path: $resolved"
        }
        Remove-Item -LiteralPath $resolved -Recurse -Force
    }
}
