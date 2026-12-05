[CmdletBinding()]
param(
    [string]$DataHome,
    [string]$InstallDir = (Join-Path $env:LOCALAPPDATA 'Programs\Tether'),
    [string]$CommandDir = (Join-Path $env:USERPROFILE '.local\bin'),
    [switch]$SkipFrontend
)
$ErrorActionPreference = 'Stop'
$sourceRoot = [IO.Path]::GetFullPath((Join-Path $PSScriptRoot '..'))
$goTool = Get-Command go -ErrorAction SilentlyContinue
$goExecutable = if ($goTool) { $goTool.Source } else { Join-Path $env:ProgramFiles 'Go\bin\go.exe' }
if (-not (Test-Path -LiteralPath $goExecutable)) { throw 'Go is required to build Tether.' }
$InstallDir = [IO.Path]::GetFullPath($InstallDir)
$CommandDir = [IO.Path]::GetFullPath($CommandDir)
if ($DataHome) {
    $DataHome = [IO.Path]::GetFullPath($DataHome)
    if (-not (Test-Path -LiteralPath $DataHome -PathType Container)) { throw 'The supplied Home must already exist.' }
    if ($DataHome.Contains("`n") -or $DataHome.Contains("`r")) { throw 'Home cannot contain a newline.' }
}
New-Item -ItemType Directory -Force -Path $InstallDir,$CommandDir | Out-Null
$installedBinary = Join-Path $InstallDir 'Tether.exe'
$stagedBinary = Join-Path $InstallDir 'Tether.next.exe'
Push-Location $sourceRoot
$previousCGO = $env:CGO_ENABLED
try {
    $env:CGO_ENABLED = '0'
    if (-not $SkipFrontend) {
        & npm --prefix web ci
        if ($LASTEXITCODE -ne 0) { throw 'npm ci failed.' }
        & npm --prefix web run build
        if ($LASTEXITCODE -ne 0) { throw 'Frontend build failed.' }
    }
    & $goExecutable build '-ldflags=-X main.defaultDesktop=true -X main.defaultManagedOllama=true' -o $stagedBinary ./cmd/tether
    if ($LASTEXITCODE -ne 0) { throw 'Tether build failed.' }
    Move-Item -LiteralPath $stagedBinary -Destination $installedBinary -Force
} finally {
    $env:CGO_ENABLED = $previousCGO
    Pop-Location
}
# The generated per-user command sets a selected home only when the caller has
# not explicitly overridden TETHER_HOME. No change of working directory needed.
$lines = @('@echo off', 'setlocal DisableDelayedExpansion')
if ($DataHome) { $lines += 'if not defined TETHER_HOME set "TETHER_HOME=' + $DataHome.Replace('%','%%') + '"' }
$lines += '"' + $installedBinary.Replace('%','%%') + '" %*'
$lines += 'exit /b %errorlevel%'
[IO.File]::WriteAllLines((Join-Path $CommandDir 'Tether.cmd'), $lines, [Text.UTF8Encoding]::new($false))
$userPath = [Environment]::GetEnvironmentVariable('Path','User')
$parts = @($userPath -split ';' | Where-Object { $_ })
if (-not ($parts | Where-Object { $_.TrimEnd('\') -ieq $CommandDir.TrimEnd('\') })) {
    [Environment]::SetEnvironmentVariable('Path', (($parts + $CommandDir) -join ';'), 'User')
}
if (-not (($env:Path -split ';') | Where-Object { $_.TrimEnd('\') -ieq $CommandDir.TrimEnd('\') })) { $env:Path += ';' + $CommandDir }
Write-Output "Installed $installedBinary"
Write-Output "Command: $(Join-Path $CommandDir 'Tether.cmd')"
Write-Output 'Type Tether from any directory. Open a new terminal if its PATH predates installation.'
