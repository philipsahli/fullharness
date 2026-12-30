---
status: accepted, amends ADR-0008, ADR-0011, ADR-0016 and ADR-0017
---

# A confirmed write runs as a Background action, and fh asks for the confirm in the page

Merge, Close Spec, Reopen Spec and Close Ticket ask in a modal dialog that can't be closed while `gh` runs, so the user waits on the page. Close Session, Remove Worktree and Discard branch ask in a dialog over the page too. The server finishes the write even when the page is reloaded, but nothing in fh says so afterwards, and nothing says how it ended. We grilled this on 2026-12-29 (Idea #768, Spec #769).

## Decision

**The confirm is a panel in the page.** It opens under the row, item or header the user clicked, for Merge, Close Spec, Reopen Spec, Close Ticket, Close Session, Remove Worktree, Discard branch and Remove Project, which had no confirm before. One panel is open at a time. Escape and Cancel close it, and leaving the page closes it without running anything. A panel that deletes something lists what is lost and starts with the focus on Cancel. Update branch stays one click, without a panel.

**The write is a Background action.** After the confirm fh runs it to its end while the user goes on, on any page.

- **The server keeps a record on disk.** One record per Background action, in a file in fh's data folder with its own format version: kind, Project, target, the choices confirmed, state, error and times. fh writes it before the command starts and at each change, so every window, a reload and a restart show the same. It never holds conversation text (ADR-0022).
- **The states** are waiting, running, done, failed and interrupted.
- **fh never runs an action again by itself after a restart.** A record that was waiting or running when fh stopped becomes interrupted. fh reads the target again: if the goal was reached there is nothing to show, else the Inbox says that fh stopped before it finished.
- **The same action runs once.** Kind and target are the key: a second request while one waits or runs gets a 409. Different actions run side by side.
- **Merges in one Project run one after another.** A merge moves `main`, so the next one reads its PR again and makes every check of ADR-0016 when its turn comes, `--match-head-commit` included.
- **A timeout is not yet a failure.** A `gh` call ends after 30 seconds, and the write may have gone through. fh reads the target again before it reports a failure.

**A success is a toast, a failure is in the Inbox.** The toast shows in every fh window for 6 seconds, longer under the pointer or the focus, with a link back to the item. The row shows the result too, and the Inbox keeps a line under Just now. A failure shows on the Inbox item that exists for the same thing, such as Merge PR #N, and gets an item of its own only when there is none. It shows the message of `gh` or `git` unchanged, with Try again and Dismiss. Try again reads the current state first; if something changed since the confirm, the panel opens again. Dismiss clears the failure and leaves an item that was there before; a failure also goes away when its goal is reached elsewhere, such as a PR merged on GitHub. A desktop Notification comes only for a failure with no fh window in view.

**The cleanup after a merge is chosen before it.** The Merge panel has a second box, unticked: close the Session and remove the Worktree afterwards. It replaces the offer in the success message of ADR-0016. Also close #N and the cleanup are records of their own: when one fails the merge still counts as done, the other still runs, and Try again runs only the failed one.

**These stay overlays**, because each one is about the whole of fh or covers the page on purpose:

- the Quit warning and the update question: they stop everything, not one row. Both list running Background actions, and Update when nothing runs waits for them;
- the Switcher, which opens from any page and belongs to none;
- the screenshot viewer, which needs the room.

The form for a Project's UI paths becomes a panel at the Project. It saves a setting, so it is no Background action. Dialogs that confirm no write of the list above, such as New Session, are not decided here.

Autopilot's own Update branch (ADR-0016) is no Background action: nobody clicked it, and the Autopilot history records it.

## Considered options

- **Keep the state in memory only.** Rejected: after a restart nobody could tell whether a merge that was running went through.
- **Quit waits until the actions are done.** Rejected: a `gh` call can take 30 seconds and a queue of merges longer. The Quit warning names them, and the user decides.
- **Run an interrupted action again at the next start.** Rejected: the state may have changed since the confirm, and a merge or a removal nobody just asked for would surprise.
- **No limit on parallel merges.** Rejected: two merges in one Project race for `main`, and the second would run on a read made before the first.
- **One action at a time per Project.** Rejected: closing a Session has no reason to wait for a merge.
- **A new Inbox item for every failure.** Rejected: Merge PR #N would show twice for one PR.
- **A button in the toast for the cleanup.** Rejected: a toast goes away after 6 seconds, and whoever missed it would have to look for the Worktree.

## Consequences

- The write routes answer once the action is recorded, waiting or running, not once it is done. A client learns the result from the event channel, or from the records at page load.
- `fh watch` reads the result of a merge, and of the Also close after it, from the answer to its POST today. It has to follow the record instead, or it would call a merge done that later fails. It keeps its own y/N question in the terminal.
- The log line of the POST (ADR-0022) no longer says how the write ended. The end of a Background action needs a line of its own, with the error, so that fh.log still says why a merge failed.
- The other one-click writes (Ask the Agent to fix, Looks good, Request changes, Approve spec, Reject, Mark ready, Roadmap moves) run as before. They can move to Background actions later without a new ADR.
- A running Background action can't be cancelled.
