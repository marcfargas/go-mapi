# Local Windows development

Use the Windows host for compilation and frontend feedback, and a disposable
Windows Sandbox for registration, certificate and installer effects.
The commands below target the current machine-wide MSI and the Windows 11 shell
package it installs.

## Install tools

Scoop is preferred. Open a fresh PowerShell after installing tools so its PATH
includes the new directories.

```powershell
scoop install go cmake ninja just mingw-mstorsjo-llvm-ucrt windows-sdk-buildtools
scoop bucket add extras
scoop install nsis@3.11
scoop bucket add versions
scoop install versions/dotnet8-sdk
scoop install versions/nodejs20

# Scoop's current Go may be newer than the qualified Wails toolchain.
$env:GOTOOLCHAIN = 'go1.25.14'
go version
go install github.com/wailsapp/wails/v2/cmd/wails@v2.12.0
npm ci
npx playwright install chromium
```

The project qualifies Go 1.25.x, Wails 2.12.0, NSIS 3.11 and .NET 8. WiX 4.0.5
is restored by the MSI projects; a global WiX installation is unnecessary.
CI uses Node 22; `just doctor-windows` accepts Node 20 or 22. The box's preinstalled
Node 26 failed the Vitest localStorage setup; use Node 20 or 22 for this checkout.
Scoop can keep both versions installed. Verify `node --version` in the build
shell. Do not change the dependency lockfile merely to set up the box.

Install developer tools explicitly as above, open a fresh shell, then check Go
and Node:

```powershell
$env:GOTOOLCHAIN = 'go1.25.14'
just doctor-windows
```

GitHub runner setup belongs to the shared `setup-windows` action.
Scoop's SDK buildtools package supplies
`makeappx.exe` and `signtool.exe` without the full Visual Studio installation.
`just package-shell` uses `makeappx.exe`; sign its output before `just package-msi`.

The x64 native build includes `src/shell`, which uses C++/WinRT. The first build
downloads the pinned `Microsoft.Windows.CppWinRT` package from nuget.org, checks
its SHA-256 and generates the headers in `build-x64/` from the Windows metadata
of the machine. Build on Windows 11 or Windows Server 2025.

## Host feedback

```powershell
just test-user
just check-user
just e2e-user
just test-windows-tooling        # includes just test-release
just check-windows               # doctor-windows and every check above except e2e-user

# Compile both native architectures, including their test binaries.
just build-native-tests x64
just build-native-tests x86
```

`just test-system` runs CTest, including a harness that writes to the canonical
queue. Run that execution in the guest, and use the guest for the broader
`just test-windows` and `just check-portable` recipes on Windows.
Serialize frontend/Wails build recipes within one checkout: Vite replaces
`frontend/dist`, which Go embeds. Concurrent builds can temporarily remove those
inputs and cause a misleading embed failure.
Use a checkout path without spaces for native builds. The current GNU linker
`--output-def` argument is unquoted; an alternate checkout containing spaces
failed during local setup. The selected development checkout has no spaces.

For a development app build, supply the OAuth variables privately through the
existing `.env.local` or environment mechanism and run `just build-user`.
Without real credentials, explicit non-secret fixture values can prove
compilation; that binary cannot authenticate and is not shippable. Never publish
fixture credentials or infer real OAuth acceptance from a compile.
Release-mode builds also require `GOMAPI_ADMIN_RELEASE_METADATA_URL` to be a
bare HTTPS origin without a path, credentials, query or fragment. The App
queries its `/machine/system/targets.json` endpoint. For disposable package
fixtures use the origin selected by the machine test scripts; do not embed that
origin in a distributable release.

`just package-shell` and `just package-msi` build the shell package and the MSI from
the app and interceptor outputs. The MSI also needs the arm64 interceptor, which
`just build-system` does not build: run `just build-native-tests arm64`. Releases come from the release workflow, which owns
the tag, version, signing and publication gates.

## Windows Sandbox

Enable virtualization and the Windows Sandbox feature. Run PowerShell 7 from
an interactive Windows desktop with `wsb` on PATH. The runner rejects service
session 0 and refuses to start while another sandbox is running.

Run `just sandbox-smoke` to check the guest setup. Follow the
[Sandbox procedure](../tests/sandbox/README.md) to prepare selected inputs with
`just prepare-native-inputs` and run the guest script with `just sandbox-test`.

Build machine signing fixtures inside the guest: the fixture builder creates
machine certificates and imports trust before it builds packages. Keep manifests
and artifacts at the paths recorded inside that guest. A T3 worktree's `.git`
file points outside the checkout; mapping only the worktree does not create a
usable guest Git repository. Use an independent disposable clone/archive with
explicit source identity and record relevant dirty input changes.

## Evidence and limits

Keep a unique run directory under ignored `test-results/`; retain unique evidence
under `$env:LOCALAPPDATA/agent-work/retained/go-mapi/<task>` when it must outlive
scratch cleanup. Record source revision, dirty input changes, tool versions,
artifact hashes, commands, results and exact cleanup. Export guest evidence before
discarding it, including failure logs.

Same-boot Sandbox testing does not establish actual reboot/postboot, no-user,
RDS/multi-user, live Gmail, native desktop or Store acceptance. Follow
[the component gate](component-integration-gate.md) and
[installed email verification](email-integration-verification.md) for those
boundaries. Existing release signing and required CI gates remain separate.

Project agent procedures live under `.agents/skills`: `go-mapi-capture`,
`go-mapi-docs`, `go-mapi-verification` and `go-mapi-windows-build`. Claude
entrypoints under `.claude/skills` point to the same maintained source using
ordinary files so Windows checkouts require no symlinks.
Restart/refresh the target host to test its native skill catalog; source presence
alone does not prove automatic selection.

## Command ownership

Just owns development commands. GitHub workflows call the same component scripts and
own runner provisioning, dependencies, artifact transport, signing and publication.
Recipes that depend on `_require-disposable` refuse to run on a development host,
including under act.

Build and package implementations live beside their components: app commands in
`src/app`, machine packaging in `src/installer/msi`, signing
support in `distribution/signing`, and desktop/performance probes in `tests`.
`just test-windows-tooling` and `just test-attachment-tooling` exercise these owners without installing the product.
The removed `scripts/` directory has no replacement general-purpose script area.
Existing immutable app manifests retain explicit compatibility with their original
builder identifiers; new manifests identify the public Just command.

The default [Windows e2e suite](component-integration-gate.md) installs the
selected Suite in a fresh Sandbox and includes the real Explorer SendTo journey
before x86/x64 queue integration. It builds its fake/probe locally. Hosted CI's
explicit `-ComponentOnly` mode covers queue integration without desktop acceptance.
The lower-level [installed attachment smoke](../tests/installed-attachment/README.md)
uses the guest's existing non-elevated desktop user and an already-installed suite.
It creates no accounts, migrates no profiles and provisions no virtual disks.
Focused Go path tests retain junction handling and escape rejection; the optional
real-volume test is separate from ordinary release acceptance. Historical alpha.7
transport/signature and alpha.9 incident machinery are retired. Current tooling
contracts do not establish a fresh installed smoke pass.
