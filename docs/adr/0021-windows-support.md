---
status: accepted, amends ADR-0001, ADR-0007 and ADR-0011
---

# fh runs natively on Windows 11

fh is macOS only: ADR-0001 says "macOS only for v1. Linux needs a build target; Windows needs ConPTY", and ADR-0011 kept that. A Windows developer can't install fh at all. The ConPTY reason no longer holds: Agents speak ACP over stdio pipes with no terminal (ADR-0003), and the terminal fallback was never built. We grilled this on 2026-11-30 and wrote it up as Spec #367.

## Decision

- **Native Windows 11, amd64 and arm64.** `fh.exe` runs from PowerShell with Windows paths and Windows processes. WSL2 is not needed and is not a tested target.
- **Full parity.** Windows support is done when every screen and flow works as on macOS: Sessions, Worktrees, Autopilot, Child Sessions, the Inbox, Notifications and the Update notice.
- **Users only.** People who run fh get native Windows. People who work on fh from Windows use WSL2; `make check`, `make dev` and `make stress` stay as they are.
- **No shell.** fh starts git, gh and the Agent CLIs directly as processes, as today, and never through `sh`, `cmd` or PowerShell. The docs show PowerShell in Windows Terminal.
- **`fh.exe` first, then the app.** The first Windows releases are `fh.exe` with the UI in the browser (ADR-0001). The Windows app comes after the macOS app (#152) and does what ADR-0011 says, with winget in place of Homebrew and a tray icon in place of the menu-bar icon.
- **winget and zip files.** Releases add `fh_windows_amd64.zip` and `fh_windows_arm64.zip`. A winget package installs and updates fh: first as a portable package that points at the zip, later pointing at the app's installer.
- **Unsigned.** `fh.exe` has no code signature. The README explains the SmartScreen warning, as it explains the macOS quarantine.
- **Notifications.** When no fh tab can notify, fh shows a Windows toast.
- **Update notice.** On Windows it names `winget upgrade`; in the app, the update button runs it.
- **Config path.** fh keeps config, state and logs in `.config/fullharness` under the home folder on every system: `%USERPROFILE%\.config\fullharness` on Windows.
- **CI.** A `windows-latest` job runs on every PR from the first Ticket. It starts with the build and grows to the full `make check`. It follows the macOS rule: a PR is done only when the job is green, even while GitHub does not require it.
- **Real Agents.** The real-Agent smoke test stays out of CI (ADR-0007). The maintainer runs it on a Windows 11 machine with each Agent before Windows support counts as shipped.

## Considered options

- **WSL2 only.** Rejected: WSL2 is Linux, so it costs little, but the user must install WSL and keep every repo inside it. That is not what a Windows user means by support.
- **A native toolchain for contributors.** Rejected for now: it means porting the Makefile and its scripts, for no gain to people who run fh.
- **Browser UI only, no Windows app.** Rejected: the user wants the same app on both systems. It costs a dependency on #152.
- **Wait for #152, then build everything.** Rejected: `fh.exe` with the browser UI needs nothing from #152, so Windows users get a working fh sooner.
- **Scoop.** Rejected: the user must install Scoop first. winget ships with Windows 11.
- **`%AppData%\fullharness`.** Rejected: the usual Windows place, but it needs a lookup per OS and two paths in the docs. git and Claude Code also keep dot-folders in the home folder on Windows.
- **A signed binary from the first release.** Rejected for now: a certificate costs money every year and puts a secret in CI. Revisit if the warning turns users away.
- **Windows as a required check.** Rejected for now: one test that fails on timing would block every merge (#153). The macOS rule gives the same result by agreement.
- **Linux in the same Feature.** Rejected: a third system to check by hand. The work here (files per OS, Go-built test fakes) makes Linux cheaper later.
- **Windows 10.** Rejected: Microsoft ended its support in October 2025.

## Consequences

- ADR-0001's "macOS only" becomes "macOS and Windows". Linux is still not a release target.
- ADR-0007's gate runs on three systems. The Windows job runs `make check` under Git Bash on the runner, so the Makefile needs no port.
- The code gets its first files per OS (`_unix.go`, `_windows.go`): stopping an Agent's process tree, opening a file without following links, opening the browser, and showing a native Notification.
- Stopping an Agent needs a new mechanism on Windows, which has no process groups or signals. The Spec uses a Job Object; `go.mod` gains `golang.org/x/sys`.
- Paths that git prints (`C:/...`) and paths Go builds (`C:\...`) must compare as equal, so every path read from git is cleaned before fh stores or compares it.
- Tests can no longer use `#!/bin/sh` fake binaries. They become Go programs, on all systems.
- arm64 is built and not tested until CI has a runner for it.
- The Windows app waits for #152. Until then a Windows user has no tray icon, and a toast may not be possible (see Still open).
- The repo gains `.gitattributes` so a clone on Windows keeps LF line endings.

## Still open

- The installer format of the Windows app, and how the app gets WebView2 on a machine that lacks it. To settle when #152 is merged.
- How fh shows a toast before the app exists. A toast needs an app identity, which `fh.exe` alone may not have. Until then: Notifications in an fh tab only.
- Whether winget accepts an unsigned zip as a portable package. The release Ticket checks it.
- `internal/proc` gives `gh` and the classifier files in place of pipes (#266). On Windows a file that a child of the command still holds can't be deleted, so its `fh-proc-*` folder stays in `%TEMP%`. Whether fh removes leftover folders at start: to settle with the Windows port.
