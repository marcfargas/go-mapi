#Requires -Version 5.1
<#
.SYNOPSIS
    Build the unsigned go-mapi-shell.msix (Windows 11 Share target and Explorer menu).
.DESCRIPTION
    Sign the result before building the MSI. The signer's subject must equal
    "publisher" in identity.json, or signing fails.
#>
[CmdletBinding()]
param(
    [Parameter(Mandatory)]
    [string]$Version,
    [string]$OutputDir = (Join-Path $PSScriptRoot '..\..\..\release\msix')
)

Set-StrictMode -Version Latest
$ErrorActionPreference = 'Stop'

# Windows only replaces a registered package by a different version. The MSI
# drops the prerelease, so keep it here: edge.N is revision N, a final release
# is higher than all of its edges.
function ConvertTo-PackageVersion([string]$SemVer) {
    if ($SemVer -notmatch '^(\d+)\.(\d+)\.(\d+)(?:-edge\.(\d+))?$') {
        throw "Invalid version '$SemVer' (expected Major.Minor.Patch or Major.Minor.Patch-edge.N)"
    }
    $base = "$($Matches[1]).$($Matches[2]).$($Matches[3])"
    if (-not $Matches.ContainsKey(4)) { return "$base.65535" }
    if ([long]$Matches[4] -gt 65534) { throw "Edge number in '$SemVer' must be at most 65534" }
    return "$base.$([long]$Matches[4])"
}

function Find-MakeAppx {
    $command = Get-Command makeappx.exe -ErrorAction SilentlyContinue
    if ($command) { return $command.Source }
    $kits = Join-Path ([Environment]::GetFolderPath('ProgramFilesX86')) 'Windows Kits\10\bin\*\x64\makeappx.exe'
    $found = Get-ChildItem -Path $kits -ErrorAction SilentlyContinue | Sort-Object { [version]$_.Directory.Parent.Name } | Select-Object -Last 1
    if (-not $found) { throw 'makeappx.exe not found. Install the Windows SDK or: scoop install windows-sdk-buildtools' }
    return $found.FullName
}

$productVersion = $Version.TrimStart('v')
$identity = Get-Content -Raw -LiteralPath (Join-Path $PSScriptRoot 'identity.json') | ConvertFrom-Json
$values = @{
    NAME            = $identity.name
    PUBLISHER       = $identity.publisher
    APPLICATION_ID  = $identity.applicationId
    PACKAGE_VERSION = ConvertTo-PackageVersion $productVersion
    PRODUCT_VERSION = $productVersion
}
$manifest = [IO.File]::ReadAllText((Join-Path $PSScriptRoot 'AppxManifest.xml.in'))
foreach ($key in $values.Keys) {
    $manifest = $manifest.Replace("@$key@", [Security.SecurityElement]::Escape($values[$key]))
}

$output = [IO.Path]::GetFullPath($OutputDir)
$layout = Join-Path $output 'layout'
if (Test-Path -LiteralPath $layout) { Remove-Item -LiteralPath $layout -Recurse -Force }
New-Item -ItemType Directory -Force -Path $layout | Out-Null
[IO.File]::WriteAllText((Join-Path $layout 'AppxManifest.xml'), $manifest)
Copy-Item -LiteralPath (Join-Path $PSScriptRoot 'Assets') -Destination $layout -Recurse

$package = Join-Path $output 'go-mapi-shell.msix'
# /nv: the binaries the manifest names are in the install folder, not in the package.
& (Find-MakeAppx) pack /o /nv /d $layout /p $package
if ($LASTEXITCODE -ne 0) { throw "makeappx failed with exit code $LASTEXITCODE" }
Write-Output "Built package: $package"
