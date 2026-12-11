# Builds agent\dist\mpc.exe (GUI subsystem, no CGO). Windows PowerShell 5.1 compatible.
$ErrorActionPreference = 'Stop'

$root = Split-Path -Parent $PSScriptRoot
$agent = Join-Path $root 'agent'
$dist = Join-Path $agent 'dist'

if (-not (Get-Command go -ErrorAction SilentlyContinue)) {
    $goBin = Join-Path $env:LOCALAPPDATA 'Programs\go\bin'
    if (Test-Path (Join-Path $goBin 'go.exe')) {
        $env:Path = "$goBin;$env:Path"
    } else {
        throw 'go not found on PATH or in %LOCALAPPDATA%\Programs\go\bin'
    }
}

New-Item -ItemType Directory -Force -Path $dist | Out-Null

$env:CGO_ENABLED = '0'
$env:GOOS = 'windows'
$env:GOARCH = 'amd64'

Push-Location $agent
try {
    & go build -trimpath -ldflags '-H windowsgui -s -w' -o (Join-Path $dist 'mpc.exe') ./cmd/mpc
    if ($LASTEXITCODE -ne 0) { throw "go build failed with exit code $LASTEXITCODE" }
} finally {
    Pop-Location
}

Write-Output ("Built " + (Join-Path $dist 'mpc.exe'))
