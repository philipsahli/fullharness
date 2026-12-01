---
name: bug-hunt
description: Hunt fh for critical bugs a user would notice (lost work, a wrong action on their behalf, a dead end, a screen that states something false), reproduce each one, and report them ranked. Use when the user asks for a bug hunt or a live pass, or wants fh checked before a release.
argument-hint: "[journey group, screen, or PR number to focus on]"
---

# Bug hunt

Find the bugs a user of fh would notice and be hurt by. A hunt ends with a short ranked list of reproduced bugs. It fixes nothing.

A **suspect** is a possible bug found by reading code. A suspect becomes a **bug** when it passes the filter and you have reproduced it in a running fh.

## The filter

Keep a suspect only if all three hold:

1. **A user sees it.** You can state it as "the user does X, expects Y, gets Z" in [`GLOSSARY.md`](../../../GLOSSARY.md) terms, without naming code.
2. **It hurts.** It is one of:
   - **Lost work**: a Session's conversation, an Agent's reply, a Worktree, a commit or a saved setting is gone or corrupted.
   - **Wrong action**: fh writes to git or GitHub on the wrong target, merges or starts an Autopilot turn the user did not approve, or passes a Stop point without the user.
   - **Dead end**: a crash, a hang, a blank screen, or an action that fails with no way forward.
   - **False screen**: a status, count or list that states something untrue, including empty data shown in place of an error.
3. **It happens on a normal path.** Ordinary use reaches it: clicking, reloading, a second tab, restarting fh, a folder or branch removed outside fh.

Everything else is out of the hunt, however real: code quality, missing or flaky tests, log noise, cosmetic layout, slowness a user would not feel, races with no visible symptom. Drop these without mention.

Rank what remains on two levels:

- **Critical**: lost work, a wrong action, or fh unusable.
- **Major**: a dead end or a false screen that has a workaround.

## 1. Learn what is already known

- Read `GLOSSARY.md` and the titles in `docs/adr/`. Behaviour an ADR chose is not a bug. If it still hurts users, report it as "Contradicts ADR-NNNN, worth reopening because …".
- `GLOSSARY.md` describes the target product. A term with no handler in `internal/app` and no screen in `web/src` is not built yet, and its absence is not a bug.
- List the open bugs, so that you do not find them again:

```bash
gh issue list --state open --label bug --json number,title --jq '.[] | "#\(.number) \(.title)"'
```

Done when you hold the list of open bug titles.

## 2. Find suspects

Start one read-only subagent per journey group, all in one message. With a focus argument, start only the matching group; for a PR number, the groups its diff touches.

| Group | Journeys | Start reading in |
| --- | --- | --- |
| Sessions | start, prompt, Queued message, Cancel, permission answer, Reopen, Close | `web/src/Sessions.tsx`, `internal/app/sessions_api.go`, `internal/session`, `internal/worktree` |
| Inbox | Approve spec, Screenshot review, Stuck after rework | `web/src/StopPoints.tsx`, `web/src/ScreenshotReview.tsx`, `internal/app/stop_points.go`, `internal/tracker/write.go` |
| Autopilot | on and off, unattended turns, Autopilot status and history | `web/src/Projects.tsx`, `internal/app/autopilot.go`, `internal/autopilot` |
| Factory | board, Mark ready, Roadmap move, Merge PR, Remove Worktree, add and remove Project | `web/src/Board.tsx`, `web/src/Roadmap.tsx`, `web/src/Merge.tsx`, `internal/app/board_api.go`, `internal/app/merge.go` |
| App shell | launch and second launch, connection banner, Switcher, Notifications, Quit warning, restart with saved state | `web/src/App.tsx`, `web/src/Switcher.tsx`, `web/src/Quit.tsx`, `internal/app/app.go`, `internal/state` |

Give each subagent its row, the whole filter section, the open bug titles, and this list of where user-visible bugs in fh have come from:

- A failed read shown as empty data: `get()` in `web/src/api.ts` returns `undefined` on every failure (#77).
- A failed save the user never hears about: persist errors go only to `fh.log`.
- One fact derived in two places that can disagree, such as a status in the rail and in the Inbox (#307).
- An action in two steps where the second can fail after the first was saved.
- State after a reload, in a second tab, or after fh restarts in the middle of an action.
- A Worktree folder or branch that was removed outside fh (#62).

Ask each for at most 5 suspects, strongest first. Each suspect is: the user does X, expects Y, gets Z; the cause at `file:line`; and the steps to reproduce it with a fake Agent and a fake `gh`.

Done when every subagent has answered and you have dropped the suspects that match an open bug or fail the filter.

## 3. Reproduce every suspect

Reproduce through the e2e harness. It starts the real `bin/fh` on a temp state folder and a free port, with a fake Agent, a fake `gh` and a guard that refuses the real Agent CLIs. This harness is the only fh a hunt starts: your own fh on port 4815, `make dev` and `make smoke` all reach the user's real repos, GitHub login and Agents.

Build once:

```bash
make e2e-bins
```

For each suspect, write `web/e2e/hunt-<slug>.spec.ts` that walks the suspect's steps and asserts what the user expects, so the test fails when the bug is there. Take the setup from the spec nearest to the journey in `web/e2e/`: `Fh.start()` in `fh.ts`, repos from `repo.ts`, PRs and merges from `gh.ts`. The Agent's script format is at the top of `internal/acp/fakeagent/main.go`. Then run it:

```bash
cd web && npx playwright test --project=chromium e2e/hunt-<slug>.spec.ts
```

Before `fh.dispose()`, save a screenshot outside the repo and read `fh.log` in `fh.dir` for the matching lines.

Give each suspect one outcome:

- **Reproduced**: the test fails on the expected assertion and the screenshot shows what the user gets. It is a bug.
- **Likely**: the code path is plain but the harness cannot reach it. This covers the tray menu, the native window, the real Quit path (`quit.spec.ts` only simulates it), and anything that needs a real Agent or a real GitHub write. Say what stopped you and the manual steps that would confirm it.
- **Dropped**: the test passes, or the behaviour is intended.

Done when every suspect has an outcome and `git status --short web/e2e` prints nothing: delete every `hunt-*.spec.ts`.

## 4. Report

List the bugs in chat, Critical first, then Likely ones. For each:

- A title that states the symptom in the present tense with glossary terms, like "Inbox drops a Ticket's Stop point when another Ticket of the same Feature starts".
- Critical or Major, and one line each for what the user does, expects and gets.
- Reproduced or Likely, with the screenshot path or the missing manual step.
- The cause at `file:line`.

Close with one line of counts: suspects, reproduced, likely, dropped. A hunt that finds no bug says so in one sentence; that is a valid result.

Then ask which bugs to file.

## 5. File the chosen bugs

Follow [`docs/agents/issue-tracker.md`](../../../docs/agents/issue-tracker.md), including its repo check before the first `gh issue create`. For each chosen bug:

- Title: the title from the report.
- Body: a first line "Found in a bug hunt on <date>.", then `## What happens`, `## Expected`, `## Steps` (numbered, as a user would do them), `## Likely cause` (with `file:line`), and `## Possible fix` when you have one. A Likely bug says under `## Steps` that it was not reproduced, and why.
- Labels: `bug` and `needs-triage`. Triage decides what comes next.

Done when you have given the user the number of each filed issue.
