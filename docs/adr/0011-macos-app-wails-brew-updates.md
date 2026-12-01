---
status: accepted, amends ADR-0001
---

# fh ships as a Wails .app in a DMG; Homebrew installs updates; channels come from the version

fullharness ships as a universal macOS `.app` inside a DMG. The `.app` is built with Wails v3, so the Go server and a webview window run in one process, and a menu-bar icon keeps fh running after the window closes. The `.app` contains no updater: it shows an Update notice, and its update button runs `brew upgrade --cask`. Decided in issue #152.

This changes one part of [ADR 0001](./0001-go-binary-with-browser-ui.md): the UI is no longer only a browser tab, and fh now has an app bundle. The rest of ADR 0001 (one Go binary, UI embedded in it, macOS only) still holds.

## Decision

- **Window and menu bar**: closing the window keeps fh and its Sessions running in the menu bar. "Quit fh" warns while Sessions are running.
- **Dock icon**: fh is a regular app with a Dock icon next to the menu-bar icon, not a menu-bar-only app. That gives Cmd+Tab and the standard app menu, which is what makes copy and paste work in the window. Decided on 2026-11-30 (Spec #382).
- **One codebase, one build tag**: the window is part of `cmd/fh`, in files that compile only with the Go build tag `app` on macOS (`make app`). `internal/desktop` holds the only Wails import. Without the tag, `fh` is the CLI that opens a browser tab, and nothing of Wails compiles: the tar.gz build keeps `CGO_ENABLED=0`, and Linux CI needs no GTK or WebKit headers. A second binary was rejected, because the binary inside the `.app` is also the `fh` command (see CLI below).
- **The window loads fh's own server**: `http://127.0.0.1:<port>`, the URL a browser tab gets. Wails' asset handler refuses WebSocket upgrades, and this way the token, cookie and origin checks are the same in both. `Info.plist` allows local networking for it.
- **Links**: a webview follows no link that asks for a new tab. The app marks its window (`window.fhWindow`), and there the UI sends such links to `POST /api/open-external`, which opens `http(s)://` and `vscode://file/` URLs with macOS and refuses any other. The mark belongs to the window, not the server, so a browser tab on the same fh keeps opening links itself.
- **Notifications**: the app shows every Notification through macOS's notification centre (Wails' notifications service), not through a tab or `osascript`: it carries fh's name and icon, and a click comes back to fh. The server hands them to the app (`app.Options.Notify`); the rules for when one fires stay in the server. A click shows the window and tells the page which Session to open with an event on `window` (`fh:open-session`), so a browser tab on the same fh does not switch. Wails runs script in a window only after its own page script reported ready, which fh's page does not have; the script that marks the window sends that message (`wails:runtime:ready`), read in the Wails v3.1.0 source. This is one more thing to check when Wails moves. The first Notification asks macOS for permission; a refusal is logged once. A binary with the `app` tag that runs outside a bundle has no bundle identifier and notifies as the CLI does. So does an fh that a terminal started and whose UI the app's window shows: the Notifications come from the server, and that server is not the app. Built in #388.
- **PATH**: an app started from Finder or the Dock gets launchd's short PATH, without the Agent CLIs. At start, when no terminal started it, the app reads PATH from the user's login shell.
- **No updater code**: Homebrew installs updates. The cask installs the `.app` and does not set `auto_updates`.
- **Update notice**: fh checks GitHub Releases at launch and every 24h. It shows "Update to vX…" in the menu bar and a banner in the UI that the user can dismiss. "Skip this version" is saved in state.
- **Update button**: runs `brew upgrade --cask fh` (or `fh@beta`). Without Homebrew it links to the DMG.
- **Updating mid-Session**: the update button lists the running Sessions and Autopilot. The user confirms the update, or picks "Update when idle".
- **Release channels**: stable uses normal tags (`v0.3.0`); beta uses prerelease tags (`v0.3.0-beta.2`). Each channel has its own cask: `fh` and `fh@beta`. To switch channel, the user installs the other cask.
- **Channel of a running app**: read from its own version. A prerelease suffix means beta. There is no setting.
- **Downgrade safety**: `state.json` gets a `schema_version`. An older fh refuses to start on newer state and says why, instead of silently dropping fields it does not know.
- **DMG build**: a new `make dmg` target will pack the universal (arm64 + amd64) `.app` with `hdiutil`, and `release.yml` will upload the DMG to the GitHub Release.
- **CLI**: the `fh` binary ships inside the `.app`. `fh` will open or focus the app window, and a planned `fh --browser` flag will keep today's browser-tab behaviour.
- **tar.gz binaries**: `fh_darwin_*.tar.gz` keep being published next to the DMG for users who only want the CLI.

## Considered options

- **Launcher `.app` that opens the browser**: least work, but no window of its own and no menu-bar icon.
- **Tauri with fh as a sidecar**: has an official updater, but adds a Rust toolchain and a second process.
- **Swift shell with Sparkle**: has mature updates and channels, but adds Xcode and Swift to the build and runs fh as a child process.
- **In-app updater (the app downloads and replaces itself)**: works without Homebrew, but means more code to write and test, and it would fight Homebrew over who owns the installed version.
- **A version picker for any release**: rejected. Moving to an older release can lose state (see Downgrade safety), and the beta channel covers what users need.

## Consequences

- Wails needs CGO on macOS (the build has `CGO_ENABLED=0` today), so release builds stay on macOS runners.
- **Homebrew users keep the `fh` command.** The cask declares a `binary` stanza pointing at `fh.app/Contents/MacOS/fh`, so Homebrew puts `fh` on PATH as it does today. Users who `brew upgrade` from today's bare binary keep the `fh` command.
- **DMG users get the command through a menu item.** "Install command-line tool" symlinks the binary inside the `.app` into `~/.local/bin`.
- **Gatekeeper**: the `.app` is ad-hoc signed, not notarized, because only a few trusted users install it.
  - The cask's postflight removes the quarantine flag from `fh.app`. Today's hook in `.goreleaser.yaml` removes it from `{{ .StagedPath }}/fh`, the bare binary; it moves to the `.app`.
  - DMG users open the app once through System Settings → Privacy & Security → Open Anyway. Right-click → Open no longer bypasses Gatekeeper on macOS 15.
- Users without Homebrew get the Update notice and a link to the DMG, but no one-click update.
- An update restarts fh and stops running Sessions, which is why the update button lists them first.
- Moving from beta to stable can mean running an older version. The `schema_version` check makes that fail loudly instead of losing state.

## Still open

- Paying for an Apple Developer ID and notarizing the `.app` before any public audience.
- Whether GoReleaser's DMG and app-bundle features are Pro-only. That assumption is why `make dmg` uses `hdiutil`.
- Whether Wails' CGO-free `purego` backend is good enough for the universal build. It would let both architectures build without a C cross toolchain. The DMG Ticket (#392) tries it.
- A Wails update can break the window build, and only the macOS CI job compiles it. Wails moves by hand, not with the weekly dependency group.
