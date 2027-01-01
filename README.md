# fullharness (fh)

fullharness (fh) is a local Mac app that runs coding agents in parallel and takes each Feature from idea to shipped.

[![CI](https://github.com/philipsahli/fullharness/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/philipsahli/fullharness/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/philipsahli/fullharness)](https://github.com/philipsahli/fullharness/releases/latest)
[![License: MIT](https://img.shields.io/github/license/philipsahli/fullharness)](LICENSE)

fh runs [Matt Pocock's engineering skills](https://github.com/mattpocock/skills). The skills, and the flow from idea to shipped that they form, are his work. fh adds the board, the Session list and Autopilot around them, and you install the skills yourself.

See what it looks like on the [landing page](https://philipsahli.github.io/fullharness/).

## Why this exists

When you run several coding agents at once, each one sits in its own terminal: you check them one by one to see which is waiting for you, and you keep in your head which idea is specified, which is being built and which is in review. fh puts every Session in one list sorted by state and collects what waits for you in one Inbox. Its Software factory shows, per repo, where each Feature is between idea and shipped, and starts the next skill for it.

## What fh does

fh has two halves:

- **Sessions**
  - A chat view for each running agent (Claude Code, Copilot CLI, OpenCode).
  - A list sorted by state shows which Sessions are waiting for you.
  - One Inbox collects every pending permission request.
- **Software factory**
  - A board per repo shows where each Feature is in the flow from idea to shipped (Idea → Spec → Tickets → Implementing → Review → Shipped).
  - Buttons start a Session that runs the next skill, for example `/to-spec` or `/implement #42`.
  - A Roadmap orders the Features of all repos into Now, Next and Later.
  - Autopilot starts the next skill by itself for the Features in Now, and waits for you at Stop points.

> **Status:** fh is released as 0.x, for macOS only; the newest version is on the [releases page](https://github.com/philipsahli/fullharness/releases/latest). The decisions so far are in [`GLOSSARY.md`](GLOSSARY.md) and [`docs/adr/`](docs/adr/). A clickable mockup with example data is in [`docs/design/fh-mockup.html`](docs/design/fh-mockup.html).

## From idea to shipped

Every Feature takes the same steps. An Agent runs each skill in a Session; you decide at the Stop points.

```mermaid
flowchart LR
  idea([Idea]) -->|grill-with-docs| grill{{You answer}}
  grill -->|to-spec| spec([Spec])
  spec --> approve{{Approve spec}}
  approve -->|to-tickets| tickets([Tickets])
  tickets -->|implement, one Session per Ticket| impl([Implementing])
  impl -->|code-review, up to 2 Rework rounds| review([Review])
  review --> merge{{You merge the PR}}
  merge --> close{{You close the Spec}}
  close -->|retro| shipped([Shipped])
```

The rounded boxes are the Stages on the board. The six-sided boxes are Stop points, where nothing moves on until you act.

The skills on the arrows are [Matt Pocock's](https://github.com/mattpocock/skills). fh starts them and never re-implements one.

Each step is described in [From idea to shipped](docs/usage.md#from-idea-to-shipped).

## Requirements

- macOS; the app needs macOS 14 or later
- `git`, and `gh` (logged in) for repos that track work in GitHub Issues
- The agent CLIs you want to use: Claude Code, Copilot CLI and/or OpenCode
- Node, only if you use Claude Code (its ACP adapter is an npm package)
- For the Software factory: [Matt Pocock's skills](https://github.com/mattpocock/skills), installed for each Agent you use ([how to install them](docs/usage.md#starting-sessions-from-the-board)). fh does not include them.

## Quickstart

Install fh with Homebrew and start it:

```bash
brew install --cask philipsahli/tap/fh
fh             # opens the fh window; fh.app is also in Applications
fh --browser   # opens the UI in a browser tab instead
```

The cask installs `fh.app` into Applications and puts the `fh` command on your `PATH`. How the window, the menu-bar icon and **Quit fh** behave is in [The macOS app](docs/usage.md#the-macos-app).

If you dragged `fh.app` from the DMG into Applications, `brew install --cask` stops at it; add `--force` to replace it.

If you installed fh with Homebrew before it shipped as an app, `brew upgrade` swaps the bare `fh` for the app, and the `fh` command keeps working.

### Release channels

There are two [Release channels](GLOSSARY.md#distribution), one cask each:

| Cask | Follows |
| --- | --- |
| `fh` | Stable releases (`v0.3.0`) |
| `fh@beta` | Beta releases (`v0.3.0-beta.2`) |

The two casks can't be installed together. To switch to beta, remove one and install the other; your Projects and Sessions stay:

```bash
brew uninstall --cask fh && brew install --cask philipsahli/tap/fh@beta
```

To go back to stable, swap the names. If the stable release is older than the beta you ran, it may refuse to start, saying that a newer fh wrote its state; it does not change that state.

### Without Homebrew

From the [latest release](https://github.com/philipsahli/fullharness/releases/latest), download `checksums.txt` and the archive for your Mac:

- `fh_darwin_arm64.tar.gz` for Apple Silicon
- `fh_darwin_amd64.tar.gz` for Intel

Then, in the folder you downloaded them to (shown for Apple Silicon):

```bash
shasum -a 256 -c checksums.txt --ignore-missing   # fh_darwin_arm64.tar.gz: OK
tar -xzf fh_darwin_arm64.tar.gz fh
xattr -d com.apple.quarantine fh                  # once; see below
mkdir -p ~/.local/bin && mv fh ~/.local/bin/
fh --version                                      # fh 0.2.2
```

The fh binaries are not signed by an Apple developer ID, so macOS blocks a downloaded `fh` until you remove its quarantine flag with `xattr`. If `xattr` prints `No such xattr`, the file was never flagged (for example, you downloaded it with `curl`), and you can go on. Homebrew removes the flag for you.

### From source

You need Go 1.27.2 or later, and Node 22.12 or later with npm.

```bash
git clone https://github.com/philipsahli/fullharness.git
cd fullharness
make install
fh
```

`make install` builds fh and copies it to `~/.local/bin` (set `PREFIX` for another folder).

To run fh in its own window with a menu-bar icon instead of a browser tab, build the app. It needs the Xcode command-line tools:

```bash
make app          # builds bin/fh.app
open bin/fh.app   # a window with the fh UI opens, and "fh" shows in the menu bar
```

How the app window, the `fh` command and **Quit fh** behave is in [The macOS app](docs/usage.md#the-macos-app).

To put the app on another Mac, pack it into a disk image. The `fh.app` inside runs on Apple Silicon and Intel:

```bash
make dmg   # built dist/fh_0.2.2.dmg   (at the tag v0.2.2; between tags the name is longer)
```

Open the DMG and drag `fh.app` onto **Applications**. The app is not signed with an Apple Developer ID, so macOS blocks a copy that came from another Mac or a download the first time you open it. On macOS 15 or later:

1. Open `fh.app`. macOS says it could not verify the app. Choose **Done**.
2. Open **System Settings → Privacy & Security** and scroll down to **Security**.
3. Choose **Open Anyway** next to the note about fh, and confirm with your password or Touch ID.

On macOS 14, Control-click `fh.app` and choose **Open** instead.

On either version, you can also remove the quarantine flag in a terminal:

```bash
xattr -dr com.apple.quarantine /Applications/fh.app   # prints nothing; fh.app now opens
```

## Configuration / Usage

fh reads `~/.config/fullharness/config.toml`. fh never writes this file, so your comments stay.

```toml
port = 4815               # the port fh listens on
scan_folder = "~/work"    # where Add Project looks for git repositories to suggest
update_check = false      # never ask GitHub for newer releases (default: true)
scope_check = true        # hold back a typed message outside the Session's Purpose; needs a [classifier] table (default: false)

[autopilot]
max_turns = 3             # how many Autopilot turns run at once across all Projects, at least 1 (default: 3)
```

Flags override the config file:

| Flag | Effect |
| --- | --- |
| `--port N` | Listen on port `N` instead. |
| `--no-open` | Print the URL instead of opening the browser. The app starts with its window hidden. |
| `--browser` | Open the UI in a browser tab, also when this `fh` is the app. |
| `--dir PATH` | Use another config and state folder. fh writes its logs there too. |
| `--verbose` | Log at debug level. |

fh writes `fh.log` and the Session logs to your OS's log folder: `~/Library/Logs/fullharness` on macOS, `%LOCALAPPDATA%\fullharness\Logs` on Windows, `$XDG_STATE_HOME/fullharness` (else `~/.local/state/fullharness`) on Linux. See [Logs](docs/usage.md#logs).

Each launch creates a new token, so a tab left open across a restart stops working and tells you to run `fh` again.

`fh status` prints Autopilot's status from the running fh, `fh status --json` the same as JSON. See [Reading Autopilot's status from a terminal](docs/usage.md#reading-autopilots-status-from-a-terminal).

`fh watch` opens the Watch window, a terminal view that follows the running fh and lists what waits for you; it starts fh when none runs. See [Watching Autopilot in a terminal window](docs/usage.md#watching-autopilot-in-a-terminal-window).

The usage guide, [`docs/usage.md`](docs/usage.md), covers the rest:

- [Configuration](docs/usage.md#configuration): Project suggestions, the update check and `state.json`.
- [Projects](docs/usage.md#projects) and [Sessions](docs/usage.md#sessions).
- [Starting Sessions from the board](docs/usage.md#starting-sessions-from-the-board), the [Roadmap](docs/usage.md#roadmap) and [Autopilot](docs/usage.md#autopilot).
- [Agents](docs/usage.md#agents), the [turn-end classifier](docs/usage.md#turn-end-classifier), the [Scope check](docs/usage.md#scope-check) and [Logs](docs/usage.md#logs).

The terms are defined in [`GLOSSARY.md`](GLOSSARY.md), and the reasons for each decision are in [`docs/adr/`](docs/adr/).

### Software factory

The board, its Stages and what fh reads from your Issue tracker are in [Software factory](docs/usage.md#software-factory).

## Contributing

See [`CONTRIBUTING.md`](CONTRIBUTING.md) for how to file issues and open pull requests.

We also build fh itself with [Matt Pocock's engineering skills](https://github.com/mattpocock/skills). [`AGENTS.md`](AGENTS.md) and [`docs/agents/`](docs/agents/) configure them: issues live in GitHub Issues on this repo, with the five default triage labels.

## Community & Support

Questions, bug reports and ideas go to [GitHub Issues](https://github.com/philipsahli/fullharness/issues). There is no chat or Discussions forum yet.

Planned work is in the issues labelled [`roadmap:now`](https://github.com/philipsahli/fullharness/issues?q=is%3Aissue+is%3Aopen+label%3Aroadmap%3Anow) and [`roadmap:next`](https://github.com/philipsahli/fullharness/issues?q=is%3Aissue+is%3Aopen+label%3Aroadmap%3Anext).

## Credits

fh exists because of [Matt Pocock's engineering skills](https://github.com/mattpocock/skills). Every skill fh starts is his, and so is the idea of a software factory that takes work from idea to shipped.

- fh contains no skill. You install his skills yourself, and fh starts them by name.
- The three files in [`docs/agents/`](docs/agents/) are copies of his setup templates. His copyright and licence are in [`NOTICE`](NOTICE).

## License

MIT. See [`LICENSE`](LICENSE). Notices for third-party material are in [`NOTICE`](NOTICE).
