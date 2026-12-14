---
status: accepted, amended by #706 and #718
---

# fh status reads Autopilot's status with its own read-only credential

Every `/api/` route needs the tab token, which `launch.json` holds (as a cookie, or as a Bearer header since the amendment below). A script, a terminal or a coding agent next to fh could not read Autopilot's status without it, and with it could do anything a tab does: send a prompt, approve a permission request, merge a PR (#662, Spec #313).

## Decision

- **`fh status` reads one route, `GET /api/status`**, which answers with the Autopilot status of each Feature and the live Sessions of each Project. It reads what fh already holds in memory (the Autopilot statuses the UI gets, the Sessions, the Projects): no `git` or `gh` call, and nothing in fh's state changes.
- **The route takes its own credential, not the tab token.** fh makes a new random credential at each start and writes it with the port to `status-reader.json` in its data folder, mode 0600, next to `launch.json`. The reader sends it as `Authorization: Bearer <credential>`.
- **The credential opens that one route and no other.** The token check runs as before for every other route and never accepts the credential. `/api/status` accepts only the credential: not the tab token, not the tab's cookie.
- **fh removes `status-reader.json` when it stops**, also in Dev mode, which keeps `launch.json`. A file left by an fh that crashed points at a port that refuses the connection or the credential, and `fh status` says no fh runs.

## Considered options

- **The tab token from `launch.json`.** Nothing new to keep, but a status reader could act as a tab. Rejected in triage.
- **The credential in the query string**, as the tab token is at `/auth`. A header keeps it out of a `curl` line in a shell's history, and out of any log that records URLs.
- **A Unix socket** in the data folder. File modes would guard it without a credential, but fh serves only TCP on 127.0.0.1 today, and the macOS app's window would gain a second listener for one route.

## Consequences

- Any program running as the same user can read `status-reader.json`, as it can read `launch.json`. What it gets is less: read-only status, titles of Sessions, Worktree paths.
- A later read-only route would need its own decision: `HandleReadOnly` keys the credential by path, so one credential could open more routes, but this ADR covers only `/api/status`.

## Amendment: the launch token as a Bearer header (2026-12-11, #706)

`fh watch` (Spec #705) answers Permission requests and Stop points, so it needs the launch token (the token a tab holds as its cookie), not the read-only credential. It reads the token from `launch.json` and sends it as `Authorization: Bearer <token>`.

- **Every route except `/api/status` accepts the launch token in that header**, `/ws` included. `/api/status` still answers only its read-only credential, and the launch token in the header gets a 401 there.
- **A request with the header needs no `Origin`**, on a command or on `/ws`. The Origin check is there because a browser attaches the cookie to any request to fh, whichever page sent it. A browser never attaches an `Authorization` header by itself. A page on another site would have to set it in `fetch` with the token, which it can't read. Such a request also needs a CORS preflight, and fh answers no CORS headers.
- **A wrong token in the header gets a 401, even next to a good cookie.** The header says which credential the client means, so fh doesn't fall back to the cookie.
- Browser requests keep the cookie and the Origin check as before.

## Amendment: `/auth?to=<path>` (2026-12-11, #718)

`fh watch` opens a Session in the browser with its `o` key (#709). The browser may hold no cookie for this fh yet: `fh watch` can start fh without opening a tab. So the window opens `/auth?token=<launch token>&to=/sessions/<id>`. `/auth` sets the cookie from the token as before, then redirects to `to` instead of `/`.

- **`to` is only a path on fh itself.** It must start with `/`. fh sends the browser to `/` instead when `to` has a scheme or a host, starts with `//`, or holds a `\`. Browsers read `//host` and `/\host` as another host.
- **`/auth` still needs the launch token or fh's cookie first.** A link from another site carries neither, since SameSite=Strict keeps the cookie off it: it gets a 401 and no redirect.
- **Why a local path only:** the link holds the token in its query. A redirect to another site would put that link in front of the site's page: a Referer header may carry it, depending on the browser's referrer policy. A local redirect keeps the token on 127.0.0.1. `/auth` would otherwise also be an open redirect on fh's port.
- `internal/app/auth_to_test.go` checks each case above.

Considered: a one-time code in place of the token, which `fh watch` would ask fh for. It keeps the token out of the browser's history, but `/auth?token=` already puts it there for the app and the first tab, and the cookie moves it out of the address bar right away. Not worth a new route for now.
