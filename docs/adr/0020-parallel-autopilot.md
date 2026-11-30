---
status: accepted, amends ADR-0009, ADR-0013 and ADR-0017
---

# Autopilot runs up to N turns per Project, one per Feature

Autopilot runs one turn per Project at a time. While any Autopilot turn runs, `holding` (`internal/autopilot/autopilot.go`) stops `Step` for the whole Project. With four Features in Now on 2026-11-30, three waited, even when their Tickets were Startable and would run in their own Worktrees (#306). By hand, the user runs many Agents at once. We grilled this on 2026-11-30.

## Decision

- **Up to N turns per Project.** Each Project has a setting next to the Autopilot switch: how many Autopilot turns may run at once, 1 to 4. The default is 2, not 4, because tests already fail under machine load (#266, #267, #275).
- **At most 3 turns on the machine.** A setting in fh's config caps Autopilot turns across all Projects. The default is 3.
- **One turn per Feature.** A Feature has at most one Autopilot turn at a time. The Tickets of one Feature often change the same files, as #255 and #256 did. Each turn runs in its own Worktree.
- **Lowest issue number first.** When Now has more Features than free turns, the next turn goes to the Feature with the lowest issue number, as today. There is still no order inside a Roadmap group.
- **A Feature that waits for a free turn is idle with a reason** (ADR-0017): "Project busy with #N, #M" when the Project's limit is reached, with the Features whose turns run, and "Machine busy" when the cap across Projects is reached. There is no new Autopilot status and no new colour.
- **Racing for `main` needs nothing new.** When two parallel PRs touch the same lines, the second one is behind or conflicts. Autopilot runs Update branch on its own PRs and asks the Agent to fix a conflict, as ADR-0016 says.
- **A turn holds its Feature, not the Project.** A Feature's Stop point never holds the Project. A turn that ends anywhere but done holds only its own Feature: Autopilot starts nothing new for that Feature until the user answers. Today a turn that ended at a question still holds the whole Project while its Feature is in Now (`holding`); this ADR ends that.

This amends ADR-0009: "At most one Autopilot Session runs per Project at a time" becomes "up to the Project's setting, at most one per Feature, and at most the config's cap across Projects". It amends ADR-0013: where it says the Project is held, read the Feature is held, and "a Project never has two Autopilot turns at once" becomes "a Feature never has two". It amends ADR-0017: the reason "Project busy with #N" lists every Feature whose turn runs, "Machine busy" follows it in the order, and a Resume takes one of the Project's turns instead of holding the Project.

## Considered options

- **Default 1, the user opts in.** Rejected: the user runs Agents in parallel by hand, and with 1 the setting changes nothing until somebody finds it. 2 shows the gain and stays light on load.
- **One turn per Feature in Now, with no limit.** Rejected: each turn is an Agent process, a Worktree and test runs. Tests already fail on a busy machine (#266, #267, #275).
- **Several Tickets of one Feature at once.** Rejected: Tickets of one Feature often change the same files, so their PRs would conflict. `/implement-spec` with subagents is still there for the user to start by hand.
- **No cap across Projects.** Rejected: three Projects at 4 each would run 12 Agents on one machine. Load is per machine, not per Project.
- **An order inside Now.** Rejected: the v1 decision stays. Lowest issue number is easy to predict, and the user steers by moving Features in and out of Now.

## Consequences

- A Project gains a setting (projects.toml, beside the Autopilot switch and the Agent), and the config gains the cap. fh never writes the config file, so the user sets the cap there by hand.
- `holding` per Project is replaced by a count of running turns per Project and across Projects, and a check per Feature. The idle reason reads the same count, so the status and the runner can't disagree (Spec #313).
- With the default, a Project now runs two Agents at once where it ran one. Expect more load, more PRs behind `main`, and more Update branch and conflict-fix turns.
- Two turns of one Project no longer share the main tree. A turn with no Ticket branch needs a Worktree of its own; the Spec says which.
- #306 is taken over by Spec #320, "Parallel Autopilot", related to #107 (not a sub-issue of it: fh would read a Spec under #107 as a Ticket, #305). It builds on Spec #313.
