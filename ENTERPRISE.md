# go-mapi for IT administrators

Deployment guide for managed Windows 10/11 desktops, Intune/SCCM/GPO fleets,
and RDS/Citrix environments.

## Package architecture

go-mapi v4.0 ships as **one signed machine-wide MSI** (`go-mapi-<version>-x64.msi`)
that installs:

- `%ProgramFiles%\go-mapi\go-mapi.exe` — per-session tray app and Gmail client
- `%ProgramFiles%\go-mapi\interceptor\<version>\AMD64\go-mapi.dll` — 64-bit Simple MAPI provider
- `%ProgramFiles%\go-mapi\interceptor\<version>\x86\go-mapi.dll` — 32-bit Simple MAPI provider
- `HKLM\SOFTWARE\Clients\Mail\go-mapi` — expandable `DLLPath` (`%PROCESSOR_ARCHITECTURE%`)
- Optional all-users logon startup (`HKLM\...\Run\go-mapi`) and daily SYSTEM update task (`go-mapi Auto Update`)

There is no resident background service. Each Windows user owns their own
settings (`%APPDATA%\go-mapi`), queue (`%LOCALAPPDATA%\go-mapi\queue`), and
Gmail OAuth tokens (Windows Credential Manager).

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
- **Uninstall:** `msiexec.exe /x "go-mapi-4.0.0-x64.msi" /qn /norestart` removes binaries, the Scheduled Task, and restores the previous `HKLM\SOFTWARE\Clients\Mail` default client. Per-user settings and credentials are preserved.

## Group Policy & enterprise controls

| Registry key / value (`HKLM\SOFTWARE\Policies\go-mapi`) | Type | Effect |
| --- | --- | --- |
| `DisableAutoUpdate` = `1` | `REG_DWORD` | Disables the `go-mapi Auto Update` SYSTEM Scheduled Task (`--update-check-silent`). |
| `DisableUpdateChecks` = `1` | `REG_DWORD` | Disables both the Scheduled Task and in-app update checks. |

Per-user settings in `%APPDATA%\go-mapi\settings.json`:
- `"mode"`: `"manual"` (default) or `"auto-draft"` (invalid values are reported rather than silently changed)
- `"autostart_enabled"`: `true` / `false`
- `"update_checks_enabled"`: `true` / `false`

## Network & OAuth

- **Gmail API:** `https://www.googleapis.com` and `https://oauth2.googleapis.com`
- **Updates:** `https://updates.lachispa.dev/marcfargas/go-mapi/desktop/latest.json` (redirects to signed GitHub Release MSI; SHA-256 + Windows Authenticode verified before `msiexec` runs)
- **Custom Google Workspace OAuth client:** Enterprises wanting an internal-only OAuth consent screen can set machine environment variables `GOMAPI_OAUTH_CLIENT_ID` and `GOMAPI_OAUTH_CLIENT_SECRET` (Desktop app OAuth client).

## Diagnostics & troubleshooting

| Location | Purpose |
| --- | --- |
| `%APPDATA%\go-mapi\app.log` | User app runtime log |
| `%ProgramData%\go-mapi\update.log` | Verbose `msiexec` log from `--update-check-silent` |
| `%LOCALAPPDATA%\go-mapi\queue\` | Pending JSON envelopes, attachments, `errors/`, and `warnings/` |
| `HKCU\SOFTWARE\Clients\Mail` | If set to another client (e.g. Outlook), overrides machine `HKLM` registration for that user |

For support or bug reports, use [GitHub Issues](https://github.com/marcfargas/go-mapi/issues).
