$ErrorActionPreference='Stop'
Push-Location (Join-Path $PSScriptRoot '..\daemon')
try {
    go build -trimpath -ldflags='-s -w' -o ../dist/MeshConnect.exe ./cmd/mesh-connect
    if ($LASTEXITCODE) { throw 'MeshConnect build failed' }
} finally {
    Pop-Location
}
$net=Join-Path $env:WINDIR 'Microsoft.NET\Framework64\v4.0.30319'
$dst=Join-Path $PSScriptRoot '..\dist\MeshDesk.exe'
& "$net\csc.exe" /nologo /target:winexe /platform:x64 /optimize+ /codepage:65001 "/out:$dst" "/reference:$net\WPF\WindowsBase.dll" "/reference:$net\WPF\PresentationCore.dll" "/reference:$net\WPF\PresentationFramework.dll" /reference:System.Windows.Forms.dll /reference:System.Xaml.dll /reference:System.Web.Extensions.dll "$PSScriptRoot\..\desktop\MeshDesk.cs" "$PSScriptRoot\..\desktop\Files.cs"
if($LASTEXITCODE){throw 'MeshDesk build failed'}
Write-Output $dst
