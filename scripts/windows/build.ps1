<#
.SYNOPSIS
  Builds guild.exe from this checkout, installs it for the current user and
  runs the Windows platform tests.

.DESCRIPTION
  Installs to %LOCALAPPDATA%\Programs\Guild\guild.exe and adds that folder to
  your user PATH. Stop the daemon first if one is running (guild daemon stop
  or Task Manager), since Windows will not replace a running .exe.

  Run from the repository root:
    powershell -ExecutionPolicy Bypass -File scripts\windows\build.ps1
  -SkipTests skips the tests.
#>
param([switch]$SkipTests)

$ErrorActionPreference = 'Stop'
$repo = Resolve-Path (Join-Path $PSScriptRoot '..\..')
Set-Location $repo

if (-not (Get-Command go -ErrorAction SilentlyContinue)) {
    throw 'Go is not on PATH. Run scripts\windows\install-deps.ps1 first, then open a new PowerShell window.'
}

$version = (Select-String -Path internal\version\version.go -Pattern 'Version\s*=\s*"([^"]+)"').Matches[0].Groups[1].Value
$sha = (git rev-parse --short HEAD 2>$null)
if ($sha) { $version = "$version-win.$sha" }

$dest = Join-Path $env:LOCALAPPDATA 'Programs\Guild'
New-Item -ItemType Directory -Force -Path $dest | Out-Null
$exe = Join-Path $dest 'guild.exe'

Write-Host "Building guild $version ..." -ForegroundColor Cyan
$env:CGO_ENABLED = '0'
go build -trimpath -ldflags "-s -w -X main.version=$version" -o $exe .\cmd\guild
if ($LASTEXITCODE -ne 0) { throw 'go build failed.' }

$userPath = [Environment]::GetEnvironmentVariable('Path', 'User')
if (-not (($userPath -split ';') -contains $dest)) {
    [Environment]::SetEnvironmentVariable('Path', ($userPath.TrimEnd(';') + ";$dest"), 'User')
    Write-Host "Added $dest to your user PATH (new terminals will see it)."
}
$env:Path = "$env:Path;$dest"

if (-not $SkipTests) {
    Write-Host 'Running the Windows platform tests ...' -ForegroundColor Cyan
    go test ./internal/engine/ ./internal/procgroup/ ./internal/shell/ ./internal/ipc/
    if ($LASTEXITCODE -ne 0) { throw 'Tests failed; see the output above.' }
}

Write-Host ''
Write-Host "Installed $exe" -ForegroundColor Green
Write-Host 'Next:  guild setup     then  guild doctor'
