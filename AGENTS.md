## Agent skills

The skills are Matt Pocock's engineering skills (https://github.com/mattpocock/skills), installed separately. The three files in `docs/agents/` are copies of his setup templates; his copyright and licence are in `NOTICE`.

### Issue tracker

GitHub Issues on `philipsahli/fullharness`, via the `gh` CLI. See `docs/agents/issue-tracker.md`.

### Triage labels

The five default labels: `needs-triage`, `needs-info`, `ready-for-agent`, `ready-for-human`, `wontfix`. See `docs/agents/triage-labels.md`.

### Domain docs

Single-context: `GLOSSARY.md` and `docs/adr/` at the repo root. See `docs/agents/domain.md`.

## Pull requests

Run `make check` before opening a PR; it runs exactly what CI runs. A PR is done when `scripts/wait-ci.sh <number>` exits 0: the ubuntu and the macOS job both passed on the head commit. GitHub refuses the merge until both passed; a branch behind `main` merges as it is, so update it only when it conflicts (exit 10). A non-zero exit prints the fault on one line; the exit codes are at the top of the script. A PR built outside Autopilot also needs `/code-review` on its diff, with each finding fixed or answered in the PR; Autopilot runs its own review step.

Run that review in a fresh agent, not the one that built the PR, with the PR's base as the fixed point (`origin/<base>...HEAD`): the builder's own review of #717 read another PR's diff.

A job that fails on a known flaky test gets one rerun (`gh run rerun <run-id> --failed`). The known flaky tests are the open sub-issues of Spec #287:

```bash
gh api 'repos/philipsahli/fullharness/issues/287/sub_issues?per_page=100' --paginate --jq '.[] | select(.state == "open") | "#\(.number) \(.title)"'
```

A failure that matches none of them and depends on timing (it passes on a rerun or under `make stress`) is a new flaky-test issue (see `docs/agents/issue-tracker.md`). Any other failure is a bug to fix in the PR.

A PR that adds or changes a Go test also runs `make stress` before it is pushed, and its description says what it ran and whether anything failed. It runs the added and changed tests 10 times under `-race`, which catches tests that fail on timing (#153). A PR that changes no Go test skips it: the nightly job stresses every test (ADR 0024).

## Allow list

`.claude/settings.json` lists the calls that run without a Permission request (ADR 0025). Any other call waits until the user answers, which can be hours: the Session for #294 waited a night on one `cat > file <<EOF`.

- **Change a file with the Edit or Write tool, never `sed -i`.** A shell call that writes a file (`cat >`, `sed -i`, a `python3` script) waits for the user: on 2026-12-10 three `sed -i` calls held the Session for #282 about 4 hours.
- **Write scratch files with the Write tool in the Worktree, under `.fh/scratch/`** (git ignores `.fh/`). A write or a redirect (`> /tmp/x.log`) outside the Worktree waits for the user, and so does running a script you wrote (`bash x.sh`). To shorten long output, pipe it to `tail` or `grep` rather than redirecting it to a file.
- **`scripts/bashguard` (PreToolUse hook) refuses these shell writes, and a background `&`, before they wait;** a write inside a script still waits (#683).
- **Run each command as its own call, written as on the list:** `make check`, `go test ./internal/app/`. A variable in front (`FOO=1 make check`), `git -C`, a pipe or a chain can make the call wait; a chain passes only when every part is on the list. A call that runs a command in the background with `&` always waits, so to run commands side by side, send several Bash calls in one message: on 2026-12-31 two `go test` runs joined with `&` held the Session for #668 for 25 hours. Type-check and format-check the web code with `npm run typecheck` and `npm run format:check` in `web/`, not `npx tsc` or `npx prettier`, which are off the list.

## UI changes

A PR that changes what a screen shows or how it behaves updates the mockup, `docs/design/fh-mockup.html`, in the same branch. The PR description names the changed mockup screen and how to reach it (which Session or Feature to click). Show the user a screenshot of that screen in chat; it stays out of the repo. The PR is done when the Pull requests rule above is met, including the macOS job, and the user has reviewed the screen. A PR that Autopilot opens and that changes a screen stops at the **Screenshot review** Stop point until the user has reviewed it. Before such a PR is opened, save a PNG screenshot of each changed screen in the Worktree under `.fh/screenshots/`; fh shows these in the Inbox (see ADR 0014 for when a PR counts as changing a screen). A PR that touches `web/src` without a visible change says "No visible UI change" in its description. The comment at the top of the mockup maps each of its screens to a `web/src` file. `make lint` fails when the colours or animations of the two drift (`scripts/mockup-drift.sh`); a known difference goes in `scripts/mockup-drift.allow` with its issue.

## Documentation

Changes to `README.md`, `CONTRIBUTING.md` or user-facing files in `docs/` go through a pull request, never straight to `main`. The PR description says which code change triggered the doc update. Style rules are in `docs/documentation-style.md` and are checked at review time (see `CODING_STANDARDS.md`).

The README holds what a first-time reader needs to install fh and start one Session. Each fact has one home:

- Install channels, requirements, the `config.toml` example and the flags table: `README.md`.
- How a screen or feature behaves: `docs/usage.md`. The README gets a link, not the text.
- Release steps: `docs/releasing.md`.
- Planned work: an issue, not a doc.

A PR that changes a flag, a config key, an install step, a requirement or the behaviour of a screen updates that home in the same PR.
