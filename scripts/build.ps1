param(
    [switch]$Windows,
    [switch]$Pack,
    [switch]$Sign
)

$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot
$manifest = Join-Path $root 'deploy\fnos\manifest'
$iconDir = Join-Path $root 'assets\icon'

$version = (Select-String -Path $manifest -Pattern '^\s*version\s*=\s*(.+)$').Matches[0].Groups[1].Value.Trim()
if (-not $version) { throw 'version not found in manifest' }

$env:CGO_ENABLED = '0'
if ($Windows) {
    $env:GOOS = 'windows'
    $env:GOARCH = 'amd64'
    $out = Join-Path $root 'dist\rypicd.exe'
} else {
    $env:GOOS = 'linux'
    $env:GOARCH = 'amd64'
    $out = Join-Path $root 'deploy\fnos\app\rypicd'
}
New-Item -ItemType Directory -Force -Path (Split-Path -Parent $out) | Out-Null

Push-Location $root
try {
    $ldflags = "-s -w -X main.version=$version"
    & go build -trimpath -ldflags $ldflags -o $out ./cmd/rypicd
    if ($LASTEXITCODE -ne 0) { throw "go build failed: $LASTEXITCODE" }
    Write-Host "[build] $out (v$version)"
} finally {
    Pop-Location
}

if (-not $Windows) {
    $ui = Join-Path $root 'deploy\fnos\app\ui\images'
    New-Item -ItemType Directory -Force -Path $ui | Out-Null
    Copy-Item (Join-Path $iconDir 'rypic-64.png') (Join-Path $root 'deploy\fnos\ICON.PNG') -Force
    Copy-Item (Join-Path $iconDir 'rypic-256.png') (Join-Path $root 'deploy\fnos\ICON_256.PNG') -Force
    Copy-Item (Join-Path $iconDir 'rypic-64.png') (Join-Path $ui 'icon_64.png') -Force
    Copy-Item (Join-Path $iconDir 'rypic-256.png') (Join-Path $ui 'icon_256.png') -Force
    Write-Host '[build] icons copied'
}

if ($Pack) {
    Push-Location $root
    try {
        # 默认打未签名包仅供自测；上架前用 -Sign（需先 fnpack cert import）。
        $packArgs = @('build', '--directory', (Join-Path $root 'deploy\fnos'))
        if (-not $Sign) { $packArgs += '--nosign' }
        & fnpack @packArgs
        if ($LASTEXITCODE -ne 0) { throw "fnpack build failed: $LASTEXITCODE" }
    } finally {
        Pop-Location
    }
}
