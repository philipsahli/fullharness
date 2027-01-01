---
status: accepted, amends ADR-0006 and ADR-0009
---

# Child Sessions: every request waits in the Inbox, and the rail groups Children and Agent worktrees under their Session

ADR-0006 planned Child Sessions but left open how the request reaches the user, which Agent a Child runs, how the rail shows Children, and what happens to Children when their Parent closes. Today fh passes an empty MCP server list in `session/new` and `session/load` (`internal/acp/acp.go`), a Session has no parent, and the rail is one flat list. An Agent's own subagent Worktrees, such as `.claude/worktrees/agent-*` inside a Session's Worktree, show as loose Agent worktrees. We grilled this on 2026-11-30 (#159).

## Decision

- **fh's MCP server.** fh serves an MCP server on its own localhost server, never on another address. Each Session gets its own token. fh passes the server and the token in `session/new` and in `session/load`. The server has two tools:
  - `start_session(prompt, agent?, branch?)`: asks for a Child Session. `branch` names the new branch and Worktree. It answers at once with "pending approval", or with the reason it was refused.
  - `get_session(id)`: answers with the Child's Session state and its Agent's last reply, so the Parent can wait for it.
- **The token decides who asks.** A request is from the Session whose token it carries. A tool call without a known token is refused. A token gives access only to that Session's own requests and Children. fh makes a new token at each `session/new` and `session/load` and keeps it in memory only, so a restart ends every old token.
- **Every request waits for the user.** Each `start_session` call becomes an Inbox item **Child Session request** with Approve and Deny. This holds for Autopilot's Sessions too, so a Child Session request is a new Stop point for Autopilot. Auto-approve never covers it (ADR-0006). The user can't change the prompt, Agent or branch: Approve or Deny only. Deny takes an optional note, which `get_session` returns to the Agent.
- **The Agent.** The Child runs the Parent's Agent, unless the request names another installed Agent. The Inbox item names the Agent the Child will run.
- **Limits stay as ADR-0006 set them:**
  - same Project as the Parent;
  - always a new Worktree, from the same base as a new Worktree from the Start dialog. The Parent's uncommitted work does not go with it. A request that names a branch that already exists is refused;
  - one level deep: a Child Session's `start_session` is refused;
  - at most 3 open Child Sessions per Parent. A Child is open until it is Closed, Exited ones included.
- **A Child's Feature.** A Child belongs to its Parent's Feature, or is Loose when its Parent is Loose.
- **A Child of an Autopilot Session is not an Autopilot Session.** Autopilot doesn't send it turns or classify its turn ends, and it doesn't hold the Project. Its permission requests go to the Inbox as for any Session.
- **Refused with a reason.** A request over a limit never reaches the Inbox. The tool answers with the reason, for example "this Session already has 3 open Child Sessions", and the Agent reads it as the tool's answer. A Deny reaches the Agent the same way, through `get_session`.
- **The rail.** A Child Session shows under its Parent. An Agent worktree whose folder lies inside a Session's Worktree shows under that Session too, collapsed. fh never starts or stops anything in an Agent worktree (GLOSSARY: Worktree).
- **Close a Parent with open Children.** The Close dialog lists the open Children with **Also close them**, unticked. Children the user keeps go on running and stay in the Parent's Feature. In the rail they move to the top level of that Feature, and their Parent Session section says "Parent closed". The Parent's pending requests leave the Inbox and count as denied, with the reason "Parent closed".

This amends ADR-0006: the Child's Agent is optional in `start_session`, the limit counts open Children, not running ones, and a request over a limit is refused before the Inbox. It amends ADR-0009: a Child Session request is a Stop point.

## Considered options

- **Autopilot approves its own Sessions' requests.** Rejected: a Child starts a new Agent process that costs money, and Autopilot never approves for the user (ADR-0009 and its permission rule).
- **The Child always runs the Parent's Agent.** Rejected: handing work to a different Agent is one reason to ask for a Child. The Inbox item names the Agent, so the user sees it before Approve.
- **Close the Children with the Parent.** Rejected: a Child can still be working, and its Worktree can hold work that is not committed.
- **Keep the Children without asking.** Rejected: the user then has to find and close each Child by hand. The unticked box keeps them by default and makes closing them one click.
- **Show only fh's Child Sessions under a Session, not the Agent's subagent Worktrees.** Rejected: the subagent Worktrees sit inside the Session's Worktree and come from that Session's Agent. Shown loose, they crowd the rail and look like work fh started.
- **Looser limits** (other Projects, an existing Worktree, more levels, more Children). Rejected: each one makes it harder to see what runs and what it costs. We can loosen a limit later, when a real case needs it.

## Consequences

- fh runs an MCP server inside its own HTTP server, and every Session it starts now carries an MCP server entry. Agents that reject it would fail to start; ADR-0006's spike found that HTTP MCP servers work for Claude Code, Copilot CLI and OpenCode.
- fh makes a token per Session and checks it on each tool call. fh must never write a token to fh.log or show it in the UI. A command an Agent asks permission for is logged as sent, so it can contain one (ADR 0022).
- A Session gains a Parent, and fh keeps it across restarts.
- Autopilot gains the Stop point **Child Session request**.
- The Close dialog gains the list of open Children.
- The Spec "Child Sessions" takes over #159.
