#Requires -Version 5.1
<#
.SYNOPSIS
    Build the single machine-wide go-mapi WiX v4 MSI (go-mapi-<ver>-x64.msi).
#>
[CmdletBinding()]
param(
    [Parameter(Mandatory)]
    [string]$Version,
    [Parameter(Mandatory)]
    [string]$AppExePath,
    [Parameter(Mandatory)]
    [string]$X64DllPath,
    [Parameter(Mandatory)]
    [string]$X86DllPath,
    [Parameter(Mandatory)]
    [string]$Arm64DllPath,
    [Parameter(Mandatory)]
    [string]$ShareExePath,
    [Parameter(Mandatory)]
    [string]$ShellDllPath,
    # Signed go-mapi-shell.msix from ..\msix\build.ps1, built for the same version.
    [Parameter(Mandatory)]
    [string]$ShellPackagePath,
    [string]$OutputDir = (Join-Path $PSScriptRoot '..\..\..\release\msi')
)

Set-StrictMode -Version Latest
$ErrorActionPreference = 'Stop'

function ConvertTo-MsiVersion([string]$SemVer) {
    $clean = $SemVer.TrimStart('v')
    if ($clean -notmatch '^(\d+)\.(\d+)\.(\d+)') {
        throw "Invalid SemVer '$SemVer' (expected Major.Minor.Patch)"
    }
    return "$($Matches[1]).$($Matches[2]).$($Matches[3]).0"
}

foreach ($p in @($AppExePath, $X64DllPath, $X86DllPath, $Arm64DllPath, $ShareExePath, $ShellDllPath, $ShellPackagePath)) {
    if (-not (Test-Path -LiteralPath $p -PathType Leaf)) {
        throw "Required payload missing: $p"
    }
}

$msiVersion = ConvertTo-MsiVersion $Version
$cleanVersion = $Version.TrimStart('v')
$outputName = "go-mapi-$cleanVersion-x64"
$resolvedOut = [System.IO.Path]::GetFullPath($OutputDir)
New-Item -ItemType Directory -Force -Path $resolvedOut | Out-Null

$msixDir = Join-Path $PSScriptRoot '..\msix'
$shellIdentity = Get-Content -Raw -LiteralPath (Join-Path $msixDir 'identity.json') | ConvertFrom-Json

$wixproj = Join-Path $PSScriptRoot 'GoMapi.wixproj'
$args = @(
    'build', $wixproj,
    '-c', 'Release',
    '--no-incremental',
    "-p:OutputName=$outputName",
    "-p:MsiProductVersion=$msiVersion",
    "-p:ProductVersion=$cleanVersion",
    "-p:SourceAppExe=$([System.IO.Path]::GetFullPath($AppExePath))",
    "-p:SourceX64=$([System.IO.Path]::GetFullPath($X64DllPath))",
    "-p:SourceX86=$([System.IO.Path]::GetFullPath($X86DllPath))",
    "-p:SourceArm64=$([System.IO.Path]::GetFullPath($Arm64DllPath))",
    "-p:SourceShareExe=$([System.IO.Path]::GetFullPath($ShareExePath))",
    "-p:SourceShellDll=$([System.IO.Path]::GetFullPath($ShellDllPath))",
    "-p:SourceShellPackage=$([System.IO.Path]::GetFullPath($ShellPackagePath))",
    "-p:SourceShellAssets=$([System.IO.Path]::GetFullPath((Join-Path $msixDir 'Assets')))",
    "-p:ShellPackageName=$($shellIdentity.name)",
    "-p:ShellPublisherId=$($shellIdentity.publisherId)",
    "-p:OutDir=$resolvedOut\"
)

& dotnet @args
if ($LASTEXITCODE -ne 0) {
    throw "dotnet build GoMapi.wixproj failed with exit code $LASTEXITCODE"
}

$msiPath = Join-Path $resolvedOut "$outputName.msi"
if (-not (Test-Path -LiteralPath $msiPath -PathType Leaf)) {
    throw "Expected MSI output missing: $msiPath"
}
Write-Output "Built MSI: $msiPath"
