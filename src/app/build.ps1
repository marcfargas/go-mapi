# App-owned Wails production build -- Wails production build with OAuth ldflags injection.
#
# QUICK-260423-olq.
#
# Reads GOMAPI_OAUTH_CLIENT_ID and GOMAPI_OAUTH_CLIENT_SECRET from the repo-root
# `.env.local` file (gitignored) and passes them to `wails build` via
# -ldflags "-X main.oauthClientID=... -X main.oauthClientSecret=...". Without
# this injection, the Wails binary's startup guard in src/app/credentials_check.go
# fatals with "OAuth client_id missing -- build was not wired correctly".
#
# Secret hygiene:
#   - The secret value is read into a local variable and passed to the child
#     process. It is NEVER printed, logged, or written to a file we commit.
#   - On failure, error messages reference the VARIABLE NAME (not the value).
#   - If you pipe this script's stdout/stderr to a log, no secret will leak.
#
# CC / CXX override (ARM64 host compatibility):
#   On Marc's ARM64 Windows dev machine, the plain `gcc` shim points at a
#   bare-metal aarch64-none-elf toolchain that cannot produce x86_64 Windows
#   binaries. Go's cgo must therefore be told to use the triple-prefixed
#   mstorsjo clang explicitly. We set CC / CXX in this script's environment
#   (child inherits); on x86_64 hosts this is a no-op because `gcc` there
#   would already produce x86_64.

#Requires -Version 5.1
[CmdletBinding()]
param(
    [string]$Platform = 'windows/amd64',
    [string]$EnvFile  = '',
    # Opt in only for an artifact that will be distributed. A normal Wails
    # production build remains a useful local-development command.
    [switch]$Release,
    # CI keeps OAuth credentials in the process environment. Opting into this
    # source avoids materialising the values in a runner file while keeping the
    # local .env.local workflow unchanged.
    [switch]$UseEnvironmentCredentials,
    # The suite MSI consumes a distinct PE whose installed channel cannot be
    # mistaken for the per-user standalone or Store package.
    [switch]$MachineDistribution,
    # The installed application's explicit identity is a release concern. The
    # empty default preserves the existing local-development build behaviour.
    [string]$Aumid = '',
    [string]$StorePackageFamilyName = ''
    ,[string]$AdminReleaseMetadataURL = ''
    ,[string]$SourceCommit = ''
    ,[string]$OutputDirectory = ''
)

$ErrorActionPreference = 'Stop'
Set-StrictMode -Version Latest

function Test-CanonicalSemVer([string]$Value) {
    if ($Value -notmatch '^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(?:-([0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*))?(?:\+[0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*)?$') { return $false }
    if (-not [string]::IsNullOrWhiteSpace($Matches[4])) {
        foreach ($identifier in $Matches[4].Split('.')) {
            if ($identifier -match '^[0-9]+$' -and $identifier.Length -gt 1 -and $identifier.StartsWith('0')) { return $false }
        }
    }
    return $true
}

function Get-SHA256Hex([string]$Path) {
    # Do not depend on the optional Get-FileHash cmdlet. The app build is used
    # by both Windows PowerShell and PowerShell 7 in CI and on customer build
    # hosts, while this .NET API is available in both supported shells.
    $stream = [System.IO.File]::OpenRead($Path)
    try {
        $hash = [System.Security.Cryptography.SHA256]::Create().ComputeHash($stream)
        return ([System.BitConverter]::ToString($hash) -replace '-', '').ToLowerInvariant()
    } finally {
        $stream.Dispose()
    }
}
# Resolve script directory manually. $PSScriptRoot is unreliable inside param
# default expressions in PS 5.1; compute it here instead.
$ScriptDir = Split-Path -Parent $MyInvocation.MyCommand.Definition
if ([string]::IsNullOrEmpty($EnvFile)) {
    $EnvFile = Join-Path $ScriptDir '..\..\.env.local'
}

# 1) Load OAuth credentials from either the local env file or the explicitly
# requested process environment. The latter is for CI only and never writes
# secrets to disk.
$required = @('GOMAPI_OAUTH_CLIENT_ID', 'GOMAPI_OAUTH_CLIENT_SECRET')
$values   = @{}

if ($UseEnvironmentCredentials) {
    foreach ($key in $required) {
        $values[$key] = [Environment]::GetEnvironmentVariable($key)
    }
} else {
    $EnvFile = [System.IO.Path]::GetFullPath($EnvFile)
    if (-not (Test-Path -LiteralPath $EnvFile)) {
        Write-Error "Missing env file: $EnvFile. Create it with GOMAPI_OAUTH_CLIENT_ID=... and GOMAPI_OAUTH_CLIENT_SECRET=... (gitignored)."
        exit 1
    }

    foreach ($line in [System.IO.File]::ReadAllLines($EnvFile)) {
        $trimmed = $line.Trim()
        if ($trimmed -eq '' -or $trimmed.StartsWith('#')) { continue }
        $eq = $trimmed.IndexOf('=')
        if ($eq -lt 1) { continue }
        $k = $trimmed.Substring(0, $eq).Trim()
        $v = $trimmed.Substring($eq + 1)
        # Strip surrounding quotes if present -- tolerate both shapes
        if (($v.StartsWith('"') -and $v.EndsWith('"')) -or
            ($v.StartsWith("'") -and $v.EndsWith("'"))) {
            $v = $v.Substring(1, $v.Length - 2)
        }
        $values[$k] = $v
    }
}

$missing = $required | Where-Object { -not $values.ContainsKey($_) -or [string]::IsNullOrEmpty($values[$_]) }
if ($missing) {
    Write-Error "Missing required variable(s) in $EnvFile : $($missing -join ', ')"
    exit 1
}

# 2) Resolve the app solely through the checked-in component manifest. This
# prevents a release command from drifting to an independent npm version or a
# machine component input.
$RepoRoot = [System.IO.Path]::GetFullPath((Join-Path $ScriptDir '../..'))
if ($Release) {
    # Wails prefers existing local assets in these paths when packaging PE
    # resources. Require a clean start before staging the app icon and
    # generating the remaining resources with the pinned Wails version.
    foreach ($relative in @('src/app/build/appicon.png', 'src/app/build/windows/icon.ico', 'src/app/build/windows/wails.exe.manifest')) {
        if (Test-Path -LiteralPath (Join-Path $RepoRoot $relative)) {
            throw "Release build input must be absent before Wails generation: $relative"
        }
    }
}
# The source may be a subdirectory of a Git checkout. Use the checkout's commit
# only if that commit contains this script here: an archive unpacked inside an
# unrelated checkout must still state its own commit.
function Test-CommittedSource {
    if (-not (Get-Command git -CommandType Application -ErrorAction SilentlyContinue)) { return $false }
    # Windows PowerShell turns redirected native stderr into error records.
    $ErrorActionPreference = 'Continue'
    & git -C $RepoRoot rev-parse --verify --quiet 'HEAD:./src/app/build.ps1' *> $null
    return $LASTEXITCODE -eq 0
}
if ((Test-Path -LiteralPath (Join-Path $RepoRoot '.git')) -or (Test-CommittedSource)) {
    $actualSourceCommit = ((& git -C $RepoRoot rev-parse HEAD) -join '').Trim().ToLowerInvariant()
    if ($LASTEXITCODE -ne 0 -or $actualSourceCommit -notmatch '^[0-9a-f]{40}$') { throw 'Build requires a Git source commit' }
    if ($SourceCommit -and $SourceCommit.ToLowerInvariant() -ne $actualSourceCommit) { throw 'Requested source commit differs from checkout' }
    $sourceCommit = $actualSourceCommit
} else {
    if ($SourceCommit -notmatch '^[0-9a-fA-F]{40}$') { throw 'Archived source build requires its verified source commit' }
    $sourceCommit = $SourceCommit.ToLowerInvariant()
}
$ManifestPath = Join-Path $RepoRoot 'components.json'
if (-not (Test-Path -LiteralPath $ManifestPath)) { throw "Missing component manifest: $ManifestPath" }
$manifest = Get-Content -LiteralPath $ManifestPath -Raw | ConvertFrom-Json
$app = $manifest.components.app
if ($null -eq $app -or $app.path -ne 'src/app' -or $app.artifact -ne 'go-mapi.exe' -or $app.versionFile -ne 'src/app/VERSION') {
    throw 'components.json app record must declare src/app, go-mapi.exe, and src/app/VERSION'
}
if ($manifest.schemaVersion -ne 2 -or $app.requires.component -ne 'interceptor' -or [string]::IsNullOrWhiteSpace($app.requires.minInclusive)) {
    throw 'components.json app record must declare a strict interceptor requirement'
}
$maxExclusiveProperty = @($app.requires.PSObject.Properties | Where-Object { $_.Name -eq 'maxExclusive' })
$RequiredInterceptorMax = if ($maxExclusiveProperty.Count -eq 0 -or $null -eq $maxExclusiveProperty[0].Value) { '' } else { [string]$maxExclusiveProperty[0].Value }
$VersionFile = Join-Path $RepoRoot $app.versionFile
$AppVersion = '0.0.0-dev'
if (Test-Path -LiteralPath $VersionFile) { $AppVersion = ([System.IO.File]::ReadAllText($VersionFile)).Trim() }

# Do not infer "release" from Wails' production build mode: developers use
# that mode routinely to get a locally runnable executable. Release callers
# must say so explicitly, which makes the version gate both intentional and
# testable. A missing/empty VERSION takes the same fallback value and is thus
# rejected here as well.
if ($Release -and (-not (Test-CanonicalSemVer $AppVersion) -or $AppVersion -eq '0.0.0-dev')) {
    Write-Error "Release builds require a non-development src/app/VERSION; refusing to package $AppVersion."
    exit 1
}
if ([string]::IsNullOrWhiteSpace($AdminReleaseMetadataURL)) { $AdminReleaseMetadataURL = [Environment]::GetEnvironmentVariable('GOMAPI_ADMIN_RELEASE_METADATA_URL') }
if ($Release -or -not [string]::IsNullOrWhiteSpace($AdminReleaseMetadataURL)) {
    $metadataOrigin = $null
    if (-not [Uri]::TryCreate($AdminReleaseMetadataURL, [UriKind]::Absolute, [ref]$metadataOrigin) -or
        $metadataOrigin.Scheme -cne 'https' -or -not $metadataOrigin.Host -or
        $metadataOrigin.AbsolutePath -cne '/' -or $metadataOrigin.UserInfo -or
        $metadataOrigin.Query -or $metadataOrigin.Fragment -or $AdminReleaseMetadataURL -cne $AdminReleaseMetadataURL.Trim()) {
        throw 'Release builds require a bare HTTPS System metadata origin, without path, credentials, query or fragment'
    }
}
if (-not (Test-CanonicalSemVer ([string]$app.requires.minInclusive)) -or
    (-not [string]::IsNullOrWhiteSpace($RequiredInterceptorMax) -and -not (Test-CanonicalSemVer $RequiredInterceptorMax))) {
    throw 'components.json app counterpart bounds must be canonical SemVer'
}

# 3) Build ldflags string. Values are passed to wails via the arg array so
# cmd.exe never re-parses them. We never echo OAuth values.
$ldflags = @(
    "-X `"main.Version=$AppVersion`"",
    "-X `"main.RequiredInterceptorMin=$($app.requires.minInclusive)`"",
    "-X `"main.RequiredInterceptorMax=$RequiredInterceptorMax`"",
    "-X `"main.oauthClientID=$($values['GOMAPI_OAUTH_CLIENT_ID'])`"",
    "-X `"main.oauthClientSecret=$($values['GOMAPI_OAUTH_CLIENT_SECRET'])`""
)
if ($MachineDistribution) {
    $ldflags += '-X "main.AppDistribution=machine"'
}
if ([string]::IsNullOrWhiteSpace($StorePackageFamilyName)) {
    $StorePackageFamilyName = [Environment]::GetEnvironmentVariable('GOMAPI_STORE_PACKAGE_FAMILY_NAME')
}
if (-not [string]::IsNullOrWhiteSpace($StorePackageFamilyName)) {
    if ($StorePackageFamilyName -notmatch '^[A-Za-z0-9._-]+$') { throw 'Invalid Store package family name' }
    $ldflags += "-X `"main.StorePackageFamilyName=$StorePackageFamilyName`""
}
if (-not [string]::IsNullOrWhiteSpace($Aumid)) {
    $ldflags += "-X `"main.aumidOverride=$Aumid`""
}
if (-not [string]::IsNullOrWhiteSpace($AdminReleaseMetadataURL)) { $ldflags += "-X `"main.AdminReleaseMetadataURL=$AdminReleaseMetadataURL`"" }
$ldflags = $ldflags -join ' '

# Existing outputs are owned only when their manifest verifies against their own
# recorded version, distribution, source and exact bytes. The next build may
# target a different VERSION or even a newer checkout.
function Assert-OwnedOutput([string]$Directory) {
    $manifestPath = Join-Path $Directory 'app-artifacts.json'
    $existing = @(Get-ChildItem -LiteralPath $Directory -File -ErrorAction SilentlyContinue |
        Where-Object { $_.Name -in @('go-mapi.exe','go-mapi-machine.exe') })
    if (-not (Test-Path -LiteralPath $manifestPath -PathType Leaf)) {
        if ($existing.Count -gt 0) { throw "Unowned app executable in $Directory" }
        return ''
    }
    $old = Get-Content -LiteralPath $manifestPath -Raw | ConvertFrom-Json
    $oldName = [string]$old.artifact.filename
    $oldDistribution = if ($old.PSObject.Properties.Name -contains 'distribution') { [string]$old.distribution } else { 'standalone' }
    if ($old.schema -cne 'go-mapi-app-artifacts-v2' -or $old.component -cne 'app' -or
        $old.version -ne $old.artifact.peProductVersion -or [string]::IsNullOrWhiteSpace($old.version) -or
        $old.source.commit -cnotmatch '^[a-f0-9]{40}$' -or
        ($oldDistribution -eq 'machine' -and $oldName -cne 'go-mapi-machine.exe') -or
        ($oldDistribution -eq 'standalone' -and $oldName -cne 'go-mapi.exe') -or
        $oldDistribution -notin @('standalone','machine') -or
        $old.build.command -notin @('scripts/build-wails.ps1','scripts/build-wails.ps1 -Release',
            'scripts/build-wails.ps1 -Release -MachineDistribution -UseEnvironmentCredentials',
            'just build-user','just build-user-release','just build-user-machine') -or
        $existing.Count -ne 1 -or $existing[0].Name -cne $oldName -or
        (Get-SHA256Hex $existing[0].FullName) -cne $old.artifact.sha256) {
        throw "Invalid or unrelated app output in $Directory"
    }
    return $oldName
}
$appDir = $ScriptDir
function Get-CanonicalDirectory([string]$Path) {
    $full = [IO.Path]::GetFullPath($Path)
    $root = [IO.Path]::GetPathRoot($full)
    if ($full -eq $root) { return $full }
    return $full.TrimEnd([char[]]@([IO.Path]::DirectorySeparatorChar, [IO.Path]::AltDirectorySeparatorChar))
}
$defaultDir = Get-CanonicalDirectory (Join-Path $appDir 'build\bin')
$targetDir = if ($OutputDirectory) { Get-CanonicalDirectory $OutputDirectory } else { $defaultDir }
$targetName = if ($MachineDistribution) { 'go-mapi-machine.exe' } else { 'go-mapi.exe' }
$oldName = Assert-OwnedOutput $targetDir
$explicitOutput = $targetDir -ine $defaultDir
$stage = Join-Path ([IO.Path]::GetTempPath()) ('go-mapi-wails-' + [Guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Path $stage | Out-Null
$windowsBuildDir = Join-Path $appDir 'build\windows'
$versionInfoPath = Join-Path $windowsBuildDir 'info.json'
$appIcon = Join-Path $appDir 'build\appicon.png'
$windowsIcon = Join-Path $windowsBuildDir 'icon.ico'
$tracked = @($versionInfoPath, $appIcon, $windowsIcon, (Join-Path $windowsBuildDir 'wails.exe.manifest'))
$original = @{}
foreach ($path in $tracked) {
    $original[$path] = if (Test-Path -LiteralPath $path -PathType Leaf) { [IO.File]::ReadAllBytes($path) } else { $null }
}
$oldCC = [Environment]::GetEnvironmentVariable('CC')
$oldCXX = [Environment]::GetEnvironmentVariable('CXX')
$defaultFiles = @{}
foreach ($name in @('go-mapi.exe','app-artifacts.json')) {
    $path = Join-Path $defaultDir $name
    if (Test-Path -LiteralPath $path -PathType Leaf) {
        $backup = Join-Path $stage ('default-' + $name)
        Copy-Item -LiteralPath $path -Destination $backup
        $defaultFiles[$path] = $backup
    } else { $defaultFiles[$path] = $null }
}
$committed = $false
try {
    $ccCandidate = Get-Command 'x86_64-w64-mingw32-clang' -ErrorAction SilentlyContinue
    $cxxCandidate = Get-Command 'x86_64-w64-mingw32-clang++' -ErrorAction SilentlyContinue
    if ($ccCandidate) { $env:CC = $ccCandidate.Source }
    if ($cxxCandidate) { $env:CXX = $cxxCandidate.Source }
    $fixedVersion = '0.0.0.0'
    if ($AppVersion -match '^(\d+)\.(\d+)\.(\d+)(?:[.-].*)?$') {
        $fixedVersion = "$($Matches[1]).$($Matches[2]).$($Matches[3]).0"
    } elseif ($Release) { throw "Release app version must begin major.minor.patch: $AppVersion" }
    $versionInfo = [ordered]@{
        fixed = [ordered]@{ file_version = $fixedVersion; product_version = $fixedVersion }
        info = [ordered]@{ '0000' = [ordered]@{
            ProductVersion = $AppVersion; FileVersion = $AppVersion; CompanyName = 'Marc Fargas'
            FileDescription = 'go-mapi'; ProductName = 'go-mapi'
        } }
    }
    New-Item -ItemType Directory -Force -Path $windowsBuildDir, $defaultDir | Out-Null
    Copy-Item -LiteralPath (Join-Path $appDir 'assets/appicon.png') -Destination $appIcon -Force
    if (Test-Path -LiteralPath $windowsIcon -PathType Leaf) { Remove-Item -LiteralPath $windowsIcon -Force }
    $versionInfo | ConvertTo-Json -Depth 10 | Set-Content -LiteralPath $versionInfoPath -NoNewline -Encoding ascii
    # Require a fresh Wails output, even when an earlier valid pair exists.
    Remove-Item -LiteralPath (Join-Path $defaultDir 'go-mapi.exe') -Force -ErrorAction SilentlyContinue
    Push-Location $appDir
    try {
        Write-Host "[build-wails] Platform: $Platform"
        Write-Host "[build-wails] Version:  $AppVersion"
        Write-Host "[build-wails] CC:       $(if ($env:CC) { $env:CC } else { '(default)' })"
        Write-Host "[build-wails] CXX:      $(if ($env:CXX) { $env:CXX } else { '(default)' })"
        Write-Host '[build-wails] ldflags:  (oauth vars set -- values redacted)'
        $previousErrorActionPreference = $ErrorActionPreference
        $ErrorActionPreference = 'Continue'
        try {
            & wails build -v 0 -skipbindings -nosyncgomod -m -platform $Platform -ldflags $ldflags 2>&1 | ForEach-Object {
                $line = [string]$_
                foreach ($protected in @($values['GOMAPI_OAUTH_CLIENT_ID'], $values['GOMAPI_OAUTH_CLIENT_SECRET'])) {
                    if (-not [string]::IsNullOrEmpty($protected)) { $line = $line.Replace($protected, '[REDACTED]') }
                }
                Write-Host $line
            }
            $rc = $LASTEXITCODE
        } finally { $ErrorActionPreference = $previousErrorActionPreference }
        if ($rc -ne 0) { throw "wails build exited with code $rc" }
    } finally { Pop-Location }
    $built = Join-Path $defaultDir 'go-mapi.exe'
    if (-not (Test-Path -LiteralPath $built -PathType Leaf)) { throw "Wails did not produce $built" }
    $stagedExe = Join-Path $stage $targetName
    Copy-Item -LiteralPath $built -Destination $stagedExe
    $artifactPath = $stagedExe
    $artifactName = $targetName
    # Binding generation can update checked-in frontend files.  The manifest
    # must describe the bytes that actually produced the executable, rather
    # than the pre-build tree if Wails changed a source input along the way.
    $artifactManifest = [ordered]@{
        schema = 'go-mapi-app-artifacts-v2'
        component = 'app'
        version = $AppVersion
        queueProtocol = $app.queueProtocol
        requires = [ordered]@{
            component = [string]$app.requires.component
            minInclusive = [string]$app.requires.minInclusive
        }
        artifact = [ordered]@{
            filename = $artifactName
            sha256 = Get-SHA256Hex $artifactPath
            peProductVersion = $AppVersion
        }
        source = [ordered]@{ commit = $sourceCommit }
        build = [ordered]@{
            command = if ($MachineDistribution -and $Release -and $UseEnvironmentCredentials) { 'just build-user-machine' } elseif ($Release) { 'just build-user-release' } else { 'just build-user' }
            go = ((& go version) -join ' ').Trim()
            wails = ((& wails version) -join ' ').Trim()
            node = ((& node --version) -join ' ').Trim()
            npm = ((& npm --version) -join ' ').Trim()
        }
    }
    if ($MachineDistribution) { $artifactManifest['distribution'] = 'machine' }
    if (-not [string]::IsNullOrWhiteSpace($RequiredInterceptorMax)) {
        $artifactManifest.requires['maxExclusive'] = $RequiredInterceptorMax
    }
    $artifactManifestJson = $artifactManifest | ConvertTo-Json -Depth 8
    $stagedManifest = Join-Path $stage 'app-artifacts.json'
    [IO.File]::WriteAllText($stagedManifest, $artifactManifestJson, [Text.UTF8Encoding]::new($false))
    if (-not (Test-Path -LiteralPath $targetDir)) { New-Item -ItemType Directory -Force -Path $targetDir | Out-Null }
    $targetExe = Join-Path $targetDir $targetName
    $targetManifest = Join-Path $targetDir 'app-artifacts.json'
    # Keep a bounded backup until both files have been committed.
    $restore = @{}
    foreach ($path in @($targetExe,$targetManifest)) {
        if (Test-Path -LiteralPath $path -PathType Leaf) {
            $backup = Join-Path $stage ('target-' + [IO.Path]::GetFileName($path))
            Copy-Item -LiteralPath $path -Destination $backup
            $restore[$path] = $backup
        } else { $restore[$path] = $null }
    }
    try {
        Copy-Item -LiteralPath $stagedExe -Destination $targetExe -Force
        Copy-Item -LiteralPath $stagedManifest -Destination $targetManifest -Force
        if ($oldName -and $oldName -cne $targetName) {
            Remove-Item -LiteralPath (Join-Path $targetDir $oldName) -Force
        } elseif ($MachineDistribution -and -not $explicitOutput) {
            # Wails always writes this scratch EXE in the default directory.
            Remove-Item -LiteralPath $built -Force
        }
        $committed = $true
    } finally {
        if (-not $committed) {
            foreach ($path in $restore.Keys) {
                if ($restore[$path]) { Copy-Item -LiteralPath $restore[$path] -Destination $path -Force }
                else { Remove-Item -LiteralPath $path -Force -ErrorAction SilentlyContinue }
            }
        }
    }
} finally {
    foreach ($path in $tracked) {
        if ($null -ne $original[$path]) { [IO.File]::WriteAllBytes($path, $original[$path]) }
        else { Remove-Item -LiteralPath $path -Force -ErrorAction SilentlyContinue }
    }
    [Environment]::SetEnvironmentVariable('CC', $oldCC)
    [Environment]::SetEnvironmentVariable('CXX', $oldCXX)
    if ($explicitOutput -or -not $committed) {
        foreach ($path in $defaultFiles.Keys) {
            if ($defaultFiles[$path]) { Copy-Item -LiteralPath $defaultFiles[$path] -Destination $path -Force }
            else { Remove-Item -LiteralPath $path -Force -ErrorAction SilentlyContinue }
        }
    }
    Remove-Item -LiteralPath $stage -Recurse -Force -ErrorAction SilentlyContinue
}
