---
status: accepted
---

# fh.log holds actions and error messages, never the token or conversation text

`fh.log` is where the user looks after something went wrong. Until #475 it held lifecycle lines only (a Session started, a Worktree was removed), and one rule: never the token or message text. It could not say what the user had done before a failure, or why an API call had failed, because the error went only into the answer to the UI.

Spec #470 adds those lines. That needs a rule on what a line may hold, because error messages carry text from `git` and `gh`.

## Decision

- Every request to fh's API is one line, written when it is answered:
  - A `POST` is something the user or an Agent did. Its line is `action`, at Info.
  - Any other request is `request`, at Debug, so it shows only with `--verbose`.
  - An answer with status 5xx is logged at Error, whatever the method.
  - Viewing a Session is logged at Debug: a tab reports it on every focus.
- A line has `route`, `status` and `ms`, `session` for a route under `/api/sessions/{id}`, and `error` when the answer had an error message.
- A handler adds what its action was about with `server.LogAttrs`: `project` (the Project's path), and `pr` or `issue` where it has one (#476). It adds names and numbers only, never text the user typed, such as a Reject note.
- `route` is the pattern the request matched, for example `POST /api/sessions/{id}/prompt`. A request that matched none is named by its method and path.
- `fh.log` never holds:
  - the launch token or a Session's token (ADR-0019),
  - a request's query string or body,
  - the text of a prompt or of an Agent's message,
  - the title of a tool call, which can be a shell command or a file path.
- `fh.log` may hold error messages, as the UI shows them. That includes what `git` and `gh` wrote to stderr, with branch names, repo names and file paths.

## Considered options

- **Route and status without the message.** Rejected: "merge answered 502" says that it failed, not why. The user would have to make it fail again while watching.
- **Log the request body.** Rejected: the body of a prompt is the user's text, and other bodies hold paths and reasons the user typed.
- **Cut tool call titles to a fixed length and log them.** Rejected for now: a short command can still hold a secret. The kind and the status of a tool call are enough to see where a turn stopped.
- **A second file for actions.** Rejected: one file read top to bottom shows what happened before a failure. The domain name "log" already means `fh.log` (see Autopilot history in `GLOSSARY.md`).

## Consequences

- Error text from `git` and `gh` can name private repos and branches. `fh.log` has mode 0600 and never leaves the machine by itself; a user who pastes it into a public issue should read it first.
- A new route that carries a secret in its path must use a wildcard for it, so the line shows the pattern and not the value.
- A handler that answers with an error message must use `server.WriteError` or `server.WriteErrorWith`; an error written another way is logged with its status only.
- The line for the event channel (`GET /ws`) is written when the tab goes away, and its `ms` is how long the tab was connected.
- `fh.log` grows faster, by one line per action. The 10 MB cap (#4) is unchanged.
