# README

## About

This is the official Wails Svelte-TS template.

## Live Development

To run in live development mode, run `wails dev` in the project directory. This will run a Vite development
server that will provide very fast hot reload of your frontend changes. If you want to develop in a browser
and have access to your Go methods, there is also a dev server that runs on http://localhost:34115. Connect
to this in your browser, and you can call your Go code from devtools.

## Building

To build a redistributable, production mode package, use `wails build`.
## Component boundary

This is the per-user Wails queue consumer. Build it with `just build-user` at
the repository root; test it with `just test-user` and `just e2e-user`. It consumes queue-v1 and
can start with an empty queue when no interceptor is installed. The app does
not install, register, elevate, or download the machine-wide interceptor.

The app has an independent version and counterpart range. See
`../../docs/component-compatibility.md`. Release builds embed only the app
version and its required interceptor bounds; supported rolling-upgrade pairs,
not a shared repository tag, are the compatibility contract.

## Windows 11 share registration

At startup `share_target_windows.go` registers `go-mapi-shell.msix` from the
install folder for the current user, so that go-mapi appears in the Share sheet
and the Explorer menu. It does so only on Windows 11 desktop editions, only from
the executable the MSI installed, and only when that package version is not yet
registered. Failures are logged and retried at the next start. The receiver and
the Explorer command are in `src/shell/`; the package is in `src/installer/msix/`.

## User settings

Canonical settings live at `%APPDATA%\go-mapi\settings.json`. `mode` is
exactly `manual` or `auto-draft`; unknown values and malformed/unreadable
files are preserved and shown as actionable errors. They are never silently
reported as manual. Unknown additive JSON fields are accepted.

`autostart_enabled` is the user's requested state and defaults to `true` when
absent. It is distinct from Windows' registered/effective startup state.
Windows can still disable startup by user action or policy, which the app must
report with a link to `ms-settings:startupapps`.

`theme` is `system`, `light` or `dark` and selects the app's appearance. When
absent or `system`, the app follows the Windows app theme, including changes
made while it is running. The Theme control under Preferences changes it; an
unsupported value is reported like an unsupported `mode`. The saved value also
sets the titlebar and the window background the app starts with.

At runtime the Store channel reads and changes
`Windows.ApplicationModel.StartupTask`; it requests enablement only from an
explicit user action and never overrides `DisabledByUser` or
`DisabledByPolicy`. The standalone channel reads back the Task Scheduler XML,
requires the exact current executable plus `--startup`, and requires
`InteractiveToken`/`LeastPrivilege` before reporting a registration healthy.

The app's always-available “Email with Send To” guidance explains that
Windows Send to > Mail recipient and other Simple MAPI calls can create Gmail
drafts when the system component is installed and the running user app is
signed in. A suite installation includes both components; user-app-only
packages do not install the system component. Missing or incompatible system
components use the existing installation or repair guidance. go-mapi does not
currently handle mailto links or register a MAILTO handler in Windows Default
Apps. Drafts are never sent automatically. See
`../../docs/email-integration-verification.md` for functional verification.

## Distribution

All user-app channels are x64, per-user, and non-elevated:

- Store: full-trust MSIX with an ordinary user-controlled StartupTask;
- direct: separately signed, current-user NSIS installer;
- winget: the exact signed direct-installer GitHub Release artifact.

The MSIX disables filesystem-write virtualization and declares
`unvirtualizedResources`, keeping `%APPDATA%\go-mapi` and
`%LOCALAPPDATA%\go-mapi\queue` canonical across channels. That capability and
the reserved package identity require Partner Center approval. Normal removal
preserves those paths and saved credentials; only the standalone uninstall
checkbox (or a separately confirmed in-app action for Store users) invokes
`--purge-user-data`.

Use `just package-user` for unsigned MSIX/NSIS validation through the CI packaging
job. CI and releases share the GitHub `package-user` action; it consumes an explicit
EXE, build manifest, version and package identity. The release workflow packages
the signed EXE and verifies the signed containers with `just verify-user-distribution`.
Public GitHub Actions releases fail closed unless the app EXE and both packages
complete the configured signing route. No app package contains or registers
the interceptor.

## Channel handoff

Direct and winget are one standalone identity. Store/standalone transitions
use `%APPDATA%\go-mapi\channel-handoff-v1.json`, written atomically with a
per-transition random token. The target process acquires the existing session
mutex before replaying the journal, removes only the known per-user source
registration, verifies the source is absent, and deletes the journal only
after verification. Any malformed journal, target mismatch, removal failure,
or verification failure exits before `NewApp` can start the queue watcher.

Standalone-to-Store gives Store precedence, launches the configured Partner
Center package family/AUMID, and lets the packaged target run the known
preserve-data uninstaller. Store-to-standalone is initiated by the installer’s
`--handoff-from-store` call: the running Store app accepts shutdown only when
the per-user journal is valid, then the standalone helper removes the current
user package. Interrupted phases are safe to retry.
