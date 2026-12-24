#Requires -Version 5.1
<#
.SYNOPSIS
    Install a test-signed MSI and check the Windows 11 share package from
    registration to uninstall. Run only on a disposable machine, elevated.
.DESCRIPTION
    Covers what can run without a desktop: per-user registration with the app's
    own code, starting the receiver through its package, the Explorer command
    through COM, and removal by the MSI. It does not open the Share sheet or the
    Explorer menu; hosted runners are Windows Server, where go-mapi itself does
    not register the package.
#>
[CmdletBinding()]
param(
    [Parameter(Mandatory)][string]$MsiPath,
    [Parameter(Mandatory)][string]$CertificatePath
)
Set-StrictMode -Version Latest
$ErrorActionPreference = 'Stop'
# A self-hosted runner keeps its state, so only a GitHub-hosted one counts as disposable.
if ($env:GOMAPI_SANDBOX -ne '1' -and ($env:GITHUB_ACTIONS -ne 'true' -or $env:RUNNER_ENVIRONMENT -ne 'github-hosted' -or $env:ACT)) {
    throw 'This test changes Windows state. Run it in an owned disposable guest.'
}

$root = [IO.Path]::GetFullPath((Join-Path $PSScriptRoot '..\..'))
$identity = Get-Content -Raw -LiteralPath (Join-Path $root 'src\installer\msix\identity.json') | ConvertFrom-Json
$installDir = Join-Path $env:ProgramFiles 'go-mapi'
$queue = Join-Path $env:LOCALAPPDATA 'go-mapi\queue'
$MsiPath = (Resolve-Path -LiteralPath $MsiPath).Path

function Assert([bool]$Condition, [string]$Message) {
    if (-not $Condition) { throw "FAILED: $Message" }
    Write-Host "[PASS] $Message"
}

function Invoke-Msi([string]$Action, [string[]]$Options) {
    $log = Join-Path $env:TEMP "go-mapi-share-$($Action.TrimStart('/')).log"
    $process = Start-Process msiexec.exe -Wait -PassThru -ArgumentList (@($Action, "`"$MsiPath`"", '/qn', '/norestart', '/l*v', "`"$log`"") + $Options)
    if ($process.ExitCode -notin 0, 3010) {
        Get-Content -LiteralPath $log -Tail 60 | Write-Host
        throw "msiexec $Action failed with exit code $($process.ExitCode)"
    }
}

function Wait-For([scriptblock]$Probe, [int]$Seconds) {
    $deadline = (Get-Date).AddSeconds($Seconds)
    do {
        $value = & $Probe
        if ($value) { return $value }
        Start-Sleep -Milliseconds 100
    } while ((Get-Date) -lt $deadline)
    return $null
}

# A missing message was rejected by the app (queue\errors) or redirected by Windows
# into the package's own folder.
function Show-State {
    $places = @((Join-Path $env:LOCALAPPDATA 'go-mapi')) +
        @(Get-ChildItem -Path (Join-Path $env:LOCALAPPDATA "Packages\$($identity.name)_*") -ErrorAction SilentlyContinue | ForEach-Object FullName)
    foreach ($place in $places) {
        Write-Host "== $place"
        Get-ChildItem -LiteralPath $place -Recurse -Force -File -ErrorAction SilentlyContinue | ForEach-Object {
            Write-Host "$($_.FullName) ($($_.Length) bytes)"
            if ($_.Extension -in '.json', '.error', '.warning') { Get-Content -Raw -Encoding UTF8 -LiteralPath $_.FullName | Write-Host }
        }
    }
    Write-Host '== processes'
    Get-Process -Name 'go-mapi*' -ErrorAction SilentlyContinue | ForEach-Object { Write-Host "$($_.Id) $($_.Name) started $($_.StartTime)" }
    $log = Join-Path $env:APPDATA 'go-mapi\app.log'
    if (Test-Path -LiteralPath $log) {
        Write-Host "== $log"
        Get-Content -LiteralPath $log -Tail 40 | Write-Host
    }
}

Add-Type -TypeDefinition @'
using System;
using System.Runtime.InteropServices;
using System.Text;

[ComImport, Guid("43826d1e-e718-42ee-bc55-a1e261c37bfe"), InterfaceType(ComInterfaceType.InterfaceIsIUnknown)]
public interface IShellItem { }

[ComImport, Guid("b63ea76d-1f85-456f-a19c-48159efa858b"), InterfaceType(ComInterfaceType.InterfaceIsIUnknown)]
public interface IShellItemArray { }

[ComImport, Guid("a08ce4d0-fa25-44ab-b57c-c7b1c323e0b9"), InterfaceType(ComInterfaceType.InterfaceIsIUnknown)]
public interface IExplorerCommand {
    void GetTitle(IShellItemArray items, [MarshalAs(UnmanagedType.LPWStr)] out string title);
    void GetIcon(IShellItemArray items, [MarshalAs(UnmanagedType.LPWStr)] out string icon);
    void GetToolTip(IShellItemArray items, [MarshalAs(UnmanagedType.LPWStr)] out string tip);
    void GetCanonicalName(out Guid name);
    void GetState(IShellItemArray items, bool okToBeSlow, out uint state);
    void Invoke(IShellItemArray items, IntPtr context);
}

[ComImport, Guid("2e941141-7f97-4756-ba1d-9decde894a3d"), InterfaceType(ComInterfaceType.InterfaceIsIUnknown)]
public interface IApplicationActivationManager {
    void ActivateApplication([MarshalAs(UnmanagedType.LPWStr)] string id, [MarshalAs(UnmanagedType.LPWStr)] string arguments, uint options, out uint processId);
}

public static class ShellProbe {
    [DllImport("shell32.dll", CharSet = CharSet.Unicode, PreserveSig = false)]
    static extern void SHCreateItemFromParsingName(string path, IntPtr context, [In] ref Guid iid, out IShellItem item);
    [DllImport("shell32.dll", PreserveSig = false)]
    static extern void SHCreateShellItemArrayFromShellItem(IShellItem item, [In] ref Guid iid, out IShellItemArray array);
    [DllImport("ole32.dll", PreserveSig = false)]
    static extern void CoCreateInstance([In] ref Guid clsid, IntPtr outer, uint context, [In] ref Guid iid, [MarshalAs(UnmanagedType.IUnknown)] out object instance);
    [DllImport("kernel32.dll", CharSet = CharSet.Unicode)]
    static extern int GetPackageFullName(IntPtr process, ref uint length, StringBuilder name);

    static IShellItemArray Selection(string path) {
        Guid itemId = typeof(IShellItem).GUID, arrayId = typeof(IShellItemArray).GUID;
        IShellItem item; IShellItemArray array;
        SHCreateItemFromParsingName(path, IntPtr.Zero, ref itemId, out item);
        SHCreateShellItemArrayFromShellItem(item, ref arrayId, out array);
        return array;
    }
    // Kept here because PowerShell cannot pass a COM object as a C# interface.
    static IExplorerCommand command;
    public static void Open(string clsid) {
        Guid id = new Guid(clsid), iid = typeof(IExplorerCommand).GUID;
        object instance;
        CoCreateInstance(ref id, IntPtr.Zero, 4 /* CLSCTX_LOCAL_SERVER */, ref iid, out instance);
        command = (IExplorerCommand)instance;
    }
    public static void Close() { Marshal.ReleaseComObject(command); command = null; }
    public static string Title(string path) {
        string title; command.GetTitle(Selection(path), out title); return title;
    }
    public static uint State(string path) {
        uint state; command.GetState(Selection(path), true, out state); return state;
    }
    public static void Invoke(string path) { command.Invoke(Selection(path), IntPtr.Zero); }
    public static uint Activate(string applicationId) {
        var manager = (IApplicationActivationManager)Activator.CreateInstance(Type.GetTypeFromCLSID(new Guid("45ba127d-10a8-46ea-8ab7-56ea9078943c")));
        uint processId; manager.ActivateApplication(applicationId, null, 0, out processId); return processId;
    }
    // 15700 is APPMODEL_ERROR_NO_PACKAGE, 122 means the process has a package.
    public static int PackageStatus(IntPtr process) { uint length = 0; return GetPackageFullName(process, ref length, null); }
}
'@

$file = Join-Path $env:TEMP 'go-mapi share probe.txt'
$trusted = Import-Certificate -FilePath $CertificatePath -CertStoreLocation 'Cert:\LocalMachine\TrustedPeople'
try {
    Invoke-Msi '/i' @('AUTOSTART=0', 'AUTOUPDATE=0')
    foreach ($name in 'go-mapi-share.exe', 'go-mapi-shell.msix', 'Assets\Square44x44Logo.png') {
        Assert (Test-Path -LiteralPath (Join-Path $installDir $name)) "$name is installed"
    }

    $env:GOMAPI_TEST_INSTALLED_DIR = $installDir
    Push-Location $root
    try { & go test -count=1 -v -run '^TestRegisterInstalledShellPackage$' ./src/app/ } finally { Pop-Location }
    Assert ($LASTEXITCODE -eq 0) 'go-mapi registers the package once for the current user'

    $package = Get-AppxPackage -Name $identity.name
    Assert ($package -and $package.PublisherId -eq $identity.publisherId) "$($package.PackageFullName) is registered"

    $share = (Get-AppxPackageManifest -Package $package.PackageFullName).GetElementsByTagName('uap:ShareTarget')
    $formats = @($share | ForEach-Object { $_.GetElementsByTagName('uap:DataFormat') } | ForEach-Object InnerText)
    Assert (($formats -join ',') -ceq 'StorageItems,Text,WebLink,ApplicationLink,Uri') 'the registered package is a Share target for files, text and links'

    $receiver = [ShellProbe]::Activate("$($package.PackageFamilyName)!$($identity.applicationId)")
    Assert ($receiver -gt 0) 'Windows starts the receiver through the package'

    [xml]$manifest = Get-Content -Raw -LiteralPath (Join-Path $root 'src\installer\msix\AppxManifest.xml.in')
    [ShellProbe]::Open($manifest.GetElementsByTagName('desktop5:Verb')[0].Clsid)
    Set-Content -LiteralPath $file -Value 'share probe' -NoNewline
    Assert ([ShellProbe]::Title($file) -eq 'Email with go-mapi') 'the Explorer command runs in its COM surrogate'
    Assert ([ShellProbe]::State($file) -eq 0) 'the command is shown for a file'
    Assert ([ShellProbe]::State($env:TEMP) -eq 2) 'the command is hidden for a folder'

    $log = Join-Path $env:APPDATA 'go-mapi\app.log'
    Remove-Item -LiteralPath $log -ErrorAction SilentlyContinue
    [ShellProbe]::Invoke($file)
    $app = Wait-For { Get-Process -Name 'go-mapi' -ErrorAction SilentlyContinue | Select-Object -First 1 } 30
    Assert ($null -ne $app) 'the command starts go-mapi.exe'
    Assert ([ShellProbe]::PackageStatus($app.Handle) -eq 15700) 'go-mapi.exe runs without package identity'

    # By then the app has read the queue and moved a rejected message to queue\errors.
    $ready = Wait-For { (Test-Path -LiteralPath $log) -and (Select-String -LiteralPath $log -SimpleMatch 'startup complete' -Quiet) } 60
    Assert ($ready -eq $true) 'go-mapi.exe finishes starting'
    Assert (-not (Select-String -LiteralPath $log -Pattern 'watcher (init|error)' -Quiet)) 'go-mapi.exe reads the queue without errors'
    $descriptor = Get-ChildItem -LiteralPath $queue -Filter '*.json' |
        ForEach-Object { Get-Content -Raw -Encoding UTF8 -LiteralPath $_.FullName | ConvertFrom-Json } |
        Where-Object { $_.attachments.Count -eq 1 -and $_.attachments[0].filename -eq (Split-Path -Leaf $file) }
    Assert ($null -ne $descriptor) 'the selected file is queued and go-mapi.exe accepted it'
    Assert ((Get-Content -Raw -LiteralPath $descriptor.attachments[0].path) -eq 'share probe') 'the queue holds a copy of the file'

    [ShellProbe]::Close()
    Stop-Process -Name 'go-mapi' -Force
    Invoke-Msi '/x' @()
    Assert (-not (Get-AppxPackage -AllUsers -Name $identity.name)) 'uninstall removes the registration'
    Assert (-not (Test-Path -LiteralPath (Join-Path $installDir 'go-mapi-share.exe'))) 'uninstall removes the receiver'
    Assert (-not (Test-Path -LiteralPath $installDir)) 'uninstall removes the install folder'
} catch {
    Show-State
    throw
} finally {
    Remove-Item -LiteralPath $trusted.PSPath -ErrorAction SilentlyContinue
    Remove-Item -LiteralPath $file -ErrorAction SilentlyContinue
}
