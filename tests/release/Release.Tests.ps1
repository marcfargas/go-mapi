#Requires -Version 7.0
# Runs the release workflow's own tag and manifest steps on an inert MSI, and reads the
# version that the shell package build writes. Nothing is signed, installed or published.
$ErrorActionPreference = 'Stop'
$repo = [IO.Path]::GetFullPath((Join-Path $PSScriptRoot '../..'))
$fixture = Join-Path ([IO.Path]::GetTempPath()) ('go-mapi-release-' + [guid]::NewGuid().ToString('N'))
$workflow = (Get-Content -LiteralPath (Join-Path $repo '.github/workflows/release.yml') -Raw) -replace "`r`n", "`n"
$oldOutput = $env:GITHUB_OUTPUT
function Assert([bool]$Condition, [string]$Message) { if (!$Condition) { throw $Message } }
function RunStep([string]$Name, [hashtable]$Values) {
    $step = [regex]::Match($workflow, '(?m)^      - name: ' + [regex]::Escape($Name) + '\n(?:        .*\n)*?        run: \|\n(?<script>(?:(?:          .*)?\n)+)')
    Assert $step.Success "Release workflow step is missing: $Name"
    $script = $step.Groups['script'].Value
    foreach ($key in $Values.Keys) { $script = $script.Replace('${{ ' + $key + ' }}', $Values[$key]) }
    Assert (!$script.Contains('${{')) "Release workflow step has an input this test does not supply: $Name"
    & ([scriptblock]::Create($script))
}
function ResolveTag([string]$Tag, [string]$Prerelease = 'false') {
    $env:GITHUB_OUTPUT = Join-Path $fixture 'github-output.txt'
    Set-Content -LiteralPath $env:GITHUB_OUTPUT -Value $null
    RunStep 'Validate tag' @{ 'inputs.tag' = $Tag; 'inputs.prerelease' = $Prerelease }
    return (Get-Content -LiteralPath $env:GITHUB_OUTPUT -Raw | ConvertFrom-StringData)
}
function Refuses([scriptblock]$Action, [string]$Expected, [string]$Message) {
    $failure = ''
    try { & $Action | Out-Null } catch { $failure = $_.Exception.Message }
    Assert ($failure -match $Expected) "${Message}: '$failure'"
}
# build.ps1 writes the package manifest before it needs makeappx, which not every host has.
function ShellPackageVersion([string]$Version) {
    $output = Join-Path $fixture "msix-$Version"
    $failure = ''
    try { & (Join-Path $repo 'src/installer/msix/build.ps1') -Version $Version -OutputDir $output *> $null } catch { $failure = $_.Exception.Message }
    $manifest = Join-Path $output 'layout/AppxManifest.xml'
    Assert (Test-Path -LiteralPath $manifest) "Shell package build wrote no manifest for ${Version}: $failure"
    return [version]([xml](Get-Content -LiteralPath $manifest -Raw)).Package.Identity.Version
}
try {
    New-Item -ItemType Directory -Path $fixture | Out-Null

    $stable = ResolveTag 'v4.2.0'
    Assert ($stable.version -ceq '4.2.0' -and $stable.is_prerelease -ceq 'false' -and $stable.manifest_name -ceq 'latest.yml') 'Stable tag does not select the stable channel'
    $edge = ResolveTag 'v4.2.0-edge.3'
    Assert ($edge.version -ceq '4.2.0-edge.3' -and $edge.is_prerelease -ceq 'true' -and $edge.manifest_name -ceq 'edge.yml') 'Edge tag does not select the edge channel'
    Refuses { ResolveTag '4.2.0' } 'Invalid release tag' 'Tag without v was accepted'
    Refuses { ResolveTag 'v4.2.0-beta.1' } 'must match' 'Prerelease outside the edge channel was accepted'
    Refuses { ResolveTag 'v4.2.0' 'true' } 'must match' 'Stable version was accepted as a prerelease'

    $msiDirectory = Join-Path $fixture 'release/msi'
    New-Item -ItemType Directory -Path $msiDirectory -Force | Out-Null
    $script:signature = [pscustomobject]@{ Status = 'Valid'; TimeStamperCertificate = 'inert' }
    function Get-AuthenticodeSignature { return $script:signature }
    Push-Location $fixture
    try {
        foreach ($release in @($stable, $edge)) {
            $name = "go-mapi-$($release.version)-x64.msi"
            $package = Join-Path $msiDirectory $name
            Set-Content -LiteralPath $package -Value "inert $($release.version)"
            $values = @{}
            foreach ($key in @('version', 'tag', 'manifest_name')) { $values["steps.meta.outputs.$key"] = $release[$key] }
            RunStep 'Verify MSI signature, generate update manifest and SHA256SUMS.txt' $values
            $hash = (Get-FileHash -LiteralPath $package -Algorithm SHA256).Hash.ToLowerInvariant()
            Assert ((Get-Content -LiteralPath (Join-Path $msiDirectory 'SHA256SUMS.txt') -Raw).Trim() -ceq "$hash  $name") 'Checksum file does not match the MSI'
            $manifest = @{}
            foreach ($line in Get-Content -LiteralPath (Join-Path $msiDirectory $release.manifest_name)) { $key, $value = $line -split ': ', 2; $manifest[$key] = $value }
            Assert ($manifest.schema -ceq 'go-mapi-update-v1' -and $manifest.version -ceq $release.version -and $manifest.path -ceq $name -and
                $manifest.sha256 -ceq $hash -and $manifest.sizeBytes -ceq [string](Get-Item -LiteralPath $package).Length -and
                $manifest.msiUrl.EndsWith("/$name") -and $manifest.releaseNotesUrl.EndsWith("/$($release.tag)")) "Update manifest does not describe the MSI: $($release.version)"
        }
        foreach ($invalid in @(@('Valid', $null), @('HashMismatch', 'inert'))) {
            $script:signature = [pscustomobject]@{ Status = $invalid[0]; TimeStamperCertificate = $invalid[1] }
            Refuses { RunStep 'Verify MSI signature, generate update manifest and SHA256SUMS.txt' $values } 'Invalid timestamped signature' 'MSI without a valid timestamped signature was accepted'
        }
    } finally { Pop-Location }

    # Windows replaces a registered package only by a different version.
    $versions = @('4.2.0-edge.3', '4.2.0-edge.4', '4.2.0', '4.2.1-edge.1' | ForEach-Object { ShellPackageVersion $_ })
    Assert (($versions -join ' ') -ceq '4.2.0.3 4.2.0.4 4.2.0.65535 4.2.1.1') "Shell package versions changed: $($versions -join ' ')"

    'Release tag, update manifest and shell package version contracts passed'
} finally {
    $env:GITHUB_OUTPUT = $oldOutput
    if (Test-Path -LiteralPath $fixture) { Remove-Item -LiteralPath $fixture -Recurse -Force }
}
