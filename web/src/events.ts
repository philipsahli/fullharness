import { useCallback, useEffect, useRef, useState } from "react";
import type { PR, PRFix } from "./PR";
import { quitWarningAsked } from "./Quit";
import { setReasonNames } from "./Autopilot";

// Worktree and Project match the JSON from internal/worktree and
// internal/project.
export type Worktree = {
  path: string;
  branch: string; // empty when HEAD is detached
  url?: string; // the branch on GitHub; absent unless origin has the branch
  // The branch's Pull request (#129): pr when it has one, noPR when gh says
  // it has none; neither when fh can't know (no GitHub origin, gh failed).
  pr?: PR;
  noPR?: boolean;
  main: boolean; // the Project's own tree
  agent: boolean; // not created by fh: fh never starts a Session in it
  // An Agent worktree inside a Session's Worktree names that Worktree's
  // path; the rail lists it under the Session, not here (ADR 0019).
  inside?: string;
  missing: boolean; // git lists it, but its folder is gone
  uncommitted: number;
  ahead: number;
  behind: number;
  base: string; // what ahead/behind compare with, e.g. "origin/main"
  // How much of its work base already has (fh's Worktrees only), matching
  // worktree.Merge: "" not merged, merged (also rebased or squashed),
  // no-own-commits (still where it was created), in-base (no reflog to
  // tell those two apart).
  merge: "" | "merged" | "no-own-commits" | "in-base";
  removal: string; // why fh won't remove it, "" when it would
  // Remove is offered all the same: removal is only "not merged as of the
  // last fetch" or a linked Session, which the remove request settles by
  // fetching again and closing that Session (#566).
  recheck?: boolean;
  fetchedAt: string | null; // last git fetch; null if never
};

export type Project = {
  path: string;
  name: string;
  missing: boolean; // folder not found
  url?: string; // the repo's GitHub page; absent when origin isn't on GitHub
  // git's message when fh's last `git fetch` of the Project failed; absent
  // after one that worked. Worktree.fetchedAt says when the last good one was.
  fetchError?: string;
  worktrees: Worktree[];
  // Autopilot: fh starts the next step of Features in Roadmap Now itself
  // (ADR-0009). agent is the Agent it starts; absent means Claude Code.
  autopilot: boolean;
  agent?: string;
  // uiPaths: a PR that changes a file under one stops at Screenshot
  // review (ADR-0014); absent means DEFAULT_UI_PATHS.
  uiPaths?: string[];
};

// DEFAULT_UI_PATHS matches internal/project.DefaultUIPaths.
export const DEFAULT_UI_PATHS = ["web/src/**"];

// Link matches internal/tracker.Link: the Feature (and Ticket) a Session
// was started from on the board.
// allTickets marks Implement spec, whose Session takes every open Ticket.
// attached: the user set the link with "Attach to a Feature…" (#571); only
// such a link can be detached.
export type Link = { feature: string; ticket?: string; allTickets?: boolean; attached?: boolean };

// SessionSummary, Tool and Item match internal/session.
export type SessionState = "starting" | "working" | "waiting" | "idle" | "exited";

export type SessionSummary = {
  id: string;
  project: string;
  worktree: string;
  agent: string; // Agent ID, e.g. "claude"
  agentName: string; // e.g. "Claude Code"
  state: SessionState;
  title: string;
  purpose?: string; // one line that says what the Session is for (#510); none yet when missing
  // Where the Purpose comes from; "user" is the user's edit in the header,
  // "derived" the line fh derived from the first message (#573), "widened"
  // the line Do it here derived from the old Purpose and the message (#575).
  purposeSource?: "user" | "ticket" | "feature" | "idea" | "derived" | "widened";
  // What Do it here added to the scope of a Session with a Feature (#575),
  // shown beside the Ticket's or Feature's Purpose.
  purposeAddition?: string;
  autoApprove: boolean; // started in the Agent's auto mode
  waiting?: "permission" | "turn"; // why a Waiting Session waits
  since: string; // when the state last changed; orders the list
  login?: string; // the command to run when the reason is "login needed"
  canReopen: boolean; // its Agent can reload it (session/load) once Exited
  folderGone?: boolean; // Exited and its Worktree's folder no longer exists
  reason?: string; // why it Exited
  stderr?: string[]; // the Agent's last stderr lines, when it crashed
  link?: Link; // started from the board (#13), or an Idea's Spec (#14)
  idea?: string; // the Idea a Grill new idea Session is for (#14)
  commands?: Command[]; // the Agent's latest slash commands
  mode?: string; // the current session mode, one of modes
  modes?: Choice[];
  options?: ConfigOption[]; // select config options, such as the model
  usage?: Usage; // the Agent's latest usage_update
  queued?: string; // the Queued message, sent when the current turn ends (#93)
  unsent?: string; // a Queued message that went back to the composer
  refused?: Refused; // a typed message the Scope check held back (#574)
};

// Refused matches internal/session.Refused: id names the check that held
// the message back, and goes with the button the user clicks. writingNote is
// set while fh waits for the old Session's handoff note (#577).
export type Refused = { id: string; text: string; reason: string; writingNote?: boolean };

// Command, Choice, ConfigOption and Usage match internal/session and
// internal/acp.
export type Command = { name: string; description?: string; hint?: string };
export type Choice = { id: string; name: string };
export type ConfigOption = {
  id: string;
  name: string;
  category?: string; // e.g. "model" or "mode"
  value: string;
  values: Choice[];
};
export type Usage = {
  used: number; // tokens in context
  size: number; // context window, in tokens
  cost?: { amount: number; currency: string };
};

// DiffFile matches internal/diff.File: a line diff of one file, as unified
// hunks with context around each change.
export type DiffFile = {
  path: string;
  added: number; // every added line, also when the hunks are cut
  removed: number;
  hunks: DiffHunk[];
  truncated?: boolean; // the hunks stop after diff.MaxChanged changed lines
};

export type DiffHunk = {
  oldStart: number;
  oldLines: number;
  newStart: number;
  newLines: number;
  lines: { op: " " | "-" | "+"; text: string; noNewline?: boolean }[]; // noNewline: last line, no newline after it
};

export type Tool = {
  id: string;
  title: string;
  kind: string;
  status: string; // pending, in_progress, completed, failed
  content?: string; // text content; diffs are in diffs
  diffs?: DiffFile[];
  rawOutput?: string;
  paths?: string[]; // the files it touches
};

// PermissionRequest matches internal/session.Request: one permission
// request, as its card and its Inbox entry show it.
export type PermissionRequest = {
  id: string;
  session: string;
  sessionTitle: string;
  project: string;
  title: string;
  kind: string;
  command?: string;
  paths?: string[];
  content?: string; // text content; diffs are in diffs
  diffs?: DiffFile[];
  always: boolean; // the Agent offers "always allow"
  status: "pending" | "allowed" | "denied" | "always" | "cancelled" | "exited";
  createdAt: string;
};

// InboxItem matches internal/session.InboxItem: one thing that waits for
// the user's answer. type says which; a permission item carries the
// request's fields next to it ("kind" there is the tool call's kind). A
// Child Session request (#318) is to become a second type. Autopilot's Stop
// points are not here: the Inbox draws them from the Autopilot status.
export type InboxItem = { type: "permission" } & PermissionRequest;

export type Item =
  // from is "fh" on a prompt fh sent on its own, such as the handoff note's.
  | { type: "user"; text: string; from?: "fh" }
  | { type: "agent" | "notice"; text: string }
  | { type: "tool"; tool: Tool }
  | { type: "permission"; permission: PermissionRequest };

// AutopilotStatus matches internal/autopilot/status.Status: what Autopilot
// is doing with one Feature (GLOSSARY.md, ADR-0013). fh works out every
// Feature's Autopilot status, off included; the UI only draws it. The
// fields the UI doesn't draw yet (error, since) are left out.
export type AutopilotKind = "off" | "idle" | "running" | "waiting" | "failed" | "done";
// AutopilotReason is why an Autopilot status is waiting (the Stop point)
// or off, matching status.Reason.
export type AutopilotReason =
  | "spec-approval"
  | "screenshot-review"
  | "merge"
  | "exited"
  | "asking"
  | "stuck"
  | "unsure"
  | "changes"
  | "stuck-after-rework"
  | "autopilot-off"
  | "not-in-now"
  // The idle reasons, in the order fh picks the first (GLOSSARY.md,
  // Autopilot status; #560): updating, merge-waits, blocked, no-session,
  // agent-worktree, project-busy, then nothing-to-start or
  // all-tickets-closed. A Feature with a Startable Ticket has project-busy
  // right after merge-waits (#675).
  | "updating" // fh is updating, so Autopilot starts no turn
  | "merge-waits" // PR #N waits for your merge
  | "blocked" // Ticket #N blocked by #M
  // #N has a branch but no Session (#563): also the Stop point of a resume
  // that made no progress
  | "no-session"
  | "agent-worktree" // #N's branch is in an Agent worktree, which Autopilot never resumes
  | "project-busy" // Project busy with #N: another Feature's Autopilot step holds it (#562)
  | "nothing-to-start"
  | "all-tickets-closed" // nothing to start, and the Spec waits for its close
  // waiting: the turn's Session waits on a permission request (#561)
  | "permission"
  // Close Spec #N is a Stop point (GLOSSARY.md), but one only the Inbox
  // item names (PRItems.tsx): fh's status.Reason has no value for it.
  | "close-spec"
  // Conflicts with main: Autopilot's own PR still conflicts after its
  // rebase turns (#296). The item of a PR opened by hand names it too.
  | "conflicts"
  // The Project's own Stop point, on a status with feature "": nothing in
  // Now is Startable, so Autopilot proposes Features to move to Now (#702).
  | "roadmap-candidates"
  // The Project's own Stop point at the end of a triage turn (#703): its
  // ticket is the issue, its triage the proposal.
  | "triage-proposal";
export type AutopilotStatus = {
  project: string;
  feature: string;
  kind: AutopilotKind;
  skill?: string;
  ticket?: string;
  reason?: AutopilotReason;
  session?: string; // the Session the step ran in, or waits in
  // tool: the tool call a running turn is on (#205), or the one a
  // permission wait asks to run (#561).
  tool?: string;
  request?: string; // a permission wait's Inbox item, which the badge links to
  // outsideNow marks a running turn of a Feature that left Roadmap Now
  // (#204): "Session running outside Now" until the turn ends.
  outsideNow?: boolean;
  // why is an idle Feature's idle reason, the one the badge's tooltip and
  // the Roadmap card show; reasons are every idle reason that applies, in
  // order, for the Feature page. why is reasons[0].
  why?: IdleWhy;
  reasons?: IdleWhy[];
  // text is the badge's words and reasonText the reason's name, as fh
  // words them (internal/autopilot/status text.go, ADR 0013). A status the
  // UI builds for an Inbox item's badge has neither.
  text?: string;
  reasonText?: string;
  // candidates is the list of the Project's Roadmap candidates Stop point
  // (#702), whose status has feature "".
  candidates?: RoadmapCandidate[];
  // triage is the proposal of the Project's Triage proposal Stop point
  // (#703).
  triage?: TriageProposal;
  // error is why a skill didn't start, or, at a Triage proposal, why
  // writing it to the issue failed (#704).
  error?: string;
};

// TriageProposal matches autopilot.TriageProposal: what a triage turn
// proposes to write to its issue. raw and error are set instead when fh
// couldn't read the turn's fh-triage block.
export type TriageProposal = {
  labels?: string[];
  parent?: string;
  comment?: string;
  raw?: string;
  error?: string;
};

// RoadmapCandidate matches autopilot.Candidate: a Feature Autopilot
// proposes to move to Now, with the one-line reason fh words.
export type RoadmapCandidate = {
  feature: string;
  ref?: string;
  title?: string;
  why: string;
};

// IdleWhy matches status.Why: one idle reason with the numbers it names.
export type IdleWhy = {
  reason: AutopilotReason;
  ticket?: string; // the Ticket whose PR waits, that is blocked, or whose branch has no Session
  blocker?: string; // blocked: the open Ticket it waits for
  pr?: number; // merge-waits: the PR
  // project-busy: the Features whose Autopilot step holds the Project; one
  // today, several once more than one runs (#349).
  features?: string[];
  text: string; // the reason with its numbers, as fh words it
};

// PRItem matches internal/app prItem: an Inbox item fh works out for a
// Ticket's PR or for a Spec (ADR-0016).
export type PRItem = MergeItem | ConflictItem | CloseSpecItem | NoSessionItem;

// Merge PR #N is there for every Open, non-Draft Ticket PR whose checks
// passed, after Looks good when it changes a screen.
export type MergeItem = {
  kind: "merge";
  project: string;
  feature: string;
  featureTitle: string;
  ticket: string;
  ticketTitle: string;
  pr: PR;
  branch: string;
  checks: { name: string; result: "passed" | "failed" | "running" }[];
  closesTicket?: boolean; // the merge closes the Ticket
  alsoClose?: boolean; // it would leave the Ticket open: the Merge dialog offers Also close
  looksGood?: boolean; // the user said Looks good at Screenshot review
  session?: string; // the Session in the Worktree on the PR's branch
  autopilot?: boolean; // Autopilot's PR, not one opened by hand
};

// Conflicts with main is there for every Open, non-Draft Ticket PR that
// conflicts with main, in place of Merge PR #N (#295). It goes while the
// Agent works on Ask the Agent to fix (Snapshot.prFixing).
export type ConflictItem = {
  kind: "conflict";
  project: string;
  feature: string;
  featureTitle: string;
  ticket: string;
  ticketTitle: string;
  pr: PR;
  branch: string;
  session?: string; // the Session in the Worktree on the PR's branch
  autopilot?: boolean; // Autopilot's PR, not one opened by hand
  // No Session runs there: Ask the Agent to fix starts one with the Agent
  // of this name. Unset: the turn goes to session.
  starts?: string;
  // held: the PR's branch is checked out in this Worktree, which fh didn't
  // create; Fix in that Worktree starts the Session there (#645).
  held?: string;
  // Autopilot sent its rebase turns and the PR still conflicts (#296).
  tried?: boolean;
};

// Close Spec #N is there for every open Spec whose Tickets are all closed
// (#298).
export type CloseSpecItem = {
  kind: "closeSpec";
  project: string;
  feature: string;
  featureTitle: string;
  ref: string; // "#87", or a local markdown spec.md's path
  url?: string; // opens the Spec in its tracker
  tickets: { number: string; title: string; merged: number[] }[]; // merged: its merged PRs
  retro?: boolean; // once the Spec is closed, the retro is Autopilot's next step
};

// "#N has a branch but no Session" is there for every Branch with no
// Session that Autopilot won't resume by itself (#564, ADR-0017): its
// Feature is outside Now, its Project has Autopilot off, its branch is in
// an Agent worktree, Autopilot's resume at this head made no progress, or
// Autopilot waits for the user at a Stop point in the Project.
export type NoSessionItem = {
  kind: "noSession";
  project: string;
  feature: string;
  featureTitle: string;
  ticket: string;
  ticketTitle: string;
  branch: string;
  starts: string; // the Agent Resume starts a Session with
  worktree?: string; // the Worktree the branch is in; unset: Resume creates one
  agentWorktree?: boolean; // that is an Agent worktree: no Resume
  // Why fh won't discard the branch (#565): an open PR uses it, or its
  // Worktree is the main tree, an Agent worktree or has uncommitted files.
  noDiscard?: NoDiscard;
};

// NoDiscard is why fh refuses Discard branch (internal/app noDiscard).
export type NoDiscard = {
  reason: string; // open-pr, uncommitted, main-tree, agent-worktree, or one only the route gives

  message: string;
};

// UpdateNotice says that fh's Release channel has a newer release (#390),
// and where its update is (#391). It matches internal/app updateNotice.
export type UpdateNotice = {
  version: string; // the release's tag, such as v0.4.0
  brew: boolean; // Homebrew installed this fh: the update button runs command
  command: string; // brew upgrade --cask fh, as the user would type it
  dmg: string; // the release's DMG on GitHub, for an fh without Homebrew
  // Missing: the notice offers the update. waiting: "Update when nothing
  // runs", fh updates once nothing holds it back. upgrading: brew runs.
  // failed: brew failed, and output is what it printed. not-yet: brew ran
  // and the release is not installed, because Homebrew does not have it
  // yet. updated: the release is installed and nobody starts this fh again
  // (fh from a terminal).
  status?: "waiting" | "upgrading" | "failed" | "not-yet" | "updated";
  output?: string;
};

// Snapshot is the full state the server sends when the event channel opens.
// transcripts holds only the conversations this tab opened; events keep
// them current. The other fields are this tab's own (#69): fh numbers each
// conversation event per Session (seq), and sends them from several
// goroutines, so they can arrive out of order or while the conversation's
// fetch is still on its way.
export type Snapshot = {
  type: "snapshot";
  launch: string; // random ID of the fh launch; changes on restart
  dev: boolean; // fh --dev: the token survives restarts, so a tab reloads
  version: string; // what the build was stamped with: a release's tag without its v (0.3.0), a git describe, or "dev"
  channel: "stable" | "beta" | ""; // the Release channel fh reads from version; "" for a source build
  update: UpdateNotice | null; // null: no newer release, or the user dismissed or skipped it
  sessions: SessionSummary[];
  inbox: InboxItem[]; // open items, oldest first
  projects: Project[];
  autopilot: AutopilotStatus[]; // the Autopilot status of every Feature fh could read
  reasonNames: Record<string, string>; // each Stop point's and reason's name, as fh words it
  prItems: PRItem[]; // the Inbox items fh works out from the tracker's PRs and Specs
  prFixing: PRFix[]; // the PRs whose conflicts the Agent is fixing: no item, and their row says so
  transcripts: Record<string, Item[]>;
  seqs: Record<string, number>; // the last event in each open conversation
  held: Record<string, ConversationEvent[]>; // events not applied yet: the fetch or an earlier event is still to come
  epoch: number; // counts snapshots; a fetch started before the latest one is stale
};

// A conversation event: an item, a chunk of text, or a reset.
type ConversationEvent = Record<string, unknown> & { session: string; seq: number };

// loadingConversation marks a conversation as being fetched, so its events
// are held until the fetch answers.
export function loadingConversation(snap: Snapshot, id: string): Snapshot {
  if (snap.transcripts[id] || snap.held[id]) return snap;
  return { ...snap, held: { ...snap.held, [id]: [] } };
}

// loadedConversation sets a fetched conversation, which holds the events up
// to seq, then applies the held events after it.
export function loadedConversation(
  snap: Snapshot,
  id: string,
  transcript: Item[],
  seq: number,
): Snapshot {
  const held = snap.held[id] ?? [];
  const next = {
    ...snap,
    transcripts: { ...snap.transcripts, [id]: transcript },
    seqs: { ...snap.seqs, [id]: seq },
  };
  return applyInOrder(next, id, held);
}

// stopLoadingConversation drops what a fetch that no longer runs held: the
// conversation closed before the fetch answered.
export function stopLoadingConversation(snap: Snapshot, id: string): Snapshot {
  if (snap.transcripts[id] || !snap.held[id]) return snap;
  const held = { ...snap.held };
  delete held[id];
  return { ...snap, held };
}

export type Connection =
  | { status: "connecting" }
  | { status: "open"; snapshot: Snapshot }
  | { status: "lost" } // fh is not reachable; retrying
  | { status: "restarted" }; // a new fh launch no longer accepts this tab's cookie

// Update changes the open snapshot, e.g. to store a fetched conversation.
export type Update = (f: (snap: Snapshot) => Snapshot) => void;

const retryMs = 2000;

// useEventChannel keeps one WebSocket open to fh and reconnects when it drops.
// A restart shows up one of two ways: fh rejects this tab's cookie, or (when
// the restarted fh's own new tab already replaced the cookie for 127.0.0.1)
// the snapshot carries a different launch ID. Either way the tab stops and
// says so instead of quietly continuing on a launch it was never opened for.
// Notify is a "notify" event: a Session started Waiting and nobody is
// looking at it (#8).
export type Notify = { session: string; title: string; body: string };

// Reconnect closes the event channel so it reconnects, e.g. after the tab
// got notification permission and fh should know.
export type Reconnect = () => void;

export function useEventChannel(onNotify?: (n: Notify) => void): [Connection, Update, Reconnect] {
  const [conn, setConn] = useState<Connection>({ status: "connecting" });
  const socket = useRef<WebSocket | undefined>(undefined);
  const reconnect = useCallback(() => socket.current?.close(), []);
  const notify = useRef(onNotify);
  useEffect(() => {
    notify.current = onNotify;
  }, [onNotify]);
  const update: Update = useCallback(
    (f) => setConn((c) => (c.status === "open" ? { ...c, snapshot: f(c.snapshot) } : c)),
    [],
  );

  useEffect(() => {
    let ws: WebSocket | undefined;
    let timer: number | undefined;
    let stopped = false;
    let launch: string | undefined;
    let epoch = 0;

    const restarted = () => {
      stopped = true;
      ws?.close();
      setConn({ status: "restarted" });
    };

    const connect = () => {
      const proto = location.protocol === "https:" ? "wss" : "ws";
      // notify=1 tells fh this tab can show notifications; without such a
      // tab fh notifies natively instead (#8).
      const canNotify = "Notification" in window && Notification.permission === "granted";
      ws = new WebSocket(`${proto}://${location.host}/ws${canNotify ? "?notify=1" : ""}`);
      socket.current = ws;
      ws.onmessage = (e) => {
        const ev = JSON.parse(e.data);
        if (ev.type === "notify") {
          notify.current?.(ev as Notify);
          return;
        }
        if (ev.type === "quit-warning") {
          quitWarningAsked();
          return;
        }
        if (ev.type !== "snapshot") {
          update((snap) => apply(snap, ev));
          return;
        }
        const snap = ev as Snapshot;
        launch ??= snap.launch;
        if (snap.launch !== launch) {
          // In dev mode the restarted fh accepts this tab's cookie, so it
          // can pick up the new build itself.
          if (snap.dev) location.reload();
          else restarted();
          return;
        }
        setReasonNames(snap.reasonNames ?? {});
        // A reconnect drops the cached conversations: events may have been
        // missed, and an open conversation fetches itself again.
        epoch++;
        setConn({
          status: "open",
          snapshot: { ...snap, transcripts: {}, seqs: {}, held: {}, epoch },
        });
      };
      ws.onclose = () => {
        if (!stopped) void checkAfterClose();
      };
    };

    const checkAfterClose = async () => {
      try {
        const resp = await fetch("/api/state", { credentials: "same-origin", cache: "no-store" });
        // The tab may have stopped (unmounted, or found fh restarted) while
        // the fetch was in flight; reconnecting now would leave a socket open
        // that nothing closes.
        if (stopped) return;
        if (resp.status === 401) {
          restarted();
          return;
        }
        if (resp.ok) {
          connect();
          return;
        }
      } catch {
        // fh is not running (yet); keep trying.
      }
      if (stopped) return;
      setConn({ status: "lost" });
      timer = window.setTimeout(checkAfterClose, retryMs);
    };

    connect();
    return () => {
      stopped = true;
      window.clearTimeout(timer);
      ws?.close();
    };
  }, [update]);

  return [conn, update, reconnect];
}

// apply folds one event into the snapshot.
function apply(snap: Snapshot, ev: Record<string, unknown>): Snapshot {
  switch (ev.type) {
    case "projects":
      return { ...snap, projects: ev.projects as Project[] };
    case "inbox":
      return { ...snap, inbox: ev.inbox as InboxItem[] };
    case "autopilot":
      return { ...snap, autopilot: ev.statuses as AutopilotStatus[] };
    case "prItems":
      // Only the item round sends fixing; fh's own drop of an item doesn't.
      return {
        ...snap,
        prItems: ev.items as PRItem[],
        prFixing: (ev.fixing as PRFix[] | undefined) ?? snap.prFixing,
      };
    case "update":
      return { ...snap, update: ev.update as UpdateNotice | null };
    case "reset":
    case "item":
    case "chunk": {
      const id = ev.session as string;
      const held = snap.held[id];
      if (!snap.transcripts[id]) {
        if (!held) return snap; // not open in this tab; fetched in full when opened
        return { ...snap, held: { ...snap.held, [id]: [...held, ev as ConversationEvent] } };
      }
      return applyInOrder(snap, id, [...(held ?? []), ev as ConversationEvent]);
    }
    case "closed": {
      const id = ev.session as string;
      const transcripts = { ...snap.transcripts };
      const seqs = { ...snap.seqs };
      const held = { ...snap.held };
      delete transcripts[id];
      delete seqs[id];
      delete held[id];
      const sessions = snap.sessions.filter((s) => s.id !== id);
      return { ...snap, sessions, transcripts, seqs, held };
    }
    case "session": {
      const s = ev.session as SessionSummary;
      const known = snap.sessions.some((x) => x.id === s.id);
      const sessions = known
        ? snap.sessions.map((x) => (x.id === s.id ? s : x))
        : [...snap.sessions, s];
      return { ...snap, sessions };
    }
  }
  return snap;
}

// applyInOrder applies the events that follow the conversation's last one,
// in seq order, drops those it already holds, and holds the rest until the
// events before them arrive.
function applyInOrder(snap: Snapshot, id: string, events: ConversationEvent[]): Snapshot {
  let next = snap;
  let last = snap.seqs[id] ?? 0;
  const rest: ConversationEvent[] = [];
  for (const ev of [...events].sort((a, b) => a.seq - b.seq)) {
    if (ev.seq <= last) continue;
    if (ev.seq === last + 1 && rest.length === 0) {
      next = applyConversation(next, ev);
      last = ev.seq;
    } else rest.push(ev);
  }
  const held = { ...next.held };
  if (rest.length > 0) held[id] = rest;
  else delete held[id];
  return { ...next, seqs: { ...next.seqs, [id]: last }, held };
}

// applyConversation folds a conversation event into an open conversation.
function applyConversation(snap: Snapshot, ev: ConversationEvent): Snapshot {
  const id = ev.session;
  // A reopened Session: the Agent replays its conversation from the start.
  if (ev.type === "reset") return { ...snap, transcripts: { ...snap.transcripts, [id]: [] } };
  const items = snap.transcripts[id];
  if (!items) return snap;
  const index = ev.index as number;
  const next = [...items];
  if (ev.type === "item") {
    next[index] = ev.item as Item;
  } else {
    const it = next[index];
    if (it && (it.type === "agent" || it.type === "user"))
      next[index] = { ...it, text: it.text + (ev.text as string) };
  }
  return { ...snap, transcripts: { ...snap.transcripts, [id]: next } };
}

const listGroup: Record<SessionState, number> = {
  waiting: 0,
  working: 1,
  starting: 1,
  idle: 2,
  exited: 3,
};

// byListOrder sorts Sessions like the server's list (internal/session):
// Waiting (longest waiting first), Working and Starting, Idle, Exited (most
// recent change first within each).
export function byListOrder(a: SessionSummary, b: SessionSummary): number {
  const g = listGroup[a.state] - listGroup[b.state];
  if (g !== 0) return g;
  const t = Date.parse(a.since) - Date.parse(b.since);
  return a.state === "waiting" ? t : -t;
}

// RailGroup is one group of the rail: the Sessions of one Feature, or the
// Loose Sessions.
export type RailGroup = {
  key: string; // differs between groups; the same for a group across snapshots
  project?: string; // the Feature's Project; none for Loose, which spans Projects
  feature?: string; // link.feature; none for Loose
  sessions: SessionSummary[]; // in byListOrder
  waiting: number; // how many of them are Waiting
};

// railGroups groups Sessions for the rail (#509): one group per Feature,
// and one, Loose, for the Sessions without a Feature. A group ranks as its
// most urgent Session does in byListOrder, Loose like any other. Two
// Projects can both have a Spec #12, so a Feature is its Project and its
// link.feature.
//
// TODO(#515): an Idea's Session without a Spec gets an Idea group, and
// Exited Sessions move to Finished; until then they are Loose or stay in
// their group.
export function railGroups(sessions: SessionSummary[]): RailGroup[] {
  const groups = new Map<string, RailGroup>();
  for (const s of [...sessions].sort(byListOrder)) {
    const feature = s.link?.feature;
    const key = feature === undefined ? "loose" : `feature\n${s.project}\n${feature}`;
    let g = groups.get(key);
    if (!g) {
      g = { key, sessions: [], waiting: 0 };
      if (feature !== undefined) Object.assign(g, { project: s.project, feature });
      groups.set(key, g);
    }
    g.sessions.push(s);
    if (s.state === "waiting") g.waiting++;
  }
  // The Sessions went in by list order, so a group's first one is its most
  // urgent, and a Map keeps the order its groups were first seen in: the
  // order of their most urgent Sessions.
  return [...groups.values()];
}

// railTitle is the title of a Session's row in the rail. A Loose Session
// shows its Purpose when it has one (#510): no group header says what it is
// for. A Feature's Session keeps its title, under the Feature's header.
export function railTitle(s: SessionSummary): string {
  return s.link === undefined && s.purpose ? s.purpose : s.title;
}

// projectName is the Project's name for path, or the folder name.
export function projectName(projects: Project[], path: string): string {
  return (
    projects.find((p) => p.path === path)?.name ?? path.split("/").filter(Boolean).pop() ?? path
  );
}

// tabID names this tab when it tells fh which Session it's looking at.
export const tabID = Math.random().toString(36).slice(2);

// shortcutLabel is how the switcher's shortcut is written on this computer.
export const shortcutLabel = /Mac|iPhone|iPad/.test(navigator.platform) ? "⌘K" : "Ctrl+K";
