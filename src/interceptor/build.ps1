# build.ps1
# Build script for go-mapi interceptor using mingw-mstorsjo-llvm-ucrt
# (triple-prefixed clang driver — x86_64-w64-mingw32-clang[++] or
#  i686-w64-mingw32-clang[++]).
#
# Usage: .\build.ps1 [-Arch x64|x86] [-Config Release] [-Tests] [-Clean]
#
# Why triple-prefixed clang (QUICK-260423-ntu T3a):
#   The host machine is Windows on ARM64. The scoop-installed `gcc.exe`
#   shim points at gcc-aarch64-none-elf (bare-metal ARM ELF cross-compiler),
#   which is unusable for Windows DLL builds. mingw-mstorsjo-llvm-ucrt
#   ships a multi-target clang driver that emits both x86_64 and i686
#   mingw32 PE binaries with a single toolchain install — no winlibs
#   fallback needed.

param(
    [ValidateSet("x64", "x86", "arm64")]
    [string]$Arch = "x64",
    [ValidateSet("Debug", "Release")]
    [string]$Config = "Debug",
    [switch]$Tests,
    [switch]$RunTests,
    [switch]$Clean,
    [string]$Version,
    # `-Config Release` controls compiler optimisation; it is also useful for
    # local developer builds. `-Release` means the resulting DLL is intended
    # for distribution and therefore may not carry the development version.
    [switch]$Release
)

$ErrorActionPreference = "Stop"
if ($RunTests) { $Tests = $true }

function Test-CanonicalSemVer([string]$Value) {
    if ($Value -notmatch '^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(?:-([0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*))?(?:\+[0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*)?$') { return $false }
    if (-not [string]::IsNullOrWhiteSpace($Matches[4])) {
        foreach ($identifier in $Matches[4].Split('.')) {
            if ($identifier -match '^[0-9]+$' -and $identifier.Length -gt 1 -and $identifier.StartsWith('0')) { return $false }
        }
    }
    return $true
}

# Navigate to the interceptor directory (where this script lives)
$interceptorRoot = Split-Path -Parent $MyInvocation.MyCommand.Path
$buildDir = Join-Path $interceptorRoot "build-$Arch"

Write-Host "================================"
Write-Host "  go-mapi Interceptor Build"
Write-Host "  (mingw-mstorsjo-llvm-ucrt / clang + Ninja)"
Write-Host "  Arch: $Arch"
Write-Host "================================"
Write-Host ""

# Find the mingw-mstorsjo-llvm-ucrt toolchain (scoop-installed). Triple-
# prefixed drivers MUST be used explicitly — on ARM64 Windows the plain
# `gcc.exe` / `g++.exe` shims resolve to gcc-aarch64-none-elf (bare-metal)
# and will not produce usable Windows PE binaries.
$clangBin = "$env:USERPROFILE\scoop\apps\mingw-mstorsjo-llvm-ucrt\current\bin"
if (-not (Test-Path $clangBin)) {
    Write-Error "mingw-mstorsjo-llvm-ucrt not found at $clangBin. Install with: scoop install mingw-mstorsjo-llvm-ucrt"
    exit 1
}

$triple = switch ($Arch) {
    "x64"   { "x86_64-w64-mingw32" }
    "x86"   { "i686-w64-mingw32" }
    "arm64" { "aarch64-w64-mingw32" }
}
$gccPath = Join-Path $clangBin "$triple-clang.exe"
$gxxPath = Join-Path $clangBin "$triple-clang++.exe"
$rcPath = Join-Path $clangBin "$triple-windres.exe"
foreach ($p in @($gccPath, $gxxPath, $rcPath)) {
    if (-not (Test-Path $p)) {
        Write-Error "Required compiler not found: $p"
        exit 1
    }
}
# CMake serialises the RC compiler verbatim into generated CMake code. Use
# forward slashes so a Windows user-profile path cannot introduce an invalid
# escape (for example, `\Users`) in CMakeRCCompiler.cmake.
$rcPathForCMake = $rcPath -replace '\\', '/'

# Check for CMake (prefer the one bundled with MinGW if available)
$cmakePath = Join-Path $clangBin "cmake.exe"
if (-not (Test-Path $cmakePath)) {
    $cmake = Get-Command cmake -ErrorAction SilentlyContinue
    if (-not $cmake) {
        Write-Error "CMake not found. Install with: scoop install cmake"
        exit 1
    }
    $cmakePath = $cmake.Source
}

# Check for Ninja (prefer the one bundled with MinGW if available)
$ninjaPath = Join-Path $clangBin "ninja.exe"
if (-not (Test-Path $ninjaPath)) {
    $ninja = Get-Command ninja -ErrorAction SilentlyContinue
    if (-not $ninja) {
        Write-Error "Ninja not found. Install with: scoop install ninja"
        exit 1
    }
    $ninjaPath = $ninja.Source
}

Write-Host "CMake: $cmakePath"
Write-Host "Ninja: $ninjaPath"
Write-Host "GCC:   $gccPath"
Write-Host "G++:   $gxxPath"
Write-Host "RC:    $rcPath"
Write-Host "Interceptor Root: $interceptorRoot"
Write-Host ""

# Clean build directory if requested
if ($Clean) {
    Write-Host "Cleaning build directory..."
    if (Test-Path $buildDir) {
        Remove-Item $buildDir -Recurse -Force
    }
}

# Create build directory
if (-not (Test-Path $buildDir)) {
    New-Item $buildDir -ItemType Directory | Out-Null
}

Write-Host "Configuration: $Config"
Write-Host "Build Tests: $Tests"
Write-Host "Build Directory: $buildDir"
Write-Host ""

# Configure CMake with Ninja generator
Write-Host "Configuring CMake..."

# The interceptor has an independent release cadence. Its checked-in version
# input is deliberately separate from the Wails app's VERSION input and from
# the repository package metadata. Do not name this file VERSION: on
# case-insensitive Windows filesystems that shadows libc++'s <version> header.
$versionFile = Join-Path $interceptorRoot "interceptor-version.txt"
$goMapiVersion = if ([string]::IsNullOrWhiteSpace($Version)) { "0.0.0-dev" } else { $Version.Trim() }
if ([string]::IsNullOrWhiteSpace($Version) -and (Test-Path $versionFile)) {
    $candidate = (Get-Content -LiteralPath $versionFile -Raw).Trim()
    if (-not [string]::IsNullOrWhiteSpace($candidate)) {
        $goMapiVersion = $candidate
    }
}
if ($Release -and (-not (Test-CanonicalSemVer $goMapiVersion) -or $goMapiVersion -eq "0.0.0-dev")) {
    Write-Error "Release builds require a non-development src/interceptor/interceptor-version.txt"
    exit 1
}
Write-Host "Version: $goMapiVersion"

$repoRoot = [IO.Path]::GetFullPath((Join-Path $interceptorRoot '..\..'))
$componentManifest = Get-Content -LiteralPath (Join-Path $repoRoot 'components.json') -Raw | ConvertFrom-Json
$requires = $componentManifest.components.interceptor.requires
if ($componentManifest.schemaVersion -ne 2 -or $requires.component -ne 'app' -or [string]::IsNullOrWhiteSpace($requires.minInclusive)) {
    Write-Error 'components.json interceptor requirement is invalid'
    exit 1
}
$requiredAppMax = if ($null -eq $requires.maxExclusive) { '' } else { [string]$requires.maxExclusive }
if (-not (Test-CanonicalSemVer ([string]$requires.minInclusive)) -or
    (-not [string]::IsNullOrWhiteSpace($requiredAppMax) -and -not (Test-CanonicalSemVer $requiredAppMax))) {
    Write-Error 'components.json interceptor counterpart bounds must be canonical SemVer'
    exit 1
}

# The x64 build includes src/shell, which needs the C++/WinRT headers. Generate
# them from this machine's Windows metadata with a pinned cppwinrt.exe.
$cppWinRTInclude = ""
if ($Arch -eq "x64") {
    $cppWinRTVersion = "2.0.250303.1"
    $cppWinRTHash = "955E3051B35DB1C00177ED14AB6B7B995C3B32A53FDB6C184EA53B1DBA66E439"
    $cppWinRTDir = Join-Path $buildDir "cppwinrt-$cppWinRTVersion"
    $cppWinRTInclude = Join-Path $cppWinRTDir "include"
    if (-not (Test-Path (Join-Path $cppWinRTInclude "complete"))) {
        New-Item $cppWinRTDir -ItemType Directory -Force | Out-Null
        $archive = Join-Path $cppWinRTDir "cppwinrt.zip"
        Invoke-WebRequest -UseBasicParsing -OutFile $archive `
            -Uri "https://www.nuget.org/api/v2/package/Microsoft.Windows.CppWinRT/$cppWinRTVersion"
        $actualHash = (Get-FileHash -Algorithm SHA256 -LiteralPath $archive).Hash
        if ($actualHash -ne $cppWinRTHash) { throw "Microsoft.Windows.CppWinRT $cppWinRTVersion has SHA-256 $actualHash, expected $cppWinRTHash" }
        Expand-Archive -LiteralPath $archive -DestinationPath (Join-Path $cppWinRTDir "package") -Force
        & (Join-Path $cppWinRTDir "package\bin\cppwinrt.exe") -in local -out $cppWinRTInclude
        if ($LASTEXITCODE -ne 0) { throw "cppwinrt.exe failed with exit code $LASTEXITCODE" }
        New-Item (Join-Path $cppWinRTInclude "complete") -ItemType File | Out-Null
    }
}

$cmakeArgs = @(
    "-G", "Ninja",
    "-DCMAKE_BUILD_TYPE=$Config",
    "-DCMAKE_C_COMPILER=$gccPath",
    "-DCMAKE_CXX_COMPILER=$gxxPath",
    "-DCMAKE_RC_COMPILER=$rcPathForCMake",
    "-DCMAKE_MAKE_PROGRAM=$ninjaPath",
    "-DBUILD_TESTS=$(if ($Tests) { 'ON' } else { 'OFF' })",
    "-DGO_MAPI_ARCH=$Arch",
    "-DGO_MAPI_VERSION=$goMapiVersion",
    "-DGO_MAPI_REQUIRED_APP_MIN=$($requires.minInclusive)",
    "-DGO_MAPI_REQUIRED_APP_MAX=$requiredAppMax",
    "-DCPPWINRT_INCLUDE_DIR=$($cppWinRTInclude -replace '\\', '/')",
    "-S", $interceptorRoot,
    "-B", $buildDir
)

& $cmakePath $cmakeArgs
if ($LASTEXITCODE -ne 0) {
    Write-Error "CMake configuration failed"
    exit 1
}

# Build
Write-Host ""
Write-Host "Building..."
& $cmakePath --build $buildDir --config $Config
if ($LASTEXITCODE -ne 0) {
    Write-Error "Build failed"
    exit 1
}
if ($RunTests) {
    & ctest --test-dir $buildDir --output-on-failure --build-config $Config --no-tests=error
    if ($LASTEXITCODE -ne 0) { throw "CTest failed with exit code $LASTEXITCODE" }
}

Write-Host ""
Write-Host "================================"
Write-Host "  Build successful!"
Write-Host "================================"
Write-Host ""
Write-Host "Output directory: $buildDir\bin"
Write-Host ""

# List built files
if (Test-Path "$buildDir\bin") {
    Write-Host "Built files:"
    Get-ChildItem "$buildDir\bin" | ForEach-Object { Write-Host "  - $($_.Name)" }
}
