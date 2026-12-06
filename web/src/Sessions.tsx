import { useEffect, useId, useRef, useState, type FormEvent, type ReactNode } from "react";
import { command, get } from "./api";
import { AttachFeature } from "./Attach";
import { BusyButton, useBusy } from "./Busy";
import { Highlighted, languageOfPath, unfence } from "./Code";
import { ChangeCounts, Diffs } from "./Diff";
import { LinkOrText } from "./LinkOrText";
import { AgentMarkdown } from "./Markdown";
import { optionIds } from "./optionIds";
import { PRPart, useFixing } from "./PR";
import { PurposeLine } from "./Purpose";
import { MergeButton } from "./Merge";
import {
  loadedConversation,
  loadingConversation,
  projectName,
  railGroups,
  railTitle,
  stopLoadingConversation,
  tabID,
} from "./events";
import { AgentChip, stateNames } from "./Chips";
import { navigate, projectKey } from "./navigation";
import { useConfirm } from "./Confirm";
import { PRItems } from "./PRItems";
import { StopPoints, awaitingUser } from "./StopPoints";
import { Acts, InboxVisit, JustNow, useAnswered, type Answering } from "./Answered";
import type {
  AutopilotStatus,
  Command,
  InboxItem,
  Item,
  Link,
  PermissionRequest,
  PRItem,
  Project,
  RailGroup,
  Refused,
  SessionState,
  SessionSummary,
  Snapshot,
  Tool,
  Update,
  Usage,
  Worktree,
} from "./events";

// SessionList is the rail's Sessions section.
export function SessionList(props: {
  sessions: SessionSummary[];
  projects: Project[];
  current?: string;
  // The Feature whose page is shown: its header is marked.
  currentFeature?: { project?: string; id: string };
  // The Spec's title, once fh has read the Project's board.
  featureTitle: (project: string, feature: string) => string | undefined;
  onOpen: (id: string) => void;
  onOpenFeature: (project: string, feature: string) => void;
  onNew: () => void;
}) {
  const groups = railGroups(props.sessions);
  const nested = agentWorktreesBySession(
    groups.flatMap((g) => g.sessions),
    props.projects,
  );
  return (
    <section aria-label="Sessions">
      <h3>Sessions</h3>
      <button className="addp" type="button" onClick={props.onNew}>
        + New Session
      </button>
      {props.sessions.length === 0 && <p className="empty">No Sessions yet.</p>}
      {groups.map((g) => (
        <RailGroupView
          key={g.key}
          group={g}
          title={g.feature === undefined ? undefined : props.featureTitle(g.project!, g.feature)}
          current={
            g.feature !== undefined &&
            props.currentFeature?.id === g.feature &&
            props.currentFeature.project === g.project
          }
          onOpen={() => props.onOpenFeature(g.project!, g.feature!)}
        >
          {g.sessions.map((s) => (
            <li key={s.id} className="fam">
              <button
                type="button"
                className={`srow ${s.state}`}
                aria-current={s.id === props.current}
                onClick={() => props.onOpen(s.id)}
              >
                <span className={`dot ${s.state}`} aria-hidden="true" />
                <span className="t">{railTitle(s)}</span>
                <StateBadge state={s.state} />
                <span className="s">
                  {projectName(props.projects, s.project)} ·{" "}
                  <AgentChip id={s.agent} name={s.agentName} />
                  {s.autoApprove && " · auto-approve"}
                  {s.state === "exited" && s.reason && ` · ${s.reason}`}
                </span>
              </button>
              {nested.has(s.id) && (
                <ul className="kids">
                  <AgentWorktrees session={s} worktrees={nested.get(s.id)!} />
                </ul>
              )}
            </li>
          ))}
        </RailGroupView>
      ))}
    </section>
  );
}

// RailGroupView is one group of the rail: a header, then its Sessions. A
// Feature's header shows the Spec's number and, once fh has read the
// Project's board, its title (on a local markdown tracker the title alone,
// or the Spec's folder name until then); a click opens the Feature's page.
// Loose has no page, so its header is text.
function RailGroupView({
  group,
  title,
  current,
  onOpen,
  children,
}: {
  group: RailGroup;
  title?: string;
  current: boolean;
  onOpen: () => void;
  children: ReactNode;
}) {
  const id = useId();
  const n = group.sessions.length;
  const numbered = group.feature !== undefined && /^\d+$/.test(group.feature);
  const name =
    group.feature === undefined
      ? "Loose"
      : numbered
        ? `#${group.feature}${title ? ` ${title}` : ""}`
        : (title ?? group.feature);
  const head = (
    <>
      <span className="n">{name}</span>
      <small>
        {n} {n === 1 ? "Session" : "Sessions"} · {group.waiting} waiting
      </small>
    </>
  );
  return (
    <div className="rgroup" role="group" aria-labelledby={id}>
      {group.feature === undefined ? (
        <div className="rhead" id={id}>
          {head}
        </div>
      ) : (
        <button type="button" className="rhead" id={id} aria-current={current} onClick={onOpen}>
          {head}
        </button>
      )}
      <ul className="slist">{children}</ul>
    </div>
  );
}

// agentWorktreesBySession maps a Session id to the Agent worktrees inside
// its Worktree (Worktree.inside, ADR 0019). When an Exited Session and a
// new one share the Worktree, they go under the first in list order only,
// so the rail doesn't list them twice.
function agentWorktreesBySession(
  sorted: SessionSummary[],
  projects: Project[],
): Map<string, Worktree[]> {
  const byHolder = new Map<string, Worktree[]>();
  for (const p of projects) {
    for (const w of p.worktrees) {
      if (!w.inside) continue;
      const key = `${p.path}\n${w.inside}`;
      byHolder.set(key, [...(byHolder.get(key) ?? []), w]);
    }
  }
  const out = new Map<string, Worktree[]>();
  for (const s of sorted) {
    const key = `${s.project}\n${s.worktree}`;
    const list = byHolder.get(key);
    if (list) {
      out.set(s.id, list);
      byHolder.delete(key);
    }
  }
  return out;
}

// AgentWorktrees is the collapsed row under a Session for the Agent
// worktrees its Agent made inside its Worktree, such as Claude Code's
// .claude/worktrees/agent-*. They are listed only: fh offers no Start, Stop
// or Remove on them (GLOSSARY: Worktree).
function AgentWorktrees({
  session,
  worktrees,
}: {
  session: SessionSummary;
  worktrees: Worktree[];
}) {
  const [open, setOpen] = useState(false);
  const id = useId();
  const n = worktrees.length;
  // Where they sit, relative to the Session's Worktree, when they share one
  // folder, as they do for Claude Code.
  const folders = new Set(worktrees.map((w) => dirname(w.path)));
  const where =
    folders.size === 1 && dirname(worktrees[0].path).startsWith(`${session.worktree}/`)
      ? `${basename(session.worktree)}/${dirname(worktrees[0].path).slice(session.worktree.length + 1)}`
      : basename(session.worktree);
  return (
    <li className="awt">
      <button
        type="button"
        className="awt-tog"
        aria-expanded={open}
        aria-controls={open ? id : undefined}
        onClick={() => setOpen(!open)}
      >
        <span className="caret" aria-hidden="true">
          ▸
        </span>
        <b>
          {n} Agent {n === 1 ? "worktree" : "worktrees"}
        </b>
        <span>from {session.agentName}</span>
      </button>
      {open && (
        <div id={id}>
          <ul className="awt-list" aria-label={`Agent worktrees of ${session.title}`}>
            {worktrees.map((w) => (
              <li key={w.path} title={w.path}>
                <i aria-hidden="true" />
                <span>{basename(w.path)}</span>
                <span className="tag">read-only</span>
              </li>
            ))}
          </ul>
          <p className="awt-note">
            In <span className="mono">{where}</span>. {session.agentName} made them; fh offers no
            Start, Stop or Remove.
          </p>
        </div>
      )}
    </li>
  );
}

function dirname(path: string): string {
  return path.slice(0, Math.max(0, path.lastIndexOf("/")));
}

// linkText names a Session's Feature and Ticket the way its tracker does:
// "Ticket #42 of Spec #1" on GitHub, whose Specs are numbered, or "Ticket
// 01 of Spec login" for a local .scratch folder.
function linkText(l: Link): string {
  const hash = /^\d+$/.test(l.feature) ? "#" : "";
  const spec = `Spec ${hash}${l.feature}`;
  return l.ticket ? `Ticket ${hash}${l.ticket} of ${spec}` : spec;
}

function StateBadge({ state }: { state: SessionState }) {
  return <span className={`state ${state}`}>{stateNames[state]}</span>;
}

type AgentInfo = {
  id: string;
  name: string;
  missing?: string;
  // With ?skill= (see StartFrom):
  skill?: string; // the slash command, e.g. "/mattpocock-skills:implement"
  noSkill?: string; // why the Agent can't run the skill
  commandsUnknown?: boolean; // none of its Sessions reported its commands yet
};

// StartFrom is a board button's Session: which skill it runs, on what, and
// where. The New Session dialog opens prefilled with it (#13).
export type StartFrom = {
  title: string; // the dialog's heading, e.g. "Start Session on #42"
  project: string;
  branch?: string; // a new Worktree on this branch…
  worktree?: string; // …or this existing one (the main tree)
  skill: string; // the skill's name, resolved per Agent, e.g. "implement"
  ref?: string; // what the skill works on, e.g. "#42"
  note?: string; // added after ref, e.g. which branch to integrate on
  link?: Link;
  // idea: Grill new idea. The dialog asks for the Idea's name instead of a
  // Worktree; fh gives it a new Worktree on idea/<name> (#14).
  idea?: boolean;
};

// Agents whose unknown commands were already pointed out in this tab: the
// warning shows once per Agent (spec #1, skill resolution).
const warnedUnknown = new Set<string>();

function startPrompt(from: StartFrom, a: AgentInfo | undefined): string {
  const cmd = a?.skill ?? `/${from.skill}`;
  const text = [cmd, from.ref, from.note].filter(Boolean).join(" ");
  return from.ref ? text : `${text} `;
}

// NewSession is the New Session dialog: Project, a new or free Worktree,
// Agent and an optional starting prompt. Choices that can't be used are
// shown disabled with the reason, so the rules are visible, not surprising.
// With from, it is a board button's Start dialog: prefilled, and Agents
// that don't have the skill are disabled.
export function NewSession(props: {
  projects: Project[];
  sessions: SessionSummary[];
  from?: StartFrom;
  onStarted: (id: string) => void;
  onCancel: () => void;
}) {
  const { from } = props;
  const usable = props.projects.filter((p) => !p.missing);
  const [project, setProject] = useState(from?.project ?? usable[0]?.path ?? "");
  // The prefilled Worktree (the main tree) may already have a live Session;
  // then the dialog offers a new Worktree instead, and says why.
  const [prefillBusy] = useState(
    () =>
      !!from?.worktree &&
      props.sessions.some((s) => s.worktree === from.worktree && s.state !== "exited"),
  );
  const [worktree, setWorktree] = useState(prefillBusy ? "" : (from?.worktree ?? "")); // "" means a new Worktree
  const [branch, setBranch] = useState(from?.branch ?? "");
  const [ideaName, setIdeaName] = useState("");
  const [agents, setAgents] = useState<AgentInfo[]>([]);
  const [agent, setAgent] = useState("");
  const [prompt, setPrompt] = useState("");
  const [autoApprove, setAutoApprove] = useState(false);
  const [error, setError] = useState("");
  // Agents already warned about before this dialog opened.
  const [alreadyWarned] = useState(() => new Set(warnedUnknown));

  useEffect(() => {
    const url = from ? `/api/agents?skill=${encodeURIComponent(from.skill)}` : "/api/agents";
    // get never rejects: a failure resolves to undefined, shown as no Agents.
    void get<AgentInfo[]>(url).then((list) => {
      const all = list ?? [];
      const first = all.find((a) => !a.missing && !a.noSkill);
      setAgents(all);
      setAgent(first?.id ?? "");
      if (from) {
        setPrompt(startPrompt(from, first));
        // Only Agents that show the warning: a missing CLI hides it.
        all.filter((a) => a.commandsUnknown && !a.missing).forEach((a) => warnedUnknown.add(a.id));
      }
    });
  }, [from]);

  const chooseAgent = (id: string) => {
    // A board prompt follows the Agent, since each names the skill its own
    // way, unless you've changed it.
    if (from) {
      const before = startPrompt(
        from,
        agents.find((a) => a.id === agent),
      );
      if (prompt === before)
        setPrompt(
          startPrompt(
            from,
            agents.find((a) => a.id === id),
          ),
        );
    }
    setAgent(id);
  };

  const p = usable.find((x) => x.path === project);
  const reason = (w: Worktree): string => {
    if (w.agent) return "Agent worktree: fh never starts Sessions in it";
    if (w.missing) return "folder not found";
    if (props.sessions.some((s) => s.worktree === w.path)) return "already has a Session";
    return "";
  };

  const [busy, run] = useBusy();
  const submit = async (e: FormEvent) => {
    e.preventDefault();
    const req: Record<string, unknown> = { project, agent, prompt, autoApprove, link: from?.link };
    if (from?.idea) req.idea = ideaName.trim();
    else if (worktree) req.worktree = worktree;
    else req.branch = branch.trim();
    // fh makes the Worktree and reads the Project again before it answers.
    const r = await run("start", () => command("/api/sessions", req));
    if (!r) return;
    if (!r.ok) {
      setError(r.error);
      return;
    }
    props.onStarted((r.body as SessionSummary).id);
  };

  if (usable.length === 0) {
    return (
      <div className="panel">
        <h2>New Session</h2>
        <p>Add a Project first, with + Add Project in the left rail.</p>
      </div>
    );
  }
  return (
    <form
      className="panel newsession"
      onSubmit={(e) => void submit(e)}
      aria-label={from?.title ?? "New Session"}
    >
      <h2>{from?.title ?? "New Session"}</h2>
      <label>
        Project
        <select
          value={project}
          // A board button's Session belongs to its Project's Feature.
          disabled={!!from}
          onChange={(e) => {
            setProject(e.target.value);
            setWorktree("");
          }}
        >
          {usable.map((x) => (
            <option key={x.path} value={x.path}>
              {x.name}
            </option>
          ))}
        </select>
      </label>
      {from?.idea ? (
        <label>
          Idea name
          <input
            value={ideaName}
            onChange={(e) => setIdeaName(e.target.value)}
            placeholder="Dark mode"
          />
          <span className="why">It gets its own Worktree on a new idea/… branch.</span>
        </label>
      ) : (
        <fieldset className="radios stack">
          <legend>Worktree</legend>
          {prefillBusy && (
            <p className="why">
              The main tree already has a Session, so this one needs a new Worktree: name its
              branch.
            </p>
          )}
          <label>
            <input type="radio" checked={worktree === ""} onChange={() => setWorktree("")} />
            New Worktree on branch
            <input
              value={branch}
              onChange={(e) => setBranch(e.target.value)}
              onFocus={() => setWorktree("")}
              placeholder="feature/login"
              aria-label="New branch name"
            />
          </label>
          {p?.worktrees.map((w) => {
            const why = reason(w);
            return (
              <label key={w.path} className={why ? "dis" : undefined}>
                <input
                  type="radio"
                  disabled={why !== ""}
                  checked={worktree === w.path}
                  onChange={() => setWorktree(w.path)}
                />
                <code>{w.branch || "(detached)"}</code>
                {w.main && <span className="tag">main tree</span>}
                {why && <span className="why">{why}</span>}
              </label>
            );
          })}
        </fieldset>
      )}
      <fieldset className="radios">
        <legend>Agent</legend>
        {agents.map((a) => {
          const why = a.missing ?? a.noSkill ?? "";
          return (
            <label key={a.id} className={why ? "dis" : undefined}>
              <input
                type="radio"
                disabled={why !== ""}
                checked={agent === a.id}
                onChange={() => chooseAgent(a.id)}
              />
              {a.name}
              {why && <span className="why">{why}</span>}
              {!why && a.commandsUnknown && !alreadyWarned.has(a.id) && (
                <span className="why">
                  fh doesn't know {a.name}'s slash commands yet, so it can't tell whether{" "}
                  <code>/{from?.skill}</code> is installed. Start any Session of {a.name} once so fh
                  learns them
                </span>
              )}
            </label>
          );
        })}
      </fieldset>
      <label className="choice">
        <input
          type="checkbox"
          checked={autoApprove}
          onChange={(e) => setAutoApprove(e.target.checked)}
        />
        Auto-approve: the Agent decides by itself what is safe to do, and asks less
      </label>
      <label>
        Starting prompt (optional)
        <textarea value={prompt} onChange={(e) => setPrompt(e.target.value)} rows={3} />
      </label>
      {error && (
        <p className="error" role="alert">
          {error}
        </p>
      )}
      <div className="row">
        <BusyButton
          className="btn primary"
          type="submit"
          busy={busy === "start"}
          during="Starting…"
          disabled={!agent || (from?.idea ? !ideaName.trim() : !worktree && !branch.trim())}
        >
          Start Session
        </BusyButton>
        <button className="btn" type="button" disabled={busy !== ""} onClick={props.onCancel}>
          Cancel
        </button>
      </div>
    </form>
  );
}

// Conversation shows one Session: its messages, tool calls and notices,
// and the composer. While the Session is Starting, Working or Waiting on a
// permission request, a message becomes the Queued message (#93), sent once
// the turn ends. Cancel sits next to Queue once the Agent is ready.
export function Conversation(props: {
  session: SessionSummary;
  snapshot: Snapshot;
  update: Update;
}) {
  const { session, update } = props;
  const items = props.snapshot.transcripts[session.id];
  const [text, setText] = useState("");
  const [error, setError] = useState("");
  const end = useRef<HTMLDivElement>(null);

  // Fetch the whole conversation once per open, and again after a
  // reconnect (a new epoch); events keep it current. A fetch that fails is
  // tried again; one that a newer fetch replaced is ignored.
  const epoch = props.snapshot.epoch;
  useEffect(() => {
    if (items) return;
    const id = session.id;
    let live = true;
    let retry: number | undefined;
    const load = () => {
      void get<{ transcript: Item[]; seq: number }>(`/api/sessions/${id}`).then((d) => {
        if (!live) return;
        if (d) update((snap) => loadedConversation(snap, id, d.transcript, d.seq));
        else retry = window.setTimeout(load, 1000);
      });
    };
    update((snap) => loadingConversation(snap, id));
    load();
    return () => {
      live = false;
      window.clearTimeout(retry);
      update((snap) => stopLoadingConversation(snap, id));
    };
  }, [session.id, items, epoch, update]);

  // You're looking at this Session while its conversation is open in a
  // visible tab. Tell fh now, every 15 s (fh forgets a tab after 30 s, so a
  // closed tab stops counting), and when that stops; a turn that ends while
  // you look then never waits for you.
  useEffect(() => {
    const say = (viewing: boolean) =>
      // A lost update only means a turn waits until the next one.
      void command(`/api/sessions/${session.id}/viewing`, { tab: tabID, viewing });
    const update = () => say(document.visibilityState === "visible");
    update();
    const timer = window.setInterval(() => {
      if (document.visibilityState === "visible") say(true);
    }, 15_000);
    document.addEventListener("visibilitychange", update);
    return () => {
      window.clearInterval(timer);
      document.removeEventListener("visibilitychange", update);
      say(false);
    };
  }, [session.id]);

  // A statement body on purpose: scrollIntoView returns a Promise in current
  // Chromium, and an effect must return nothing or a cleanup function.
  useEffect(() => {
    end.current?.scrollIntoView({ block: "end" });
  }, [items?.length]);

  // Tied to the Session: if another Session is shown while fh asks, the
  // question goes away with the one it was about.
  const [ask, confirmDialog] = useConfirm(session.id);
  // Named with the Session's ID: this component stays when another Session
  // is shown, and that one's buttons must not spin for this one's command.
  const [busy, run] = useBusy();
  const reopen = async () => {
    const r = await run(`reopen ${session.id}`, () =>
      command(`/api/sessions/${session.id}/reopen`),
    );
    if (r) setError(r.ok ? "" : r.error);
  };
  const close = async () => {
    const live = session.state !== "exited";
    // A live Session's Agent is stopped by Close (#1, story 57): ask first.
    if (
      live &&
      !(await ask({
        title: `Close “${session.title}”?`,
        body: (
          <>
            {session.agentName} is stopped first. The Worktree{" "}
            <span className="mono">{session.worktree}</span> and its commits stay;{" "}
            {session.agentName} keeps its own history.
          </>
        ),
        action: "Close Session",
      }))
    )
      return;
    // fh waits up to 3 s for the Agent to stop before it answers.
    const r = await run(`close ${session.id}`, () =>
      command(`/api/sessions/${session.id}/close`, { confirm: live }),
    );
    if (r) setError(r.ok ? "" : r.error);
    // A Feature's Session is gone: its Feature's page shows what is left
    // to do there. It replaces the Session's Address, which now names
    // nothing, so Back goes to the screen before the Session.
    if (r?.ok && session.link) {
      navigate(
        {
          view: "factory",
          project: projectKey(props.snapshot.projects, session.project),
          feature: session.link.feature,
        },
        { replace: true },
      );
    }
  };

  // With scope_check on, fh checks the message before it answers (#574),
  // which takes seconds: the button spins meanwhile. A message it holds
  // back leaves the composer too; it shows as the refused message. Only
  // the sent text leaves: what was typed during the check stays.
  const send = async (e: FormEvent) => {
    e.preventDefault();
    const sent = text;
    const r = await run(`send ${session.id}`, () =>
      command(`/api/sessions/${session.id}/prompt`, { text: sent }),
    );
    if (!r) return;
    if (r.ok) setText((t) => withoutSent(t, sent));
    setError(r.ok ? "" : r.error);
  };
  // Dismiss on the refused message puts its text back after what the
  // composer holds.
  const takeBackRefused = (back: string) => setText((t) => joinMessages(t, back));

  // Edit takes the Queued message (and any unsent text) back from fh into
  // the composer, after what is already typed.
  const takeBack = async () => {
    const r = await command(`/api/sessions/${session.id}/queued`, { action: "edit" });
    if (!r.ok) return setError(r.error);
    const back = (r.body as { text?: string } | undefined)?.text;
    if (back) setText((t) => joinMessages(t, back));
  };
  const actOnQueued = async (action: "remove" | "send-now") => {
    const r = await command(`/api/sessions/${session.id}/queued`, { action });
    setError(r.ok ? "" : r.error);
  };
  // A Queued message the turn couldn't send (cancel, error, exit) comes back
  // into the composer, so it's never lost; then fh forgets it. backFromFh
  // is what this tab took, until fh has forgotten it: the same text can
  // come back again later.
  const [backFromFh, setBackFromFh] = useState("");
  if (session.unsent && session.unsent !== backFromFh) {
    setBackFromFh(session.unsent);
    const back = session.unsent;
    setText((t) => joinMessages(t, back));
  } else if (!session.unsent && backFromFh) {
    setBackFromFh("");
  }
  useEffect(() => {
    // A lost clear only means the text comes back again on the next load.
    if (session.unsent)
      void command(`/api/sessions/${session.id}/queued`, { action: "clear-unsent" });
  }, [session.id, session.unsent]);

  // A message sent now becomes the Queued message.
  const queues =
    session.state === "starting" ||
    session.state === "working" ||
    (session.state === "waiting" && session.waiting !== "turn");
  const canSend = session.state !== "exited" && text.trim() !== "";

  // The "/" list: shown while the composer holds only "/" and a partial
  // command name.
  const [pick, setPick] = useState(0);
  const [slashOff, setSlashOff] = useState(false); // Escape hides it until the text changes
  const matches = slashMatches(session.commands ?? [], text);
  const showSlash = !slashOff && matches.length > 0;
  // The Agent can shorten its command list while the list shows; the pick
  // then falls on the last command left.
  const picked = Math.min(pick, matches.length - 1);
  // Option ids let the textarea name the picked option in
  // aria-activedescendant, so a screen reader hears it while focus stays in
  // the textarea.
  const slashId = useId();
  const slashIds = optionIds(
    slashId,
    matches.map((c) => c.name),
  );
  const choose = (c: Command) => {
    setText(`/${c.name} `);
    setPick(0);
  };
  const change = (t: string) => {
    setText(t);
    setPick(0);
    setSlashOff(false);
  };
  const setting = async (path: string, body: Record<string, string>) => {
    const r = await command(`/api/sessions/${session.id}/${path}`, body);
    setError(r.ok ? "" : r.error);
  };

  return (
    <section className="conversation" aria-label={`Session ${session.title}`}>
      <header className="mhead">
        <h2>{session.title}</h2>
        <AgentChip id={session.agent} name={session.agentName} />
        <StateBadge state={session.state} />
        {session.autoApprove && <span className="tag">auto-approve</span>}
        <BusyButton
          className="btn small close"
          busy={busy === `close ${session.id}`}
          during="Closing…"
          onClick={() => void close()}
        >
          Close
        </BusyButton>
        <PurposeLine key={session.id} session={session} />
        <span className="crumb" title={session.worktree}>
          {session.worktree}
          {session.idea && ` · Idea "${session.idea}"`}
          {session.link &&
            (session.idea
              ? ` → ${linkText(session.link)}`
              : ` · ${session.link.attached ? "attached to" : "started from"} ${linkText(session.link)}`)}
        </span>
        {/* Its own key: PurposeLine, a sibling, has key={session.id}. */}
        <AttachFeature key={`attach ${session.id}`} session={session} />
        <BranchLine
          project={session.project}
          worktree={props.snapshot.projects
            .flatMap((p) => p.worktrees)
            .find((w) => w.path === session.worktree)}
        />
        <SessionSettings session={session} onSet={(p, b) => void setting(p, b)} />
      </header>
      <div className="items">
        {(items ?? []).map((it, i) => (
          <ItemView key={i} item={it} session={session.id} />
        ))}
        {session.state === "exited" && (
          <div className="notice bad" role="status">
            Exited: {session.reason}
            {session.login && (
              <p>
                Log in from a terminal, then start a new Session: <code>{session.login}</code>
              </p>
            )}
            {session.stderr && session.stderr.length > 0 && <pre>{session.stderr.join("\n")}</pre>}
            {session.folderGone && <p>Can't reopen: the Worktree's folder is gone.</p>}
            {session.canReopen && (
              <p>
                <BusyButton
                  className="btn primary"
                  busy={busy === `reopen ${session.id}`}
                  during="Reopening…"
                  onClick={() => void reopen()}
                >
                  Reopen
                </BusyButton>{" "}
                restarts the Agent and loads this conversation again.
              </p>
            )}
          </div>
        )}
        {session.queued && (
          <div className="queued" role="status" aria-label="Queued message">
            <span className="why">Queued, sends when the turn ends</span>
            <p>{session.queued}</p>
            <div className="row">
              <button className="btn small" type="button" onClick={() => void takeBack()}>
                Edit
              </button>
              <button
                className="btn small"
                type="button"
                onClick={() => void actOnQueued("remove")}
              >
                Remove
              </button>
              {session.state !== "starting" && (
                <button
                  className="btn small"
                  type="button"
                  onClick={() => void actOnQueued("send-now")}
                >
                  Send now
                </button>
              )}
            </div>
          </div>
        )}
        {session.refused && (
          <RefusedMessage
            key={session.refused.id}
            session={session.id}
            refused={session.refused}
            onDismissed={takeBackRefused}
            onError={setError}
          />
        )}
        <div ref={end} />
      </div>
      <form className="composer" onSubmit={(e) => void send(e)}>
        {showSlash && (
          <ul className="slash" role="listbox" aria-label="Slash commands">
            {matches.map((c, i) => (
              <li
                key={slashIds[i]}
                id={slashIds[i]}
                role="option"
                aria-selected={i === picked}
                // mousedown, not click: the textarea keeps focus.
                onMouseDown={(e) => {
                  e.preventDefault();
                  choose(c);
                }}
              >
                <code>/{c.name}</code>
                {c.hint && <span className="hint">{c.hint}</span>}
                {c.description && <span className="desc">{c.description}</span>}
              </li>
            ))}
          </ul>
        )}
        <textarea
          value={text}
          onChange={(e) => change(e.target.value)}
          placeholder={
            queues
              ? `${stateNames[session.state]}: a message waits until the turn ends`
              : session.state === "exited"
                ? stateNames[session.state]
                : `Message the Agent${session.commands?.length ? ", or / for its commands" : ""}`
          }
          aria-label="Message"
          aria-activedescendant={showSlash ? slashIds[picked] : undefined}
          rows={2}
          onKeyDown={(e) => {
            if (showSlash) {
              const n = matches.length;
              if (e.key === "ArrowDown" || e.key === "ArrowUp") {
                e.preventDefault();
                setPick((picked + (e.key === "ArrowDown" ? 1 : n - 1)) % n);
                return;
              }
              if (e.key === "Tab" || (e.key === "Enter" && !e.shiftKey)) {
                e.preventDefault();
                choose(matches[picked]);
                return;
              }
              if (e.key === "Escape") {
                setSlashOff(true);
                return;
              }
            }
            if (e.key === "Enter" && !e.shiftKey && canSend) {
              e.preventDefault();
              void send(e);
            }
          }}
        />
        <BusyButton
          className="btn primary"
          type="submit"
          busy={busy === `send ${session.id}`}
          during="Sending…"
          disabled={!canSend}
        >
          {queues ? "Queue" : "Send"}
        </BusyButton>
        {queues && session.state !== "starting" && (
          <button
            className="btn"
            type="button"
            onClick={() => void command(`/api/sessions/${session.id}/cancel`)}
          >
            Cancel
          </button>
        )}
      </form>
      {error && (
        <p className="error" role="alert">
          {error}
        </p>
      )}
      {confirmDialog}
    </section>
  );
}

// BranchLine is the Session header's branch and PR (#129): the branch
// links to GitHub once origin has it, then the branch's Pull request, or
// No PR yet. When fh can't know the PR, the PR part is left out.
function BranchLine({ worktree: w, project }: { worktree?: Worktree; project: string }) {
  const fixing = useFixing();
  if (!w?.branch) return null;
  return (
    <span className="crumb branchline">
      <LinkOrText url={w.url} title={w.url && `Branch ${w.branch} on GitHub`}>
        {w.branch}
        {w.url && " ↗"}
      </LinkOrText>
      {w.pr && (
        <>
          {" · "}
          <PRPart pr={w.pr} labelled fixing={fixing(project, w.pr.number)} />{" "}
          {/* The Worktree panel's Merge (#290); the panel itself is #127. */}
          <MergeButton project={project} pr={w.pr} label={`Merge #${w.pr.number}`} />
        </>
      )}
      {w.noPR && " · No PR yet"}
    </span>
  );
}

// RefusedMessage is a typed message the Scope check held back (#574): fh
// did not send it. Do it here sends it as typed (queued while a turn
// runs); Dismiss gives its text back to this tab's composer; Start as new
// Session starts a Loose Session with it as its first prompt (#576) and
// this tab shows that Session. With "with context" ticked, the old Session
// first writes a handoff note for the new one (#577); while fh waits for
// it, every tab says so and no button can be clicked. Every tab shows the
// message until one of them picks a button.
function RefusedMessage(props: {
  session: string;
  refused: Refused;
  onDismissed: (text: string) => void;
  onError: (error: string) => void;
}) {
  const { session, refused } = props;
  const [busy, run] = useBusy();
  const [withContext, setWithContext] = useState(false);
  const waiting = !!refused.writingNote;
  const act = async (action: "start-new-session" | "do-it-here" | "dismiss") => {
    const body =
      action === "start-new-session" && withContext
        ? { id: refused.id, action, withContext: true }
        : { id: refused.id, action };
    const r = await run(action, () => command(`/api/sessions/${session}/refused`, body));
    if (!r) return;
    if (!r.ok) return props.onError(r.error);
    props.onError("");
    if (action === "start-new-session") {
      navigate({ view: "sessions", session: (r.body as SessionSummary).id });
      return;
    }
    const back = (r.body as { text?: string } | undefined)?.text;
    if (action === "dismiss" && back) props.onDismissed(back);
  };
  return (
    <div className="refused" role="status" aria-label="Refused message">
      <span className="why">Not sent: outside this Session's Purpose</span>
      <p className="reason">{refused.reason}</p>
      <p className="text">{refused.text}</p>
      {waiting && (
        <p className="waitnote">
          <span className="bspin" aria-hidden="true" />
          Waiting for this Session's handoff note…
        </p>
      )}
      <div className="row">
        <BusyButton
          className="btn small primary"
          busy={busy === "start-new-session"}
          during={withContext ? "Writing note…" : "Starting…"}
          disabled={waiting || !!busy}
          onClick={() => void act("start-new-session")}
        >
          Start as new Session
        </BusyButton>
        <label className="withcontext">
          <input
            type="checkbox"
            checked={withContext}
            disabled={waiting || !!busy}
            onChange={(e) => setWithContext(e.target.checked)}
          />
          with context
        </label>
        <BusyButton
          className="btn small"
          busy={busy === "do-it-here"}
          during="Sending…"
          disabled={waiting || !!busy}
          onClick={() => void act("do-it-here")}
        >
          Do it here
        </BusyButton>
        <BusyButton
          className="btn small"
          busy={busy === "dismiss"}
          during="Dismissing…"
          disabled={waiting || !!busy}
          onClick={() => void act("dismiss")}
        >
          Dismiss
        </BusyButton>
      </div>
    </div>
  );
}

// joinMessages puts more after what the composer holds, a blank line apart,
// as fh joins a Queued message.
function joinMessages(held: string, more: string): string {
  return held.trim() ? `${held}\n\n${more}` : more;
}

// withoutSent is what the composer keeps once sent went out: the Scope
// check takes seconds, and the composer stays editable meanwhile. Text
// typed after sent stays; text that no longer starts with sent was
// rewritten and stays whole.
function withoutSent(held: string, sent: string): string {
  return held.startsWith(sent) ? held.slice(sent.length).trimStart() : held;
}

// slashMatches lists the commands for a composer holding "/" and a partial
// name. A plugin's "<plugin>:<skill>" also matches by its skill part, so
// "/tdd" finds "mattpocock-skills:tdd".
function slashMatches(commands: Command[], text: string): Command[] {
  const m = /^\/(\S*)$/.exec(text);
  if (!m) return [];
  const q = m[1].toLowerCase();
  return commands.filter((c) => {
    const name = c.name.toLowerCase();
    return name.startsWith(q) || name.split(":").pop()!.startsWith(q);
  });
}

// SessionSettings shows the Session's mode and config options (the model,
// say) where the Agent offers them, and its usage.
function SessionSettings(props: {
  session: SessionSummary;
  onSet: (path: string, body: Record<string, string>) => void;
}) {
  const { session: s, onSet } = props;
  // The Agent can only change them while it runs and its session exists.
  const off = s.state === "starting" || s.state === "exited";
  return (
    <div className="settings">
      {s.modes && s.modes.length > 0 && (
        <label>
          Mode
          <select
            value={s.mode ?? ""}
            disabled={off}
            onChange={(e) => onSet("mode", { mode: e.target.value })}
          >
            {s.modes.map((m) => (
              <option key={m.id} value={m.id}>
                {m.name}
              </option>
            ))}
          </select>
        </label>
      )}
      {s.options?.map((o) => (
        <label key={o.id}>
          {o.name}
          <select
            value={o.value}
            disabled={off}
            onChange={(e) => onSet("option", { option: o.id, value: e.target.value })}
          >
            {o.values.map((v) => (
              <option key={v.id} value={v.id}>
                {v.name}
              </option>
            ))}
          </select>
        </label>
      ))}
      {s.usage && <UsageView usage={s.usage} />}
    </div>
  );
}

function UsageView({ usage }: { usage: Usage }) {
  const pct = usage.size > 0 ? Math.round((usage.used / usage.size) * 100) : 0;
  return (
    <span className="usage" title={`${usage.used} of ${usage.size} tokens in context`}>
      context {tokens(usage.used)} / {tokens(usage.size)} ({pct}%)
      {usage.cost && ` · ${money(usage.cost.amount, usage.cost.currency)}`}
    </span>
  );
}

// tokens writes a token count short: 950, 53k, 1.2M.
function tokens(n: number): string {
  if (n >= 1_000_000) return `${(n / 1_000_000).toFixed(1)}M`;
  if (n >= 1000) return `${Math.round(n / 1000)}k`;
  return String(n);
}

// money writes an ISO 4217 amount as currency; ACP also allows other units,
// such as "credits", which are written after the number.
function money(amount: number, unit: string): string {
  if (/^[A-Z]{3}$/.test(unit)) {
    try {
      return new Intl.NumberFormat(undefined, { style: "currency", currency: unit }).format(amount);
    } catch {
      // An unknown code: fall through to the plain form.
    }
  }
  return `${amount} ${unit}`;
}

function ItemView({ item, session }: { item: Item; session: string }) {
  switch (item.type) {
    case "user":
      if (item.from === "fh")
        return (
          <div className="msg user fromfh">
            <span className="from">Sent by fh</span>
            {item.text}
          </div>
        );
      return <div className="msg user">{item.text}</div>;
    case "agent":
      return (
        <div className="msg agent">
          <AgentMarkdown text={item.text} />
        </div>
      );
    case "notice":
      return (
        <div className="notice" role="note">
          {item.text}
        </div>
      );
    case "tool":
      return <ToolCard tool={item.tool} session={session} />;
    case "permission":
      return <PermissionCard request={item.permission} />;
  }
}

const settledLabels: Record<PermissionRequest["status"], string> = {
  pending: "",
  allowed: "Allowed",
  denied: "Denied",
  always: "Always allowed",
  cancelled: "Cancelled", // with the turn, or withdrawn by the Agent
  exited: "Agent exited before you answered",
};

// PermissionCard is one permission request, in its Session and in the
// Inbox. Answering in either place answers the same request. In the Inbox,
// inbox keeps the answered card in place (#426): fh's request then reads
// pending until the Inbox drops it, so the label comes from the answer.
export function PermissionCard({
  request,
  showSession,
  inbox,
  marked,
}: {
  request: PermissionRequest;
  showSession?: () => void;
  inbox?: Answering;
  // marked: the Address named this card (/inbox?item=R), from an Autopilot
  // badge waiting on it (#561); it scrolls into view and flashes once.
  marked?: boolean;
}) {
  const [error, setError] = useState("");
  const [busy, run] = useBusy();
  const card = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (marked) card.current?.scrollIntoView({ block: "nearest" });
  }, [marked]);
  const answer = async (choice: "allow" | "deny" | "always") => {
    const send = () => command(`/api/inbox/${request.id}/answer`, { choice });
    const label = settledLabels[choiceStatus[choice]];
    const r = await run(choice, () =>
      inbox
        ? inbox.send(
            label,
            {
              mark: choice === "deny" ? "✕" : "✓",
              text: `${label}: ${request.title}`,
              what: `${request.sessionTitle} · ${basename(request.project)}`,
            },
            send,
          )
        : send(),
    );
    if (r) setError(r.ok ? "" : r.error);
  };
  // fh's answer, in the Session. In the Inbox, fh lists open requests only:
  // an answered one is kept by inbox and labelled from there.
  const settled = request.status !== "pending" ? settledLabels[request.status] : "";
  return (
    <div
      ref={card}
      className={`permcard ${inbox?.label ? "answered" : request.status}${marked ? " sw-flash" : ""}`}
      data-request={request.id}
      role="group"
      aria-label={`Permission: ${request.title}`}
    >
      <div className="permhead">
        <span className="kind">{request.kind || "tool"}</span>
        <strong>{request.title}</strong>
        {showSession && (
          <button type="button" className="link" onClick={showSession}>
            {request.sessionTitle} · {basename(request.project)}
          </button>
        )}
      </div>
      {request.command && <pre>{request.command}</pre>}
      {request.paths && request.paths.length > 0 && (
        <p className="paths">{request.paths.join(", ")}</p>
      )}
      {request.content && <pre>{request.content}</pre>}
      {request.diffs && request.diffs.length > 0 && (
        <Diffs files={request.diffs} session={request.session} item={request.id} />
      )}
      {settled ? (
        <p className="settled">{settled}</p>
      ) : (
        <Acts className="row" label={inbox?.label}>
          <BusyButton
            className="btn primary"
            busy={busy === "allow"}
            during="Allowing…"
            disabled={busy !== ""}
            onClick={() => void answer("allow")}
          >
            Allow
          </BusyButton>
          <BusyButton
            busy={busy === "deny"}
            during="Denying…"
            disabled={busy !== ""}
            onClick={() => void answer("deny")}
          >
            Deny
          </BusyButton>
          {request.always && (
            <BusyButton
              busy={busy === "always"}
              during="Allowing…"
              disabled={busy !== ""}
              onClick={() => void answer("always")}
            >
              Always allow
            </BusyButton>
          )}
        </Acts>
      )}
      {error && (
        <p className="error" role="alert">
          {error}
        </p>
      )}
    </div>
  );
}

const choiceStatus = { allow: "allowed", deny: "denied", always: "always" } as const;

// Inbox lists Autopilot's Stop points, then the PRs that wait for a merge,
// then every open Inbox item across Sessions, oldest first. An item the
// user answered stays in place until the user leaves the Inbox; then it is
// a line under Just now, at the bottom (#426).
export function Inbox(props: {
  inbox: InboxItem[];
  marked?: string; // the Inbox item the Address names (/inbox?item=R)
  autopilot: AutopilotStatus[];
  prItems: PRItem[];
  projects: Project[];
  sessions: SessionSummary[];
  onOpen: (session: string) => void;
  onOpenFeature: (project: string, feature: string) => void;
}) {
  // Autopilot's Stop points come first: each holds a whole Feature or Ticket.
  const stops = awaitingUser(props.autopilot).length;
  return (
    <section className="panel inbox" aria-label="Inbox">
      <h2>Inbox</h2>
      <InboxVisit>
        {props.inbox.length === 0 && stops === 0 && props.prItems.length === 0 && (
          <p className="empty">Nothing is waiting for your answer.</p>
        )}
        <StopPoints statuses={props.autopilot} sessions={props.sessions} onOpen={props.onOpen} />
        <PRItems
          items={props.prItems}
          projects={props.projects}
          sessions={props.sessions}
          onOpen={props.onOpen}
          onOpenFeature={props.onOpenFeature}
        />
        <Requests inbox={props.inbox} marked={props.marked} onOpen={props.onOpen} />
        <JustNow statuses={props.autopilot} />
      </InboxVisit>
    </section>
  );
}

// Requests draws the open Inbox items of the Sessions, each by its type.
// Each type brings its own card and its own answer route.
function Requests({
  inbox,
  marked,
  onOpen,
}: {
  inbox: InboxItem[];
  marked?: string;
  onOpen: (session: string) => void;
}) {
  const { shown, answering } = useAnswered(inbox, (item) => item.id);
  return (
    <>
      {shown.map(({ key, item }) => {
        switch (item.type) {
          case "permission":
            return (
              <PermissionCard
                key={key}
                request={item}
                showSession={() => onOpen(item.session)}
                inbox={answering(key)}
                marked={item.id === marked}
              />
            );
          default:
            return null;
        }
      })}
    </>
  );
}

function basename(path: string): string {
  return path.split("/").filter(Boolean).pop() ?? path;
}

// ToolCard is collapsed by default, so following the Agent isn't noisy. A
// failed call opens itself, to show why; an edit's summary shows +N −M.
function ToolCard({ tool, session }: { tool: Tool; session: string }) {
  // A read's text is the file, highlighted by its extension; a failed read's
  // text is an error message.
  const lang =
    tool.kind === "read" && tool.status !== "failed" ? languageOfPath(tool.paths?.[0]) : undefined;
  const readText = lang && tool.content ? unfence(tool.content) : undefined;
  const output = [readText === undefined && tool.content, tool.rawOutput]
    .filter(Boolean)
    .join("\n");
  const diffs = tool.diffs ?? [];
  return (
    <details className="toolcard" open={tool.status === "failed" || undefined}>
      <summary>
        <span className="kind">{tool.kind || "tool"}</span>
        <span className="title">{tool.title}</span>
        {diffs.length > 0 && <ChangeCounts files={diffs} />}
        <span className={`status ${tool.status}`}>{tool.status.replace("_", " ")}</span>
      </summary>
      {lang && readText !== undefined && (
        <pre>
          <code className={`language-${lang}`}>
            <Highlighted language={lang} text={readText} />
          </code>
        </pre>
      )}
      {output && <pre>{output}</pre>}
      {diffs.length > 0 && <Diffs files={diffs} session={session} item={tool.id} />}
      {readText === undefined && !output && diffs.length === 0 && (
        <p className="empty">No output yet.</p>
      )}
    </details>
  );
}
