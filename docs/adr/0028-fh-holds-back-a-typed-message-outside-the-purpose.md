---
status: accepted
---

# fh holds back a typed message that the Scope check calls outside the Purpose

Until now fh never stood between the user and the Agent: every message typed into the composer went to the Agent, or waited as the Queued message for the running turn to end. Spec #510 wants work that has nothing to do with a Session's Purpose to go elsewhere, so the Session, its Worktree and its PR hold one piece of work. A notice after the message went out comes too late: the Agent has already started on it.

## Decision

- With `scope_check = true` and a `[classifier]` table in `config.toml`, fh runs the Scope check on a message typed into the composer before it sends or queues it. The default is off.
- The check runs on the server, in `POST /api/sessions/{id}/prompt`, when the user submits. A message typed while a turn runs is checked then, not when the turn ends.
- A message the check calls out is not sent and not queued. The Session keeps it as its Refused message, with the reason, until the user clicks **Do it here** (send it as typed, or queue it) or **Dismiss** (its text goes back to the composer).
- Never checked:
  - a Session's first prompt, which includes a skill button's prompt;
  - every prompt fh builds, such as Autopilot's, Ask the Agent to fix, and the handoff note's prompt for Start as new Session with context (#577), which call the Session directly and never take the route above;
  - a slash command;
  - a message to a Session with no Purpose.
- A broken check sends. A check that fails, runs out of time (30 s, `scopecheck.Timeout`) or answers unsure lets the message through with no notice. Only a definite out holds a message back.
- The check asks the `[classifier]` command of ADR 0010 as its own kind of call, `scope`. The key alone does not turn it on: without a `[classifier]` table no message is checked and no call is made, whatever `scope_check` says (#572, #581). The check never falls back to the default `claude -p` command.
- Each check is recorded in `classifier.jsonl` with its verdict, latency and cost. The button the user clicks on a Refused message is appended as a line against that check, so the record file stays append-only and real messages with the user's answer can join the replay set.

## Considered options

- **Warn after sending.** Rejected: the Agent is already working on the message, and taking it back costs a cancelled turn.
- **Check in the browser.** Rejected: a second tab, or a tab reloaded during the check, would lose the message; on the server the Refused message shows in every tab.
- **Check a queued message when the turn ends.** Rejected: the user may be gone by then, and the message would wait twice.
- **On by default.** Not chosen: a check takes a median of 5 to 6.5 s and up to 30 s (measured in #572 on a busy machine). It stays off until the replay set holds real messages.

## Consequences

- A typed message to a Session with a Purpose waits for the check before it is sent: seconds, not milliseconds. The Send button shows Sending… meanwhile.
- A Refused message lives as long as fh runs, like the Queued message. A restart drops it.
- To turn the check on, the user writes both the key and a `[classifier]` table. If that command fails, for example because it is not on `PATH`, every check fails and every message is sent.
