param(
    [Parameter(Mandatory = $true)]
    [string] $OutputDir
)

$ErrorActionPreference = 'Stop'
$sources = Join-Path $PSScriptRoot 'native/windows'
$framework = Join-Path $env:WINDIR 'Microsoft.NET/Framework64/v4.0.30319'
$compiler = Join-Path $framework 'csc.exe'
$wpf = Join-Path $framework 'WPF'
$facades = Join-Path $env:WINDIR 'Microsoft.NET/assembly/GAC_MSIL/System.Runtime'
$runtime = (Get-ChildItem -LiteralPath $facades -Filter System.Runtime.dll -Recurse |
    Select-Object -First 1).FullName
$metadata = Join-Path $env:WINDIR 'System32/WinMetadata'
$winrt = @('Foundation', 'Graphics', 'Storage') | ForEach-Object {
    Join-Path $metadata "Windows.$_.winmd"
}
$shared = @(
    (Join-Path $wpf 'UIAutomationClient.dll'),
    (Join-Path $wpf 'UIAutomationTypes.dll'),
    (Join-Path $wpf 'WindowsBase.dll')
)
foreach ($file in (@($compiler, $runtime) + $winrt + $shared)) {
    if (!$file -or !(Test-Path -LiteralPath $file -PathType Leaf)) {
        throw "Missing Windows observer build dependency: $file"
    }
}

$out = (New-Item -ItemType Directory -Force -Path $OutputDir).FullName
$refs = $shared | ForEach-Object { "/reference:$_" }
$winrtRefs = $winrt | ForEach-Object { "/reference:$_" }
$observer = Join-Path $out 'makc-observe-windows.exe'
& $compiler /nologo /target:exe "/out:$observer" $refs "/reference:$runtime" $winrtRefs `
    /reference:System.Web.Extensions.dll /reference:Accessibility.dll /reference:System.Windows.Forms.dll /reference:System.Drawing.dll `
    (Join-Path $sources 'Observe.cs') (Join-Path $sources 'WindowCapture.cs')
if ($LASTEXITCODE -ne 0) { throw 'Could not compile makc-observe-windows.exe' }

$fixture = Join-Path $out 'makc-observe-test.exe'
& $compiler /nologo /target:exe "/out:$fixture" $refs `
    /reference:System.Windows.Forms.dll /reference:System.Drawing.dll /reference:System.Web.Extensions.dll `
    (Join-Path $sources 'ObserveTest.cs')
if ($LASTEXITCODE -ne 0) { throw 'Could not compile makc-observe-test.exe' }
