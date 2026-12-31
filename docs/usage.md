# Using fh

How each part of fh behaves. Install steps, the `config.toml` example and the flags are in the [README](../README.md).

## From idea to shipped

The [README](../README.md#from-idea-to-shipped) shows the flow as a diagram. The skills in it are [Matt Pocock's engineering skills](https://github.com/mattpocock/skills): his work, which fh starts and which you install yourself ([how](#starting-sessions-from-the-board)). Its steps:

1. **Grill the Idea.** `grill-with-docs` asks you questions until the open decisions are settled.
2. **Write the Spec.** `to-spec` writes the Spec as an issue in your Issue tracker.
3. **Approve spec.** You approve the Spec in the Inbox, or reject it with a note.
4. **Cut Tickets.** `to-tickets` splits the Spec into Tickets.
5. **Implement.** `implement` runs once per Ticket, in its own Session and Worktree, and opens a PR.
6. **Review.** `code-review` checks the PR. Up to 2 Rework rounds fix what it finds.
7. **Merge.** You merge the PR, with **Merge** in fh or on GitHub. When the PR's description doesn't close its Ticket, the Merge dialog shows a ticked **Also close #N** box: fh then closes the Ticket after the merge. Untick it when the PR is only one part of the Ticket. A PR that changes a screen shows you its screenshot in the Inbox first.
8. **Close and retro.** You close the Spec once every Ticket is closed, with **Close Spec** in fh or on GitHub, and `retro` records what to do better next time.

Several Features can be in this flow at once, each at its own Stage, because every Ticket gets its own Session and Worktree. You start each step with a button on the board ([Starting Sessions from the board](#starting-sessions-from-the-board)), or let [Autopilot](#autopilot) start it.

## The macOS app

The binary inside the app is also the `fh` command. **Install command-line tool** in the menu-bar menu links it as `~/.local/bin/fh` and tells you when that folder is not on your `PATH`. It replaces a link that is already there, and leaves a real `fh` file alone.

```bash
fh             # opens the app window; while the app runs, brings its window to the front and exits
fh --browser   # opens the UI in a browser tab instead, with the app running or not
```

An `fh` built without the app (`make install`, the release archives) opens a browser tab for both commands.

Closing the window keeps fh and your Sessions running; **Quit fh** in the menu-bar menu stops them. The Homebrew casks `fh` and `fh@beta` install the app and link its binary as `fh`; the release archives still hold the browser-tab `fh`. A release made after v0.2.2 also holds the app as `fh_<version>.dmg`.

While a Session is Starting, Working or Waiting, or an Autopilot turn runs, **Quit fh** and Cmd+Q first show the window with a list of them; fh quits when you pick **Quit**. With nothing running it quits at once. Ctrl+C in the terminal that started the app never asks.

## Addresses

Each screen of fh has an Address, which the address bar shows. Back and Forward move between the screens you saw, and a reload stays on the same screen.

| Screen | Address |
|---|---|
| The Session list | `/` |
| One Session | `/sessions/<id>` |
| The Board of one Project | `/board/<project>` |
| One Feature's page | `/board/<project>/<number>`, with `?ticket=<number>` for a highlighted Ticket |
| Roadmap, Loop, Inbox | `/roadmap`, `/loop`, `/inbox` |
| The Inbox with one permission request highlighted | `/inbox?item=<id>` |

`<project>` is the Project's folder name. When two Projects have the same folder name, the one added later gets `~` and six characters from its path, such as `shop~3f9a1c`.

You can copy an Address into another tab of the same browser while fh runs. Opening one from outside fh, such as from a terminal, does not work yet. Dialogs, such as ⌘K or Merge, have no Address: Back never opens one again.

When an Address names a Session, Project or Feature that is gone, fh says so and links back to its list.

## Configuration

`scan_folder` suggestions go two levels deep, so both `~/work/<name>` and `~/work/<org>/<name>` show up. fh never adds a Project on its own.

An fh installed from a release asks GitHub at launch and every 24 hours whether a newer release exists. If one does, a banner says "Update to vX"; in the app, the menu-bar menu says it too. The **×** hides both until fh starts again. **Skip this version** hides them until a release newer than that one is out. An fh built from source never asks.

**Update** in the banner runs `brew upgrade --cask fh` (`fh@beta` for a beta) and starts the app again, which stops every Session. If Sessions or Autopilot turns are running, fh lists them first. Pick **Update now**, or **Update when nothing runs**: fh then updates once no Session is working or asking for a permission and no Autopilot turn runs. A finished turn you have not read yet does not hold the update back. While Homebrew installs, fh starts no new Session and takes no new message.

If the upgrade fails, fh keeps running and shows Homebrew's output. If Homebrew does not list the release yet, fh says so and you can try again later. If Homebrew did not install your fh, the button is **Download**, a link to the release's DMG.

fh keeps what it needs across restarts in `~/.config/fullharness/state.json`, which has a `schema_version`. An fh older than the one that wrote the file refuses to start and names both versions: update fh, or start it with `--dir` on another folder.

## Projects

Add the git repositories you work in as Projects with **+ Add Project** in the left rail. Type a path, or pick a suggestion from `scan_folder`.

- A path inside a git repository adds the whole repository.
- fh refuses a linked worktree.
- Add the linked worktree's main repository instead; its Project lists all its Worktrees.
- **Remove** takes a Project out of fh. The folder on disk stays as it is.

fh keeps your Projects in `~/.config/fullharness/projects.toml`. Only fh writes that file.

Each Project lists every git Worktree, with:

- its branch;
- a **main tree** tag for the Project's own folder, or an **Agent worktree** tag. fh shows an Agent worktree but never starts a Session in it or removes it. That's every Worktree fh didn't create itself, except one a Session moved into: when the Agent's git commands run twice in a row in another Worktree of the Project, fh moves the Session there and counts that Worktree as its own. The Session's old Worktree stays fh's, now without a Session. The main tree is never taken, nor a Worktree inside another one's folder, such as a Claude Code subagent's `.claude/worktrees/agent-*`;
- its uncommitted files;
- its commits ahead of and behind `origin/<default branch>`, or the local `main` (else `master`) when there's no remote.

fh runs `git fetch --prune origin` in each Project whose `origin` is on GitHub when it starts and then every 5 minutes, so ahead/behind is at most 5 minutes old. It never asks for anything, so a fetch that needs a password, a key passphrase or a new host key fails and shows git's message instead: it runs with no terminal and no askpass window, and with `ssh -o BatchMode=yes` unless you set your own ssh command (`GIT_SSH_COMMAND`, `GIT_SSH` or `core.sshCommand`), which fh runs as it is. A credential helper or an ssh agent still answers. It gives up after a minute. A fetch only updates the `origin/*` refs; your local branches stay as they are. Under the Project's name, **Last fetch** shows when the last fetch was. When a fetch failed, git's message shows below it (the whole message in its tooltip), and fh goes on with the refs it has. A Project without a GitHub `origin` is not fetched. The list refreshes every 10 seconds while a tab is open, or right away with **Refresh**; neither fetches.

A Worktree fh created has a **Remove** button. It runs `git worktree remove` and keeps the branch. When you click it, fh fetches the Project first (as above, only with a GitHub `origin`), so a branch merged on GitHub since the last fetch counts as merged. fh skips that fetch when its last good fetch of the Project is less than 30 seconds old, so your confirm right after the dialog doesn't fetch a second time. The removal goes ahead only when all of these hold:

- its branch is merged into the default branch, or it has no commits of its own;
- it has no uncommitted or untracked files;
- it isn't locked (`git worktree lock`);
- no Session linked to it is Working or Starting. Wait until it is Idle.

The confirmation names each Session linked to the Worktree that is Waiting, Idle or Exited. **Close Session and remove Worktree** closes those Sessions and removes the Worktree in one step; no new Session can start in the Worktree in between. When the fetch failed, the confirmation shows git's message and fh checks the merge against the refs it has.

fh counts a branch as merged when the default branch has its work in any of these forms:

- the same commits, for example after a fast-forward or a merge commit;
- copies of each commit, as GitHub's **Rebase and merge** leaves them;
- one commit with all of the branch's changes, as GitHub's **Squash and merge** leaves it.

fh also counts a branch as merged when its PR is Merged on GitHub and the branch's last commit is the PR's last commit. A commit you add after that makes the branch unmerged again, until the default branch has it. The Software factory uses the same rule (see Stages below).

When the button doesn't work, it's greyed out and its tooltip says why. Click it to see the reason as text.

Before removing, fh asks you to confirm. The question says whether the branch is merged or has no commits of its own. When fh can't tell those two apart, because the branch has no reflog, it says that everything on the branch is already in the default branch. It also lists the ignored files at the top of the Worktree, such as `.env` or `node_modules`, because `git worktree remove` deletes them with the folder.

fh never removes a Worktree on its own, and never removes the main tree or an Agent worktree.

## Sessions

Start one with **+ New Session** in the left rail. Pick:

- a Project;
- a Worktree: a new one on a new branch, or a free existing one;
- the Agent (Claude Code, Copilot CLI or OpenCode);
- an optional starting prompt;
- **Auto-approve**, off by default.

A Worktree that already has a Session, or is an Agent worktree, is greyed out with the reason.

A new Worktree goes to `<project>.worktrees/<branch>/`, next to the Project's folder. Its branch starts from `origin/<default branch>`, or the local default branch when there's no remote.

The Session header shows its Worktree's branch, linked to GitHub once pushed, and the branch's PR:

- `PR #n ↗`, then its PR state (Draft, Open, Merged or Closed) and its checks: passed, failed or running.
- An Unmerged (Open or Draft) PR wins over older ones; without one, the most recent PR shows.
- **No PR yet** when the branch has none.
- Nothing about PRs when the remote isn't GitHub or `gh` can't read them.

The header also shows the Session's **Purpose**, one line that says what the Session is for:

| The Session was started | Its Purpose |
| --- | --- |
| from a Ticket | "Ticket #N: " and the Ticket's title |
| from a Spec, without a Ticket | the Feature's title |
| with **Grill new idea** | the Idea's name |
| with **+ New Session** and a prompt | one line fh derives from the prompt |
| with **+ New Session** and no prompt | one line fh derives from the first message you send |

- fh derives the line with the [classifier](#turn-end-classifier) command. The first turn does not wait for it: the line shows a few seconds after the Session starts.
- fh derives a line only when `config.toml` has a `[classifier]` table. Without one, the Session has no Purpose until you type one.
- A derived line is at most 80 characters. fh cuts a longer answer.
- A slash command, such as `/compact`, is not the first message: fh derives the line from the first message that is no slash command.
- When the classifier command fails or takes more than 30 seconds, the Session has no Purpose.
- The order of sources is: your edit, the Ticket's or the Feature's title, the Idea's name, the derived line.
- **Do it here** on a refused message widens the Purpose (see [Scope check](#scope-check)).
- A Session with a Ticket, a Spec or an Idea gets no derived line.
- Click the Purpose to edit it, then **Save** or press Enter. Escape or **Cancel** leaves it as it was.
- A Session without a Purpose shows "None yet. Add one…". Click it to type one.
- Your text shows at once in every open tab, and fh keeps it across restarts.
- A Purpose from a Ticket or a Spec follows its title each time the Software factory board is read. A Purpose you typed stays as you typed it.
- Save an empty Purpose to take your edit back.
- A Purpose is at most 200 characters.

The conversation shows your messages, the Agent's reply as it streams in, and each tool call as a card you can expand.

While the Agent is starting, working, or waiting on a permission request, you can still write. The button reads **Queue**:

- Your message waits as the Queued message and goes out as the next turn when this one ends.
- Sending again adds to the Queued message.
- **Edit** takes it back into the composer, **Remove** drops it, and **Send now** cancels the turn and sends it at once.
- **Cancel** sits next to **Queue** once the Agent is ready.
- If you cancel, the turn fails, or the Agent exits, the Queued message comes back into the composer, so it is never lost.

With the [Scope check](#scope-check) on, a message outside the Session's Purpose is held back before it is sent or queued.

When the Agent wants to edit a file or run a command, it asks first:

- The request shows as a card in its Session, with **Allow**, **Deny** and, when the Agent offers it, **Always allow**.
- The **Inbox** lists every open request across Sessions, oldest first. Above them it lists what waits for you outside a Session:
  - Autopilot's Stop points, also **Roadmap candidates** when nothing in Now can start.
  - A **Merge PR #N** item for each Ticket PR that is ready to merge, or that needs **Update branch** first.
  - A **Conflicts with main** item for each Ticket PR that conflicts with `main`.
  - A **Close Spec #N** item for each open Spec whose Tickets are all closed.
  - A **#N has a branch but no Session** item, with **Resume** and **Discard branch**, for each Ticket branch with work that nobody is on and that Autopilot won't resume by itself.
- The Inbox count stays visible in the tab bar. It drops as soon as you answer an item.
- Answering in the Inbox or in the Session is the same answer.
- An item you answer in the Inbox stays where it is, marked with your answer ("Allowed", "Approved", "Merged" and so on), until you leave the Inbox. The next item never moves up under the pointer, so a double click answers one item only. When you come back, your answers are lines under **Just now**, at the bottom; fh keeps the newest 10 until you reload the page.
- A Session with an open request is **Waiting**.
- **Cancel** ends the turn, answers its open requests as cancelled, and puts a Queued message back in the composer.
- If you cancel before your message has gone out to the Agent, the turn ends at once and the Agent never sees that message. The conversation still shows it, followed by "Turn cancelled."

fh starts Claude Code in its asking mode (`default`), even if your own Claude Code setting is `auto`. With **Auto-approve** on, fh starts it in `auto` instead: Claude Code decides by itself what's safe and asks less. Anything it still asks goes to the Inbox. fh never uses the mode that skips asking altogether.

Each Session shows its state:

| State | Meaning |
| --- | --- |
| Starting | The Agent is launching. |
| Working | The Agent is on a turn. |
| Waiting | The Agent wants you: a permission request is open, or a turn ended and you haven't looked yet. |
| Idle | Nothing to do: you've seen the last turn, or cancelled it. |
| Exited | The Agent is gone: Agent crashed, login needed, or fh quit. |

A turn counts as seen once its conversation is open in a visible tab. If a Session exits with **login needed**, it shows the command to run in your terminal (`claude auth login`, `copilot login` or `opencode auth login`).

The Sessions list in the left rail covers all Projects. It groups the Sessions by Feature:

- A Session started from a Ticket or a Spec, or attached to a Feature, is in its Feature's group. The header shows the Spec's number and title, such as **#12 Login**. The title shows once fh has read the Project's Issue tracker; until then the header shows the number alone (on a local markdown tracker, the Spec's folder name).
- Click a Feature's header to open the Feature's page.
- Every other Session is in the **Loose** group, a Grill new idea Session included until its Idea has a Spec.
- A Loose Session's row shows its Purpose as its title. Without a Purpose it shows the Session's title: the branch, until the Agent names the Session.
- Each header counts its group, such as "2 Sessions · 1 waiting".
- A Feature without a Session has no group. Find it on the Software factory tab.

To put a Loose Session into a Feature, open it and attach it:

1. Click **Attach to a Feature…** in the Session header. It lists the Features of the Session's Project that have a Spec and are not Shipped.
2. Pick one. The Session moves into that Feature's group, in every open tab, and its header says "attached to" with the Spec. The Feature's page lists it too.

- The Session keeps its Worktree and its branch. Attaching starts no Ticket: every Ticket of the Feature stays at its Stage.
- An attached Session's Purpose is the Feature's title, unless you typed one.
- **Detach** in the header makes the Session Loose again. Only a Session you attached has it. The Feature's title stops being the Purpose; a Purpose you typed stays.
- After **Detach**, a line that **Do it here** added beside the Feature's title becomes the Purpose. Beside a Purpose you typed, fh drops it.
- A Session started from a Ticket or a Spec has neither button: it keeps its Feature.
- A Grill new idea Session has neither button: link its Idea to its Spec on the board.
- fh keeps the attachment across a restart.

The list puts what needs you first. Inside a group the order is:

1. Waiting, longest waiting first;
2. Working and Starting;
3. Idle;
4. Exited, faded.

The groups follow the same order, each ranked by its first Session: a group with a Waiting Session is above one whose Sessions only work, and that is above one whose Sessions are all Idle.

When a Session starts Waiting and you're not looking at it, fh notifies you:

- Through an fh tab that may show notifications, as a browser notification. Click **Turn on notifications** in the header once to allow it.
- Clicking a browser notification opens its Session.
- Otherwise (no fh tab open, or none allowed to notify), as a macOS notification.
- The app (`fh.app`) shows every notification itself, under fh's name. macOS asks you to allow them at the first one.
- Clicking a notification from the app shows the window on its Session.
- A Session in a hidden window counts as not looked at.
- At most one per Session per minute.
- None for the Session you're looking at.

Press **⌘K** (Ctrl+K off macOS) to jump to a Session by words from its title, Project or Agent, or to start a New Session.

Quitting fh stops every Agent. When fh starts again, your Sessions are listed as Exited ("fh quit"):

- **Reopen** restarts the Agent in the same Worktree, with the same auto-approve setting.
- The Agent then replays the conversation (ACP `session/load`).
- Reopen isn't offered for an Agent that can't reload Sessions, or one no longer configured. Use the Agent's own resume command instead.
- Reopen is refused while another Session uses that Worktree.
- **Close** removes a Session from fh and frees its Worktree. For a Session whose Agent still runs, fh asks first and stops the Agent.
- Close can take a few seconds, because fh waits for the Agent to stop. Until fh answers, the button shows a spinner and **Closing…**, and takes no second click. Start Session and the other buttons that wait for git or GitHub do the same.
- The Agent keeps its own history; fh keeps the Session's log for 7 days (see [Logs](#logs)).

A Session whose Agent exited also frees its Worktree for a new Session.

## Software factory

The **Software factory** tab shows one Project's Features, each under its Stage: Idea, Spec, Tickets, Implementing, Review, Shipped. Pick the Project at the top.

Click a Feature's card to open its page. A Roadmap card's **Open** and the Feature's header in the left rail open the same page. It shows:

- the Spec, linked to the Issue tracker, and the Feature's Stage among the six;
- the Feature's Autopilot status, when it has one, and the Project's Autopilot switch;
- the flow graph, also for a Feature that Autopilot never ran on: it then shows the Stages reached by hand;
- the Tickets with their label, Stage and blockers, each with its Sessions and PRs. Click a Session to open it. **Startable** marks the Tickets an Agent can pick up: labelled `ready-for-agent`, no open blockers, and not started yet (no branch with commits, no open PR). A Ticket with a merged PR is never Startable, even while it is open: see [Closing a Ticket whose PR is merged](#closing-a-ticket-whose-pr-is-merged).

**← Software factory** goes back to the board of the Project picked there; opening a Feature of another Project doesn't change that pick. **Refresh** reads the Issue tracker again. Back returns to the screen you opened the Feature from. When you close a Session that belongs to a Feature, fh shows that Feature's page.

fh reads the Issue tracker named in the Project's `docs/agents/issue-tracker.md`. Without that file, a `.scratch/` folder means local markdown, and a GitHub remote means GitHub. Local markdown follows the files [Matt Pocock's skills](https://github.com/mattpocock/skills) write:

- `.scratch/<feature>/spec.md` is a Feature's Spec; `.scratch/<feature>/issues/<NN>-<slug>.md` are its Tickets.
- A Ticket's `**Status:**` line is its label (`ready-for-agent`, `needs-triage`, …).
- `**Status:** done` (or `closed`) closes a Ticket.
- No skill writes that line yet: add it yourself when a Ticket is done.
- A `**Status:** done` line in `spec.md` closes the Spec and ships the Feature.
- `**Blocked by:** 01, 02` names blocking Tickets in the same folder: the number starting each comma-separated item counts, so `01 (the form), 03` means 01 and 03.
- A folder without `spec.md` isn't a Feature. Each open issue file in its `issues/` is an Untriaged issue, under **Needs triage**. A closed one is left off the board.
- Spec and Ticket numbers open their files in VS Code, whatever the Project's remote is. Blocker numbers stay plain text.

A Feature's Stage is the earliest Stage of its open Tickets. A Ticket is Implementing once a branch `<N>-<slug>…` (e.g. `1-form` for `01-form.md`) has commits ahead of the Project's base (`origin/<default branch>`, or the local default branch without a remote), or once you started a Session from it, even if that Session has Exited. A merged branch doesn't count, by the same rule as Remove Worktree: a branch whose PR is Merged at the branch's last commit, or whose work the base has, leaves its Ticket at Tickets. Without a merged PR the Ticket can be started again; with one it is [not Startable](#closing-a-ticket-whose-pr-is-merged). fh fetches every 5 minutes, so the base is as fresh as that fetch. A Feature whose Tickets are all closed but whose Spec is open waits in Review until you close the Spec.

### Closing and reopening a Spec

The Feature page of such a Feature shows **Close Spec**, and the Inbox shows a **Close Spec #N** item with the same button. It opens a dialog that lists the Tickets and what fh will run:

- On GitHub, fh closes the Spec issue as completed, with a comment that names the merged PRs of its Tickets, such as "Shipped in PR #5, PR #7."
- In local markdown, fh sets the `Status:` line of `spec.md` to `closed`.
- fh reads the tracker again first, and closes nothing when a Ticket is open again.
- When `gh` fails, the dialog shows its message unchanged.

The Feature is then Shipped. When it is in Roadmap Now and [Autopilot](#autopilot) worked on it, the `retro` is Autopilot's next step: it starts at once, or after the Stop point or turn Autopilot is at. Otherwise the page offers **Start Retro**.

A Spec that was closed while a Ticket is still open counts as Shipped, and its Feature page says so:

- On GitHub the page offers **Reopen Spec** next to that note. It runs `gh issue reopen`, and the Feature reads at the earliest Stage of its open Tickets again.
- In local markdown, edit the `Status:` line of `spec.md` yourself.

### Closing a Ticket whose PR is merged

A Ticket can stay open after its PR is merged: for a short time until GitHub closes the issue, or for good when the PR doesn't close it and **Also close** was not ticked. Such a Ticket keeps its Stage, but it is not Startable, so neither you nor [Autopilot](#autopilot) starts its work again. Its row on the Feature page shows the merged PR and **Close Ticket #N**, which opens a dialog with what fh will run:

- On GitHub, fh closes the issue as completed, with a comment that names the newest merged PR, such as "Merged in PR #5."
- In local markdown, fh sets the Ticket's `Status:` line to `closed`.
- fh reads the tracker again first, and closes nothing when the Ticket is closed already or has a PR that is not merged.
- When `gh` fails, the dialog shows its message unchanged.

For GitHub, fh reads issues, labels, sub-issues, blocking links and PRs through your own `gh` login (`brew install gh`, then `gh auth login`):

- A Spec is an issue with sub-issues, or one that other issues name with `Part of #N` or a `## Parent` section. An issue without Tickets counts as a Spec only while open and labelled `ready-for-agent` or `spec`. The `spec` label lets an unapproved Spec wait at Approve spec before it has Tickets.
- An open issue with no parent, no Tickets and neither the `ready-for-agent` nor the `spec` label is an Untriaged issue. It goes under **Needs triage**, described below.
- An open Ticket whose parent isn't on the board is an Untriaged issue too, whatever its labels. Its parent is a `wayfinder:*` issue, or `Part of #N` names an issue fh didn't read.
- A closed issue without Tickets is left off the board.
- Issues labelled `wayfinder:*` are left out.
- Blockers are GitHub's issue dependencies. Without them, fh reads a `Blocked by: #N` line or a `## Blocked by` section's `- #N` list in the body.
- Spec, Ticket and blocker numbers link to their GitHub issues. A blocker in another repo, or one fh can't read, shows as plain text.
- An Unmerged (Open or Draft) PR puts its Ticket in Review. Merged and Closed PRs leave the Stage alone.
- A PR belongs to a Ticket by its branch `<N>-…`, or by `Closes`, `Fixes` or `Resolves #N` in its body.
- Each Ticket row lists its PRs, newest first, each with its PR state and checks, or **No PR yet**.
- fh reads the 500 most recent PRs, so a long-closed Ticket's old PR may not show.
- fh reuses a Project's GitHub results for 50 seconds, so several tabs share one `gh` call.
- Results between 50 seconds and 5 minutes old still show at once on the board and the Roadmap.
- fh then reads GitHub again in the background. The next read of the board shows the new results.
- Past 5 minutes the board waits for GitHub.
- fh reads PRs for the Session headers in the background, so a turn end never waits on GitHub.
- **Refresh** reads GitHub again at once, PRs included.
- fh keeps the last board of each Project while the page is open ([ADR 0015](adr/0015-board-and-roadmap-show-the-last-read-then-update.md)). When you come back to the tab or to a Project, that board shows at once and fh reads it again in the background.
- The board can be up to 2 minutes behind GitHub. Press **Refresh** to read now.
- **Refresh** pulses while a read runs. The board stays as it is until the new one arrives.
- The first time you open a Project's board after loading the page, placeholders show until the board arrives.
- When a read fails, the board stays and a note says how old it is: **Last read 3 min ago**. fh reads again every minute.

A local markdown Project with a GitHub remote gets its PRs the same way, matched by branch `<N>-<slug>…`.

A board with no Specs says so, with a hint to run `/to-spec` in a Session. When it has Untriaged issues, the note reads "No Specs yet; N issues need triage" instead.

The **Needs triage** group at the top of the Idea column lists the Project's Untriaged issues:

- On GitHub, each row shows the issue's `#N` link, its title, and its labels as tags (`needs-triage`, `needs-info`, or none).
- On local markdown, each row shows the file's path, such as `.scratch/x/issues/01-a.md`, its title, and its `**Status:**` as a tag.
- `Idea: …` issues are listed here too.
- A Ticket whose parent isn't on the board shows the note "parent #N not on the board".
- Rows are newest first: by issue number on GitHub, by file name on local markdown.
- The heading shows how many there are, even while the group is collapsed.
- The group starts collapsed when it has more than 5 rows. Once you open or close it, it stays that way across board refreshes, until you reload the page.
- **Triage** on a row opens New Session with the `triage` skill on that issue: `#N`, or the file's path. You start triage yourself: Autopilot never does.

Other trackers (GitLab, Jira, …) show a "not supported in v1" note.

### Starting Sessions from the board

Each button opens New Session, prefilled with a Worktree, an Agent and a starting prompt that runs one of [Matt Pocock's skills](https://github.com/mattpocock/skills). Change anything before you click **Start Session**.

| Button | Where | Skill | Worktree |
| --- | --- | --- | --- |
| **Start Session** | a Startable Ticket | `implement` | new, on the Ticket's branch, e.g. `42-login-form` |
| **Make tickets** | a Feature at Spec | `to-tickets` | the main tree |
| **Implement spec** | a Feature at Tickets, Implementing or Review with an open Ticket | `implement-spec` | new, on the Spec's branch, which the prompt names as the integration branch |
| **Start Retro** | a Shipped Feature whose Tickets are all closed, unless Autopilot runs or ran its retro | `retro` | the main tree |
| **Grill new idea** | the board header | `grill-with-docs` | new, on `idea/<name>`; the dialog asks for the Idea's name |
| **Write spec** | the board header | `to-spec` | the main tree |
| **Triage** | a row under Needs triage | `triage` | the main tree |
| **Set up tracker** | a Project without a tracker | `setup-matt-pocock-skills` | the main tree |

A Session started from a Ticket or Feature shows that link in its header. A Session started from a Ticket makes that Ticket Implementing; an Implement spec Session does the same for every open Ticket of its Feature that isn't in Review. Both hold once the Session has Exited. Closing the Session removes the link, so a start you abandon leaves the Ticket Startable again.

An Idea is a Feature at the Idea Stage. Until it has a Spec, the Idea is the named Session that **Grill new idea** started, and it waits in the Idea column:

- The Session's starting prompt always begins with the Agent's `grill-with-docs` command. An Agent that doesn't have the skill can't start an Idea.
- Each Idea gets its own Worktree, so two Ideas grilled at once don't overwrite each other's glossary edits.
- Once a Spec appears that wasn't on the board when the Idea started, and no other Idea has it, the Idea's card offers **Link #N**. One click links them.
- The linked Spec names its Idea, and fh keeps the link in `state.json` across restarts.
- Closing the Idea's Session removes the Idea.

Each Agent names skills its own way, so fh looks for the skill among the slash commands the Agent last reported: by its exact name, or as `<plugin>:<name>` (Claude Code lists plugin skills as `mattpocock-skills:implement`).

- An Agent without the skill is greyed out in New Session, with a note such as "`/implement` isn't installed for Copilot CLI".
- fh learns an Agent's slash commands from its first Session and keeps them across restarts. Until then the Agent can still be picked, with the plain skill name (`/implement`), and the dialog warns once: start any Session of that Agent so fh learns its commands.

For Claude Code, install the skills as a plugin, as [their README](https://github.com/mattpocock/skills#installation-30-second-setup) says:

```bash
claude plugin install mattpocock-skills@claude-plugins-official
# then start a new Claude Code Session, so fh learns its commands
```

Copilot CLI and OpenCode see Matt's skills only once they're installed where each Agent looks for skills:

| Agent | Skills folder |
| --- | --- |
| Copilot CLI | `~/.copilot/skills` |
| OpenCode | `~/.claude/skills` (it reads Claude Code's folder) |

For Copilot CLI:

```bash
git clone https://github.com/mattpocock/skills.git ~/src/mattpocock-skills
mkdir -p ~/.copilot/skills
ln -s ~/src/mattpocock-skills/skills/engineering/* ~/.copilot/skills/
ls ~/.copilot/skills   # code-review  implement  implement-spec  …  to-spec  to-tickets
# then start a new Session of that Agent, so fh learns its commands
```

For OpenCode, link the same folders into `~/.claude/skills`. Claude Code then lists each skill twice, as `implement` and as `mattpocock-skills:implement`.

### Roadmap

The **Roadmap** tab shows the Features of all Projects in three groups, Now, Next and Later, without dates ([ADR 0005](adr/0005-fh-writes-roadmap-group-to-tracker.md)).

- Only a Feature with a Spec is on the Roadmap. A Spec that names no group shows in Later.
- The ← and → buttons on a card move the Feature to the group before or after.
- fh writes the group to the Spec: the label `roadmap:now`, `roadmap:next` or `roadmap:later` on GitHub, or the `**Roadmap:**` line in `spec.md` for local markdown.
- Each card shows the Feature's Autopilot status. Autopilot works only on Features in Now.
- Like the board, the Roadmap from your last visit shows at once when you come back to the tab, and fh reads it again in the background.
- The first time you open the Roadmap after loading the page, placeholders show in the three groups until it arrives.
- When a read fails, the Roadmap stays and a note says how old it is.

### Autopilot

Turn on **Autopilot** under a Project in the left rail, and fh moves that Project's Features in Roadmap **Now** on by itself ([ADR 0009](adr/0009-autopilot-starts-skills-and-tracker-writes.md)). The switch stays on across restarts.

While it is on, **2 at once** beside the switch says how many Autopilot turns the Project runs at once: pick 1 to 4. A Project runs 2 until you change it. The Feature page has the same control and switch, to the right of the Autopilot status.

- A Feature has one Autopilot turn at a time, also when two of its Tickets are Startable. Each turn runs in its own Worktree, except the ones that run in the main tree on local markdown (see below).
- When Now has more Features than free turns, the lowest issue number goes first. The next Feature starts as soon as a turn ends.
- A lower number stops nothing: the turns that run finish, and fh starts nothing new until fewer run than you set.
- All Projects together run at most 3 turns at once. The last free turn goes to the Project that asks first.
- To change that 3, set `max_turns` under `[autopilot]` in [`config.toml`](../README.md#configuration--usage) and restart fh.
- A turn that waits on a permission request counts.
- The turn of a Feature you moved out of Now counts until it ends.
- A turn that ended at a question doesn't count.
- A turn whose Session exited doesn't count, also after you reopen that Session.
- The Sessions you start yourself don't count.

- A Feature is in Now when its Spec has the label `roadmap:now` (GitHub), or a `**Roadmap:** now` line in `spec.md` (local markdown).
- An approved Spec (`ready-for-agent`) without Tickets gets `/to-tickets`.
- A Startable Ticket gets `/implement` in a new Worktree, as **Start Session** does. fh adds to the prompt how to reach a PR and end the turn (see [below](#the-prompt-autopilot-sends)).
- A Ticket whose branch has commits that aren't merged, with no open PR and no live Session in its Worktree or on the Ticket, is resumed first, before any Startable Ticket of the Feature. fh starts `/implement #N` with "continue from the commits already on this branch" in the branch's Worktree, and creates a Worktree on the branch when it has none. The resume is an Autopilot turn like any other: it waits while the Project's turns are all taken, and the flow graph on the Feature page marks its dot as a resume.
  - fh resumes a branch once per commit. If the resume ends with the branch where it started, Autopilot doesn't resume it again until a new commit lands on it. The Inbox then offers **Resume** (see below).
  - A branch checked out in an Agent worktree is never resumed.
- A Ticket whose PR is open gets `/code-review` as the next message in its own Autopilot Session, or in a new Session in its Worktree once that one has exited.
- A review that finds problems gets a Rework round: fh asks the Ticket's Session to fix them, then reviews again. It does this at most 2 times.
- A Feature Autopilot worked on gets `/retro` once its Spec is closed.
- On GitHub, `/to-tickets`, `/retro` and the revision of a rejected Spec run in the Feature's own Worktree, on the branch `fh/feature-<N>` from `origin/main`. fh creates it at the Feature's first such turn and reuses it after that. On local markdown they run in the main tree, where the `.scratch` files are.
  - While the Feature's own Autopilot Session is open there, the next of these skills goes to it as its next message, once its turn has ended. fh starts a new Session once that one has exited or is closed.
  - A Session you started there never gets the skill. Autopilot shows **Failed to start** until you close it.
- An Untriaged issue gets nothing, even one labelled `roadmap:now`: use its **Triage** button.

An idle Feature in Now says why. Hover its Autopilot badge, or read the line under the badge on its Roadmap card, for the first reason that applies:

1. **fh is updating**: Autopilot starts nothing until fh restarts.
2. **PR #N waits for your merge**: an Open Ticket PR whose checks passed, also one you opened by hand. Click it to open the **Merge PR #N** item in the Inbox.
3. **Ticket #N blocked by #M**: a Ticket nobody has started waits for an open blocker.
4. **#N has a branch but no Session**: the Ticket's branch has work nobody is on. Autopilot resumes it once one of the Project's turns is free, or waits for a new commit after a resume that made none. **#N's branch is in an Agent worktree** comes right after it: Autopilot leaves that branch alone.
5. **Project busy with #N, #M**: the Autopilot turns of Specs #N and #M are all the Project runs at once, lowest number first. This Feature goes on once one of them ends, however it ends. The badge stays idle.
   - A Feature that waits for you at a question or another Stop point doesn't make the Project busy: it holds only itself.
   - On local markdown, a Feature whose next step runs in the main tree, such as `/to-tickets`, also says this while another Feature's turn runs there. The main tree takes one turn at a time.
6. **Machine busy**: the Autopilot turns of all your Projects reach `max_turns`, so this Feature waits even when its own Project has a turn free. fh goes on as soon as one of those turns ends, in any Project.
7. **Nothing to start**. When every Ticket is closed and the Spec is open, it reads **All Tickets closed: close the Spec**. Click it to open the **Close Spec #N** item in the Inbox.

A Feature with a Startable Ticket would start it but for those turns, so **Project busy with #N, #M** and **Machine busy** move up to right after **PR #N waits for your merge**, before any blocked Ticket or branch with no Session.

The Feature page lists every reason that applies, in that order.

A Feature whose Autopilot turn ended at a Stop point is not idle: its badge reads waiting, with that turn's Session and why it waits, also while another Feature's turn runs. That is the Agent's verdict, such as asking, or exited when the Session exited before its turn ended. It says this even when the Feature's latest Autopilot step was on another Ticket. A wait in the Session of a Ticket that is closed on the board is over: the badge no longer says waiting for it, and the Feature goes on. That Session stays open.

fh looks for new work every minute, and again as soon as a turn of its own Session ends. A turn that ended at a Stop point holds only its Feature: that Feature gets no new turn until you answer, and Autopilot goes on with the other Features in Now. It waits for you at these Stop points:

- The Agent asks you something: answer in the Session.
- The [turn-end classifier](#turn-end-classifier) can't tell how the turn ended: answer in the Session.
- The Agent stopped before its turn ended: reopen the Session and tell it to go on, or close it.
- A permission request: Autopilot Sessions never auto-approve.
  - While the request is open, the Feature's Autopilot status reads **Waiting · allow** and the tool, such as "Waiting · allow Edit web/src/Board.tsx", in place of Running.
  - On the Roadmap card, the Feature page and the Loop view, the badge links to the request in the Inbox.
  - Once you answer, it reads Running again.
  - The turn still runs, so it still counts as one of the Project's turns at once.
- A Spec that isn't approved yet: the Inbox shows **Approve spec**. Approve it, or reject it with a note, and Autopilot revises it with `/to-spec`.
- A PR that changes a screen: the Inbox shows the Agent's screenshots from `.fh/screenshots/` in the Worktree. Pick **Looks good**, or **Request changes** with a note, which goes to the Ticket's Session.
- A review that still finds problems after 2 Rework rounds: the Inbox shows **Stuck after rework** with a link to the Session.
- Nothing to build: no Feature in Now has a Startable Ticket, and no Autopilot turn runs or waits. The Inbox shows **Roadmap candidates** for the Project.
  - It lists up to 3 Features to move into Now: those in Next first, then approved Specs outside Now with `ready-for-agent` Tickets. Each comes with its reason, such as "in Next, 2 ready Tickets" or "approved Spec with 3 ready Tickets".
  - A Feature you moved out of Now with fh is left out for 7 days, so the list doesn't undo your move. A move made outside fh, such as a label edited on GitHub, doesn't count.
  - fh picks them from the board. No Agent turn runs for it.
  - **Accept** on one moves it to Now, as the Roadmap's move does, and steps the Project at once. Only a Feature of the list shown now can be accepted.
  - **Dismiss** removes the item. The same list doesn't come back; a different one does, once the board changes.
  - It doesn't hold the Project: a Ticket that becomes Startable starts, and the item goes.
  - Only a new list comes back: once Autopilot has worked, the same list doesn't show again.
  - fh.log has an `autopilot status` line for it, with `reason=roadmap-candidates` and the Features, and `fh status` prints it under the Project.
- A PR to merge: the Inbox shows **Merge PR #N**. Autopilot never merges.
  - Every Open Ticket PR whose checks passed gets the item, also a PR you opened by hand.
  - A PR that changes a screen gets it after **Looks good**.
  - A Draft, a PR with a running or failed check, and a PR that belongs to no Ticket get none.
  - **Merge** opens the Merge dialog. The item goes once the PR is merged.
  - A PR that is behind `main`, in a repo that merges only up-to-date branches, shows **Update branch** in place of Merge.
    - You see it on the Ticket row, in the Session header and in the item.
    - One click runs `gh pr update-branch`. fh asks nothing first.
    - The update adds a merge commit to the PR's branch.
    - The item stays while the checks run again. **Merge** shows again once all of them passed.
    - When `gh` fails, fh shows its message unchanged.
    - The Worktree's branch is then behind its remote: the Agent pulls before its next push.
    - Autopilot runs Update branch by itself on a PR from one of its own Sessions that is only behind `main`.
    - Only behind means: its checks passed and it has no conflict.
    - Autopilot waits with that while a turn runs in the PR's Session.
    - Autopilot never updates a PR you opened by hand.
- A PR that conflicts with `main`: the Inbox shows **Conflicts with main**, in place of Merge PR #N.
  - Every Open Ticket PR that conflicts gets the item, whatever its checks say. A Draft gets none.
  - **Ask the Agent to fix** is in the item, on the Ticket row and in the Session header.
  - One click sends the turn. fh asks nothing first.
  - It sends "Rebase onto main and resolve the conflicts" to the Session in the Worktree on the PR's branch, as a Queued message when the Agent works.
  - When that Session has exited, fh starts a new Session in the same Worktree with the Project's Agent, then closes the old one.
  - A Project that names no Agent gets Claude Code.
  - When the PR's branch has no Worktree in fh, fh makes one first.
  - When the branch is checked out in a Worktree fh didn't create (an Agent made it), fh starts no Session there on its own.
    - The item names that Worktree, and its button is **Fix in that Worktree**: it starts the Session there.
    - On the Ticket row and in the Session header, **Ask the Agent to fix** shows fh's reason and starts nothing. Its button then becomes **Fix in that Worktree**, as in the item.
  - fh starts no `git fetch` for it: a branch your repo doesn't have as of the last fetch starts from the default base.
  - While the Agent works, the item is gone and the Ticket row says **Agent fixing**.
  - When the turn ends, fh reads the PR again. If it still conflicts, the item and the button are back.
  - After a restart of fh, the item shows again, also for a PR you asked about before.
  - For a PR from one of its own Sessions, Autopilot sends that turn by itself, in a Feature in Now.
    - It does so after the Ticket's review, when no turn of the Ticket runs.
    - A turn that ends with the PR still conflicting is a failed try.
    - After 2 failed tries Autopilot stops: the Feature waits at **Conflicts with main**, and the item shows.
    - The item also shows when Autopilot can't send its next try: the Autopilot turns of the Project or of all Projects are all taken, another Ticket of the Feature waits for you, the Session exited mid-turn, or the turn failed to start.
    - **Ask the Agent to fix** there is your turn. If the PR still conflicts after it, the item is back.
    - Once the PR no longer conflicts, it is back at Merge PR #N. A later conflict gets 2 new tries.
    - Autopilot sends no such turn for a PR you opened by hand.
- A Spec to close: the Inbox shows **Close Spec #N**. Autopilot never closes one.
  - Every open Spec whose Tickets are all closed gets the item, in every Project, also with Autopilot off.
  - A Spec with an open Ticket or with no Tickets gets none.
  - The item lists the Tickets with their merged PRs.
  - It says whether closing starts Autopilot's retro.
  - **Close Spec #N** opens the Close Spec dialog.
  - The item goes once the Spec is closed.
  - **Close Spec** is also on the Feature page.
- A branch with work and no Session that Autopilot won't resume: the Inbox shows **#N has a branch but no Session**.
  - The Ticket is open, its branch has commits that aren't merged, no PR is open on it, and no live Session runs in its Worktree or on the Ticket.
  - The item is there when the Feature is outside Now, when the Project has Autopilot off, when Autopilot's resume made no progress (see above), or when Autopilot waits for you at a Stop point of another Ticket of the same Feature. While Autopilot can still resume the branch by itself, there is no item, and a Resume is refused.
  - **Resume** starts `/implement #N` with "continue from the commits already on this branch", with the Project's Agent, in the branch's Worktree, or in a new Worktree on the branch when it has none. It is the same start as Autopilot's resume, but the Session is yours, not Autopilot's. An Exited Session of Autopilot's on the branch stays open. One click starts it; fh asks nothing first.
  - Then fh steps the Project's Autopilot at once, and the item goes. A second Resume while that Session lives is refused.
  - When fh can't read the PRs from GitHub, Resume is refused: fh can't tell whether a PR is open on the branch.
  - A branch checked out in an Agent worktree gets the item without Resume: it says "#N's branch is in an Agent worktree".
  - The item also goes once a PR is open on the branch, or once the branch is merged.
  - **Discard branch** opens a dialog that lists the commits on the branch that aren't in `origin/main`, with their short SHA and subject. **Discard** removes the branch's Worktree and deletes the local branch. The branch on GitHub stays. **Cancel** changes nothing.
    - fh reads the branch, its PRs and its Worktree again before it acts, and checks the branch's head once more right before it removes the Worktree. If a commit landed on the branch after the dialog opened, fh refuses, keeps the Worktree and the branch, and says so; open the dialog again to see the new list.
    - An Exited Session in the Worktree is named in the dialog, and **Close Session and discard** closes it in the same step, as Remove Worktree does.
    - fh refuses when an open PR uses the branch, when the Worktree has uncommitted files or is locked (`git worktree lock`), and when the branch is checked out in the main tree or in an Agent worktree. The item says why, and the button is disabled.
    - Then fh steps the Project's Autopilot at once. The Ticket is Startable again, unless a PR of it is merged.

A Stop point stays one across restarts. Closing the waiting Session hands the Feature back to Autopilot.

Autopilot starts Claude Code; pick another Agent under the Autopilot switch. fh keeps what it started in `state.json`, so a restart doesn't start a step twice.

fh also keeps a history per Feature in `state.json`: each skill Autopilot started, how each of its turns ended, each Stop point it reached, and each skill that failed to start. An Update branch that Autopilot ran is in it too, as `"kind": "update-branch"` with the PR's number. Each Roadmap candidates list, your Accept or Dismiss on it, and each move of a Feature out of Now you made with fh (`"answer": "left-now"`) belong to the Project, so they are listed under `"feature": ""`, with the Features in `"candidates"`.

To read it, open `/api/autopilot?project=<path>` in the browser where fh runs (shortened here):

```json
{ "features": [ { "feature": "login", "events": [
  { "kind": "skill", "ticket": "01", "skill": "implement", "session": "uacsy6t46u" },
  { "kind": "classified", "ticket": "01", "skill": "implement", "verdict": "asking", "by": "rule:permission" },
  { "kind": "stop", "ticket": "01", "skill": "implement", "reason": "asking" } ] } ] }
```

#### The prompt Autopilot sends

For a Startable Ticket #11, the Agent gets this prompt:

```text
/implement #11

If you change a screen, save a PNG screenshot of each changed screen under .fh/screenshots/ in this Worktree before you open the PR; fh shows them to the user at Screenshot review. If the PR changes no screen, say "No visible UI change" in its description.

Run this repo's full checks (`make check`, if it has that) before you open the PR. Open the PR without asking once they pass, then wait for its CI (`scripts/wait-ci.sh <PR number>`, if the repo has it). Put open questions and the decisions you made in the PR description, not in your last message. Don't merge the PR and don't ask for the merge: fh offers it to the user. Run the checks in the foreground, and end your turn only when every command you started has finished. End with a short report of what you did, not with a question. Ask only when you can't finish without the answer.

Skip the skill's code-review step: fh runs the review next.
```

- A resume adds the line about the commits already on the branch.
- **Resume** in the Inbox leaves out the last line, because Autopilot doesn't review your Session. So does a new Session started by **Request changes**, because no review follows it.
- In a Project without a GitHub remote, the lines about the PR and the last line are left out. The Agent runs the skill's own review there.
- **Request changes** in the Ticket's live Session sends the skill, the part from "Run the checks in the foreground" to "without the answer.", and your note.
- A Rework round gets "Fix the problems the review above found in #11, then push the fixes to the PR." and the part from "Run the checks in the foreground" to "without the answer."

### Reading Autopilot's status from a terminal

`fh status` prints Autopilot's status from the fh that runs, for a terminal, a script or a coding agent next to fh. It changes nothing in fh.

```bash
fh status
```

```text
shop  Autopilot on  (/path/to/shop)
  #login Login: Running /implement · #01
  #search Search: Idle · Project busy with #login
  Session "Login form" running in /path/to/shop.worktrees/login-form
```

- Each Project with Autopilot on, or with a live Session, gets a block.
- Each Feature in Now gets a line with its Autopilot status in the badge's words: running and its step, waiting and its Stop point, or idle and the idle reason the Roadmap card shows.
- Each live Session gets a line with its title, whether it runs or waits, and its Worktree.
- `fh status --json` prints the same as JSON. Each Feature has its `kind`, `skill`, `ticket`, `reason`, the idle reason with its numbers as `why`, and the line above as `text`.
- `--dir PATH` reads the fh that runs with that config and state folder.

When no fh runs, `fh status` prints `fh: no fh is running for <folder>` and exits with status 1.

`fh status` does not use the tab's token. fh writes a read-only credential to `~/.config/fullharness/status-reader.json` at each start, readable only by you, and removes the file when it stops. The credential opens `GET /api/status` and no other route ([ADR 0031](adr/0031-fh-status-reads-with-its-own-read-only-credential.md)).

### Watching Autopilot in a terminal window

`fh watch` opens the Watch window: a terminal view of the fh that runs, which stays open and follows fh as it changes.

```bash
fh watch
```

```text
fh watch · connected to fh on :4815                                     12:00:00
Now 5: 2 waiting, 1 running, 2 idle │ ●#313 /implement #320  ◐#287 Approve spec…
━━ WAITING FOR YOU · 3 ━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━
▌ MERGE · waited 3h36m
▌ PR #698 Add the login form
▌ shop #382 Login page
▌ [m]erge (y/N)

┃ STOP POINT · waited 2h00m
┃ Approve spec
┃ shop #287
┃ [y] approve  [r] reject

┃ PERMISSION · waited 2m
┃ Edit internal/app/merge_test.go
┃ shop · Session Implement #690
┃ [a]llow  [d]eny  [A]lways

── FEED · following Session 01-form ────────────────────────────────────────────
11:37:11 ● shop #login running /implement #01
11:37:11 → following Session 01-form · shop #login /implement #01
11:37:11   › /implement .scratch/login/issues/01-form.md If you change a screen, sa…
11:37:11   ✓ Read login/issues/01-form.md
11:37:11   » The Ticket asks for a login form. I'll add it with a test first.
11:37:12 ◐ PERMISSION Edit web/src/Login.tsx · shop · Session 01-form
11:37:14 ✓ PERMISSION ended after 2s · Edit web/src/Login.tsx · shop · Session 0…
11:37:14   ✓ execute go test ./...
11:37:15   » Opened a PR.

↑↓ select · keys under a wait answer it · tab Session · f hide · o open · q quit
```

- The first line says whether the window is connected to fh.
- The second line counts the Features in Now of each Project with Autopilot on.
- After the counts, it names each Feature that runs (●), failed to start (✗), is done (✓) or waits (◐).
- **Waiting for you** lists, oldest first, each Stop point of a Feature in Now, each Permission request, also of a Session you started, and each PR that waits for your merge.
- Each item's first line names its kind: PERMISSION for a Permission request, MERGE for Merge PR #N, STOP POINT for any other Stop point.
- Each item says how long it has waited. That time stays right across a restart of fh.
- An item whose start fh doesn't send, as an older fh may not, shows no time and comes last.
- The terminal bell rings once for each new item. The items there when the window opens ring nothing.
- Each line is cut to the window's width.
- In a window too low for everything, the first line stays. The feed goes first, then the items, then the key line at the bottom.
- Press `q` to close the window. fh runs on.

The window has no prompt box: type to a Session in the app or the browser tab. What waits for you, you can answer from the window (below).

#### The feed

The **feed** under Waiting for you lists what happened since the window opened, newest last, each line with its time:

- A Feature in Now that starts a step, goes idle, fails or is done.
- Each wait that starts (◐) and ends (✓).
- The followed Autopilot Session's conversation, indented: each tool call with its status (… running, ✓ done, ✗ failed), the Agent's text, and the prompt fh sent.

The feed follows one Autopilot Session at a time:

- It follows the first Autopilot Session that runs or waits in a Feature in Now, and stays on it while it does.
- When that Session's turn ends, the feed follows the next one that runs.
- When the feed starts to follow a Session, it first shows that Session's last 8 lines.
- After a reconnect, what the Session said meanwhile goes after its older lines.
- Press `tab` to follow the next Autopilot Session instead.
- Press `f` to hide the Session's lines, and again to show them.
- Press `o` to open the followed Session in the browser, where you can read the whole conversation or type to it.

#### Answering from the window

Select an item with `↑` `↓` (or `j` `k`); the selected one has a `▌` bar. The keys under it answer it. Each key sends what the button of the same name in the app sends.

| Item | Key | What it does |
|---|---|---|
| Permission request | `a` / `d` / `A` | Allow, Deny, or Always allow (only when the Agent offers it) |
| Approve spec | `y` | Approve the Spec |
| Approve spec | `r` | Reject, with a note you type under the item |
| Screenshot review | `g` | Looks good |
| Screenshot review | `c` | Request changes, with a note you type under the item |
| Conflicts with main | `x` | Ask the Agent to fix |
| Session exited | `R` | Reopen: start the Session's Agent again in its Worktree (only when fh can reopen it) |
| Merge PR #N | `m` | Merge, after you press `y` at "Merge PR #N at <commit>? y/N" |

- A note sends on `Enter` and closes on `Esc` without sending. An empty note sends nothing.
- At the merge question, any key other than `y` closes it and sends nothing.
- The merge uses the repo's merge method and the head commit the question showed. fh refuses it when the PR has new commits since.
- When the app's Merge dialog would offer Also close, the merge closes the Ticket too, and the question says so.
- If that close fails, the item says so with gh's message. The PR stays merged.
- A PR behind `main`, or one whose updated branch waits for its checks, has no `m`: use Update branch in the app.
- After a key, the item says "sending" and then that fh took the answer; fh then drops the item.
- An error from fh shows in red on the item, which stays.
- The keys of an answered item do nothing for 30 seconds, so a second press can't merge twice.
- After those 30 seconds, the item no longer says fh took the answer, and its keys work again.
- When the selected item goes, nothing is selected until you press `↑` or `↓`.
- When the item of an open note or merge question goes, the question stays, says so, and takes no key but `Esc`: nothing is sent.
- An error that arrives after its item went shows under the list until your next key.
- A Stop point that needs a message to the Session (the Agent asks, is stuck or unsure, found problems, or is Stuck after rework) has no key: answer it in the app.
- `--dir PATH` watches the fh that runs with that config and state folder.

When no fh runs, `fh watch` starts one with `--no-open`, in a session of its own with no terminal, then opens the window on it. When the fh in `launch.json` runs but is too busy to answer, `fh watch` waits up to 30 seconds for it and starts none.

The fh that `fh watch` started runs on after you close the window or the terminal. It has no app window, so its UI has no Quit. To stop it, send it the signal Ctrl-C would. `fh watch` prints its PID when you close the window, and `launch.json` in fh's folder holds it as `pid`:

```bash
kill <pid>
```

That fh logs to `fh.log` as every fh does. What it prints before its log opens, such as an error in `config.toml`, goes to `watch-start.log` in the same [log folder](#logs). When it fails to start, `fh watch` names both files.

When fh stops, the window says **DISCONNECTED** and keeps the last state fh sent, marked "last known state". It tries again each second (**RECONNECTING**) and attaches by itself once fh runs again.

The window pings fh every 15 seconds. When the connection went dead without closing, for example after the laptop slept, the ping gets no answer: the window then says **DISCONNECTED** and connects again.

`fh watch` reads the port and the launch token from `launch.json` in fh's folder, readable only by you, and sends the token in an `Authorization: Bearer` header ([ADR 0031](adr/0031-fh-status-reads-with-its-own-read-only-credential.md), amended by #706).

It asks fh's event channel for the followed Session's conversation only (`/ws?session=<id>`), not every Session's; a browser tab still gets every Session's.

`o` opens `/auth?token=…&to=/sessions/<id>`, which signs the browser in, then shows the Session. So it works also when `fh watch` started fh and no tab has opened yet. `/auth` goes only to a path on fh itself (ADR 0031, amended by #718).

### Loop

The **Loop** tab draws that history: one flow graph per Feature in Roadmap Now, grouped by Project. It is the graph the Feature page shows.

- The Stages are the main line. Each Ticket's Worktree is a branch that merges back once the Ticket is closed.
- Each dot is a skill Autopilot ran. ◉ marks a Stop point that waits for you, ✖ a skill that failed to start.
- Click a dot that ran in a Session to open that Session.
- Each Project has its **Autopilot** box here too. It is the same switch as in the left rail.
- A Feature you moved out of Now stays on the tab until its running turn ends.
- The line at the top shows the [turn-end classifier](#turn-end-classifier)'s totals: its calls, how often you decided differently, its mean latency and its cost.

## Agents

fh knows three Agents. Each needs its CLI installed and logged in:

| Agent | Needs | Started as |
| --- | --- | --- |
| Claude Code | `claude`, Node (`node`, `npx`) | its ACP adapter, `@agentclientprotocol/claude-agent-acp`, at a version fh has tested |
| Copilot CLI | `copilot` (`brew install --cask copilot-cli`) | `copilot --acp --stdio` |
| OpenCode | `opencode` (`brew install opencode`) | `opencode acp` |

If a CLI is missing, New Session greys that Agent out and shows the install command.

fh makes each built-in Agent ask before it acts, whatever your own Agent settings say. With **Auto-approve**, it uses the Agent's own way of asking less:

| Agent | Asks before acting | Auto-approve |
| --- | --- | --- |
| Claude Code | mode `default` | mode `auto` |
| Copilot CLI | `allow_all` off | `allow_all` on |
| OpenCode | `OPENCODE_PERMISSION={"bash":"ask","edit":"ask"}` | `{"bash":"allow","edit":"allow"}` |

Two exceptions:

- An Agent you add in `config.toml` follows its own settings. fh says so in the conversation, and auto-approve has no effect on it.
- `env` in `config.toml` comes last, so setting `OPENCODE_PERMISSION` there replaces fh's value, for asking and for auto-approve alike.

fh removes `ANTHROPIC_API_KEY` from Claude Code's environment, so Claude Code uses your Claude login rather than billing an API key.

OpenCode over ACP doesn't use the model `opencode run` picks. Set one in your OpenCode config (`~/.config/opencode/opencode.jsonc`), or a prompt can hang with no reply:

```json
{ "model": "github-copilot/claude-haiku-5.5" }
```

To change how an Agent starts, or to add one, use `config.toml`:

```toml
[agents.claude]
command = ["npx", "-y", "@agentclientprotocol/claude-agent-acp@0.109.1"]
env = { ANTHROPIC_API_KEY = "your-api-key" }   # only if you do want API billing

[agents.myagent]                               # any ACP Agent
command = ["my-agent", "--acp"]
```

## Turn-end classifier

When a turn of an Autopilot Session ends, fh decides how it ended: when no fixed rule says, fh asks a model whether the Agent is asking you something, is done, or is stuck ([ADR 0010](adr/0010-turn-end-classifier.md)). Only Autopilot Sessions are classified.

- By default fh runs `claude -p --model claude-haiku-5-5` on your Claude login.
- Any `claude` command runs without `ANTHROPIC_API_KEY`, as fh's Claude Code Agents do.
- `claude` must be on your `PATH` for that.
- If the call fails, fh stops and asks you.

To use another model, set a command in `config.toml`. fh sends it the Agent's message on stdin, adds `--system-prompt` with the question, and reads output in the shape `claude -p --output-format json` prints:

```toml
[classifier]
name = "claude sonnet"                         # how the measurements record it
command = ["claude", "-p", "--model", "claude-sonnet-5-5", "--output-format", "json", "--tools", ""]
```

The same command derives a new Session's [Purpose](#sessions) from its first message, runs the [Scope check](#scope-check), and widens a Purpose after **Do it here**, each with its own question. These three calls need the `[classifier]` table: without it, fh makes none of them and does not fall back to `claude -p`.

fh records each call in `classifier.jsonl` next to `state.json`: its kind (`turn-end`, `purpose` for a derived Purpose, `scope` for a Scope check, or `widen` for a widened Purpose), the message, the verdict, the latency and the cost. A Scope check that held a message back also gets the button you clicked, as a `button` line after it. A record without a kind, written by an older fh, is a `turn-end` record. The messages come from your repos and go only to the configured command. The [Loop](#loop) tab shows the totals of the `turn-end` calls. To read all of them, open `/api/classifier` in the browser where fh runs (shortened here):

```json
{ "provider": "claude -p claude-haiku-5-5", "calls": 12, "overrides": 1, "meanLatencyMs": 2100, "costUsd": 0.0014 }
```

## Scope check

With `scope_check = true` and a `[classifier]` table in `config.toml`, fh checks each message you type into a Session with a Purpose before it sends it ([ADR 0028](adr/0028-fh-holds-back-a-typed-message-outside-the-purpose.md)). The check is off by default. The key alone does not turn it on: without a `[classifier]` table, no message is checked.

```toml
scope_check = true   # a top-level key: put it above the first [table]

[classifier]                         # needed: the key alone checks nothing
command = ["claude", "-p", "--model", "claude-haiku-5-5", "--output-format", "json", "--tools", ""]
```

- The [classifier command](#turn-end-classifier) reads the Session's scope, the Agent's last message and your message, and answers in, out or unsure.
- The scope of a Session with a Feature is the whole Feature: the Spec's title and the titles of all its Tickets, open and closed.
- That holds for a Session started from a Ticket or a Spec, and for one you attached to a Feature.
- In a Ticket's Session you can ask for rework, for a fix of a review finding or for another Ticket of the same Feature, and the message is sent.
- In a Ticket's Session, a message about another Feature is held back.
- fh reads the Feature from the Issue tracker at each check, so a Ticket added later counts. On GitHub it uses the last read of the Issues if that is younger than 50 seconds.
- The scope of any other Session is its Purpose line. That is also the scope of a Session with a Feature when fh cannot read the Feature from the Issue tracker, and of a Session after you detach it.
- The Agent's last message is the last text it wrote in its last turn, without tool output, cut to its last 2 KB.
- A reply to a question in it is in, also a reply of one word such as "yes" or "the second one".
- A message that ignores the question and asks for other work is still checked against the scope.
- Before the Agent's first message, and after a restart of fh when the reopened Agent did not replay the conversation, the check runs without the Agent's last message.
- While it runs, **Send** shows **Sending…**. A check takes a few seconds, at most 30.
- You can type on while it runs. Once the message is sent, only its text leaves the composer; what you typed after it stays.
- A message typed while a turn runs is checked when you click **Queue**, not when the turn ends.
- Not checked: a slash command, a Session's first prompt, a skill button's prompt, Autopilot's prompts, and any message to a Session with no Purpose.
- If the check is unsure, fails or takes more than 30 seconds, your message goes out as usual, with no notice.

A message the check calls out is not sent and not queued. It shows under the conversation, in every open tab, as "Not sent: outside this Session's Purpose" with the check's reason, and three buttons.

### Start as new Session

- **Start as new Session** starts a new Session with your message, exactly as you typed it, as its first prompt. No dialog opens.
- The new Session is in the same Project with the same Agent, in a new Worktree.
- fh names its branch `loose/<words of your message>`, with `-2`, `-3` and so on added when that name is taken.
- It has no Feature, so it shows in the Loose group.
- Auto-approve and the other start settings are a new Session's defaults.
- The tab shows the new Session. The old Session's Agent never gets the message.
- If the start fails, the message stays and fh shows why.

**with context** is a checkbox beside **Start as new Session**, not ticked by default. Tick it, and before the new Session starts, the old Session runs one more turn: fh asks its Agent for a short note on what the new Session needs to know.

- The conversation shows that prompt as "Sent by fh". The Scope check does not check it.
- If a turn runs, the note turn waits for it to end.
- Meanwhile every open tab shows "Waiting for this Session's handoff note…", and none of the buttons can be clicked.
- The new Session's first prompt is the note, a blank line, and your message. The branch is still named after your message.
- If the note turn fails, is cancelled or gives no text, the new Session starts with your message alone. Its conversation starts with a notice that the note is missing.

### Do it here

- **Do it here** sends it exactly as you typed it, or queues it while a turn runs.
- **Do it here** also widens the Purpose to cover the message. The classifier command writes one line from the old Purpose and the message, and the header shows it a few seconds later. The message does not wait for it.
- The next message on the same topic is then in scope and goes out without a check refusing it.
- A Session with a Ticket or a Spec keeps its Purpose. The widening shows beside it as "+ <one line>", and the Scope check reads both. Click the addition to edit it; save it empty to remove it.
- You can edit a widened Purpose like any other. fh keeps the widened Purpose, the addition and your edits across restarts.
- When the classifier command fails or takes more than 30 seconds, the message is still sent and the Purpose stays as it was.

### Dismiss, and how long a held message stays

- **Dismiss** removes it and puts its text back in the composer, after anything you have typed there since.
- It stays until you pick one, also when you reload the tab. A restart of fh drops it.
- A Session holds one. If a second message is held back, the first one's text goes back to the composer.
- While fh waits for a handoff note, a second message that the check calls out stays in the composer, and fh says why. Send it again once the new Session has started.

## Logs

fh logs to the terminal and to `fh.log` in the log folder, which it starts over at 10 MB. The log folder is where your OS keeps logs:

| OS | Log folder |
|---|---|
| macOS | `~/Library/Logs/fullharness`, which Console.app lists |
| Windows | `%LOCALAPPDATA%\fullharness\Logs` |
| Linux | `$XDG_STATE_HOME/fullharness`, else `~/.local/state/fullharness` |

Without `--dir`, `config.toml` and the state files stay in `~/.config/fullharness`. With `--dir PATH`, the log folder is that folder, with the config and state.

Earlier versions of fh kept their logs in `~/.config/fullharness`. At the first start without `--dir`, fh moves `fh.log`, `crash.log`, `crash.prev.log`, `watch-start.log` and the Session logs to the log folder. It does this once: when the log folder has an `fh.log`, nothing moves. If a file fails to move, fh says so in the terminal, logs to `~/.config/fullharness` for that run, and tries again at the next start.

The first line of a run is `fh started`, with the `version`, the `commit` and the `build` (`cli`, or `app` for the macOS app), your `os` and `arch`, and the `port`, `dir` and `logs` folder in use. Put it in a bug report.

The `level` of a line says how bad it is, so `grep level=ERROR fh.log` lists the failures:

- `ERROR`: something failed and fh gave up on it. An Agent did not start or crashed, Autopilot could not start a Session, fh could not save its state.
- `WARN`: something failed and fh goes on without it or tries again. An update check failed, a Notification could not be shown.
- `INFO`: what happened. A cancelled turn and a closed Session are `INFO`.

Every line about one Session has `session=<id>`, and every line about one Project has `project=<path>`.

Each thing you do in fh is one `action` line with its `route`, the `session` it was about, the `status` of the answer and how long it took in `ms`. When it failed, the line also has the `error` the UI showed, including what `git` or `gh` reported, and a status of 500 or above is logged as `level=ERROR`. For example:

```text
level=INFO msg=action route="POST /api/sessions/{id}/prompt" session=qvj2zvkuvx status=202 ms=3
level=ERROR msg=action route="POST /api/prs/merge" project=/src/shop pr=42 status=502 ms=840 error="GraphQL: Head branch was modified."
```

An action on a Project also has its `project`, and starting a Session also has the new `session`. An action on a PR adds the `pr` number. Mark ready, a Roadmap move, Close Spec, Reopen Spec and a merge that closes its Ticket add the `issue`. So `grep project=<path> fh.log` lists what you did on that Project.

`issue` is written as the board names it: `#11` on GitHub, the file path in local markdown. A note or prompt you typed, such as the reason for a Reject, is never in the line.

What the Agent does in a Session is in the log by turn. Each line names the `session`, so `grep session=<id> fh.log` lists them in order:

- `turn started` with the number of the `turn` in this Session.
- `turn ended` with how the Agent ended it as `stop` (`end_turn`, `cancelled`, `max_tokens`, …), how long it took in `ms` and how many tool calls it made as `tools`. A turn the Agent refused has its `error` in place of `stop`.
- `permission asked` with the `kind` of the tool call (`execute`, `edit`, …) and which call it is:
  - `command`: the shell command as the Agent sent it, cut to 200 characters.
  - `path`: for a Write, an Edit or another call without a command, the first file it names. The content is never in the line.
- `permission answered` with the same `kind` and `command` or `path`, and the `outcome`: `allow_once`, `reject_once`, `allow_always`, or `cancelled` when the turn was cancelled or the Agent exited first.
- `tool call` with its `kind` and `status`, for a tool call that failed.

```text
level=INFO msg="turn started" session=qvj2zvkuvx turn=3
level=INFO msg="permission asked" session=qvj2zvkuvx kind=execute command="npm install left-pad"
level=INFO msg="permission answered" session=qvj2zvkuvx kind=execute command="npm install left-pad" outcome=allow_once
level=INFO msg="permission asked" session=qvj2zvkuvx kind=edit path=/path/to/shop/package.json
level=INFO msg="permission answered" session=qvj2zvkuvx kind=edit path=/path/to/shop/package.json outcome=allow_once
level=INFO msg="turn ended" session=qvj2zvkuvx turn=3 stop=end_turn ms=41250 tools=6
```

Autopilot is in the log by Feature. Each time a Feature's [Autopilot status](#autopilot) changes, fh writes one `autopilot status` line with the `project`, the `feature` and the `kind` (`idle`, `running`, `waiting`, `failed` or `done`), and the fields that apply:

- `skill` and `ticket`: the step that runs, waits, or failed to start.
- `session`: the Session of that step.
- `reason`: the Stop point (`spec-approval`, `merge`, `asking`, …) or the idle reason (`project-busy`, `machine-busy`, `blocked`, `nothing-to-start`, …).
- What the idle reason names: `ticket`, `blocker` (the Ticket it waits for), `pr`, and `features`, the Features whose turns keep the Project busy.
- `err`: why the skill did not start.

A new tool call in a running turn is no change, so an Autopilot that finds nothing new adds no lines. After fh starts, each Feature in Now gets one line with its first status once fh has read the Project's issues, so the log says what Autopilot found after a restart. A Feature outside Now, or in a Project with Autopilot off, gets no line, also while a turn of it runs on.

```text
level=INFO msg="autopilot status" project=/path/to/shop feature=search kind=idle reason=project-busy features=login
level=INFO msg="autopilot status" project=/path/to/shop feature=search kind=running skill=implement ticket=01 session=pknmivacuv
level=INFO msg="autopilot status" project=/path/to/shop feature=search kind=waiting skill=implement ticket=01 session=pknmivacuv reason=asking
```

With `--verbose`, fh also logs each read as a `request` line and every finished tool call as a `tool call` line.

fh never writes its launch token, the text of your messages or the Agent's replies to `fh.log`. The command or file of a tool call is there only when the Agent asked for permission.

Read the file before you share it: a command can hold a password, a token or text the Agent writes to a file, and error messages can name your repos, branches and files.

If fh itself crashes, the stack is in `crash.log` in the log folder. At the next start fh moves it to `crash.prev.log`, in place of an older one, and writes a `previous run crashed` line with that path to `fh.log`.

Each Session's Agent writes its own error output to `logs/<session-id>.log` in the log folder, unfiltered. A Session whose Agent crashed shows the last 20 lines of it. After you close a Session its log stays: fh deletes it at a start more than 7 days after the last line was written to it.

Only you can read these files.

