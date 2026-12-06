---
status: accepted, amends ADR-0007
---

# `make check` runs its parts side by side; `make stress` runs only added or changed tests

The user runs three to six Sessions at once, and each Agent runs `make check` before a PR and `make stress` before a push. Both take one lock for all Worktrees (`scripts/one-at-a-time.sh`), so the Sessions wait for each other. A `make check` took about 6 minutes, with `lint`, `test` and `e2e` one after another. `make stress` ran every test of every package that depends on a changed package 10 times under `-race`; almost any change under `internal/` pulled in `internal/app`, which holds 390 of the 506 tests. Decided with the user on 2026-12-04 (#522).

## Decision

- **`make check` stays the one full check**, the same locally and in CI ([ADR 0007](./0007-quality-gates.md)). We did not add a smaller check to run in its place: two checks mean a PR can pass the one the Agent ran and fail the one CI runs.
- **Its four parts start together**: Go lint, UI lint, `make test` and the Playwright run. `scripts/side-by-side.sh` runs them, prints each part's output whole when it ends, and names the failed parts on the last line. A failed part does not stop the others, so one run shows every failure. What two parts would both build (the UI, the lint tools, the e2e binaries) is built before they start.
- **Not `make -j`.** macOS ships GNU make 3.81, which has no `--output-sync`; the lines of four parts would mix.
- **`CHECK_JOBS=1` runs the parts one after another**, as before.
- **The lock across Worktrees stays.** One check now uses more of the machine, so two at once would cost more than before.
- **`make stress` runs the `Test` functions added or changed against `origin/main`**, 10 times each under `-race` (`scripts/stresstests`). A change in a test file outside any `Test` function (a helper, `TestMain`, an import) selects every test of that file. A change to other Go code selects nothing.
- **The nightly job is the stress run for everything else.** `.github/workflows/stress.yml` runs every package 20 times on ubuntu and macOS and opens an issue when a test fails. It is unchanged.

## Measured

On a 10-core Mac, on 2026-12-04, three pairs of runs, each pair one after the other. Other Sessions were working on the same Mac the whole time (load average 26 to 75), so the figures show the direction, not a budget.

| Pair | One after another | Side by side |
| --- | --- | --- |
| 1 | 376 s | 203 s |
| 2 | 181 s | 168 s, one e2e test failed |
| 3 | 158 s | 107 s |

The Playwright run took as long in both forms (3.1 and 3.0 min, 2.1 and 2.6, 1.7 and 1.7), so it now sets the length of `make check`: the other three parts end while it runs.

The failed test (`merge.spec.ts:260`) hit its 30 s limit at load average 75. Three runs can't say whether the other Sessions or the side-by-side parts caused it.

## Consequences

- An old test that a change to production code makes fail on timing is found by the nightly job, after the merge, not before the push. Before, the push found it at the cost of minutes on every push.
- A change to a helper in a `_test.go` file with no `Test` function of its own stresses nothing.
- If `make check` fails more often side by side than one after another, the next step is fewer Playwright workers during `make check`, not a return to one after another; `CHECK_JOBS=1` is there until then.
- ADR 0007's "Time budget" (the whole PR workflow in under 3 minutes) no longer holds: the macOS job takes about 7 minutes, most of it the Wails build and the Playwright run.
- #440 is closed by this: a change with no Go test runs no stress.
