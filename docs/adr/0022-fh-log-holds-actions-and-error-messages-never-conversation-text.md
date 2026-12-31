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
- `fh.log` never holds, except where the command of a permission request contains it (see below):
  - the launch token or a Session's token (ADR-0019),
  - a request's query string or body,
  - the text of a prompt or of an Agent's message,
  - the title of a tool call, which can be a shell command or a file path.
- `fh.log` may hold error messages, as the UI shows them. That includes what `git` and `gh` wrote to stderr, with branch names, repo names and file paths.

## Permission requests name their call

Added by #755. On 2026-12-15 to 17 `fh.log` said that a call waited, but not which one, so the retro could not tell which allow-list rule was missing.

- `permission asked` and `permission answered` have `command`: the call as the Agent sent it, cut to 200 characters.
- An edit has `path` instead, the first file it names, and so has any other request without a command. Its `command` is never logged, because it can be a patch.
- The title, the text content and the diff of a request stay out.
- A `tool call` line still has only its `kind` and `status`.

## The log folder

Added by #481. A user looks for logs where their OS keeps them, and on macOS Console.app lists that folder. So `fh.log`, `crash.log`, `crash.prev.log`, `watch-start.log` and the Session logs (`logs/<session-id>.log`) live in the log folder, and `config.toml` and the state files stay in the config folder:

| OS | Log folder |
|---|---|
| macOS | `~/Library/Logs/fullharness` |
| Windows | `%LOCALAPPDATA%\fullharness\Logs` |
| Linux and other Unix | `$XDG_STATE_HOME/fullharness` when it is an absolute path, else `~/.local/state/fullharness` |

- `--dir` makes that folder the log folder as well. `make dev` and the tests keep their logs with their state, and nothing goes to the OS's log folder.
- fh creates the folder with mode 0700, like the config folder. A folder that already exists keeps its mode.
- The `fh started` line names it as `logs`.
- Linux has no log folder for a user's programs. The XDG spec names `$XDG_STATE_HOME` for "actions history (logs, ...)", so fh uses it.
- At start without `--dir`, when the log folder has no `fh.log` and the config folder has one, fh moves the old logs there once. A rename that can't cross volumes becomes a copy and a delete. When a file fails to move, fh logs to the config folder for that run, so the log folder still has no `fh.log` and the next start tries again; `fh.log` moves last for the same reason. A Session log keeps its name and modification time: a reopened Session appends to it, and the 7-day sweep (#480) ages it as before.
- An older fh that still runs during the move keeps writing to the files it has open, which on Unix are now in the log folder. A Session log it creates after the move is in the config folder and stays there.

## Considered options

- **Route and status without the message.** Rejected: "merge answered 502" says that it failed, not why. The user would have to make it fail again while watching.
- **Log the request body.** Rejected: the body of a prompt is the user's text, and other bodies hold paths and reasons the user typed.
- **Cut tool call titles to a fixed length and log them.** Rejected for now: a short command can still hold a secret. The kind and the status of a tool call are enough to see where a turn stopped. #755 accepts that risk for permission requests only, where the command is what the reader needs.
- **A second file for actions.** Rejected: one file read top to bottom shows what happened before a failure. The domain name "log" already means `fh.log` (see Autopilot history in `GLOSSARY.md`).

## Consequences

- The command of a permission request can hold a secret, one of fh's tokens, or text that a heredoc writes to a file. fh does not search it for them.
- Error text from `git` and `gh` can name private repos and branches. `fh.log` has mode 0600 and never leaves the machine by itself; a user who pastes it into a public issue should read it first.
- A new route that carries a secret in its path must use a wildcard for it, so the line shows the pattern and not the value.
- A handler that answers with an error message must use `server.WriteError` or `server.WriteErrorWith`; an error written another way is logged with its status only.
- The line for the event channel (`GET /ws`) is written when the tab goes away, and its `ms` is how long the tab was connected.
- `fh.log` grows faster, by one line per action. The 10 MB cap (#4) is unchanged.
