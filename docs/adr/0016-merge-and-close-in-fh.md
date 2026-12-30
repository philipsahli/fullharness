---
status: accepted, amends ADR-0008 and ADR-0009, amended by ADR-0032
---

# fh merges PRs, updates branches and closes Specs, and Autopilot updates its own branches

ADR-0008 put Merge on the Ticket row, and the triage briefs on #187 and #188 said how Merge and Close Spec run. They left three gaps. A PR that is behind `main` or conflicts with it has no way forward in fh. A PR opened by hand never reaches the user, because only Autopilot records a merge Stop point. And a merged PR that doesn't close its Ticket leaves the Ticket open, so a Ticket it blocks never becomes Startable. We grilled this on 2026-11-28 and 2026-11-29.

## Decision

The #187 brief still holds: Merge runs only when the PR is Open, not Draft and its checks read passed. fh merges with squash, else merge, else rebase, from the repo's allowed methods. It always passes `--match-head-commit`, and never `--delete-branch` or `--auto`. The server reads the PR again just before it merges. A failed merge shows `gh`'s error unchanged. fh refreshes its caches after every write.

- **Behind main.** fh reads each PR's `mergeStateStatus`. A PR that is behind shows **Update branch** in place of Merge. It runs `gh pr update-branch <n>`, which adds a merge commit, GitHub's default. Merge shows again once the new checks pass. fh never sets auto-merge.
- **Autopilot updates its own PRs.** For a PR from a Session that Autopilot started, Autopilot runs Update branch itself when the PR is only behind: its checks passed and it has no conflict. This is the first write Autopilot starts without a click, and fh records it in the Autopilot history. The user still merges.
- **Where Merge shows.** Merge shows on the Ticket row (Feature page), in the Session's Worktree panel, and as an Inbox item **Merge PR #N**. The Inbox item is there for every Open, non-Draft Ticket PR whose checks passed, also for PRs opened by hand. While the PR is behind, the item shows Update branch in place of Merge. A PR that belongs to no Ticket gets Merge only in the Worktree panel.
- **Screenshot review first.** A Ticket PR that changes a screen (ADR-0014: a file under the Project's UI paths, unless "No visible UI change") shows Merge only after Looks good. This holds for every Ticket PR, hand-opened ones too.
- **Conflicts with main.** The Inbox item says "Conflicts with main" and offers **Ask the Agent to fix**. fh sends "Rebase onto main and resolve the conflicts" as a follow-up turn to the PR's Session. If that Session has exited, fh closes it and starts a new Session in the same Worktree with the Project's Agent, so the Worktree keeps one Session; the Agent keeps its own history. If the PR's branch has no Worktree in fh, fh creates one on that branch first. If the branch is checked out in a Worktree fh didn't create (an Agent made it), git won't check it out a second time, and fh starts no Session there unasked: the item names that Worktree and offers **Fix in that Worktree** in place of the button, which starts the Session there (#645). Ask the Agent to fix is also on the Ticket row, next to where Merge and Update branch show. For an Autopilot PR, Autopilot sends that turn itself. After two attempts that leave the PR conflicting, it stops and the Inbox item shows the button. Failed checks stay with #113.
- **The Merge dialog** is an in-app dialog, not `window.confirm` (since ADR-0032 a panel under the row or item). It names the PR, the merge method and the checks. When the PR closes its Ticket (`Closes #N`), it says "Merging closes #N". When it doesn't, it warns and shows a ticked **Also close #N** box. On local markdown, Also close sets the Ticket file's `Status:` line to closed.
- **After a merge,** fh steps that Project's Autopilot at once, as ADR-0014 does after its actions. The success message offers **Close Session and remove Worktree** (since ADR-0032 an unticked box in the Merge panel, chosen before the merge). fh removes nothing by itself.
- **Close Spec.** When every Ticket of a Spec is closed, an Inbox item **Close Spec #N** appears. Closing the Spec steps Autopilot at once, so a Feature in Now starts its retro without waiting for the next tick. Close Spec is already on ADR-0008's list.
- **One PR at a time.** There is no "merge all".

This adds two writes to ADR-0008's list: **update a PR's branch** (`gh pr update-branch`) and **close a Ticket issue** (the Also close box; on local markdown, the Ticket file's `Status:` line). It amends ADR-0009: Autopilot may start Update branch on its own PRs, next to the label writes. Merge stays a Stop point.

## Considered options

- **Leave updating a branch out.** Rejected: a repo that requires up-to-date branches could never merge from fh.
- **Update, then merge, in one click.** Rejected: the update starts new checks, and fh never merges on a running check.
- **No Inbox item for Merge.** Rejected: a PR waiting for the user would show only on pages the user may not open.
- **An Inbox item only for Autopilot's PRs.** Rejected: a PR opened by hand waits for the user just the same.
- **Always close the Ticket after a merge.** Rejected: a PR can be one part of a Ticket. The ticked box lets the user say no. Since #442 (decided 2026-12-08), a Ticket with a merged PR is not Startable even while open, so neither Start Session nor Autopilot starts the rest of such a Ticket: the user moves the rest into a new Ticket. Restarting merged work by mistake cost a whole Session.
- **Only warn that the Ticket stays open.** Rejected: an open Ticket keeps the Tickets it blocks from being Startable.
- **Only show that a PR conflicts.** Rejected: the Agent that wrote the change is the one best placed to fix it.
- **Autopilot never writes by itself.** Rejected: a PR that is only behind needs no decision, and waiting for a click there stalls the Feature.
- **Two Specs, one for Merge and one for Close Spec.** Rejected: both end a Feature, and Close Spec only shows once the merges have closed the Tickets.

## Consequences

- `tracker.PR` gains `mergeStateStatus` and the head commit (`headRefOid`, for `--match-head-commit`). Nothing reads either today.
- After Update branch, the Worktree's branch is behind its remote. The Agent has to pull before its next push.
- The Autopilot history gains an event for Autopilot's own Update branch and for each conflict fix it sends.
- A Feature whose Tickets close through Merge reaches Close Spec in the Inbox without the user opening the Feature page.
- #187 and #188 are taken over by the Spec "Merge and close in fh", under #107.
