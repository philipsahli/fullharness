---
status: accepted, amends ADR-0009 and ADR-0013, amended by ADR-0020 and ADR-0032
---

# Autopilot says why a Feature is idle, resumes a branch with no Session, and fh fetches

While we dogfooded Autopilot on 2026-11-30, three of four Features in Now showed Autopilot status idle, for reasons nobody could see (#303):

- The Project was held by another Feature's turn (`holding`, `internal/autopilot/autopilot.go`).
- Every Ticket was at Review, through PRs opened by hand that waited for the user's merge.
- A Ticket was blocked.
- A Ticket was at Implementing with a branch ahead of `main` and no Session. `stepFeature` has no case for it, so Autopilot skipped it without a word (#304).

`status.Of` returns idle for all of these. And fh never runs `git fetch`, so the local branch of a PR merged long ago still counted as ahead (#112), and merged Worktrees looked unmerged (#189). In the same day's UX check, a Feature showed Autopilot status running while its Session waited on a permission request (#307). We grilled this on 2026-11-30.

## Decision

- **Idle carries one reason.** fh works it out in Go with the Autopilot status (ADR-0013). When several apply, the first in this list wins:
  1. "PR #N waits for your merge"
  2. "Ticket #N blocked by #M"
  3. "#N has a branch but no Session"
  4. "Project busy with #N" (the Autopilot turns of the Features it names take all of the Project's turns, or on the local tracker the main tree this Feature's turn needs; changed by ADR-0020)
  5. "Machine busy" (the turns of all Projects reach the cap in fh's config; added by ADR-0020)
  6. "Nothing to start". When every Ticket is closed and the Spec is open, this reads "All Tickets closed: close the Spec" and links to the Close Spec #N Inbox item (#298).
- **Where it shows.** The reason is in the badge's tooltip and on the Roadmap card. The Feature page lists every reason that applies, not only the first.
- **Project busy is idle.** It stays Autopilot status idle with that reason. There is no new status and no new colour.
- **A permission request is waiting.** An Autopilot turn whose Session is Waiting on a permission request has Autopilot status waiting, Stop point `permission`, not running. When the user answers, the status is running again.
- **Autopilot resumes a branch with no Session.** A Ticket whose branch has commits that are not merged, and that has no live Session, is a branch with no Session. For a Feature in Now with Autopilot on, Autopilot resumes it itself: it starts `/implement #N` with "continue from the commits already on this branch" in that branch's Worktree. If the branch has no Worktree, fh creates one on it first. This is an Autopilot turn like any other: it holds the Project, and it waits while the Project is held.
- **Otherwise, an Inbox item.** For a Feature outside Now, or with Autopilot off, the Inbox shows "#N has a branch but no Session" with **Resume** (the same start as above, by the user's click) and **Discard branch**.
- **Discard branch** asks first, in a dialog (since ADR-0032 a panel in the page) that lists the commits that would be lost. On confirm, fh removes the Worktree and deletes the local branch. It never deletes the GitHub branch. It refuses when an open PR uses the branch.
- **fh fetches.** fh runs `git fetch --prune` in each Project every 5 minutes, with a timeout and without any prompt: `GIT_TERMINAL_PROMPT=0`, no askpass, no controlling terminal, and `ssh -o BatchMode=yes` when the user set no ssh command of their own. This only reads from GitHub. A failed fetch shows git's message in the Projects view, and fh goes on with the refs it has. The Remove Worktree flow fetches once more before its merged check (#189).
- **What is merged.** A branch is merged when its PR is Merged, or when its commits are in `origin/main` (through ancestry, `git cherry` or squash patch IDs, as today). A merged branch is not ahead, so its Ticket is not at Implementing and it is never a branch with no Session. A Merged PR counts only while the branch's head equals the PR's head commit (`headRefOid`): commits added after the merge leave the decision to the local check, so fh never treats unpushed work as merged (#189 brief).
- **Remove Worktree in one confirm.** For a merged Worktree whose linked Session is Waiting, Idle or Exited, Remove Worktree closes that Session and removes the Worktree in one confirm (#189). A Working or Starting Session still blocks.

This amends ADR-0009: Autopilot may resume a branch with no Session, next to starting a Startable ticket, and a permission request makes the Autopilot status waiting while the turn runs. It amends ADR-0013: idle carries a reason.

## Considered options

- **All reasons on the badge.** Rejected: the badge has room for one line. The Feature page lists them all.
- **A new "queued" status for Project busy.** Rejected: it adds a colour and a state for something that clears by itself when the other turn ends.
- **Always ask before resuming.** Rejected: for a Feature in Now the next step is obvious, and waiting for a click stalls the Feature, as with Update branch in ADR-0016.
- **Discard branch also deletes the GitHub branch.** Rejected: fh never deletes branches on GitHub (ADR-0016), and a remote branch is how work is recovered.
- **PR state only, without fetch.** Rejected: a branch merged without a PR, or a PR merged with an edited squash commit, would still look ahead; and `origin/main` would stay stale for every other check.
- **Fetch only when a PR turns Merged and before Remove Worktree** (the #189 brief). Rejected: a branch whose PR merged before fh started never triggers it.
- **Take over #303 and #304 only, without #189.** Rejected: both read whether a branch is merged, and fixing that needs the fetch #189 asks for.

## Consequences

- fh now runs `git fetch --prune` on a timer, one network call per Project every 5 minutes. `--prune` drops `origin/*` refs of branches deleted on GitHub; it never touches local branches.
- fh gains a local git write: deleting a local branch, only from Discard branch after a confirm. Removing a Worktree was already there. fh deletes it with `git update-ref -d refs/heads/<branch> <head>`, where `<head>` is the commit the dialog showed, and then drops the branch's config section as `git branch -D` would. `git branch -D` deletes whatever the branch points at, so a commit made after the dialog opened would be lost unseen; `update-ref` compares and deletes in one step and refuses when the branch moved (amended in the #313 review).
- `status.Status` gains the idle reason and the list of all reasons; the `autopilot` WebSocket event carries both.
- `stepFeature` gains a case for a branch with no Session, and the Autopilot history records each resume.
- A Startable ticket stays as GLOSSARY.md defines it: a merged branch no longer stops a Ticket from being Startable. Changed by #442 (decided 2026-12-08): a Ticket with a Merged PR is not Startable, even while it is open. A branch merged without a PR still leaves its Ticket Startable.
- #303, #304 and #189 are taken over by the Spec "Autopilot says why, and resumes", under #107. The permission part of #307 is in that Spec; the rest of #307 stays there.
