---
status: accepted
---

# Estimates stay on this machine, and a model is asked only when the user starts a run

The Table (Spec #525) shows an Estimate for each item of a Project's board: a Size, a Value and one line of reason, given by a model. Two questions had an obvious answer that we did not take: where an Estimate is kept, and when the model is asked.

## Decision

- **An Estimate is kept in fh's local state, never in the Issue tracker.** It is not a label, a comment or a line in the issue's body. [ADR 0005](./0005-fh-writes-roadmap-group-to-tracker.md) and [ADR 0008](./0008-fh-runs-a-fixed-list-of-tracker-writes.md) stand: the list of tracker writes does not grow.
- **It has its own file beside `state.json`**, keyed by Project and reference. An older fh that rewrites `state.json` cannot drop it, and `state.json` needs no new schema version.
- **A model is asked only when the user starts an Estimate run.** Opening the board or the Table, a refresh and a timer never start a call. Before a run starts, fh says how many items it will ask about.
- **A run asks only where the answer can differ**: items with no Estimate, and items whose Estimate is Stale because the title or body changed. fh keeps a hash of the text the model saw to tell.
- **A value the user set by hand wins**, over the model's and over a counted Size. A run leaves it alone, and it does not go Stale.
- **fh does not ask for what it can work out.** The Size of a Spec with Tickets is counted from its open Tickets (one is S, two to four are M, five or more are L). A Ticket shows its Spec's Value, and a Pull request shows its Ticket's Estimate.
- **The call follows the classifier's pattern** ([ADR 0010](./0010-turn-end-classifier.md)): `claude -p` with a Haiku model, no tools, the Claude Code login the user already has, one item per call, each call logged with its cost. An `[estimator] command` entry in `config.toml` replaces it.

## Considered options

- **Labels such as `size:M` and `value:3`.** Rejected: a label cannot hold the reason or the hash, so fh could not show why or tell a Stale Estimate. On a public repo a model's guess would also read as the maintainer's judgement. And it adds tracker writes that ADR 0008 would have to list.
- **A comment on the issue.** Rejected for the same reasons, and each new run would add noise to the issue.
- **A field in `state.json`.** Rejected: an older fh started on the same state would drop the field on its next write.
- **Estimate on load or on a timer.** Rejected: a board with about 190 open issues, as fh's own has, is about 190 calls the user did not ask for, on their own Claude login.
- **Ask the model for a Kind when an item has no label.** Rejected: Kind is a fact from the labels, and a guessed Kind in a filter looks like a fact.

## Consequences

- Estimates are not shared. A second machine, or a second person on the same repo, has none until it runs its own, and two machines can disagree.
- Deleting the file loses every Estimate and every value set by hand. A new run brings back the first, not the second.
- Between runs an Estimate can be Stale. The row says so and still sorts by it.
- `claude` must be on `PATH` for the default estimator. Without it a run fails for every item and the Table works without Estimates.
- The item's title and body go to the configured estimator and nowhere else.
