[CmdletBinding()]
param(
    [string]$InstallDir = 'D:\Programs\loris-tunnel'
)

$ErrorActionPreference = 'Stop'

if ([Environment]::OSVersion.Platform -ne [PlatformID]::Win32NT) {
    throw 'This script must run on Windows.'
}

$wails = Get-Command wails -CommandType Application -ErrorAction SilentlyContinue | Select-Object -First 1
if (!$wails) {
    throw 'Wails CLI was not found on PATH.'
}

$appName = 'loris-tunnel.exe'
$sourceApp = Join-Path $PSScriptRoot "build\bin\$appName"
$installPath = $ExecutionContext.SessionState.Path.GetUnresolvedProviderPathFromPSPath($InstallDir)
$targetApp = Join-Path $installPath $appName

Write-Host "Building Loris Tunnel in $PSScriptRoot..."
Push-Location -LiteralPath $PSScriptRoot
try {
    & $wails.Source build -nosyncgomod -m -o $appName
    if ($LASTEXITCODE -ne 0) {
        throw "Wails build failed with exit code $LASTEXITCODE."
    }
} finally {
    Pop-Location
}

if (!(Test-Path -LiteralPath $sourceApp -PathType Leaf)) {
    throw "Build output was not found at $sourceApp."
}

$runningApp = Get-Process -Name 'loris-tunnel' -ErrorAction SilentlyContinue |
    Where-Object { $_.Path -eq $targetApp }
if ($runningApp) {
    throw "Loris Tunnel is running from $targetApp. Quit it from the Windows system tray, then rerun this script."
}

[void][IO.Directory]::CreateDirectory($installPath)
$stagedApp = Join-Path $installPath ".$appName.$([Guid]::NewGuid()).new"
try {
    Copy-Item -LiteralPath $sourceApp -Destination $stagedApp
    if ([IO.File]::Exists($targetApp)) {
        $backupApp = "$targetApp.bak-$(Get-Date -Format 'yyyyMMdd-HHmmss-fff')"
        [IO.File]::Replace($stagedApp, $targetApp, $backupApp)
        Write-Host "Backup saved to $backupApp"
    } else {
        [IO.File]::Move($stagedApp, $targetApp)
    }
    Write-Host "Installed $targetApp"
} finally {
    if ([IO.File]::Exists($stagedApp)) {
        Remove-Item -LiteralPath $stagedApp
    }
}
