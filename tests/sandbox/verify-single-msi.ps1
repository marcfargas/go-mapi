<#
.SYNOPSIS
    Disposable Windows Sandbox E2E verification script for the go-mapi v4 single MSI.

.DESCRIPTION
    Run inside Windows Sandbox via tests/sandbox/run.ps1:
      pwsh -NoProfile -File tests/sandbox/run.ps1 `
        -InputDirectory <dir-containing-msi> `
        -ScriptPath tests/sandbox/verify-single-msi.ps1 `
        -RunAs System -TimeoutSeconds 300

    Input directory expectations:
      - At least one go-mapi-*-x64.msi file (sorted lexicographically; first is base install).
      - Optional second go-mapi-*-x64.msi (or upgrade.msi) to also verify in-place v1 -> v2 upgrade.

    Checks performed:
      1. Clean silent MSI install (/qn /norestart)
      2. File layout: go-mapi.exe + interceptor\<ver>\{AMD64,x86,ARM64}\go-mapi.dll
      3. Registry: HKLM\SOFTWARE\Clients\Mail\go-mapi (DLLPath present, DLLPathEx absent,
         MSIInstallOnWTS absent) and HKLM Run startup entry
      4. Scheduled Task: "go-mapi Auto Update" exists with hourly repetition
      5. Live x64 & x86 Simple MAPI probes (LoadLibraryW + MAPISendMail) produce queue JSON files
      6. Optional in-place MSI upgrade (v1 -> v2) updates ProductVersion, swaps interceptor dir,
         and keeps MAPI probes working
      7. go-mapi.exe --update-check-silent exits 0 without crashing
      8. Clean silent MSI uninstall removes binaries, registry entries, and scheduled task
#>
[CmdletBinding()]
param(
    [string]$InputDirectory = '',
    [string]$OutputDirectory = ''
)

$ErrorActionPreference = 'Stop'
Set-StrictMode -Version Latest

function Assert-Condition {
    param(
        [Parameter(Mandatory)][bool]$Condition,
        [Parameter(Mandatory)][string]$Message
    )
    if (-not $Condition) {
        throw "ASSERTION FAILED: $Message"
    }
    Write-Host "[PASS] $Message"
}

function Invoke-MsiExec {
    param(
        [Parameter(Mandatory)][string[]]$Arguments,
        [Parameter(Mandatory)][string]$Description
    )
    Write-Host "[RUN]  msiexec $($Arguments -join ' ')"
    $proc = Start-Process -FilePath "$env:SystemRoot\System32\msiexec.exe" -ArgumentList $Arguments -Wait -PassThru
    Assert-Condition ($proc.ExitCode -eq 0 -or $proc.ExitCode -eq 3010) "$Description (msiexec exit=$($proc.ExitCode))"
}

function Test-MapiSendMailProbe {
    param(
        [Parameter(Mandatory)][string]$DllPath,
        [Parameter(Mandatory)][string]$ArchLabel
    )
    $code = @'
using System;
using System.Runtime.InteropServices;

public static class MapiProbe {
    [StructLayout(LayoutKind.Sequential, CharSet = CharSet.Ansi)]
    public struct MapiMessage {
        public uint ulReserved;
        public string lpszSubject;
        public string lpszNoteText;
        public string lpszMessageType;
        public string lpszDateReceived;
        public string lpszConversationID;
        public uint flFlags;
        public IntPtr lpOriginator;
        public uint nRecipCount;
        public IntPtr lpRecips;
        public uint nFileCount;
        public IntPtr lpFiles;
    }

    [DllImport("kernel32.dll", CharSet = CharSet.Unicode, SetLastError = true)]
    static extern IntPtr LoadLibraryW(string lpFileName);

    [DllImport("kernel32.dll", CharSet = CharSet.Ansi, SetLastError = true)]
    static extern IntPtr GetProcAddress(IntPtr hModule, string procName);

    [UnmanagedFunctionPointer(CallingConvention.StdCall)]
    delegate uint MapiSendMailDelegate(IntPtr lhSession, IntPtr ulUIParam, ref MapiMessage lpMessage, uint flFlags, uint ulReserved);

    public static uint Run(string dllPath, string subject) {
        IntPtr mod = LoadLibraryW(dllPath);
        if (mod == IntPtr.Zero) {
            throw new InvalidOperationException("LoadLibraryW failed: " + Marshal.GetLastWin32Error());
        }
        IntPtr fn = GetProcAddress(mod, "MAPISendMail");
        if (fn == IntPtr.Zero) {
            throw new InvalidOperationException("GetProcAddress(MAPISendMail) failed");
        }
        var sendMail = (MapiSendMailDelegate)Marshal.GetDelegateForFunctionPointer(fn, typeof(MapiSendMailDelegate));
        var msg = new MapiMessage {
            lpszSubject = subject,
            lpszNoteText = "Sandbox E2E probe body",
        };
        return sendMail(IntPtr.Zero, IntPtr.Zero, ref msg, 0, 0);
    }
}
'@
    $subject = "sandbox-probe-$ArchLabel-$([Guid]::NewGuid().ToString('N'))"
    if ($ArchLabel -eq 'x64') {
        Add-Type -TypeDefinition $code -Language CSharp -ErrorAction SilentlyContinue
        $rc = [MapiProbe]::Run($DllPath, $subject)
        Assert-Condition ($rc -eq 0) "x64 MAPISendMail returned SUCCESS_SUCCESS (rc=$rc)"
    } else {
        $probeScript = Join-Path $env:TEMP "probe-x86.ps1"
        @"
`$ErrorActionPreference = 'Stop'
Add-Type -TypeDefinition @'
$code
'@ -Language CSharp
`$rc = [MapiProbe]::Run('$DllPath', '$subject')
if (`$rc -ne 0) { throw "x86 MAPISendMail returned `$rc" }
"@ | Set-Content -Path $probeScript -Encoding UTF8
        $syswowPs = "$env:SystemRoot\SysWOW64\WindowsPowerShell\v1.0\powershell.exe"
        $proc = Start-Process -FilePath $syswowPs -ArgumentList @('-NoProfile', '-ExecutionPolicy', 'Bypass', '-File', $probeScript) -Wait -PassThru
        Assert-Condition ($proc.ExitCode -eq 0) "x86 WOW64 MAPISendMail returned SUCCESS_SUCCESS (exit=$($proc.ExitCode))"
    }

    $queueRoots = @(
        "$env:LOCALAPPDATA\go-mapi\queue",
        "$env:SystemRoot\System32\config\systemprofile\AppData\Local\go-mapi\queue",
        "$env:SystemRoot\SysWOW64\config\systemprofile\AppData\Local\go-mapi\queue"
    )
    $found = $false
    foreach ($root in $queueRoots) {
        if (Test-Path $root) {
            $match = Get-ChildItem -Path $root -Filter '*.json' -ErrorAction SilentlyContinue |
                Where-Object { (Get-Content -Raw $_.FullName) -match [regex]::Escape($subject) }
            if ($match) {
                $found = $true
                break
            }
        }
    }
    Assert-Condition $found "$ArchLabel MAPISendMail wrote queue JSON containing subject '$subject'"
}

function Assert-InstalledState {
    param([string]$ExpectedVersion = '')

    $installDir = 'C:\Program Files\go-mapi'
    $exePath = Join-Path $installDir 'go-mapi.exe'
    Assert-Condition (Test-Path $exePath) "go-mapi.exe installed at $exePath"

    $ver = (Get-Item $exePath).VersionInfo.ProductVersion
    if ($ExpectedVersion) {
        Assert-Condition ($ver -eq $ExpectedVersion) "ProductVersion is $ExpectedVersion (actual=$ver)"
    } else {
        Assert-Condition (-not [string]::IsNullOrWhiteSpace($ver)) "ProductVersion populated ($ver)"
    }

    foreach ($arch in @('AMD64', 'x86', 'ARM64')) {
        $dll = Join-Path $installDir "interceptor\$ver\$arch\go-mapi.dll"
        Assert-Condition (Test-Path $dll) "Interceptor DLL present: $dll"
    }

    $mailRoot = Get-ItemProperty -Path 'HKLM:\SOFTWARE\Clients\Mail' -ErrorAction Stop
    Assert-Condition ($mailRoot.'(default)' -eq 'go-mapi') "HKLM default Mail client is go-mapi"

    $mailReg = Get-Item -Path 'HKLM:\SOFTWARE\Clients\Mail\go-mapi' -ErrorAction Stop
    $rawDllPath = $mailReg.GetValue('DLLPath', '', 'DoNotExpandEnvironmentNames')
    Assert-Condition ($rawDllPath -like '*%PROCESSOR_ARCHITECTURE%\go-mapi.dll') "DLLPath uses %PROCESSOR_ARCHITECTURE% ($rawDllPath)"
    $mailKey = Get-ItemProperty -Path 'HKLM:\SOFTWARE\Clients\Mail\go-mapi' -ErrorAction Stop
    Assert-Condition (-not ($mailKey.PSObject.Properties.Name -contains 'DLLPathEx')) "DLLPathEx is absent (prevents Outlook fallback dialog)"
    Assert-Condition (-not ($mailKey.PSObject.Properties.Name -contains 'MSIInstallOnWTS')) "MSIInstallOnWTS is absent"

    $runKey = Get-ItemProperty -Path 'HKLM:\SOFTWARE\Microsoft\Windows\CurrentVersion\Run' -ErrorAction Stop
    Assert-Condition ($runKey.'go-mapi' -like '*go-mapi.exe*--startup*') "HKLM Run startup entry registered ($($runKey.'go-mapi'))"

    $task = Get-ScheduledTask -TaskName 'go-mapi Auto Update' -ErrorAction Stop
    Assert-Condition ($null -ne $task) "Scheduled task 'go-mapi Auto Update' exists"
    $hasHourly = $false
    foreach ($tr in $task.Triggers) {
        if ($tr.Repetition -and $tr.Repetition.Interval -eq 'PT1H') {
            $hasHourly = $true
        }
    }
    Assert-Condition $hasHourly "Scheduled task 'go-mapi Auto Update' has PT1H hourly repetition"

    Test-MapiSendMailProbe -DllPath (Join-Path $installDir "interceptor\$ver\AMD64\go-mapi.dll") -ArchLabel 'x64'
    Test-MapiSendMailProbe -DllPath (Join-Path $installDir "interceptor\$ver\x86\go-mapi.dll") -ArchLabel 'x86'

    return $ver
}

$inputDir = if ($InputDirectory) { $InputDirectory } elseif ($env:SANDBOX_INPUT_DIR) { $env:SANDBOX_INPUT_DIR } elseif ($PSScriptRoot) { $PSScriptRoot } else { 'C:\input' }
$msis = @(Get-ChildItem -Path $inputDir -Filter '*.msi' | Sort-Object Name)
Assert-Condition ($msis.Count -ge 1) "Found at least one MSI in $inputDir (count=$($msis.Count))"

$baseMsi = $msis[0]
$upgradeMsi = if ($msis.Count -ge 2) { $msis[1] } else { $null }
$logDir = if ($OutputDirectory) { $OutputDirectory } elseif ($env:SANDBOX_OUTPUT_DIR) { $env:SANDBOX_OUTPUT_DIR } else { $env:TEMP }

# 1. Fresh install
Invoke-MsiExec -Arguments @('/i', "`"$($baseMsi.FullName)`"", '/qn', '/norestart', '/l*v', "`"$logDir\install-v1.log`"") -Description "Install $($baseMsi.Name)"
$v1 = Assert-InstalledState

# 2. Optional in-place upgrade (v1 -> v2)
$activeMsi = $baseMsi
if ($upgradeMsi) {
    Invoke-MsiExec -Arguments @('/i', "`"$($upgradeMsi.FullName)`"", '/qn', '/norestart', '/l*v', "`"$logDir\upgrade-v2.log`"") -Description "Upgrade to $($upgradeMsi.Name)"
    $v2 = Assert-InstalledState
    if ($v2 -ne $v1) {
        Assert-Condition (-not (Test-Path "C:\Program Files\go-mapi\interceptor\$v1")) "Old interceptor dir $v1 removed after upgrade to $v2"
    }
    $activeMsi = $upgradeMsi
}

# 3. Verify --update-check-silent exits cleanly (disable network checks via policy so offline sandbox is deterministic)
New-Item -Path 'HKLM:\SOFTWARE\Policies\go-mapi' -Force | Out-Null
New-ItemProperty -Path 'HKLM:\SOFTWARE\Policies\go-mapi' -Name 'DisableAutoUpdate' -PropertyType DWord -Value 1 -Force | Out-Null
$silentProc = Start-Process -FilePath 'C:\Program Files\go-mapi\go-mapi.exe' -ArgumentList @('--update-check-silent') -Wait -PassThru
Assert-Condition ($silentProc.ExitCode -eq 0) "go-mapi.exe --update-check-silent exited 0 under DisableAutoUpdate policy"
Remove-Item -Path 'HKLM:\SOFTWARE\Policies\go-mapi' -Recurse -Force -ErrorAction SilentlyContinue

# 4. Clean uninstall
Invoke-MsiExec -Arguments @('/x', "`"$($activeMsi.FullName)`"", '/qn', '/norestart', '/l*v', "`"$logDir\uninstall.log`"") -Description "Uninstall $($activeMsi.Name)"
Assert-Condition (-not (Test-Path 'C:\Program Files\go-mapi\go-mapi.exe')) "go-mapi.exe removed after uninstall"
Assert-Condition (-not (Test-Path 'HKLM:\SOFTWARE\Clients\Mail\go-mapi')) "HKLM Mail registration removed after uninstall"
$taskAfter = Get-ScheduledTask -TaskName 'go-mapi Auto Update' -ErrorAction SilentlyContinue
Assert-Condition ($null -eq $taskAfter) "Scheduled task 'go-mapi Auto Update' removed after uninstall"

Write-Host "[DONE] All single-MSI Sandbox E2E assertions passed."
