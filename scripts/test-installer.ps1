$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot
$setup = Join-Path $root 'dist\LAN-Agent-Mesh-0.4.0-preview.2-win-x64-Setup.exe'
$app = Join-Path $env:LOCALAPPDATA 'Programs\LAN Agent Mesh'
$shortcut = Join-Path ([Environment]::GetFolderPath('Programs')) 'LAN Agent Mesh.lnk'
$key = 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Uninstall\LANAgentMesh'
$uninstall = Join-Path $app 'Uninstall.exe'
$cli = Join-Path $app 'mesh-daemon-windows-amd64.exe'
foreach ($path in @($key, $app, $shortcut)) {
    if (Test-Path -LiteralPath $path) { throw "Existing installation or shortcut, refusing to test: $path" }
}

function Invoke-MeshSetup([string]$File, [int]$Expected = 0) {
    $p = Start-Process -FilePath $File -ArgumentList '/S' -WindowStyle Hidden -PassThru -Wait
    if ($p.ExitCode -ne $Expected) { throw "$File returned $($p.ExitCode), expected $Expected" }
}
function Confirm-MeshInstall {
    if ((Get-ItemPropertyValue -LiteralPath $key -Name InstallLocation) -ne $app) { throw 'Registration failed' }
    $target = (New-Object -ComObject WScript.Shell).CreateShortcut($shortcut).TargetPath
    if ($target -ne (Join-Path $app 'MeshDesk.exe')) { throw 'Invalid Start menu shortcut' }
    foreach ($name in @('MeshDesk.exe', 'MeshConnect.exe', 'mesh-daemon-windows-amd64.exe')) {
        $source = Join-Path $root "dist\$name"
        if ((Get-FileHash -LiteralPath $source).Hash -ne (Get-FileHash -LiteralPath (Join-Path $app $name)).Hash) {
            throw "Installed program differs: $name"
        }
    }
}
try {
    Invoke-MeshSetup $setup
    Confirm-MeshInstall
    Write-Output 'PASS installed binaries, Start menu and uninstall registration'
    $lock = [IO.File]::Open($cli, 'Open', 'Read', 'Read')
    try {
        Invoke-MeshSetup $setup 2
    } finally {
        $lock.Dispose()
    }
    Confirm-MeshInstall
    Write-Output 'PASS locked program detected before update'
    Invoke-MeshSetup $setup
    Confirm-MeshInstall
    Write-Output 'PASS in-place reinstall'
    python (Join-Path $PSScriptRoot 'test-connect.py') --installed
    if ($LASTEXITCODE) { throw 'Installed MCP integration test failed' }
} finally {
    if ((Test-Path -LiteralPath $uninstall) -and (Test-Path -LiteralPath $key)) {
        Invoke-MeshSetup $uninstall
    }
}
foreach ($path in @($key, $app, $shortcut)) {
    if (Test-Path -LiteralPath $path) { throw "Uninstall left $path" }
}
Write-Output 'PASS uninstall and shortcut removal'
