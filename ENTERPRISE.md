# go-mapi for IT administrators

Deployment guide for managed Windows 10/11 desktops, Intune/SCCM/GPO fleets,
and RDS/Citrix environments.

## Package architecture

go-mapi v4.0 ships as **one signed machine-wide MSI** (`go-mapi-<version>-x64.msi`)
that installs:

- `%ProgramFiles%\go-mapi\go-mapi.exe` — per-session tray app and Gmail client
- `%ProgramFiles%\go-mapi\interceptor\<version>\AMD64\go-mapi.dll` — 64-bit Simple MAPI provider
- `%ProgramFiles%\go-mapi\interceptor\<version>\x86\go-mapi.dll` — 32-bit Simple MAPI provider
- `%ProgramFiles%\go-mapi\go-mapi-share.exe`, `go-mapi-shell.msix`, `Assets\` and `shell\<version>\go-mapi-shell.dll` — Windows 11 Share target and Explorer menu entry
- `HKLM\SOFTWARE\Clients\Mail\go-mapi` — expandable `DLLPath` (`%PROCESSOR_ARCHITECTURE%`)
- Optional all-users logon startup (`HKLM\...\Run\go-mapi`) and hourly SYSTEM update task (`go-mapi Auto Update`)

There is no resident background service. Each Windows user owns their own
settings (`%APPDATA%\go-mapi`), queue (`%LOCALAPPDATA%\go-mapi\queue`), and
Gmail OAuth tokens (Windows Credential Manager).

### Windows 11 Share target and Explorer menu

The MSI only copies these files. On Windows 11 desktop editions, `go-mapi.exe`
registers `go-mapi-shell.msix` for the signed-in user when it starts, silently
and without elevation (`Add-AppxPackage` with the install folder as external
location). The package holds no binaries; it is named `MarcFargas.go-mapi.Shell`
and signed with the same certificate as the MSI. On Windows 10 and Windows
Server, including RDS session hosts, go-mapi never registers it.

If policy blocks the registration, only this integration is missing; the reason
is in `%APPDATA%\go-mapi\app.log` and go-mapi tries again at its next start.
Check a user with `Get-AppxPackage MarcFargas.go-mapi.Shell`.

Uninstalling the MSI also removes the registration of every user. That step does
not stop the uninstall if policy blocks it; the MSI log then shows the error, and
this command removes what is left:

```powershell
Get-AppxPackage -AllUsers MarcFargas.go-mapi.Shell | Where-Object PublisherId -eq 'jqk11xz7pkjme' | Remove-AppxPackage -AllUsers
```

## Silent install, upgrade, and uninstall

Run from an elevated PowerShell or your MDM/deployment tool:

```powershell
# Standard silent install (autostart + auto-update enabled by default)
msiexec.exe /i "go-mapi-4.0.0-x64.msi" /qn /norestart /l*v "C:\Windows\Temp\go-mapi-install.log"

# Managed fleet: disable built-in auto-update (manage updates via Intune/winget)
msiexec.exe /i "go-mapi-4.0.0-x64.msi" AUTOUPDATE=0 /qn /norestart

# Disable machine-wide Run autostart as well (DLL still launches app on MAPI call)
msiexec.exe /i "go-mapi-4.0.0-x64.msi" AUTOUPDATE=0 AUTOSTART=0 /qn /norestart
```

- **Exit codes:** `0` = success, `3010` = success with optional pending file cleanup on next reboot (never forces a reboot).
- **Upgrades:** Standard MSI `MajorUpgrade` (`Schedule="afterInstallInitialize"`) cleanly replaces older v4.x and v3.2-beta MSIs. Versioned DLL folders prevent file-in-use collisions with open Explorer or ERP processes, and `MSIRMSHUTDOWN=2` ensures Restart Manager closes only `go-mapi.exe`.
- **Upgrading from v3.0 NSIS:** The MSI blocks side-by-side install when legacy `HKLM\SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall\go-mapi` is present. Uninstall v3.0 first, then install v4.0 (users re-authenticate to Gmail).
- **Uninstall:** `msiexec.exe /x "go-mapi-4.0.0-x64.msi" /qn /norestart` removes binaries, the Scheduled Task and the Windows 11 share registrations, and restores the previous `HKLM\SOFTWARE\Clients\Mail` default client. Per-user settings and credentials are preserved.

## Group Policy & enterprise controls

The updater reads the three rows marked **Yes**. Other rows describe the
policy format only. They do not restrict the app. A policy never changes a
saved preference.

Set values under `SOFTWARE\Policies\go-mapi` in HKLM or HKCU. Use DWORD
`1` for true and `0` for false. A false disable flag leaves the user's
opt-out in effect. Users can still check manually after opting out.
`DisableUpdateChecks=1` also blocks manual checks and **Update now**.
Existing QWORD values for both update flags and an expandable string for
`UpdateChannel` are also accepted. Use literal channel names.

<!-- policygen:start -->
| Policy ID | Registry value | Type | Scope | Default | Enforced here | Purpose |
| --- | --- | --- | --- | --- | --- | --- |
| `mode` | `Mode` | `REG_SZ` | Machine and user | `"manual"` | No | Lock draft creation to manual or auto-draft. Values are `manual`, `auto-draft`. |
| `autostart_enabled` | `AutostartEnabled` | `REG_DWORD` | Machine and user | `true` | No | Start the app when the user signs in. |
| `disable_auto_update` | `DisableAutoUpdate` | `REG_DWORD` | Machine | `false` | Yes | Stop the SYSTEM task from checking and installing. In-app updates remain available. |
| `disable_update_checks` | `DisableUpdateChecks` | `REG_DWORD` | Machine | `false` | Yes | Block scheduled and in-app checks, hide offers and disable the tray update commands. |
| `update_channel` | `UpdateChannel` | `REG_SZ` | Machine and user | Build channel | Yes | Select stable or edge for update checks and installation. An unset channel follows the installed build. Values are `stable`, `edge`. |
| `theme` | `Theme` | `REG_SZ` | Machine and user | `"system"` | No | Choose the app appearance. Values are `system`, `light`, `dark`. |
| `allowed_google_domains` | `AllowedGoogleDomains` | `REG_MULTI_SZ` | Machine and user | Unrestricted | No | Limit account domains. Omission allows all domains and an empty list allows none. |
| `custom_oauth_client_id` | `CustomOAuthClientID` | `REG_SZ` | Machine | `""` | No | Select a custom Google OAuth client ID. |
| `offline_policy_mode` | `OfflinePolicyMode` | `REG_SZ` | Machine and user | `"keep_working"` | No | Keep working with the last known policy by default. Values are `keep_working`, `fail_closed`. |
| `telemetry_level` | `TelemetryLevel` | `REG_SZ` | Machine and user | `"standard"` | No | Turn off reporting or allow standard usage statistics without personal data. Values are `off`, `standard`. |
| `disable_cloud_policy` | `DisableCloudPolicy` | `REG_DWORD` | Machine | `false` | No | Disable remote policy retrieval. |
| `ui_lockdown` | `UILockdown` | `REG_DWORD` | Machine and user | `false` | No | Prevent changes in the settings interface. |

<!-- policygen:end -->

### Source order

For each field, the evaluator takes the first valid machine value from
HKLM, managed machine policy, then `%ProgramData%\go-mapi\policy.json`.
It takes the first valid user value from HKCU, managed account policy,
then `%APPDATA%\go-mapi\policy.json`. Managed inputs are part of the
format only. This build reads local sources.

Machine values take precedence. Only machine sources can impose the two
update prohibitions. For UI lockdown either restriction wins, and domain
lists intersect. Without an enforced value the evaluator uses a mapped
user preference, then a recommendation, then the default. Unknown or invalid
fields are ignored and reported by key.

The SYSTEM task uses only machine sources. The app uses the same machine
channel for checks and **Update now**. Without one it uses user policy,
then the saved channel. With no selection, prerelease builds check edge
and stable, and other builds check stable only.

### Deploy a policy file

Use a flat UTF-8 JSON object up to 64 KiB, for example
`{"update_channel":"stable","disable_auto_update":true}`. An initial UTF-8
BOM is accepted. Use the policy IDs exactly as written.

For machine policy, provision the directory and file as an administrator.
If the directory already exists, verify its owner and permissions first.
Quarantine an untrusted directory and create a clean one. Do not follow
links or take ownership of an unknown file in place. Apply these protected
security descriptors to the directory and file respectively before use.

```text
O:SYG:SYD:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)(A;;FR;;;BU)
O:SYG:SYD:P(A;;FA;;;SY)(A;;FA;;;BA)(A;;FR;;;BU)
```

SYSTEM or Administrators must own both objects and be the only writers.
Users need read access to each object. The directory's Users grant does
not extend to installer staging directories. The reader rejects reparse
points and untrusted permissions. Missing or rejected files contribute
no settings. If the machine file is unreadable, malformed or too large,
the scheduled task logs the error and skips that run. A local user who
opens the directory or file without sharing can stall scheduled updates
for as long as they hold it open. The app logs an unreadable or malformed
file and continues without its settings, including any update prohibition
in that file. Use HKLM for restrictions that must survive a file error.

Earlier updates may have left the directory accessible only to administrators.
The scheduled task can still read it, but the app cannot. Apply the permissions
above when deploying policy after an upgrade. Staging an update with this
build also restores read access to the directory.

Per-user settings in `%APPDATA%\go-mapi\settings.json`:
- `"mode"`: `"manual"` (default) or `"auto-draft"` (invalid values are reported rather than silently changed)
- `"autostart_enabled"`: `true` / `false`
- `"update_checks_enabled"`: `true` / `false`
- `"update_channel"`: `"stable"` or `"edge"` (omit to follow the build)
- `"theme"`: `"system"` (default; follows the Windows app theme), `"light"` or `"dark"`

## Network & OAuth

- **Gmail API:** `https://www.googleapis.com` and `https://oauth2.googleapis.com`
- **Updates:** `https://updates.lachispa.dev/marcfargas/go-mapi/desktop/latest.yml` (redirects to signed GitHub Release MSI; SHA-256 + Windows Authenticode verified before `msiexec` runs)
- **Custom Google Workspace OAuth client:** Enterprises wanting an internal-only OAuth consent screen can set machine environment variables `GOMAPI_OAUTH_CLIENT_ID` and `GOMAPI_OAUTH_CLIENT_SECRET` (Desktop app OAuth client).

## Diagnostics & troubleshooting

| Location | Purpose |
| --- | --- |
| `%APPDATA%\go-mapi\app.log` | User app runtime log |
| `%ProgramData%\go-mapi\update.log` | Verbose `msiexec` log from `--update-check-silent` |
| `%LOCALAPPDATA%\go-mapi\queue\` | Pending JSON envelopes, attachments, `errors/`, and `warnings/` |
| `HKCU\SOFTWARE\Clients\Mail` | If set to another client (e.g. Outlook), overrides machine `HKLM` registration for that user |

For support or bug reports, use [GitHub Issues](https://github.com/marcfargas/go-mapi/issues).
