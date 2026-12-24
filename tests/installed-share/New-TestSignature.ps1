#Requires -Version 5.1
<#
.SYNOPSIS
    Sign a go-mapi-shell.msix with a new self-signed certificate and export its public part.
.DESCRIPTION
    The certificate has the subject the package manifest requires. Windows trusts
    it only where Test-InstalledShare.ps1 imports the exported public part. The
    key exists only in a temporary file, deleted after signing; this machine's
    certificate stores are not used.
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

$rsa = [Security.Cryptography.RSACng]::new(2048)
$subject = [Security.Cryptography.X509Certificates.X500DistinguishedName]::new($identity.publisher)
$request = [Security.Cryptography.X509Certificates.CertificateRequest]::new($subject, $rsa,
    [Security.Cryptography.HashAlgorithmName]::SHA256, [Security.Cryptography.RSASignaturePadding]::Pkcs1)
$usages = [Security.Cryptography.OidCollection]::new()
$usages.Add([Security.Cryptography.Oid]::new('1.3.6.1.5.5.7.3.3')) | Out-Null # code signing
$request.CertificateExtensions.Add([Security.Cryptography.X509Certificates.X509EnhancedKeyUsageExtension]::new($usages, $false))
$request.CertificateExtensions.Add([Security.Cryptography.X509Certificates.X509KeyUsageExtension]::new('DigitalSignature', $true))
$request.CertificateExtensions.Add([Security.Cryptography.X509Certificates.X509BasicConstraintsExtension]::new($false, $false, 0, $true))
$certificate = $request.CreateSelfSigned([DateTimeOffset]::Now.AddMinutes(-5), [DateTimeOffset]::Now.AddDays(1))

# Actions empties RUNNER_TEMP even when a job is cancelled before the finally block.
$temp = if ($env:RUNNER_TEMP) { $env:RUNNER_TEMP } else { [IO.Path]::GetTempPath() }
$pfx = Join-Path $temp "go-mapi-test-signer-$([guid]::NewGuid().ToString('N')).pfx"
$password = [guid]::NewGuid().ToString('N')
try {
    [IO.File]::WriteAllBytes($pfx, $certificate.Export('Pfx', $password))
    & $signtool.FullName sign /fd SHA256 /f $pfx /p $password $PackagePath
    if ($LASTEXITCODE -ne 0) { throw "signtool failed with exit code $LASTEXITCODE" }
    $publicPart = $ExecutionContext.SessionState.Path.GetUnresolvedProviderPathFromPSPath($CertificatePath)
    [IO.File]::WriteAllBytes($publicPart, $certificate.Export('Cert'))
} finally {
    $certificate.Dispose()
    $rsa.Dispose()
    if (Test-Path -LiteralPath $pfx) { Remove-Item -LiteralPath $pfx }
}
