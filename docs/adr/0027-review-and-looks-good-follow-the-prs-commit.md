---
status: accepted, amends ADR-0009, ADR-0014 and ADR-0016
---

# Review and Looks good follow the PR's commit, and a Take-over is not Autopilot's result

Triage on 2026-12-06 found three faults with one cause (#324, #427, #428). Autopilot read the end of any turn in a Session it started as the result of its own last step, also a turn the user typed. And Looks good could only answer a Stop point that Autopilot's own review recorded. So a user's fix after Stuck after rework was never reviewed again, Screenshot review came back before a requested fix had run, and a Ticket PR that changes a screen could never be merged from fh when Autopilot was off or the Ticket was Stuck after rework. We grilled this on 2026-12-06.

## Decision

- **A Take-over is the user's.** A Take-over is the user sending a message in a Session Autopilot started, or pushing a commit to that Session's PR. Autopilot reads only the end of a turn it started as the result of its step. The end of a turn the user started changes no result.
- **One starter per turn.** A message from Autopilot always runs as its own turn, after any running turn or queued message of the user. fh never joins it with the user's text.
- **Autopilot reviews the newest commit.** For a Ticket Autopilot started, Screenshot review and Merge PR #N are offered only when the PR's newest commit passed review. A newer commit gets one review, whoever pushed it. The review starts by itself once no turn runs in the Session.
- **After Stuck after rework.** Each commit the user pushes gets one review. A pass goes on to Screenshot review or Merge PR #N. A fail is Stuck after rework again. Autopilot sends no Rework round for a Ticket that was Stuck once, so only the user's commits can start a review there.
- **Before Stuck after rework,** a failed review of a newer commit uses the Rework rounds that are left.
- **Hand-started Tickets stay the user's.** Autopilot reviews only the PRs of Tickets it started, also in a Project with Autopilot on. A Ticket PR Autopilot did not start gets Screenshot review and Merge PR #N as soon as its checks pass, as with Autopilot off. The Merge dialog still shows the latest Review and whether it is Stale (ADR-0018).
- **Screenshot review is an Inbox item for every Ticket PR that changes a screen,** worked out from the PR as Merge PR #N is (ADR-0016), with Autopilot on or off. It no longer depends on a Stop point in the Autopilot history.
  - The item shows the screenshots the Worktree holds and says so when there are none. Looks good is allowed without a screenshot, as in ADR-0014.
  - Request changes needs an open Session of the Ticket to send the note to. Without one it is shown disabled, with that reason.
- **Looks good belongs to a commit.** A later commit that changes a file under the Project's UI paths asks for Screenshot review again. A later commit that changes no such file keeps it.

## Considered options

- **No review after a Take-over; the Stuck after rework item offers Merge.** Rejected: the user's fix would be merged without a review, and Autopilot's promise is that it never offers Merge for code it did not review.
- **A fresh budget of Rework rounds after a Take-over.** Rejected: Autopilot would change code again on a Ticket it already failed twice.
- **A Review again button in place of the commit as the trigger.** Rejected: a fix pushed from a terminal outside fh would wait for a click nobody knows about.
- **The user's turn pauses Autopilot for that Feature.** Rejected: it adds a state and a button to hand the Feature back.
- **Merge with a warning when no Looks good exists.** Rejected: the same PR would follow two rules, depending on who opened it.
- **Hold only Autopilot's PRs for Screenshot review.** Rejected: ADR-0016 already decided that a hand-opened PR that changes a screen waits for Looks good; only the way to give it was missing.
- **Review every Ticket PR while Autopilot is on.** Rejected: Autopilot would start turns in a Worktree the user works in.
- **Looks good once per PR.** Rejected: a screen changed after Looks good would be merged unseen.

## Consequences

- fh has to know who started each turn, and which commit each review and each Looks good was for.
- The Autopilot history records a review per commit. Stuck after rework can show more than once for a Ticket.
- Screenshot review, like Merge PR #N, shows for PRs the Autopilot history knows nothing about, so its Inbox item is worked out per PR and not per Feature. That also keeps a Ticket's item when another Ticket of the same Feature starts (#323).
- With Autopilot off, a Ticket PR that changes a screen has a way to Merge that does not need "No visible UI change" in its description.
- Several pushes in a row can each start a review. The last one is the one that counts.
