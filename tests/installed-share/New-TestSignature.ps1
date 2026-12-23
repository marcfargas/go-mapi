#Requires -Version 5.1
<#
.SYNOPSIS
    Sign a go-mapi-shell.msix with a new self-signed certificate and export its public part.
.DESCRIPTION
    The certificate has the subject the package manifest requires. Windows trusts
    it only where Test-InstalledShare.ps1 imports the exported public part. The
    private key is deleted after signing.
#>
[CmdletBinding()]
param(
    [Parameter(Mandatory)][string]$PackagePath,
    [Parameter(Mandatory)][string]$CertificatePath
)
Set-StrictMode -Version Latest
$ErrorActionPreference = 'Stop'

$identity = Get-Content -Raw -LiteralPath (Join-Path $PSScriptRoot '..\..\src\installer\msix\identity.json') | ConvertFrom-Json
$kits = Join-Path ([Environment]::GetFolderPath('ProgramFilesX86')) 'Windows Kits\10\bin\*\x64\signtool.exe'
$signtool = Get-ChildItem -Path $kits | Sort-Object { [version]$_.Directory.Parent.Name } | Select-Object -Last 1
if (-not $signtool) { throw 'signtool.exe not found; install the Windows SDK' }

$certificate = New-SelfSignedCertificate -Type Custom -Subject $identity.publisher -KeyUsage DigitalSignature `
    -FriendlyName 'go-mapi share test' -CertStoreLocation 'Cert:\CurrentUser\My' -NotAfter (Get-Date).AddDays(1) `
    -TextExtension @('2.5.29.37={text}1.3.6.1.5.5.7.3.3', '2.5.29.19={text}')
try {
    & $signtool.FullName sign /fd SHA256 /sha1 $certificate.Thumbprint $PackagePath
    if ($LASTEXITCODE -ne 0) { throw "signtool failed with exit code $LASTEXITCODE" }
    Export-Certificate -Cert $certificate -FilePath $CertificatePath | Out-Null
} finally {
    Remove-Item -LiteralPath "Cert:\CurrentUser\My\$($certificate.Thumbprint)" -DeleteKey
}
