---
status: accepted, amends ADR-0001, amended by ADR-0032
---

# fh ships as a Wails .app in a DMG; Homebrew installs updates; channels come from the version

fullharness ships as a universal macOS `.app` inside a DMG. The `.app` is built with Wails v3, so the Go server and a webview window run in one process, and a menu-bar icon keeps fh running after the window closes. The `.app` contains no updater: it shows an Update notice, and its update button runs `brew upgrade --cask`. Decided in issue #152.

This changes one part of [ADR 0001](./0001-go-binary-with-browser-ui.md): the UI is no longer only a browser tab, and fh now has an app bundle. The rest of ADR 0001 (one Go binary, UI embedded in it, macOS only) still holds.

## Decision

- **Window and menu bar**: closing the window keeps fh and its Sessions running in the menu bar. "Quit fh" warns while Sessions are running.
- **Dock icon**: fh is a regular app with a Dock icon next to the menu-bar icon, not a menu-bar-only app. That gives Cmd+Tab and the standard app menu, which is what makes copy and paste work in the window. Decided on 2026-11-30 (Spec #382).
- **Quit warning**: Quit fh, Cmd+Q and the Dock's Quit ask fh first (#386). A Session that is Starting, Working or Waiting, or a Feature whose Autopilot status is running (since ADR-0032 also a waiting or running Background action), makes fh refuse the quit, show the window and send it a `quit-warning` event; the UI lists them from `GET /api/running` and its Quit button calls `POST /api/quit`, which only the app serves. The dialog is fh's own, not a native one, because the window loads fh's server without Wails' JavaScript runtime, and Wails' `ExecJS` holds a script back until that runtime reports ready; the event channel is the one way from fh to its window. A browser tab on the same fh gets the event too and ignores it. Focus starts on Cancel, so Enter cancels: the dialog exists to stop a quit nobody meant, and Cmd+Q then Enter is one (decided by the user on 2026-12-01). A signal (Ctrl+C, SIGTERM) quits without asking. A quit of an app whose window shows an fh that a terminal started never asks, because that fh keeps running.
- **One codebase, one build tag**: the window is part of `cmd/fh`, in files that compile only with the Go build tag `app` on macOS (`make app`). `internal/desktop` holds the only Wails import. Without the tag, `fh` is the CLI that opens a browser tab, and nothing of Wails compiles: the tar.gz build keeps `CGO_ENABLED=0`, and Linux CI needs no GTK or WebKit headers. A second binary was rejected, because the binary inside the `.app` is also the `fh` command (see CLI below).
- **The window loads fh's own server**: `http://127.0.0.1:<port>`, the URL a browser tab gets. Wails' asset handler refuses WebSocket upgrades, and this way the token, cookie and origin checks are the same in both. `Info.plist` allows local networking for it.
- **Links**: a webview follows no link that asks for a new tab. The app marks its window (`window.fhWindow`), and there the UI sends such links to `POST /api/open-external`, which opens `http(s)://` and `vscode://file/` URLs with macOS and refuses any other. The mark belongs to the window, not the server, so a browser tab on the same fh keeps opening links itself.
- **Notifications**: the app shows every Notification through macOS's notification centre (Wails' notifications service), not through a tab or `osascript`: it carries fh's name and icon, and a click comes back to fh. The server hands them to the app (`app.Options.Notify`); the rules for when one fires stay in the server. A click shows the window and tells the page which Session to open with an event on `window` (`fh:open-session`), so a browser tab on the same fh does not switch. The Notification of a failed Background action opens the Inbox instead (ADR-0032). Wails runs script in a window only after its own page script reported ready, which fh's page does not have; the script that marks the window sends that message (`wails:runtime:ready`), read in the Wails v3.1.0 source. This is one more thing to check when Wails moves. The first Notification asks macOS for permission; a refusal is logged once. A binary with the `app` tag that runs outside a bundle has no bundle identifier and notifies as the CLI does. So does an fh that a terminal started and whose UI the app's window shows: the Notifications come from the server, and that server is not the app. Built in #388.
- **PATH**: an app started from Finder or the Dock gets launchd's short PATH, without the Agent CLIs. At start, when no terminal started it, the app reads PATH from the user's login shell.
- **No updater code**: Homebrew installs updates. The cask installs the `.app` and does not set `auto_updates`.
- **Update notice**: fh checks GitHub Releases at launch and every 24h. It shows "Update to vX…" in the menu bar and a banner in the UI that the user can dismiss. "Skip this version" is saved in state. Built in #390:
  - The check runs in the background with a 10 s timeout, so a start never waits for GitHub. A check that fails shows nothing and writes one line to `fh.log`; the next check asks again.
  - fh takes the newest release by version, not the first in GitHub's list. A stable fh skips every release that has a prerelease tag or that GitHub marks as a prerelease. Drafts never count.
  - The server holds the notice, not the tab: the snapshot has an `update` field, and an `update` event follows each change. Dismiss (`POST /api/update/dismiss`) hides the banner in every tab until the next launch; Skip (`POST /api/update/skip`) saves `skippedVersion` in `state.json`. A release newer than the dismissed or skipped one shows a new notice.
  - The menu-bar item shows and hides with the banner, so a dismissed notice has no menu item either. A click on the item shows the window, where the banner and its update button are.
  - `skippedVersion` raised `schema_version` to 2: an fh that writes 1 would drop the field, and the user would get the notice they skipped again.
  - `update_check = false` in `config.toml` turns the check off. The `fh` command also takes `--releases-url`, which tests point at a local server; empty turns the check off too. Inside fh the check is off unless a Releases URL is given, so a test that gives none can't reach GitHub.
- **Update button**: runs `brew upgrade --cask fh` (or `fh@beta`). Without Homebrew it links to the DMG. Built in #391:
  - fh asks `brew list --cask <cask>` once per check that finds a release. Only when that succeeds is the button "Update"; with no `brew` on PATH, or a brew that did not install the cask, it is "Download", a link to `releases/download/v<version>/fh_<version>.dmg`. GitHub has no fixed link to the newest DMG, so fh builds the link from the tag.
  - fh sets `HOMEBREW_AUTO_UPDATE_SECS=60` for the upgrade unless the user set that variable. Homebrew fetches its taps at most once in 24 hours before an upgrade (read in `Library/Homebrew/utils/auto-update.sh`), so without it brew would not see a release that came out since the last fetch and would answer that fh is up to date. Not tried against the real Homebrew: no test runs it.
  - brew runs in fh's folder, with its two output streams kept together; fh keeps the last 16 KB. A brew that exits with an error leaves fh running, and the banner shows that output and the command to run by hand.
  - After a good upgrade the app starts again: a helper process waits for the app to end and opens the bundle with the launch's arguments, and the app quits without the Quit warning, because the user saw the list before they confirmed. An fh started from a terminal has nobody to start it again; its banner says that the release is installed and to quit and start fh.
  - brew exits 0 too when it had nothing to upgrade to. So after a brew that exits 0, fh reads the installed version with `brew list --cask --versions <cask>`, which brew answers without the network. When that is not the announced release, fh does not start again: it keeps running, and the banner says "Homebrew does not have vX yet" with "Try again". An fh that came back as the old release would offer the same update at once.
  - The update's status is part of the notice in the snapshot (`waiting`, `upgrading`, `failed`, `not-yet`, `updated`), so every tab shows the same. `POST /api/update/start` takes `when`: `now` or `nothing-runs`; `POST /api/update/cancel` ends a wait. While brew runs, fh refuses Dismiss, Skip and a second start.
  - While the status is `upgrading`, fh takes no new work, because the restart would cut it. `POST /api/sessions` and a Session's `prompt` answer 409 with "fh is updating and restarts in a moment", which the UI shows where it shows any refused command. Autopilot starts no turn, and an idle Feature's Autopilot status carries the reason "fh is updating". A failed upgrade, and one that installed nothing, lift all three; Autopilot then goes on at its next look.
- **Updating mid-Session**: the update button lists the running Sessions and Autopilot. The user confirms the update, or picks "Update when nothing runs". Decided by the user on 2026-12-02:
  - The list is the Quit warning's (`GET /api/running`). With nothing running there is no dialog: one click updates.
  - The button says "nothing runs", not "idle": Idle is a Session state and idle is an Autopilot status, and the wait is about neither.
  - "Update when nothing runs" waits while a Session is Starting or Working, or Waiting on an open permission request, or a Feature's Autopilot status is running, or a Background action waits or runs (ADR-0032). A Session that is Waiting only because nobody has read its finished turn holds nothing back: an update cuts no work there. The dialog and the Quit warning still list that Session. fh looks again each time a Session changes state and each time the Autopilot statuses change. The wait lives in memory; a quit ends it.
  - The mark that a turn is unread does not survive a restart, so after the update such a Session no longer shows as Waiting (#445).
  - A Feature counts as running for the whole turn and while the turn-end classifier runs: its Autopilot status changes only once the verdict is recorded. After that, while Autopilot reads the board and prepares the next Session, nothing holds the update back, and it can start there. It cuts no turn, and Autopilot starts none while brew runs. After the restart Autopilot goes on at its first look, about a minute after launch.
  - In the dialog, focus starts on "Update when nothing runs", so Enter stops nothing; "Update now" is the primary button.
  - Dismiss and Skip end a wait.
- **Release channels**: stable uses normal tags (`v0.3.0`); beta uses prerelease tags (`v0.3.0-beta.2`). A prerelease tag is published as a GitHub prerelease, which GitHub never shows as "latest", and it does not update the `fh` cask (#393). Each channel has its own cask: `fh` and `fh@beta`. To switch channel, the user installs the other cask.
- **Channel of a running app**: read from its own version. A prerelease suffix means beta. There is no setting.
  - Every build is stamped with a version: a release with its tag without the `v` (`0.3.0`, as GoReleaser does it), `make build` and `make app` with `git describe`, a plain `go build` with `dev`.
  - A source build has no Release channel, so it gets no Update notice. fh takes a version for a source build when it is `dev`, a `git describe` between tags (`v0.3.0-12-g4f9c2ab`), a tree with uncommitted changes (`-dirty`), a GoReleaser snapshot, or no version at all.
  - fh reads the channel from either form, with or without the `v`.
  - A beta tag has the shape `v0.3.0-beta.2`: after the hyphen come a name that starts with a letter and dot-separated parts, with no second hyphen. `-rc.1` and `-alpha` count as beta too. A tag like `v0.3.0-beta-2` would read as a source build, because `git describe` output has the same shape.
  - A source build made on the exact commit of a release tag reports that tag, and fh can't tell it from the release. Decided with #389.
- **Downgrade safety**: `state.json` gets a `schema_version`. An older fh refuses to start on newer state and says why, instead of silently dropping fields it does not know.
- **DMG build**: `make dmg` builds the `.app` once per architecture (arm64 and amd64), joins the two binaries with `lipo`, signs the bundle ad hoc and packs it with `hdiutil` into `dist/fh_<version>.dmg`, next to a link to `/Applications`. The release runs `make dmg` from a GoReleaser hook and uploads the DMG to the GitHub Release next to the tar.gz files, with a line in `checksums.txt`; its name is `fh_<version>.dmg`, the tag without the `v` (#393).
- **Both architectures use Wails' cgo backend**, not its CGO-free `purego` backend. Decided in #392, which tried both on an Apple Silicon Mac with Wails v3.1.0:
  - The cgo build needs no cross C toolchain on a Mac: `clang` from the Xcode command-line tools compiles the other architecture too, and release builds run on macOS runners anyway. That was the one thing `purego` would have bought.
  - The `purego` build (`CGO_ENABLED=0 -tags purego`) also compiled for both architectures, started, and its window loaded the UI from fh's server. Nothing more of it was tried: no menu, no menu-bar icon, no dialog.
  - Wails calls that backend experimental in its build file, and its notes (`pkg/application/PUREGO_MACOS.md`) ask for more interactive testing before production.
  - `make app`, `make lint` and `make test` use the cgo backend. A `purego` DMG would ship code that no CI job and no source build runs.
  - Look again when Wails drops the "experimental" label, or when the DMG has to build on a host that is not a Mac.
- **CLI**: the `fh` binary ships inside the `.app`. `fh` opens the app window, or, when the app already runs, asks it over `POST /api/show-window` to bring its window to the front and exits. `fh --browser` keeps the browser-tab behaviour.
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
  - GoReleaser no longer writes the casks: its `homebrew_casks` takes `url` and `sha256` only from the archives it built, not from the DMG (v2.20.3, `internal/pipe/cask/cask.go:257-264`). `scripts/cask` renders `fh.rb` or `fh@beta.rb`, and `release.yml` pushes it to the tap (#394). The cask's postflight removes the quarantine flag from `fh.app`.
  - DMG users open the app once through System Settings → Privacy & Security → Open Anyway. Right-click → Open no longer bypasses Gatekeeper on macOS 15.
- Users without Homebrew get the Update notice and a link to the DMG, but no one-click update.
- An update restarts fh and stops running Sessions, which is why the update button lists them first.
- Moving from beta to stable can mean running an older version. The `schema_version` check makes that fail loudly instead of losing state.

## Still open

- Paying for an Apple Developer ID and notarizing the `.app` before any public audience.
- Whether GoReleaser's DMG and app-bundle features are Pro-only. That assumption is why `make dmg` uses `hdiutil`.
- A Wails update can break the window build, and only the macOS CI job compiles it. Wails moves by hand, not with the weekly dependency group.
