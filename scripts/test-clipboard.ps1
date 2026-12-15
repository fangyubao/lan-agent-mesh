$ErrorActionPreference='Stop'
$net=Join-Path $env:WINDIR 'Microsoft.NET\Framework64\v4.0.30319'
$runner=Join-Path $env:TEMP ("mesh-clipboard-test-"+[Guid]::NewGuid().ToString('N')+'.exe')
try {
    & "$net\csc.exe" /nologo /codepage:65001 /platform:x64 "/out:$runner" "/reference:$net\WPF\WindowsBase.dll" "/reference:$net\WPF\PresentationCore.dll" "/reference:$net\WPF\PresentationFramework.dll" /reference:System.Xaml.dll /reference:System.Web.Extensions.dll "$PSScriptRoot\ClipboardTest.cs"
    if ($LASTEXITCODE) { throw 'Clipboard test build failed' }
    & $runner "$PSScriptRoot\..\dist\MeshDesk.exe"
    if ($LASTEXITCODE) { throw 'Clipboard test failed' }
} finally {
    if (Test-Path -LiteralPath $runner) { Remove-Item -LiteralPath $runner }
}
