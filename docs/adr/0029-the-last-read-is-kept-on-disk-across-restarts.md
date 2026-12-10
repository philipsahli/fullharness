---
status: accepted, amends ADR-0015
---

# The Last read is kept on disk, across reloads and restarts

ADR 0015 made the Software factory and Roadmap tabs show the Last read at once, but only within one sitting: "A page reload starts empty", and a restart of fh does too. After starting fh, every tab and the Inbox's PR items wait for each Project's `gh` and `git` reads (Idea #593, Spec #600).

## Decision

- **fh keeps each Project's Last read on disk**: its board, the Roadmap's input from it, and its PR items for the Inbox. It lives in fh's data folder next to `state.json`, in its own file with its own format version, written after each successful read.
- **At start-up and on every page load, each window gets the kept Last read at once**, with the time it was read, and fh reads again right away; after that it polls as before (ADR 0015).
- **Any age is shown**, always with its age. It is replaced as soon as the new read returns.
- **Nothing fh acts on uses a Last read from disk.** Inbox PR items from disk show with their buttons (Merge, Looks good, Ask the Agent to fix) disabled, marked "checking…", until the new read is in. Merge, Stop points and Autopilot keep waiting for a current read.
- **A failed read keeps the Last read** and says why ("couldn't read: logged out of gh, showing data from 3 h ago"). It is retried at the next poll. This replaces "No PR yet" on every Ticket (#436) on these screens.
- **The kept Last read is dropped** when fh writes to the Issue tracker for that Project (as the memory cache expires today), when the Project is removed, when its Issue tracker changes, and when the file's format version differs from this fh's.
- **Browser storage stays rejected**: the browser keeps its in-memory copy only (ADR 0015).

## Considered options

- **Browser storage** (`localStorage`, IndexedDB). Survives a reload of one window only; the macOS app and a browser tab would each start empty after a restart. Rejected in ADR 0015 for the same reason.
- **Both disk and browser storage.** Saves the few milliseconds of one local request at a reload, at the cost of two copies that can disagree.
- **A maximum age** (1 hour, 24 hours, 7 days) after which the tab starts empty. Not needed: fh reads again right away, and the age label says how old the data is.
- **Board and Roadmap only, without PR items.** The Inbox would still start empty after a restart, which is where waiting work shows first.

## Consequences

- fh's data folder grows by one file holding the Last read of all Projects.
- The age label of #435 shows on Inbox PR items too.
- #502 (Roadmap Refresh) and #503 (read when the window becomes visible) stay separate and work on top of this.
