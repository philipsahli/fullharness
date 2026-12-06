---
status: accepted
---

# Design files and Screenshots open in fh, and HTML runs from a separate origin

A Project's mockups and an Agent's screenshots are reachable in fh only at a Screenshot review Stop point (`internal/app/screenshot_review.go`). The mockup (`docs/design/fh-mockup.html` here) is opened by hand, and a Worktree's `.fh/screenshots/` are gone when fh removes the Worktree (#423). Idea #534 asked to reach both from anywhere in fh.

## Decision

- **A Project names its Design files with Design paths**, a per-Project setting stored like UI paths. fh scans the default branch for likely design files (`docs/design/**`, `design/**`, `mockups/**`, `*mockup*.html`) while a Project has none and on every fetch, and suggests paths on the Designs screen and in the Project's settings. It never applies them by itself, and marks a Design path that matches nothing. No Inbox item: nothing waits on it.
- **The default branch's copy** opens everywhere, as for Project docs (#464). A Session whose branch changed a Design file also shows the Worktree's copy, marked "changed in this branch".
- **Files open in a viewer in fh**, a screen with an Address (ADR 0023); `↗` opens the same file in the browser.
- **Design files are served from a second loopback port** that has no API, no auth cookie and serves nothing but Design files and Screenshots. The viewer embeds it in an iframe and `↗` opens its URL, so a mockup's scripts cannot call fh's API.
- **fh copies a Worktree's Screenshots before it removes the Worktree** into its own data folder and keeps them 30 days, marked "Worktree removed".
- **Entry points**: a "N screenshots" chip in the Session header, the Feature page lists its Tickets' Screenshots, ⌘K finds every Design file, and each Project in the rail links to its Designs screen.
- Playwright pixel baselines and other test snapshots are not Design files.

## Considered options

- **A fixed `docs/design/` folder.** Nothing to set, but a repo with another layout gets nothing.
- **A committed config file in the repo.** Travels with the repo, but every Project needs a commit before fh shows anything.
- **A sandboxed iframe on fh's own origin** (`sandbox="allow-scripts"`, no `allow-same-origin`). Isolates the viewer, but `↗` to the browser would run the mockup with fh's cookie.
- **Same origin, no isolation.** Simplest, and the files are the user's own; but any script in a cloned repo's mockup could call fh's API.
- **Screenshots gone with the Worktree.** No disk use, but a merged Ticket's screenshots can't be looked at again, and #423 stays.

## Consequences

- fh listens on a second loopback port; the macOS app window must load from it in the iframe.
- Reading committed files from the default branch is built once by Project docs (#464); this work is blocked by it.
- fh's data folder grows by the Screenshots of removed Worktrees, bounded by the 30 days.
