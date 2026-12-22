<#
.SYNOPSIS
  Builds guild.exe (the command line and daemon) and guild-app.exe (the desktop
  app) from this checkout, installs them for the current user and runs the
  Windows tests.

.DESCRIPTION
  Installs both into %LOCALAPPDATA%\Programs\Guild, adds that folder to your
  user PATH and puts Guild in the Start menu. Quit the app and stop the daemon
  first (end guild.exe in Task Manager), since Windows will not replace a
  running .exe.

  Run from the repository root:
    powershell -ExecutionPolicy Bypass -File scripts\windows\build.ps1
  -SkipTests skips the tests; -SkipApp builds only the command line.
#>
param([switch]$SkipTests, [switch]$SkipApp)

# Not 'Stop': Windows PowerShell 5.1 would stop at the first line go or npm writes to stderr ("go: downloading
# ...", npm warnings) even when they succeed. Each step checks its exit code instead.
$ErrorActionPreference = 'Continue'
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

if (-not $SkipApp) {
    if (-not (Get-Command npm -ErrorAction SilentlyContinue)) {
        throw 'Node.js is not on PATH. Run scripts\windows\install-deps.ps1, open a new PowerShell window, or use -SkipApp.'
    }
    $nv = ((node --version) -replace '^v', '').Split('.') | ForEach-Object { [int]$_ }
    if (-not (($nv[0] -ge 24) -or ($nv[0] -eq 22 -and $nv[1] -ge 22))) {
        throw "The desktop app needs Node.js 22.22 or later; this is $(node --version). Run scripts\windows\install-deps.ps1, or use -SkipApp."
    }
    Write-Host 'Building the desktop app UI ...' -ForegroundColor Cyan
    Push-Location apps\windows\frontend
    try {
        npm ci --no-audit --no-fund
        if ($LASTEXITCODE -ne 0) { throw 'npm ci failed.' }
        if (-not $SkipTests) {
            npm test
            if ($LASTEXITCODE -ne 0) { throw 'The UI tests failed.' }
        }
        npm run build
        if ($LASTEXITCODE -ne 0) { throw 'Building the UI failed.' }
    } finally { Pop-Location }

    Write-Host 'Building guild-app.exe ...' -ForegroundColor Cyan
    Push-Location apps\windows
    try {
        # The app is its own Go module (Wails stays out of the main one). Its go.mod and go.sum are committed,
        # so the build leaves them alone; only if they no longer cover what the code needs does tidy run.
        $appExe = Join-Path $dest 'guild-app.exe'
        go build -tags desktop,production -trimpath -ldflags "-s -w -H windowsgui" -o $appExe .
        if ($LASTEXITCODE -ne 0) {
            Write-Host 'Updating the app''s go.mod and go.sum, then building again ...' -ForegroundColor Yellow
            go mod tidy
            if ($LASTEXITCODE -ne 0) { throw 'go mod tidy failed in apps\windows.' }
            go build -tags desktop,production -trimpath -ldflags "-s -w -H windowsgui" -o $appExe .
            if ($LASTEXITCODE -ne 0) { throw 'Building guild-app.exe failed.' }
            Write-Host 'apps\windows\go.mod or go.sum changed; commit them so others get the same.' -ForegroundColor Yellow
        }
        if (-not $SkipTests) {
            go test ./bridge/
            if ($LASTEXITCODE -ne 0) { throw 'The bridge tests failed.' }
        }
    } finally { Pop-Location }

    $lnk = Join-Path ([Environment]::GetFolderPath('Programs')) 'Guild.lnk'
    $shell = New-Object -ComObject WScript.Shell
    $sc = $shell.CreateShortcut($lnk)
    $sc.TargetPath = $appExe
    $sc.WorkingDirectory = $dest
    $sc.Description = 'Guild'
    $sc.Save()
    Write-Host "Added Guild to the Start menu."
}

if (-not $SkipTests) {
    Write-Host 'Running the Windows platform tests ...' -ForegroundColor Cyan
    go test ./internal/engine/ ./internal/procgroup/ ./internal/shell/ ./internal/ipc/
    if ($LASTEXITCODE -ne 0) { throw 'Tests failed; see the output above.' }
}

Write-Host ''
Write-Host "Installed $exe" -ForegroundColor Green
if (-not $SkipApp) { Write-Host "Installed $appExe (Start menu: Guild, or run guild with no arguments)" -ForegroundColor Green }
Write-Host 'Next:  guild setup     then  guild doctor'
