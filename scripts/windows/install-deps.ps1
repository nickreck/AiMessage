<#
.SYNOPSIS
  Installs what Guild needs on Windows: Git, Go 1.26+, the GitHub CLI, Claude Code, and for the
  desktop app Node.js (to build its UI) and the WebView2 runtime (to show it).

.DESCRIPTION
  Checks each tool first and installs only what is missing, with winget
  (Claude Code with its own installer, which keeps itself up to date).
  Nothing needs Administrator; winget may show its own consent prompts.

  Run from PowerShell:
    powershell -ExecutionPolicy Bypass -File scripts\windows\install-deps.ps1
  Add -WithPython to also install Python 3 (only needed for commission checks).
#>
param([switch]$WithPython)

# Not 'Stop': Windows PowerShell 5.1 turns anything a program writes to stderr into a terminating error
# under 'Stop', even when the program succeeded. Every step below checks its own result instead.
$ErrorActionPreference = 'Continue'

function Refresh-Path {
    $machine = [Environment]::GetEnvironmentVariable('Path', 'Machine')
    $user = [Environment]::GetEnvironmentVariable('Path', 'User')
    $env:Path = "$machine;$user;$env:USERPROFILE\.local\bin"
}

function Have($name) { [bool](Get-Command $name -ErrorAction SilentlyContinue) }

function Winget-Install($id, $label) {
    if (-not (Have 'winget')) {
        throw "winget is missing. Install 'App Installer' from the Microsoft Store, then run this again."
    }
    Write-Host "Installing $label ($id) ..." -ForegroundColor Cyan
    winget install --id $id --exact --source winget --accept-package-agreements --accept-source-agreements --silent
    if ($LASTEXITCODE -ne 0 -and $LASTEXITCODE -ne -1978335189) { # the second code: already installed
        throw "winget could not install $label (exit code $LASTEXITCODE)."
    }
    Refresh-Path
}

# ConPTY (pseudoconsoles) needs Windows 10 1809, build 17763, or later; Unix sockets need 1803.
$build = [int](Get-ItemProperty 'HKLM:\SOFTWARE\Microsoft\Windows NT\CurrentVersion').CurrentBuildNumber
if ($build -lt 17763) {
    throw "Guild needs Windows 10 version 1809 (build 17763) or later; this is build $build."
}

Refresh-Path

if (-not (Have 'git')) { Winget-Install 'Git.Git' 'Git for Windows' }

$goOK = $false
if (Have 'go') {
    $v = (go env GOVERSION) -replace '^go', ''
    $parts = $v.Split('.')
    $goOK = ([int]$parts[0] -gt 1) -or ([int]$parts[0] -eq 1 -and [int]$parts[1] -ge 26)
    if (-not $goOK) { Write-Host "Go $v is older than 1.26; upgrading." -ForegroundColor Yellow }
}
if (-not $goOK) {
    if (Have 'go') { winget upgrade --id GoLang.Go --exact --source winget --accept-package-agreements --accept-source-agreements --silent; Refresh-Path }
    else { Winget-Install 'GoLang.Go' 'Go' }
}

if (-not (Have 'gh')) { Winget-Install 'GitHub.cli' 'GitHub CLI' }

if (-not (Have 'claude')) {
    Write-Host 'Installing Claude Code ...' -ForegroundColor Cyan
    Invoke-RestMethod https://claude.ai/install.ps1 | Invoke-Expression
    Refresh-Path
}

# The desktop app's UI tools need Node.js 22.22 or later (24 or 26 are fine).
function Node-OK {
    if (-not (Have 'node')) { return $false }
    $v = (node --version) -replace '^v', ''
    $p = $v.Split('.') | ForEach-Object { [int]$_ }
    return ($p[0] -ge 24) -or ($p[0] -eq 22 -and $p[1] -ge 22)
}
if (-not (Node-OK)) {
    if (Have 'node') {
        Write-Host "Node.js $(node --version) is too old for the desktop app; installing the current LTS." -ForegroundColor Yellow
        winget upgrade --id OpenJS.NodeJS.LTS --exact --source winget --accept-package-agreements --accept-source-agreements --silent
        Refresh-Path
    }
    if (-not (Node-OK)) { Winget-Install 'OpenJS.NodeJS.LTS' 'Node.js LTS' }
    if (-not (Node-OK)) {
        $now = if (Have 'node') { node --version } else { 'none' }
        throw "Node.js is still $now. Install the LTS version from https://nodejs.org (it replaces the old one), open a new PowerShell window and run this again."
    }
}

# The desktop app draws its window with WebView2, which Windows 11 has built in. Some Windows 10 PCs do not.
$wv = @('HKLM:\SOFTWARE\WOW6432Node\Microsoft\EdgeUpdate\Clients\{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}',
        'HKLM:\SOFTWARE\Microsoft\EdgeUpdate\Clients\{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}',
        'HKCU:\Software\Microsoft\EdgeUpdate\Clients\{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}') |
      Where-Object { Test-Path $_ }
if (-not $wv) { Winget-Install 'Microsoft.EdgeWebView2Runtime' 'WebView2 runtime' }

if ($WithPython -and -not (Have 'py') -and -not (Have 'python')) {
    Winget-Install 'Python.Python.3.13' 'Python 3'
}

Write-Host ''
Write-Host 'Installed:' -ForegroundColor Green
foreach ($c in @(@('git', '--version'), @('go', 'version'), @('gh', '--version'), @('claude', '--version'), @('node', '--version'))) {
    if (Have $c[0]) {
        $line = (& $c[0] $c[1] 2>&1 | Select-Object -First 1 | ForEach-Object { "$_" })
        Write-Host ("  {0,-7} {1}" -f $c[0], $line)
    } else {
        Write-Host ("  {0,-7} NOT FOUND - open a new PowerShell window and run this again" -f $c[0]) -ForegroundColor Red
    }
}

if (Have 'gh') {
    gh auth status 2>&1 | Out-Null
    if ($LASTEXITCODE -ne 0) {
        Write-Host ''
        Write-Host 'GitHub CLI is not signed in. Run:  gh auth login' -ForegroundColor Yellow
    }
}
Write-Host 'If claude is not signed in yet, run:  claude   (it opens the browser to sign in)'
