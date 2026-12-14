---
status: accepted
---

# The runner, the Autopilot status and the Inbox read one Autopilot decision

Autopilot worked out what it waits on in three places. The runner's hold (`hold` in `internal/autopilot/autopilot.go`) read the Project's latest Action, the Session's state and the board. The Autopilot status (`internal/autopilot/status`) read each Feature's latest history event. The Inbox's Resume item read the runner's hold. On 2026-12-10 the runner held a Project for three days for a question in the Session of a closed Ticket (#674), while that Feature's badge said "idle, blocked" (#675). #677 and #678 patched each side on its own. Spec #680 settles this.

## Decision

- **One decision.** `autopilot.Decide` takes one Project's snapshot as values: the Autopilot history, the Actions, each Session's state, the board (or that it can't be read), the Branches with no Session, whether fh is updating, and the turn limit. It returns each Feature's Autopilot status and the turn slots in use. It makes no git, gh or Session call.
- **The only reader of both records.** The decision is the only code that reads both the Actions and the Autopilot history. Folding one into the other waits until the decision shows where they drift.
- **Per Feature, with a turn limit.** The answer is per Feature from the start. Today's one turn per Project is a limit of 1 (`autopilot.TurnLimit`), and with it the decision gives the same answers as before. #320 raises the limit (ADR 0020).
- **Only the live layer on top.** The Autopilot status is the decision plus the running tool call and an open permission request, which change between reads of the Session. Nothing else is added.
- **Fresh each time.** Each refresh of the Autopilot statuses makes the decision on a fresh snapshot. It never reuses the runner's last Look, so a Session that exits between two Looks shows on the next refresh.
- **The Autopilot status types live with the decision**, in package `autopilot`, so the runner can return them in a Look (#682) without an import cycle. Package `status` keeps their names for the rest of fh.
- **The idle step (Spec #701).** When Autopilot has nothing to build (no Feature in Now has a Startable Ticket, no turn slot is in use, the board was read, fh isn't updating), the decision also gives the Project's own Stop points and the issue of the next triage turn. Roadmap candidates (#702) come from the board. The triage turn (#703) is the oldest Untriaged issue, at most 5 a day and none while a Triage proposal is open, so the snapshot also carries the Untriaged issues and the time. Each open Triage proposal is a waiting status with no Feature. The runner records the candidates and starts the triage turn only in a Look that starts nothing else, so building always comes first. Neither Stop point holds the Project: a triage turn holds its turn slot only while it runs. A Feature that waits at Approve spec, or at a Branch with no Session whose resume made no progress, doesn't stop the idle step: only the user's answer moves it on, so Autopilot has nothing to build and may triage meanwhile (rows in `TestTheDecision`). A turn that ended asking (or stuck, unsure, exited) still holds its turn slot, so the Project shows no Roadmap candidates and starts no triage turn until the user answers it: the user's answer to the Agent comes before new work.

## Order of the work

#681 makes the Autopilot status read the decision. #682 makes the runner's hold, `WaitsForUser` and the Inbox's Resume item read it, and has `Step` return a Look. Until #682, the runner still uses `hold`, and `TestTheStatusAndTheRunnerAgreeWhoHoldsTheProject` shows that the two agree.

## Considered options

- **Keep the status and the hold apart, with a test that they agree.** This is what #562 and #675 did. Each new rule, such as #320's per-Feature hold, would have to be written twice, and a test would have to catch each drift.
- **The decision in package `status`.** The runner can't import `status`, which imports `autopilot`, so #682 would have to move it again.
- **Reuse the runner's last Look for the badge.** A Session that exits between Looks would show only at the next Look, up to a minute later.
