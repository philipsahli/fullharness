# Contributing to fullharness

Thanks for taking a look. fh is released as 0.x, for macOS only, and planned work is tracked as issues.

## Building and running

You need Go 1.27.2 or later, and Node 22.12 or later with npm.

| Command | What it does |
| --- | --- |
| `make build` | Builds the UI into `web/dist` and a binary at `bin/fh` that embeds it. |
| `make install` | Runs `make build` and copies `bin/fh` to `~/.local/bin` (set `PREFIX` for another folder), so `fh` runs from any terminal. |
| `make app` | macOS only. Builds `bin/fh.app`: fh in its own window with a menu-bar icon ([ADR 0011](docs/adr/0011-macos-app-wails-brew-updates.md)). It compiles `cmd/fh` with the build tag `app`, which needs cgo. On macOS, `make lint` and `make test` also check and build this variant. |
| `make dmg` | macOS only. Builds `dist/fh_<version>.dmg`: one `fh.app` for Apple Silicon and Intel, next to a link to Applications, packed with `hdiutil`. It runs `make app` once per architecture and joins the two binaries with `lipo`; the Xcode command-line tools compile both. The app is ad-hoc signed, so see the [README](README.md#from-source) for how to open it the first time. |
| `make dev` | Starts the Vite dev server on `127.0.0.1:5173`, proxied to a Go server on port 4816 with its own state folder `.dev/`, and opens the UI. The UI reloads on web changes; fh rebuilds and restarts on Go changes, and the open tab reloads by itself. A failed build is printed, and the last good build keeps running. |
| `make lint` | Runs golangci-lint, a gofmt check and govulncheck on the Go code, and `tsc`, ESLint and a Prettier check on the UI. |
| `make test` | Runs the Go tests with the race detector, the UI's unit tests (vitest, `web/src/*.test.ts`), and the tests of the scripts in `scripts/`. Each Go package may run 12 minutes (`go test -timeout 12m`); on macOS CI `internal/app` takes up to about 7. The test of `wait-ci.sh` needs `jq` and prints `skip` without it. |
| `make load` | Runs the 10-Session load test without the race detector. CI runs it as part of `make check`; your local `make check` skips it. |
| `make e2e` | Builds `bin/fh` and runs the Playwright smoke tests in Chromium. The first run downloads Chromium (about 150 MB). |
| `make check` | Runs `lint`, `test` and `e2e`, the same as CI; CI also runs `load`. Run it before you open a PR. The Go lint, the UI lint, the tests and the Playwright run start together. Each prints its output whole when it ends, under a line like `== test: ok (140 s)`, and the last line names the parts that failed. `make check CHECK_JOBS=1` runs them one after another. Only one `make check` or `make stress` runs at a time across your Worktrees of this repo; a second one prints `waiting for another make check (pid N)` and starts when the first ends. |
| `make stress` | Runs the Go tests you added or changed against `origin/main`, 5 times each at `-cpu 1,2` with the race detector, to catch tests that fail on timing. A change in a test file outside any `Test` function, such as a helper, runs every test of that file. With no test changed it runs nothing. `STRESS_PKGS=./...` runs every package. CI runs it nightly on `main` 20 times each (`STRESS_COUNT=20`) and opens a `needs-triage` issue when a test fails. |
| `make e2e-visual` | Takes twenty-seven screenshots each in light and dark (among them the rail grouped by Feature and Loose, the rail with Agent worktrees under a Session, the Software factory board with Autopilot badges in two states, the Switcher with results by number and with a closed item, the Roadmap, the Inbox with Approve spec, the Inbox with Screenshot review, the Feature page with its flow graph, the Ticket row and the Inbox with Update branch, and the Merge dialog) and compares them with your last baselines. Mac only; CI never runs it. |
| `make e2e-visual-update` | Takes new baselines in `web/e2e/__visual__/`, which git ignores. |
| `make smoke` | Runs the release smoke test against the real Claude Code, Copilot CLI and OpenCode. It needs all three installed and logged in, and spends real tokens, so CI never runs it. See [Releasing](docs/releasing.md). |
| `make scope-replay` | Runs the Scope check's replay set against your classifier and prints how it did. It spends real tokens, so `make check` and CI never run it. See [The Scope check's replay](#the-scope-checks-replay). |

The lint tool versions are pinned in `tools/go.mod` (Go) and `web/package.json` (UI). `cd web && npm run format` fixes Prettier findings.

The Go tests in `internal/app` start fh in-process against a temp folder and drive it over HTTP and WebSocket, the same way the UI does. New tests go through that API, not against unexported code.

### The Scope check's replay

`make scope-replay` sends each message of `internal/scopecheck/replayset.jsonl` to the Scope check, one at a time:

- It uses the classifier your `config.toml` sets, or the default `claude -p` with Haiku when it has no `[classifier]`.
- Each check gets 30 seconds, as in fh. A check that runs out of time counts as in.
- It prints the agreement, the median and 95th-percentile latency, the checks that timed out, and the cost per check.
- It lists each message the check got wrong.
- `go run ./scripts/scopereplay --dir <folder>` reads the `config.toml` of another fh folder.

## Filing an issue

Open an issue on [GitHub Issues](https://github.com/philipsahli/fullharness/issues). Describe what you expected and what happened, or the problem an idea solves.

We triage new issues with the five default labels of [Matt Pocock's skills](https://github.com/mattpocock/skills):

| Label | Meaning |
| --- | --- |
| `needs-triage` | A maintainer still needs to evaluate it. |
| `needs-info` | We're waiting on the reporter for more information. |
| `ready-for-agent` | Fully specified; a coding agent can pick it up. |
| `ready-for-human` | Needs a person to implement it. |
| `wontfix` | We won't act on it. |

## Opening a pull request

- Branch from `main` and open a PR against it.
- Run `make check` before you open it. If it adds or changes a Go test, run `make stress` too and say in the PR what it ran and whether anything failed.
- Merge only when the PR's checks are green: `scripts/wait-ci.sh <number>` waits for both jobs and exits 0 when they passed.
- If CI cannot finish, for example because the PR conflicts with `main`, the script stops with a one-line reason. Its exit codes are at the top of the script.
- GitHub blocks the merge until both jobs passed and the branch is up to date with `main`. If the script's last line is `behind main`, run `gh pr update-branch <number>` and wait again.
- `main` takes changes only through a PR; force pushes and deleting the branch are blocked. To read the rule, run `gh api repos/philipsahli/fullharness/branches/main/protection`.
- If the PR's branch is checked out in an fh Worktree, merge with `gh pr merge <number> --squash`, then run `git push origin --delete <branch>`. `--delete-branch` also deletes the Worktree, along with its ignored files, and its Sessions can no longer reopen. Remove the Worktree in fh instead.
- Link the issue the PR closes, for example `Closes #42`.
- If the PR changes a stylesheet or a screen, run the pixel tests ([ADR 0012](docs/adr/0012-ui-look-follows-the-mockup.md)). Take baselines on `main` with `make e2e-visual-update`, then run `make e2e-visual` on your branch. A failed screen leaves an image of the difference under `web/test-results/`. If every difference is one you meant, run `make e2e-visual-update` on your branch to accept it.
- Name decisions with the terms in [`GLOSSARY.md`](GLOSSARY.md). Record new decisions as an ADR in [`docs/adr/`](docs/adr/).

## Changing the docs

- Changes to `README.md`, `CONTRIBUTING.md` or user-facing files in `docs/` go through a PR, never straight to `main`.
- Say in the PR description which change triggered the doc update.
- Follow [`docs/documentation-style.md`](docs/documentation-style.md).

## Review

We review changes with the `code-review` skill from [Matt Pocock's skills](https://github.com/mattpocock/skills) (`/mattpocock-skills:code-review` in Claude Code), which checks them against [`CODING_STANDARDS.md`](CODING_STANDARDS.md).

A change to [`.claude/settings.json`](.claude/settings.json) needs the maintainer's review. The file lists the calls that Claude Code runs in this repo without asking, and the rule for what may be on it is in [ADR 0025](docs/adr/0025-allow-list-for-calls-that-stay-in-the-worktree.md).
