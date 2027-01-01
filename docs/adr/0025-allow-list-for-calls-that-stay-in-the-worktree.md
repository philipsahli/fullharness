---
status: accepted, amends ADR-0009
---

# An Allow list in the repo lets Sessions run calls that stay in the Worktree without a Permission request

Sessions stood still on calls nobody answered. The retro for Spec #107 measured it: the Session for #113 waited 5 h 05 min of 6 h 14 min on two calls (an edit and a `make web-deps; npm run typecheck` chain), and the first Session for #114 waited 81 of 83 minutes and wrote nothing. Each call was a build, a test or an edit inside the Session's own Worktree. We grilled this on 2026-12-05.

## Decision

- **The repo holds an Allow list.** `.claude/settings.json` is checked in. A call it covers is not a Permission request (GLOSSARY: Permission request, Allow list).
- **One rule decides what is on it:** the call stays inside the Session's Worktree and changes nothing outside it. On the list:
  - edits to files in the Worktree;
  - reads: `cat`, `head`, `tail`, `sed -n`, `jq`, `grep`, `cut`, `ls`, `wc`, `git status`, `git diff`, `git log`, `git show`;
  - `echo`, which only prints;
  - `mkdir -p .fh/scratch`, this folder only;
  - builds and tests: `make check`, `make lint*`, `make test*`, `make stress*`, `make e2e*`, `make web-deps`, `go test`, `go build`, `go vet`, `npm run`;
  - `gofmt -d` and `gofmt -l`, which only report;
  - `scripts/wait-ci.sh`, which only reads a PR's checks;
  - `git add` and `git commit`: nothing leaves the machine before a push.
- **Never on the list:** a call that changes GitHub or another folder. `git push`, `gh pr create`, `gh pr merge`, a `gh issue` write, a history rewrite (`git reset --hard`, `git rebase`) and an install stay Permission requests.
- **Amended 2026-12-17: each rule that rtk rewrites is also listed in its `rtk` form.** rtk (https://www.rtk-ai.app/) is a CLI that shortens command output before it reaches an Agent. Its Claude Code hook rewrites a call before Claude Code checks it: `make e2e` becomes `rtk make e2e`, `cat` and `head` become `rtk read`, `npm run lint` becomes `rtk lint`. Why: #754. Autopilot Sessions waited 6.4 h (#476) and 9.3 h (#481) on such rewritten calls.
  - rtk allows a call itself only when every part of the original is on the list. Otherwise Claude Code checks the rewritten call, which the plain rule (`make e2e*`) does not match. So the list holds `rtk make e2e*` beside `make e2e*`.
  - An `rtk` rule is no wider than its plain rule: `rtk npm run *`, not `rtk npm *`, which would allow an install. `rtk lint` is listed without arguments, because `npx eslint -o <file>` is rewritten to `rtk lint -o <file>`.
  - `npx tsc` and `npx prettier` are not on the list: at the repo root, which has no `package.json`, `npx` can download a package. Agents type-check and format-check with `npm run typecheck` and `npm run format:check` in `web/`.
- **The list can't widen itself.** An edit under `.claude/` is always a Permission request (the `ask` rule in the same file).
- **It holds for every Session, Autopilot's included.** A checked-in file can't leave Autopilot out. ADR-0009's "Autopilot Sessions never auto-approve" stays true as written: fh starts them without auto-approve and answers nothing for the user. The list changes which calls the Agent asks about, not who answers. A Permission request is still a Stop point.

This amends ADR-0009: a call on the Allow list is not a Permission request, so it is not a Stop point.

## Considered options

- **`.claude/settings.local.json`, which git ignores.** Rejected: it covers one machine, and each new Worktree that Autopilot makes would start without it and stand still again.
- **An fh feature: an Allow list per Project that fh passes to any Agent.** Not now: it needs a config key and a screen, and belongs in its own Spec. The file covers Claude Code only, which is the Agent that stood still.
- **Leave Autopilot's Sessions out.** Rejected: those are the Sessions that run with nobody watching, so they gain the most.
- **A sandbox around each Session.** Not now: see the first consequence.

## Consequences

- **The rule is a promise, not a fence.** `make check` and `npm run` run what the `Makefile` and `package.json` say, and edits in the Worktree are on the list. An Agent could edit the `Makefile` and reach outside the Worktree through `make check` with no Permission request. Only a sandbox would stop that. What still catches it: the PR's diff shows the edit, `git push` is a Permission request, and the user merges. A rule matches the start of a call, so it can't refuse a write flag added later: `go build -o <path>`, `gofmt -d -w`, `npm run lint -- --fix` (2026-12-17, #754). `scripts/bashguard` refuses a redirect out of the Worktree, but not these flags.
- **The repo is public.** Everyone who opens it in Claude Code gets this list, and a PR could try to widen it. A change to `.claude/settings.json` needs the maintainer's review (`CONTRIBUTING.md`).
- **Claude Code reads the list only in a folder the user has trusted.** Until the user accepts the trust dialog once for the repo, Claude Code ignores the `allow` entries and says so at start.
- **A call must be written plainly to match.** Each part of a chain (`a && b`, `a; b`, `a | b`) is matched by itself, so a chain passes only when every part is on the list. A variable in front (`FOO=1 go vet ./...`) or `git -C <dir> status` matches nothing and is a Permission request. So is any call that runs a command in the background with `&`, even `echo a & echo b` (checked on 2027-01-01), so `scripts/bashguard` refuses it and tells the Agent to send separate calls. `AGENTS.md` tells Agents to write calls plainly.
- **A user's own settings can allow more.** Claude Code adds the user's and the machine's own allow rules to this list. If those allow `git push`, a push is no Permission request on that machine, whatever this file says.
- **Checked on 2026-12-05** with `claude -p --permission-mode default` and this file: `wc`, an edit in the Worktree, `go vet … | tail`, `cd web && npm run …` and `git add` ran; `go version`, a write to `/tmp`, a write under `.claude/`, `FOO=1 go vet …` and `go vet … && go version` were refused.
