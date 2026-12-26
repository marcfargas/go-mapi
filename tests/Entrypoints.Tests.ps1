# Exercise the actual Just process boundary with inert component implementations.
$ErrorActionPreference = 'Stop'
$repo = Split-Path -Parent $PSScriptRoot
$fixture = Join-Path ([IO.Path]::GetTempPath()) ('gomapi-entrypoints-' + [guid]::NewGuid().ToString('N'))
$marker = $env:GOMAPI_SANDBOX
function FailureExit([scriptblock]$Action) {
    # Windows PowerShell turns redirected native stderr into error records.
    $ErrorActionPreference='Continue'
    & $Action *> $null
    return $LASTEXITCODE
}
try {
    New-Item -ItemType Directory -Path (Join-Path $fixture 'distribution/signing'),(Join-Path $fixture 'src/app'),(Join-Path $fixture 'src/interceptor') -Force | Out-Null
    Copy-Item -LiteralPath (Join-Path $repo 'Justfile') -Destination $fixture
    $signing = @'
param([string]$Mode,[string]$StatePath,[string[]]$SignedFiles)
@{mode=$Mode;state=$StatePath;files=@($SignedFiles)} | ConvertTo-Json -Compress
'@
    $registration = @'
param([string]$ExePath,[switch]$Force)
@{path=$ExePath;force=[bool]$Force} | ConvertTo-Json -Compress
'@
    Set-Content -LiteralPath (Join-Path $fixture 'distribution/signing/azure-test-trust.ps1') -Value $signing
    Set-Content -LiteralPath (Join-Path $fixture 'src/app/register-dev-aumid.ps1') -Value $registration
    Set-Content -LiteralPath (Join-Path $fixture 'src/interceptor/build.ps1') -Value 'exit 0'
    # This marker reaches only the inert temporary implementations above.
    $env:GOMAPI_SANDBOX = '1'
    $justfile = Join-Path $fixture 'Justfile'
    $raw = & just --justfile $justfile azure-test-trust Prepare 'state path.json' 'first image.exe' 'second image.dll'
    if ($LASTEXITCODE -ne 0) { throw 'Signing entrypoint failed' }
    $result = $raw | ConvertFrom-Json
    if ($result.mode -cne 'Prepare' -or $result.state -cne 'state path.json' -or ($result.files -join '|') -cne 'first image.exe|second image.dll') { throw 'Signing entrypoint lost array boundaries' }
    $raw = & just --justfile $justfile azure-test-trust Cleanup 'state path.json'
    if ($LASTEXITCODE -ne 0 -or @(($raw | ConvertFrom-Json).files | Where-Object { $null -ne $_ }).Count) { throw 'Cleanup requires no signed files' }
    $raw = & just --justfile $justfile register-dev-aumid -ExePath 'app path.exe' -Force
    if ($LASTEXITCODE -ne 0) { throw 'Registration entrypoint failed' }
    $result = $raw | ConvertFrom-Json
    if ($result.path -cne 'app path.exe' -or !$result.force) { throw 'Registration entrypoint lost overrides' }
    Add-Content -LiteralPath (Join-Path $fixture 'distribution/signing/azure-test-trust.ps1') -Value "throw 'inert failure'"
    $code=FailureExit { & just --justfile $justfile azure-test-trust Prepare 'state path.json' 'image.exe' }
    if ($code -eq 0) { throw 'Signing entrypoint swallowed component failure' }
    $code=FailureExit { & just --justfile $justfile test-system x64 Release }
    if ($code -ne 0) { throw 'Machine-changing command failed in a disposable guest' }
    $oldActions = $env:GITHUB_ACTIONS; $oldAct = $env:ACT
    try {
        $env:GOMAPI_SANDBOX = $null; $env:GITHUB_ACTIONS = 'true'; $env:ACT = 'true'
        $code=FailureExit { & just --justfile $justfile test-system x64 Release }
        if ($code -eq 0) { throw 'Machine-changing command accepted a local act runner' }
    } finally { $env:GITHUB_ACTIONS = $oldActions; $env:ACT = $oldAct }
    'Just argument and failure contracts passed'
} finally {
    $env:GOMAPI_SANDBOX = $marker
    if ([IO.Path]::GetFullPath($fixture).StartsWith([IO.Path]::GetFullPath([IO.Path]::GetTempPath()),[StringComparison]::OrdinalIgnoreCase)) { Remove-Item -LiteralPath $fixture -Recurse -Force }
}
