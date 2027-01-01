---
status: accepted
---

# The runner, the Autopilot status and the Inbox read one Autopilot decision

Autopilot worked out what it waits on in three places. The runner's hold (`hold` in `internal/autopilot/autopilot.go`) read the Project's latest Action, the Session's state and the board. The Autopilot status (`internal/autopilot/status`) read each Feature's latest history event. The Inbox's Resume item read the runner's hold. On 2026-12-10 the runner held a Project for three days for a question in the Session of a closed Ticket (#674), while that Feature's badge said "idle, blocked" (#675). #677 and #678 patched each side on its own. Spec #680 settles this.

## Decision

- **One decision.** `autopilot.Decide` takes one Project's snapshot as values: the Autopilot history, the Actions, each Session's state, the board (or that it can't be read), the Branches with no Session, whether fh is updating, the turn limit, and the turns that run in all Projects with the cap on them (`max_turns`, #354). It returns each Feature's Autopilot status, the turn of each Feature that runs or waits at a Stop point (#349), and the turn slots in use. It makes no git, gh or Session call.
- **The only reader of both records.** The decision is the only code that reads both the Actions and the Autopilot history. Folding one into the other waits until the decision shows where they drift.
- **Per Feature, with a turn limit.** The answer is per Feature from the start. One turn per Project is a limit of 1, and with it the decision gives the same answers as before. The limit is the Project's setting, 1 to 4 (ADR 0020, #352).
- **One count across Projects.** `autopilot.RunningTurns` counts the turns that run in all Projects, by the rule the decision uses for one Project. The runner asks it before each start and the Autopilot status shows it. The runner adds the starts under way, which have no Action yet (#354).
- **Only the live layer on top.** The Autopilot status is the decision plus the running tool call and an open permission request, which change between reads of the Session. Nothing else is added.
- **Fresh each time.** Each refresh of the Autopilot statuses makes the decision on a fresh snapshot. It never reuses the runner's last Look, so a Session that exits between two Looks shows on the next refresh.
- **The Autopilot status types live with the decision**, in package `autopilot`, so the runner can return them in a Look (#682) without an import cycle. Package `status` keeps their names for the rest of fh.

## Order of the work

#681 makes the Autopilot status read the decision. #682 makes the runner's hold, `WaitsForUser` and the Inbox's Resume item read it, and has `Step` return a Look. Until #682, the runner still uses `hold`, and `TestTheStatusAndTheRunnerAgreeWhoHoldsTheProject` shows that the two agree.

## Considered options

- **Keep the status and the hold apart, with a test that they agree.** This is what #562 and #675 did. Each new rule, such as #320's per-Feature hold, would have to be written twice, and a test would have to catch each drift.
- **The decision in package `status`.** The runner can't import `status`, which imports `autopilot`, so #682 would have to move it again.
- **Reuse the runner's last Look for the badge.** A Session that exits between Looks would show only at the next Look, up to a minute later.
