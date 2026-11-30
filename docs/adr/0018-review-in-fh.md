---
status: accepted, amends ADR-0008
---

# fh starts code-review on a PR or a Feature and shows its findings

The triage brief on #90 put a Review button on a Feature at Review and kept the findings in the Session. That leaves out every PR that isn't part of a Feature's branch, PRs opened by hand included. It also leaves the findings where only the Session shows them, so the Merge dialog can't say whether a PR was reviewed. We grilled this on 2026-11-30.

## Decision

The #90 brief still holds where this ADR doesn't change it:

- Both Review steps use the skill name `mattpocock-skills:code-review`, never the Agent's built-in `/code-review`.
- A Feature at Review offers Review in place of Implement spec.
- An Agent without the skill is disabled in the Start dialog with "isn't installed for <Agent>". With no Agent that has it, the Review button is disabled and shows that reason.

What this ADR adds:

- **Where Review shows.**
  - On a Feature at Review. The Agent reviews the Feature's branch since its merge-base with the base branch. The Spec axis is the Spec.
  - On every Unmerged PR, opened by Autopilot or by hand. The Agent reviews the PR's diff. The Spec axis is the PR's Ticket. Review shows on the Ticket row, in the Worktree panel and in the Merge PR #N Inbox item (ADR-0016).
- **One skill.** Review runs only Matt's `code-review` for now. Other review lenses, such as security or UX, are a separate Idea.
- **Where it runs.** The review turn goes to the Session in the Worktree of the reviewed branch:
  - as a Queued message when that Session is live,
  - in a new Session in that Worktree when it has exited, as Ask the Agent to fix does in ADR-0016,
  - in a new Worktree on that branch when fh has none, so a fix can follow in the same Session.
- **The findings file.** The review prompt asks the Agent to write its findings to `.fh/reviews/<ref>.md` in its Worktree. `<ref>` is the PR number for a PR and the Spec number for a Feature. The file has two sections, `## Standards` and `## Spec`, with one list item per finding. `.fh/` is in `.git/info/exclude` (ADR-0014), so the file is never committed.
- **The findings card.** fh reads that file and shows a card on the PR or Feature: the count per axis, the findings, and a link to the Session. Without the file, the card shows only the link to the Session. While the review turn runs, the card says so. A finished Review adds no Inbox item of its own; the Session's turn end makes it Waiting, as any turn does.
- **Post to PR.** The card's Post to PR posts the findings as one PR comment (`gh pr comment`). The user's click starts it, and there is no confirmation, as for the comments in ADR-0014.
- **Ask the Agent to fix.** The card's Ask the Agent to fix sends the findings as a follow-up turn (a Queued message) to the Session of the reviewed branch, as ADR-0016 does for conflicts. For Autopilot's own PRs, the rework rounds of #113 already send the findings without a click.
- **Merge doesn't wait.** A Review never blocks Merge. The Merge dialog (ADR-0016) shows the latest Review as "no findings", "N findings" or "not reviewed". It warns on findings, on "not reviewed" and on a Stale Review, but Merge stays enabled.
- **Stale.** When fh starts a review, it records the commit the review sees: the PR's head commit, or the head of the Feature's branch. The Review is Stale once that head differs. A Stale card says so and offers **Review again**.
- **One Spec.** "Review in fh", under #107, takes over #90.

This adds one write to ADR-0008's list: **a comment on a PR with a Review's findings**. The user's click starts it.

## Considered options

- **Review only on a Feature** (the #90 brief). Rejected: a hand-opened PR, or a Ticket PR merged one at a time, would never get a review in fh.
- **Findings stay in the Session only** (the #90 brief). Rejected: the Merge dialog couldn't say whether a PR was reviewed, and the user would have to read the whole Session to find the findings.
- **Always post the findings to the PR.** Rejected: a comment goes out to GitHub without the user reading it first. Post to PR leaves that choice to the user.
- **fh parses the Agent's reply.** Rejected: the reply is free text, and its form changes with the Agent and the skill version. A file with two fixed headings is a contract fh can read.
- **Run the review read-only in the main tree.** Rejected: a fix would need a second Session in a different Worktree, which would not have the review in its history.
- **Block Merge on findings.** Rejected: findings are advice. Some are wrong, and the user decides. The Merge dialog warns instead.
- **No Stale.** Rejected: after a fix, the old findings would look current, and the Merge dialog would report a Review of code that is gone.
- **A choice of review skills.** Rejected for now: one skill keeps the prompt, the file and the card simple. Other lenses are a separate Idea.

## Consequences

- The Start prompt for Review names the skill, the ref for the Spec axis, the branch or PR, the base and the findings file path. Autopilot's review step uses the same prompt, so its Reviews show the same card.
- fh keeps, per reviewed ref, the Session, the reviewed commit and the time the review started. This is fh's own state, like the Autopilot history.
- `tracker.PR` already has `headRefOid` (ADR-0016). Stale for a Feature needs the head of the Feature's branch, which fh reads with git.
- A review can run in the same Session that wrote the change. `code-review` runs each axis in its own sub-agent, which keeps the Session's history out of the verdict.
- #90 is taken over by the Spec "Review in fh".
