---
status: accepted, amends ADR-0012
---

# A Reference leads into fh first, and every screen has an Address

fh shows many names and numbers it does not let the user follow: `Ticket #42 of Spec #82` in the Session header, the Autopilot badge, the flow graph and the Stop point cards are plain text. Where fh does link, the link leaves fh: since #101 the Board's Spec and Ticket numbers open GitHub, and only when the Project has a github.com remote. Moves inside fh are click handlers, and the address bar never changes, so Back does nothing and a reload loses the screen. We grilled this on 2026-12-03 and wrote it up as Idea #489.

## Decision

- **Every Reference leads somewhere** (GLOSSARY.md, Navigation). It leads to the thing's screen in fh when there is one; the GitHub page is a separate `↗` Link out next to it. So `Spec #82` on the Board opens the Feature, no longer the GitHub issue.
- **Things without a screen of their own lead to the screen they belong to.** A PR leads to the Session whose Worktree has its branch, a branch or Worktree path to its Session, a Stop point to its Feature, and an Autopilot turn to the Session running it. A PR or branch with no Session is a Link out only. An Agent name and a Roadmap group are labels and stay plain.
- **Screens have an Address; dialogs do not.** The Session list, one Session, the Board, one Feature (with a Ticket highlighted), the Roadmap and the Inbox each have one. Following a Reference changes it, so Back, Forward and reload work. The Switcher, Merge, Screenshot review, Confirm and Quit warning dialogs have none.
- **An Address names a Project by its name**, with a short suffix when two Projects share a name, because a Project's name is its folder's base name.
- **References keep their current look.** They underline on hover and keyboard focus; only `↗` is always shown.
- **First inside a running fh.** Opening an Address from outside fh (a Notification, `fh` in a terminal, a pasted Address) is later work: `/auth` redirects to `/` today and `/api/show-window` takes no target.

This amends ADR-0012's "Links are only for navigation, for example to GitHub, a branch or an issue": navigation inside fh comes first, and GitHub is one `↗` away.

## Considered options

- **Keep GitHub as the destination** (#101). A local tracker, GitHub Enterprise or a cross-repo blocker has no GitHub URL, so many numbers stayed plain, and every click left fh (ADR-0008: "every link out breaks the loop").
- **Links without Addresses**, reusing the click handlers. Cheaper, but more jumps with no Back makes it easier to get lost.
- **Project in the Address as a hash of its path, or the full path.** A hash never collides but can't be read; the full path is long and puts the user's home folder into every pasted Address.

## Consequences

- Board and Roadmap numbers open the Feature; users who expect GitHub use `↗`.
- A thing that gains a screen in fh (a Project page, a PR page) changes where its Reference leads, without changing this rule.
