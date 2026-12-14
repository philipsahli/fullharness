# Coding standards

`/code-review` reads this file when it checks a change against the repo's standards. Agents writing the change don't need to read it first; the review catches violations.

## Documentation

Changes to `README.md`, `CONTRIBUTING.md` or user-facing files in `docs/` follow [`docs/documentation-style.md`](docs/documentation-style.md).

Internal docs are exempt from its README structure and audience rules, but not from its anti-slop and command-verification rules:

- `docs/adr/` (decision records)
- `docs/agents/` (skill configuration)
- `docs/design/` (mockups)
- `GLOSSARY.md`

## Code

Mechanical rules live in the linters, which `make lint` runs (see [ADR 0007](docs/adr/0007-quality-gates.md)):

- Go: [`.golangci.yml`](.golangci.yml) (golangci-lint's standard linters, gofmt, and forbidigo, which rejects `time.Sleep` in `_test.go` files and `exec.Cmd.WaitDelay` everywhere: a command whose output fh reads runs through `internal/proc` (#266)), plus govulncheck
- UI: [`web/eslint.config.js`](web/eslint.config.js) and Prettier ([`web/.prettierrc.json`](web/.prettierrc.json))

This file holds only the rules a linter can't check:

- **An ignored error says why.** When code drops an error on purpose, write `_ =` and a short comment giving the reason, for example `_ = resp.Body.Close() // only the status matters`. A linter suppression (`//nolint`) needs the same kind of comment.
- **Tests go through the API.** Tests drive fh over HTTP and WebSocket, as the UI does, and never call unexported code (spec #1, Testing Decisions). The exception is a package of pure logic with no I/O, such as `internal/diff`: it can have table tests of its exported functions, in a `_test` package, when edge cases are too many to reach over HTTP (spec #81). The same holds for a package with one narrow job whose only I/O is its own file in a folder the test chooses and a command it runs, which the test fakes, such as `internal/classify` (#111) and `internal/scopecheck` (#572). The commands `scripts/cask`, `scripts/stresstests` and `scripts/bashguard` are such packages too: they have no HTTP API, so `main_test` calls their exported `cask.Run`, which writes only into a tap folder the test chooses (#394), the pure `stresstests.SelectTests` and `stresstests.Hunks` (#522), and `bashguard.Check`, `bashguard.Run` and `bashguard.Root`, which read a hook input and a git folder the test makes (#725). Tests in `internal/session` may drive the exported `session.Manager` directly when they need a timing hook the HTTP and WebSocket API can't reach, such as a `Broadcast` hook that runs synchronously; such a test says why in a comment (#56). A test in `internal/app` may call `Instance.RequestQuit`, which the macOS app calls in-process and no route reaches (#386). The Autopilot decision, `autopilot.Decide`, is a pure function inside a package with I/O, so it can have table tests too, in `autopilot_test` (ADR 0030, #681). Its rules are too many to set up as Sessions and boards over HTTP. The Look that `Runner.Step` returns is on no route, so a test in `autopilot_test` may call `Runner.Step` and `Runner.WaitsForUser` on a Runner with fake `Deps` (#682). For the same reason a test in `internal/app` may call `Instance.Look`, which runs one look at a Project and returns its Look; it is defined in `export_test.go`, so only the test binary has it (#683). An Autopilot test there asserts on the Look rather than polling the Autopilot status, which the status goroutine refreshes and can be a round behind. The Watch window, `internal/watch`, has no HTTP API of its own: it is a client of fh's. Its tests sit inside the package, because teatest drives the Bubble Tea model that `watch.Run` builds and doesn't export. They feed the model recorded `/api/state` and `/ws` messages and compare its frames with golden files. Its client is tested against a fake fh over HTTP and WebSocket, and `cmd/fh` runs the whole `fh watch` as a process (#707).
- **A UI unit test is for a pure function.** `web/src/*.test.ts` (vitest) tests functions that take data and return data, such as `railGroups`. What a screen shows, and anything that needs a DOM or a running fh, is a Playwright test in `web/e2e/` (ADR 0007, #514).
- **A test waits for an event, not for a time.** A test waits on a channel, a state change or a file a fake writes, never a fixed sleep or a deadline it expects to meet. The linter rejects `time.Sleep` in tests; a `//nolint:forbidigo` is for a poll inside a deadline loop or a sleep that is not a wait (a slow fake, two distinct timestamps), and its comment says which. The fixed sleeps that remain name #533. A test that counts calls uses its own cache or state, not one shared with other tests. The wait budget in `fh_test.go` only guards against a hang. It is for each step of progress, such as one more event, not for a whole chain of steps (#266). Raising a time limit is not a fix: #269 still failed after 61 s (#287). The same holds for Playwright: each expect waits on a change in the page, and its timeout only guards against a hang. `web/playwright.config.ts` sets the expect timeout to the wait budget and gives the test timeout room for several such waits; no test sets its own longer timeout (#360).
- **A test for "never does X" fails when the guard is removed.** The test sets up every other condition for X, so that only the guard stops it. Check it once: take the guard out and see the test fail. In #294 the test "never updates a hand-opened PR" passed without reaching the ownership check, and the code updated such a PR.
- **A test asserts no order between events of independent goroutines.** It asserts that each event is there, or it waits for the first before it starts the second. In #294 two tests expected the Stop point before the update-branch event; they passed alone and failed under `make check`.
- **A test of a client of fh's events feeds them in the order fh sends them.** A client such as the Watch window or the web UI gets its events from fixtures recorded from a real fh, as `TestRecordWatchFeed` records them (#718), not written by hand. #716's hand-written fixtures never sent `autopilot` before `prItems`, so the double bell for a merge wait passed its tests.

Add a rule here when `/retro` or a review finds a judgement call worth enforcing. Turn mechanical rules into linter config instead.
