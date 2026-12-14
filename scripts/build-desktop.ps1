$ErrorActionPreference='Stop'
$net=Join-Path $env:WINDIR 'Microsoft.NET\Framework64\v4.0.30319'
$dst=Join-Path $PSScriptRoot '..\dist\MeshDesk.exe'
& "$net\csc.exe" /nologo /target:winexe /platform:x64 /optimize+ /codepage:65001 "/out:$dst" "/reference:$net\WPF\WindowsBase.dll" "/reference:$net\WPF\PresentationCore.dll" "/reference:$net\WPF\PresentationFramework.dll" /reference:System.Xaml.dll /reference:System.Web.Extensions.dll "$PSScriptRoot\..\desktop\MeshDesk.cs"
if($LASTEXITCODE){throw 'MeshDesk build failed'}
Write-Output $dst
