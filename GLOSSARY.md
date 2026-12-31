# fullharness

fullharness is a graphical interface with two halves: a conversational interface to several coding agents running in parallel across a developer's repos, and a graphical interface to the Software factory, the flow of Matt Pocock's skills (https://github.com/mattpocock/skills) from idea to shipped code.

## Workspace

**Agent**:
A coding-agent CLI that fullharness can launch, such as Claude Code, Copilot CLI or OpenCode.
_Avoid_: tool, assistant, AI, harness

**Project**:
One git repository the user has added to fullharness.
_Avoid_: repo (in UI and docs), workspace

**Worktree**:
A git worktree of a Project; the working directory a Session runs in. An **Agent worktree** is one an Agent created itself (for example `/implement-spec`'s subagents); fullharness shows it but never starts a Session in it, stops anything in it or removes it. A Session whose Agent moves into another Worktree of the Project (two git events in a row from there) takes that Worktree as its own: it is then one fullharness created, and the Session's old Worktree is left without a Session (#653). The main tree and a Worktree inside another one's folder are never taken. An Agent worktree whose folder lies inside a Session's Worktree (such as `.claude/worktrees/agent-*`) shows under that Session in the rail, collapsed. A Worktree's branch is **merged** when its PR is Merged (while the branch's head is still the PR's head commit) or when its commits are in `origin/main` as of the last fetch; fullharness runs `git fetch --prune` in each Project every 5 minutes (ADR 0017).
_Avoid_: checkout, branch (a Worktree has a branch, but is not one)

**Project docs**:
The Markdown files of a Project as fullharness shows them, starting at its `README.md`. They are the text on the Project's default branch as of the last fetch, never a Worktree's files. Collapsed, Project docs show the start of the README beside the conversation; expanded, the whole document scrolls in a panel on the right. A relative link to another Markdown file of the Project opens it in the same panel.
_Avoid_: README viewer, file viewer, preview, repo docs

**Design paths**:
A Project's setting: the globs that name its Design files, such as `docs/design/**`. While a Project has none, and on every fetch, fullharness scans the default branch for likely design files and suggests paths; it never sets them by itself. A Design path that matches no file is marked in the setting (ADR 0028).
_Avoid_: mockup folder, design config

**Design file**:
A committed file of a Project matched by its Design paths, such as a mockup in HTML or an image. fullharness opens the copy on the default branch as of the last fetch; a Session whose branch changed a Design file also shows the Worktree's copy, marked "changed in this branch". An HTML Design file runs in a separate origin that has no fullharness API (ADR 0028).
_Avoid_: mockup (as a term; a mockup is one kind of Design file), asset, artifact

**Screenshot**:
A PNG an Agent saved under `.fh/screenshots/` in a Worktree; it exists only on this machine. When fullharness removes the Worktree it keeps a copy of its Screenshots for 30 days, marked "Worktree removed".
_Avoid_: capture, snapshot, image

**Designs**:
The screen of one Project's Design files and the Screenshots of all its Worktrees, each marked committed or local only (Address `/designs/<project>`). A Design file or Screenshot opens in a viewer inside fullharness with its own Address; `↗` opens the same file in the browser.
_Avoid_: gallery, visuals, media

## Sessions

**Session**:
One running conversation of one Agent, inside exactly one Worktree, started by fullharness.
_Avoid_: chat, run, terminal, instance

**Child Session**:
A Session that another Session's Agent asked fullharness to start, through fh's `start_session` tool, and the user approved in the Inbox. The Session that asked is its **Parent Session**. A Child Session runs in its own new Worktree of the same Project, with the Parent's Agent or another installed Agent the request names. It belongs to its Parent's Feature unless the user changes it, and shows under its Parent in the rail. A Child Session can't ask for Children of its own, and a Parent has at most 3 open Children (not yet Closed, Exited ones included). A Child keeps running when its Parent is Closed, unless the user ticks Also close them.
_Avoid_: subagent (that runs inside one Session), spawned session, sub-session

**Child Session request**:
An Agent's call to `start_session`, waiting in the Inbox for Approve or Deny. The item names the Parent Session, the Agent the Child will run, its branch and its prompt. Every request waits for the user, also from Autopilot's Sessions, and auto-approve never covers one. A request over a limit (another Project, a Child asking, a fourth open Child) never reaches the Inbox: fh refuses it and the Agent gets the reason as the tool's answer.
_Avoid_: spawn request, Child approval

**Loose Session**:
A Session that belongs to no Feature, because it was started outside the Software factory. The user can attach it to a Feature of its Project or turn it into a new Idea; until then it stays Loose. An attached Session keeps its Worktree and branch and marks no Ticket as started. The user can detach it, and it is Loose again; a Session started from a Ticket or a Spec keeps its Feature.
_Avoid_: orphan, ad-hoc session, scratch session

**Purpose**:
One line that says what a Session is for. It comes from the first of these that the Session has: the text the user typed in the Session header; "Ticket #N: <title>" of the Ticket it was started from, or the title of its Feature; the name of its Idea; one line the classifier command derived from the first message the user sent. A Session whose classifier call failed, or whose config has no `[classifier]` table, has no Purpose until the user types one. Do it here on a Refused message widens it: the classifier command writes one line that covers the old Purpose and the message. A Session with a Ticket or Feature keeps that Purpose and gets the line as an addition beside it, which the Scope check also reads. A Purpose from a Ticket or Feature follows the title in the Issue tracker; the user's text is never replaced. It is kept across restarts, and it is not the Session's title, which is the branch until the Agent names the Session.
_Avoid_: goal, topic, scope, description, title

**Scope check**:
fh's question, before it sends a message the user typed, whether the message belongs to the Session's scope: the Purpose, or for a Session started from a Ticket its Feature's Spec and Tickets. The answer is in, out or unsure, with a one-line reason. A slash command is in without a check, and a Session with no Purpose is not checked. The classifier command of ADR 0010 answers, as its own kind of call; the Agent's last message goes with it, so a reply or "yes, do that" reads as in. Only out holds a message back, as a Refused message: a check that fails, runs out of time or is unsure lets it through. It runs only with both `scope_check = true` and a `[classifier]` table in `config.toml`, and only on a message typed into the composer: a Session's first prompt, a skill button's prompt and the prompts fh builds, such as Autopilot's, are never checked (ADR 0028).
_Avoid_: topic filter, drift check, guard

**Refused message**:
A message the user typed that the Scope check called out. fh did not send it to the Agent and did not queue it; the Session keeps it, with the check's reason, and every tab shows it under the conversation until the user picks Start as new Session, which starts a Loose Session in a new Worktree with it as the first prompt, Do it here, which sends it as typed (or queues it while a turn runs), or Dismiss, which puts its text back in the composer. A Session has at most one: a newer one puts the older one's text back in the composer. It is kept while fh runs, not across a restart. The button the user picks is recorded with the check.
_Avoid_: rejected message, blocked message, unsent message

**Handoff note**:
A short note the old Session's Agent writes for the Agent of a new Session, when the user ticks "with context" before Start as new Session. fh asks for it in one extra turn of the old Session with a fixed prompt, after any running turn; the Scope check never sees that prompt. The new Session's first prompt is the note, then the Refused message. Without a note (the turn failed, was cancelled or gave no text) the new Session starts with the message alone and says so (#577).
_Avoid_: summary, context dump

**Permission request**:
A call that an Agent asks the user about before it runs it. It waits in the Inbox, and the Session is Waiting until the user answers. A call that the Project's Allow list covers is not a Permission request: the Agent runs it without asking.
_Avoid_: approval, permission prompt, confirmation

**Allow list**:
The calls that a Project lets an Agent run without a Permission request. The Project keeps it in its repository, so it holds for every Session in that Project, Autopilot's Sessions included. It is not auto-approve: fullharness answers nothing for the user, the Agent only asks about fewer calls.
_Avoid_: allowlist, whitelist, auto-approve list

**Inbox**:
The single list of everything waiting for the user's answer across all Sessions: permission requests, Child Session requests, the Autopilot Stop points Approve spec, Stuck after rework and Roadmap candidates, and these items for every Project: **Screenshot review** for each open Ticket PR that changes a screen, **Merge PR #N** for each Open, non-Draft Ticket PR whose checks passed (after Looks good, if it changes a screen; with Update branch in place of Merge while it is behind `main`; after Update branch the item stays, in the running colour and without Merge, until the new checks pass), **Conflicts with main** for a Ticket PR that conflicts with `main`, **Close Spec #N** once every Ticket of a Spec is closed, and **#N has a branch but no Session** (with Resume and Discard branch) for a Branch with no Session that Autopilot doesn't resume: its Feature is outside Now, its Project has Autopilot off, its branch is in an Agent worktree (then without Resume), Autopilot's resume at that head made no progress, or Autopilot waits for the user at a Stop point of another Ticket of that Feature. A Merge PR #N item is there for PRs opened by hand too, not only for Autopilot's, and also offers Review. A finished Review adds no item of its own. A Background action that failed or was interrupted shows on the item for the same thing, such as Merge PR #N, or as an item of its own when there is none, with Try again and Dismiss. An item the user answered stays where it is, marked with the answer, until the user leaves the Inbox; after that it is a line under Just now. The Inbox count drops at the moment of the answer.
_Avoid_: queue (that is a Queued message), notifications, approvals

**Background action**:
A write the user confirmed (Update branch: clicked) that fh runs to its end while the user goes on: Merge, Update branch, Close Spec, Reopen Spec, Close Ticket, Close Session, Remove Worktree, Discard branch and Remove Project. It is **waiting** (a merge waits for the merge before it in the same Project), **running**, **done**, **failed** or **interrupted** (fh stopped before it finished; fh never runs it again by itself). Done shows as a toast in every fh window, failed and interrupted in the Inbox. Autopilot's own Update branch is not one (ADR 0032).
_Avoid_: job (that is a CI job), task

**Switcher**:
The dialog that ⌘K (Ctrl+K off macOS) opens. It finds a Session or an Idea by words, and a Spec, Ticket, PR or issue by its number across all Projects, and goes to it in fullharness. Closed and merged items show dimmed.
_Avoid_: command palette, search, ⌘K menu, jump bar

**Session state**:
Where a Session is in its life: **Starting** (the Agent is launching, not ready yet), **Working** (producing output), **Waiting** (the Agent wants input from the user: a permission request is open, or it finished a turn the user hasn't looked at), **Idle** (quiet, not asking for anything), or **Exited** (the Agent process is gone). An Exited Session always carries its reason: fh quit, Agent crashed, or login needed. (Closing a Session removes it, so "closed" is never shown as a reason.)
_Avoid_: status, busy, blocked, error (an error is an Exited reason)

**Queued message**:
A message the user sent while the Agent was Starting, Working or Waiting. fullharness sends it as the Session's next turn once the current turn ends, never into the running turn. A Session has at most one; sending again adds to it.
_Avoid_: pending message, draft; and never call the Inbox a queue

**Cancel**:
The button in the Session composer that ends the running turn. If the prompt hasn't gone out to the Agent yet, the turn ends at once and the Agent never sees that message; the conversation still shows it, followed by "Turn cancelled."
_Avoid_: stop, abort, kill

**Notification**:
A desktop alert that a Session started Waiting while nobody was looking at it: shown by an fh tab, or natively by the OS when no tab can (macOS today; a Windows toast per ADR 0021). The macOS app shows every Notification itself, under fh's name, and a click shows the window on the Session (ADR 0011). A Session in a hidden window counts as not looked at. It points to the Session; answering happens there or in the Inbox. A Background action that failed while no fh window was in view is the one other reason for a Notification; it points to the Inbox.
_Avoid_: alert, ping; and never "notifications" for the Inbox

**Waiting indicator**:
The dot on the fh tab's favicon while any Session is Waiting. The page title then starts with the **Waiting count**: "(N) fullharness" for N Waiting Sessions. With no Waiting Session the title is "fullharness" and the icon has no dot. Both show in the tab only; they are not a Notification.
_Avoid_: badge, unread count, notification dot

**Close (a Session)**:
Remove a Session from fullharness and free its Worktree; a live Session's Agent is stopped first. The Agent keeps its own history. Closing a Parent Session with open Child Sessions lists them in the Close panel with **Also close them**, unticked; the Children the user keeps go on running in the Parent's Feature.
_Avoid_: delete, kill, end

## Navigation

**Reference**:
A name or number that fullharness shows for a thing, such as Spec #82, a Session's title or a branch. Every Reference leads somewhere: to the thing's screen in fullharness when it has one, and otherwise as a Link out (ADR 0023). From any Reference the user can walk the chain Spec ↔ Ticket ↔ Session ↔ PR ↔ Worktree in both directions.
_Avoid_: link (say Reference or Link out), mention, ref (in UI and docs)

**Address**:
The location of one screen of fullharness, such as one Session or one Feature, shown in the browser's or app window's address bar. Following a Reference changes the Address, so Back returns to the screen before, and a reload stays on the same screen. A dialog has no Address.
_Avoid_: URL (in UI and docs), route, deep link, permalink

**Link out**:
A Reference that leaves fullharness: to an issue, PR, branch or commit on GitHub, or to a file in VS Code. It carries a ↗ mark. A thing that has a screen in fullharness shows its Link out as a separate ↗ next to its Reference.
_Avoid_: external link

**Watch window**:
The terminal view of the fh that runs, opened with `fh watch`: one line on the Now Features, below it everything that waits for the user (the Stop points of the Now Features, every Permission request, also of a Session outside Now, and every PR waiting for the user's merge, also one opened by hand), each with how long it has waited, and at the bottom its feed: what happened since the window opened, with the conversation of one Autopilot Session it follows. It is a client of fh like a browser tab; fh keeps the state. With no fh running it starts one that runs on without a terminal, and closing the window leaves fh running. When fh stops or restarts, the window says it is disconnected and reconnects by itself. It rings the terminal bell once for each new wait.
_Avoid_: TUI, CLI mode, headless

## Software factory

**Software factory**:
The flow of skills (grilling, prototype, spec, tickets, implement, review, retro) that takes work from idea to shipped, recorded in a Project's Issue tracker. The term and the skills are Matt Pocock's (https://github.com/mattpocock/skills); fullharness starts the skills and shows the flow, and contains neither.
_Avoid_: pipeline, backlog, workflow

**Spec**:
The issue (or `spec.md`) describing a whole Feature, produced by `/to-spec`; its Tickets hang off it. A Spec is never a Ticket. On GitHub a Spec issue carries the `spec` label, so fullharness reads it as a Spec before it is approved or has Tickets, and it can wait at Approve spec. A retro's follow-ups can be a Spec of their own, with each follow-up a Ticket (#140).
_Avoid_: PRD, epic, plan

**Issue tracker**:
Where a Project's Software factory records specs and Tickets: GitHub Issues or local markdown files, as declared by the Project.
_Avoid_: backlog, board

**Feature**:
One piece of work moving through the Software factory, from Idea to Shipped; matches a spec and its Tickets in the Issue tracker.
_Avoid_: effort (that is wayfinder's term), initiative, work item, epic

**Feature page**:
The screen of one Feature: its Spec, Stage, Tickets with their Sessions and PRs, flow graph and Autopilot status. It has an Address.
_Avoid_: Feature panel, Feature detail, drawer

**Idea**:
The first Stage of a Feature, and a Feature at that Stage. An Idea is an issue in the Issue tracker, whether or not anyone has grilled it yet. It outlives any Session that grills it. Linking the Spec its grilling wrote moves the Feature on to Spec.
_Avoid_: draft, proposal; and never call a grilling Session the Idea

**Stage**:
Where a Feature is in the Software factory: Idea, Spec, Tickets, Implementing, Review or Shipped. A Feature is at the earliest Stage of its open Tickets, and Shipped once its Spec is closed. With every Ticket closed but the Spec still open, it is at Review. A closed Spec means Shipped even if a Ticket is still open; that is a mistake to show, not a different Stage.
_Avoid_: status, phase, column

**Ticket**:
An issue in the Software factory that describes one buildable piece of work, typically produced by `/to-tickets`. A Ticket belongs to one Spec, through a GitHub sub-issue or a `Part of #N` or `## Parent` line in its body.
_Avoid_: task, story, card, parent issue (say "the Ticket's Spec"; Parent is a Session term)

**Pull request** (**PR**):
A GitHub pull request from a Worktree's branch. It belongs to a Ticket when its branch is named after the Ticket's number or its description closes the Ticket. It belongs to a Session when its branch is the branch of the Session's Worktree.
_Avoid_: merge request, MR, change

**PR state**:
Where a Pull request is: **Draft**, **Open**, **Merged** or **Closed** (closed without merging), together with its checks taken as one result: passed, failed or running. **Unmerged**: an Open or Draft PR. An Open PR can also be **behind** `main` (Update branch fixes it) or **conflict with** `main` (the Agent has to fix it), as GitHub's `mergeStateStatus` says.
_Avoid_: status (also avoided for Session state), CI status

**Untriaged issue**:
An open issue the Software factory can't place: it has no parent, no Tickets, and neither the `ready-for-agent` nor the `spec` label. Any other label, such as `needs-triage` or `needs-info`, still leaves it Untriaged.

A Ticket whose parent isn't on the board is Untriaged too, whatever its labels, `ready-for-agent` included: its parent is a `wayfinder:*` issue, or `Part of #N` names an issue outside the board. Its row carries the note "parent #N not on the board".

The board lists Untriaged issues under **Needs triage**. Closed issues and `wayfinder:*` issues are never Untriaged. On local markdown, an open issue file in a `.scratch` folder without `spec.md` is an Untriaged issue.
_Avoid_: backlog, inbox (the Inbox is Waiting Sessions), orphan, needs-triage issue (that is one label)

**Startable ticket**:
A Ticket of a Spec, labelled `ready-for-agent`, with no open blockers, that nobody has started (no branch with commits that are not merged, no Session started from it, no open PR) and that has no merged PR; the only kind of Ticket a Session can be started from.
_Avoid_: ready ticket ("ready" means the `ready-for-agent` label alone), unblocked, available

**Autopilot**:
fullharness starting the next skill for a Feature by itself, for Features in the Roadmap group Now of a Project where the user turned it on. It acts when a Session's turn ends or when the Issue tracker shows new Startable work, and waits at Stop points. It runs up to the Project's setting of turns at once (1 to 4, default 2), at most one per Feature, each in its own Worktree, and at most the cap in fh's config across all Projects (default 3). When Now has more Features than free turns, the lowest issue number goes first. A Feature that waits for a free turn has Autopilot status idle, with the idle reason "Project busy with #N, #M" (the Features whose turns run) or "Machine busy" (the cap across Projects is reached) (ADR 0020).
_Avoid_: pipeline, automation, bot, agent (an Agent is a CLI)

**Stop point**:
A place where Autopilot waits for the user instead of going on: an answer to a grilling question, approving a Spec (Approve spec), reviewing the screen of a PR that changes a screen, merging a PR (Merge PR #N), a PR that still conflicts with `main` after Autopilot asked its Agent twice to fix it, closing a Spec (Close Spec #N), a permission request, a Child Session request, a Ticket whose review still found problems after 2 Rework rounds (Stuck after rework), or Features to move into Now when nothing in Now can start (Roadmap candidates). A permission request is a Stop point while the turn still runs: from the moment the Session is Waiting on it until the user answers, the Autopilot status is waiting, not running. Each one is a Waiting Session or an Inbox item. A turn that ended at a Stop point holds only its own Feature, which gets no new turn until the user answers; Autopilot goes on with the other Features (ADR 0020). A PR that is only behind `main` is not a Stop point: Autopilot runs Update branch on its own PRs itself.
_Avoid_: gate, checkpoint, pause

**Roadmap candidates**:
The Stop point of a Project with Autopilot on, when no Feature in Now has a Startable Ticket and no Autopilot turn runs or waits: up to 3 Features to move into Now, chosen from the board without an Agent turn. Features in Next come first, then approved Specs outside Now with ready-for-agent Tickets, each in board order and each with a one-line reason, such as "in Next, 2 ready Tickets". A Feature the user moved out of Now with fh is no candidate for 7 days; a move made outside fh, such as a label edited on GitHub, doesn't count. **Accept** on one moves it to Now, and Autopilot starts on it at once; **Dismiss** keeps that list away until the board makes a different one. It belongs to the Project, not to a Feature, and takes no turn slot: a Ticket that becomes Startable starts while it waits. Autopilot records a list in its history when it looks, finds it and starts nothing, and only a new list: one that differs from the last list it recorded or the user dismissed. Only a recorded list shows, and only until Autopilot next starts a skill, so it doesn't flash up between two turns of one Ticket, and an unchanged list doesn't come back after Autopilot worked.
_Avoid_: suggestions, recommendations, backlog proposals

**Rework round**:
A follow-up turn that Autopilot sends to a Ticket's Session after its `/code-review` turn found problems to fix, followed by another review. After 2 Rework rounds, a review that still finds problems is the Stop point **Stuck after rework**: Autopilot sends no more Rework rounds for that Ticket, and the Inbox links to its Session for a Take-over.
_Avoid_: retry, fix loop, iteration

**Take-over**:
The user sending a message in a Session Autopilot started, or pushing a commit to that Session's PR. Autopilot does not read the end of a Take-over turn as the result of its own step. It reviews the PR's newest commit once before Screenshot review or Merge PR #N is offered; after Stuck after rework, a review that still finds problems is Stuck after rework again, with no Rework round. A Ticket whose Session the user started is not a Take-over: Autopilot leaves that Ticket to the user (ADR 0027).
_Avoid_: intervention, override, manual mode

**Autopilot history**:
What Autopilot did for one Feature, in order: each skill it started, each Rework round, how each turn ended, each Stop point it reached, each skill that failed to start, each Update branch it ran on one of its own PRs, each rebase turn it sent for one of its own PRs that conflicts with `main`. An Update branch is no step: a Stop point recorded before it still waits. It is kept across restarts.
_Avoid_: log (fh.log is fh's own log), audit trail, timeline

**Autopilot status**:
What Autopilot is doing with one Feature right now, worked out by fullharness from the Autopilot history, the Issue tracker and the Sessions: **off** (Autopilot is off for the Project, or the Feature is not in Now and no Autopilot turn of it is still running), **idle** (in Now, nothing to start yet), **running** a skill (also just after the Feature left Now, until that turn ends), **waiting** at a Stop point, **failed** to start a skill, or **done** (the Spec is closed and the retro turn ended done). A Feature has exactly one. Idle always carries one **idle reason**, the first that applies of: "fh is updating" (an update installs, so Autopilot starts no turn), "PR #N waits for your merge", "Ticket #N blocked by #M", "#N has a branch but no Session", "#N's branch is in an Agent worktree" (Autopilot never resumes it), "Project busy with #N, #M" (the Project's Autopilot turns are all taken, by the Features listed, or on local markdown the one listed runs in the main tree this Feature's next turn needs), "Machine busy" (the cap on Autopilot turns across all Projects is reached), and "Nothing to start" (which reads "All Tickets closed: close the Spec" when every Ticket is closed and the Spec is open). A Feature with a Startable Ticket has "Project busy" right after "PR #N waits for your merge": only the hold keeps that Ticket from starting. The Feature page lists every reason that applies. Only a turn that runs takes a place among the Project's turns, so a Feature that waits at a Stop point makes no other Feature "Project busy". A Feature held by its ended Autopilot turn is waiting, not idle, with that turn's Session and its verdict (or exited). Idle and waiting are not the Session states Idle and Waiting: a Feature can wait at Approve spec while no Session is Waiting.
_Avoid_: status alone (say Autopilot status), state (that is a Session state), stage (that is a Stage), progress

**Look**:
One time Autopilot looks at a Project and acts: it works out every Feature's Autopilot status from what it just read (its history, the Sessions, the Issue tracker), then starts a skill, records a Stop point, updates a branch, or does nothing. A Look's result is the Autopilot statuses it decided on plus what it did. Autopilot looks every minute, when a turn of its own ends, and when the user acts at a Stop point. The badge never waits for a Look: each time fullharness refreshes the Autopilot statuses, it works them out the same way from a fresh read, so a Session that exits shows at once (ADR 0030).
_Avoid_: tick, poll, cycle, step (a step is one skill on a Feature or Ticket)

**Branch with no Session**:
A Ticket's branch that has commits that are not merged, while no live Session runs in its Worktree or on its Ticket. Its Ticket is at Implementing but not Startable. For a Feature in Now, Autopilot resumes it, once per head commit and never in an Agent worktree; otherwise the Inbox offers Resume and Discard branch.
_Avoid_: stale branch, orphan branch, abandoned Ticket

**Resume**:
Start `/implement #N` with "continue from the commits already on this branch" in the Worktree of a Branch with no Session, creating a Worktree on the branch if it has none. Autopilot does it by itself for a Feature in Now; otherwise the user clicks it in the Inbox.
_Avoid_: restart, retry, continue (as a button name)

**Discard branch**:
Remove the Worktree of a Branch with no Session and delete the local branch, after a confirm that lists the commits that would be lost. Never deletes the GitHub branch, and is refused while an open PR uses the branch.
_Avoid_: delete branch (it never touches GitHub), abandon, reset

**Screenshot review**:
The Inbox item for an open Ticket PR that changes a screen, which fullharness tells from the PR's changed files: a file under one of the Project's UI paths (by default `web/src/**`), unless its description says "No visible UI change". The user sees the Agent's screenshot of the changed screen in the Inbox, or reads that none was saved, and picks Looks good or Request changes; merging waits until then. It is there with Autopilot on or off; for a Ticket Autopilot started, it shows once the PR's newest commit passed review, and it is a Stop point. **Looks good** belongs to the commit it was given on: a later commit that changes a file under the UI paths asks again (ADR 0027).
_Avoid_: UI review, visual check, design review

**Review**:
The findings of one `mattpocock-skills:code-review` run on an Unmerged PR or on a Feature (its branch, or the combined diff of its merged Ticket PRs), in two parts: **Standards** (the repo's coding standards) and **Spec** (what the PR's Ticket, the Feature's Spec, or a PR's own description when it has no Ticket, asked for). The Agent writes them to `.fh/reviews/<ref>.md` in its Worktree, and fullharness shows them as a findings card on the PR or Feature. A Review is **Stale** once the PR's head commit, or the head of the Feature's branch, differs from the commit it saw, or, for a Feature without its own branch, once another of its Ticket PRs merges. A Review never blocks Merge; the Merge panel only warns. The Review Stage is where a Feature gets its Review, but a PR can get one at any Stage. See ADR 0018.
_Avoid_: code review alone (the Agent's built-in `/code-review` has a different job), audit, Assessment (that is a verdict on a Spec's Readiness)

## Planning

**Roadmap**:
The user's ordering of Features across all Projects into the Roadmap groups Now, Next and Later, without dates.
_Avoid_: timeline, backlog, plan

**Roadmap group**:
One of Now, Next or Later. For a Feature with a Spec it is recorded on the Spec in the Issue tracker; an Idea's group exists only in fullharness.
_Avoid_: bucket, column, priority, lane

**Last read**:
The board of a Project, or the Roadmap, as fullharness last got it from the Issue tracker, together with the time that answer arrived. fullharness keeps each Project's Last read, its PR items included, on disk, so it shows at once after a page reload or a restart, with its age, while a new read runs. Nothing fullharness acts on (merge, a Stop point, Autopilot) uses a Last read from disk (ADR 0029).
_Avoid_: stale board, cached board, snapshot (Stale is for an Assessment)

**Readiness**:
Whether a Spec and its Tickets can be handed to `/implement-spec` and left to run: either Ready or Not ready, decided by fixed checks.
_Avoid_: score, quality, health, "plan" (say Spec and its Tickets)

**Assessment**:
An Agent's written verdict on a Spec's Readiness, posted to the Issue tracker by the `plan-readiness` skill. It is Stale once the Spec or one of its Tickets changes after it was posted.
_Avoid_: review (that is `/code-review`), audit, evaluation

**Table**:
The second view of a Project's board: one row for each open Idea, Untriaged issue, Spec and Ticket and each Unmerged Pull request, which the user filters by Stage and by Kind and sorts by any heading. It shows what can be picked next, so nothing closed, Merged or Shipped is a row.
_Avoid_: list view, backlog, grid

**Kind**:
What sort of work an item is, such as `bug` or `enhancement`, read from its labels and never guessed. An item with no such label is unlabelled; an item with several has each of them, and counts as a bug when `bug` is among them. Kind is not Stage: a bug can be an Idea, a Spec or a Ticket.
_Avoid_: type, category, class

**Estimate**:
A model's judgement of one item in the Issue tracker: its Size, its Value and one line of reason, and nothing else. fullharness asks for Estimates only when the user starts a run. An Estimate is **Stale** once the item's title or body differs from the text the model saw; it stays on the row until the next run. A Size or Value the user **sets by hand** replaces the model's and a counted Size, never goes Stale, and stays until the user clears it. A Pull request has no Estimate of its own; it shows its Ticket's.
_Avoid_: score, rating, priority, effort

**Size**:
How much work an item is for an Agent, by the shape the work will take: **S** is one Pull request, **M** is a few Tickets, **L** needs a Spec with many Tickets. A Ticket that is not S is too big and should be split. The Size of a Spec that has Tickets is **counted** from its open Tickets, not estimated: one is S, two to four are M, five or more are L. So a Spec gets smaller as its Tickets close.
_Avoid_: effort (that is wayfinder's term), story points, complexity

**Value**:
How much an item moves the Project for its users, from 1 to 3; 3 is the most. A Ticket has no Value of its own; it shows its Spec's.
_Avoid_: priority (a Roadmap group is the user's ordering), impact, importance, score

## Distribution

**Release channel**:
Which releases an installed fullharness follows: **stable** (tags like `v0.3.0`) or **beta** (prerelease tags like `v0.3.0-beta.2`). fh reads it from its own version. A source build (`dev`, or a build between two tags) has no Release channel. See ADR 0011 for how a channel is installed and switched.
_Avoid_: track, ring, edition, branch (a branch is git)

**Quit warning**:
The dialog the macOS app shows in its window when the user picks Quit fh or presses Cmd+Q while a Session is Starting, Working or Waiting, a Feature's Autopilot status is running, or a Background action is waiting or running. It lists those Sessions, Features and actions; fullharness quits only when the user picks Quit; Enter picks Cancel, so Cmd+Q then Enter leaves it running. With nothing running there is no Quit warning, and a signal (Ctrl+C) never shows one. See ADR 0011.
_Avoid_: quit confirmation, exit dialog, shutdown prompt

**Update notice**:
The menu-bar item and the UI banner saying that a newer release exists on the user's Release channel. The user can dismiss the banner, which hides both until the next launch, or pick "Skip this version", which fh saves in its state: no Update notice shows for that release again, and a newer one gets one. The banner's Update button runs the update through Homebrew (through winget on Windows, ADR 0021) and starts fullharness again; fullharness never replaces itself. While Sessions, Autopilot turns or Background actions run, the button first lists them and offers **Update when nothing runs**: fullharness then updates once no Session is Starting or Working, no permission request is open, no Feature's Autopilot status is running, and no Background action is waiting or running. A Session that is Waiting only because the user has not read its finished turn does not hold the update back. While the update installs, fullharness takes no new Session and no new message, and Autopilot starts no turn. If Homebrew does not have the release yet, fullharness keeps running and says so. An fh that Homebrew did not install gets a link to the release's DMG instead of the button.
_Avoid_: notification (that is a Session's Notification), auto-update, updater, "update when idle" (Idle is a Session state and idle is an Autopilot status; the update waits on neither)
