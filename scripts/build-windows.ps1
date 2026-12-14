$ErrorActionPreference = "Stop"
$Root = Split-Path -Parent $PSScriptRoot
$Daemon = Join-Path $Root "daemon"
$Dist = Join-Path $Root "dist"
New-Item -ItemType Directory -Force -Path $Dist | Out-Null
Push-Location $Daemon
try {
    go test ./...
    if ($LASTEXITCODE -ne 0) { throw "Go tests failed" }
    go build -buildvcs=false -trimpath -ldflags="-s -w" -o (Join-Path $Dist "mesh-daemon-windows-amd64.exe") ./cmd/mesh-daemon
    if ($LASTEXITCODE -ne 0) { throw "Build failed" }
} finally {
    Pop-Location
}
Write-Host "Built $Dist\mesh-daemon-windows-amd64.exe"
