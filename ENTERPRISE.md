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

| Registry key / value (`HKLM\SOFTWARE\Policies\go-mapi`) | Type | Effect |
| --- | --- | --- |
| `DisableAutoUpdate` = `1` | `REG_DWORD` | Disables the `go-mapi Auto Update` SYSTEM Scheduled Task (`--update-check-silent`). |
| `DisableUpdateChecks` = `1` | `REG_DWORD` | Disables both the Scheduled Task and in-app update checks. The app looks up no new version, offers no update, and greys out **Check for updates** and **Check for updates now** in the notification-area menu. Each user's saved preference is kept. |

Per-user settings in `%APPDATA%\go-mapi\settings.json`:
- `"mode"`: `"manual"` (default) or `"auto-draft"` (invalid values are reported rather than silently changed)
- `"autostart_enabled"`: `true` / `false`
- `"update_checks_enabled"`: `true` / `false`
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
