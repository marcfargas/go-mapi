# go-mapi

> Right-click any file in Windows Explorer, click "Send to → Mail recipient",
> and the email appears ready to send in Gmail.
>
> No configuration. No subscription fees. [Completely open source](https://github.com/marcfargas/go-mapi).

[![Watch the demo](https://img.youtube.com/vi/gxTpMXVdP40/maxresdefault.jpg)](https://youtu.be/gxTpMXVdP40)

## What it does

go-mapi connects Windows **Send to → Mail recipient** (Simple MAPI) to your
Gmail or Google Workspace account. Any Windows app that uses Simple MAPI —
File Explorer, Word, Excel, accounting and ERP software — routes the email
to Gmail as a draft you can review before sending.

- Works with both 32-bit (`x86`) and 64-bit (`AMD64`) Windows apps
- Drafts land in Gmail — review and send normally, nothing is sent automatically
- Manual or automatic draft creation (switch any time in the window)
- Your emails go directly to Gmail's servers — nowhere else
- Does not hijack `mailto:` links or Windows Default Apps `UserChoice`

Use Explorer's **Send to → Mail recipient** (under **Show more options** on
Windows 11).

On Windows 11 you can also:

- pick **go-mapi** in the Windows **Share** sheet, from Explorer or any app that
  shares files, text or links. The title becomes the subject, text and links the
  body, and files the attachments.
- right-click files in Explorer and choose **Email with go-mapi**, without
  opening *Show more options*.

Both appear after go-mapi has started once in your account. Folders cannot be
attached; compress them first.

## Requirements

- Windows 10 or Windows 11 (`x64`) with **Microsoft Edge WebView2 Evergreen Runtime** (preinstalled on Windows 11; on Windows 10 install from [Microsoft](https://developer.microsoft.com/microsoft-edge/webview2/))
- Administrator permission for installation (required to register the Simple MAPI DLL in `HKLM`)
- A Gmail or Google Workspace account

## Install

go-mapi ships as a single signed machine-wide MSI (`go-mapi-<version>-x64.msi`)
containing the tray app (`go-mapi.exe`) and both `x86` and `AMD64` MAPI DLLs.
Each Windows user on the machine keeps their own settings, queue, and Gmail sign-in.

- **Direct download:** Download `go-mapi-<version>-x64.msi` from [GitHub Releases](https://github.com/marcfargas/go-mapi/releases), double-click it, and approve UAC.
- **winget:** `winget install MarcFargas.go-mapi` (available once published to the winget catalog).
- **Silent / enterprise install:** See [ENTERPRISE.md](ENTERPRISE.md).

After installing, open **go-mapi** from the Start Menu (or trigger *Send to → Mail recipient* — the DLL automatically starts go-mapi in the system tray) and sign in with Google when prompted.

> **Upgrading from go-mapi v3.x or v2.x?**
> Uninstall the older version first via **Settings → Apps → Installed apps**, then
> install v4.0 (you will sign in to Gmail again afterward). Running v3.x and v4.0
> side-by-side is blocked by the installer.

## How to use it

Trigger **Send to → Mail recipient** in any Windows app. If a program was
already open before you installed go-mapi, restart that program so Windows loads
the new MAPI provider.

- **Manual mode** (default): queued emails appear in the go-mapi window until you click **Create draft**.
- **Auto mode**: go-mapi creates the Gmail draft immediately and shows a Windows notification.

## Automatic updates

By default, the MSI registers an hourly Windows Scheduled Task (`go-mapi Auto Update`)
that checks `https://updates.lachispa.dev/marcfargas/go-mapi/desktop/latest.yml`,
downloads the signed MSI, verifies its SHA-256 hash and Windows Authenticode
signature, and installs it silently without forcing a reboot.

You can also check for updates from the app window (**Updates**) or tray menu.
Update checks never include email, account, or message data.

Administrators can opt out at install time (`AUTOUPDATE=0`) or via Group Policy
(`HKLM\SOFTWARE\Policies\go-mapi\DisableAutoUpdate = 1`).
`DisableUpdateChecks = 1` under the same key also turns off update checks in the app.
See [ENTERPRISE.md](ENTERPRISE.md).

## License

LGPL-3.0-or-later — free and open source. See [LICENSE](LICENSE).

---

- IT administrators & fleet deployment (silent install, GPO, RDS/Citrix): [ENTERPRISE.md](ENTERPRISE.md)
- Contributors & maintainers: [DEVELOPMENT.md](DEVELOPMENT.md)
