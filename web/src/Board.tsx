import { Fragment, useEffect, useRef, useState, type ReactNode } from "react";
import { command } from "./api";
import { BusyButton, useBusy } from "./Busy";
import type { AutopilotStatus, Project } from "./events";
import { AutopilotBadge, AutopilotLive, goToSwitch, OutsideNow, showsBadge } from "./Autopilot";
import { FeatureFlow } from "./Flow";
import { PRPart, type PR } from "./PR";
import { MergeButton } from "./Merge";
import {
  CloseSpecButton,
  ReopenSpecButton,
  specName,
  useRetroComing,
  type SpecFeature,
} from "./SpecDialog";
import { LinkOrText } from "./LinkOrText";
import { failedNote, lastRead, type LastReads } from "./lastRead";
import { Missing } from "./Missing";
import { projectKey } from "./navigation";
import type { StartFrom } from "./Sessions";

// These types match internal/tracker. A url opens the item in its tracker;
// the server leaves it out where it can't build one (#86).
type Stage = "idea" | "spec" | "tickets" | "implementing" | "review" | "shipped";
type Blocker = { number: string; known: boolean; open: boolean; url?: string };
// Step is one row of the server's next-step rule (internal/tracker/next.go).
type Step = { skill: string; label: string; implements?: boolean };
type Ticket = {
  number: string;
  title: string;
  label: string;
  closed: boolean;
  blockers: Blocker[];
  stage: Stage;
  startable: boolean;
  branch: string; // Start Session's new Worktree
  ref: string; // how a skill prompt names it, e.g. "#42"
  url?: string;
  next?: Step; // offered only while startable
  prs: PR[]; // newest first; empty means No PR yet
};
type Feature = {
  id: string;
  title: string;
  closed: boolean;
  stage: Stage;
  note?: string;
  tickets: Ticket[];
  breakdown: Partial<Record<Stage, number>>;
  branch: string; // Implement spec's new Worktree
  ref: string;
  idea?: string; // the Idea it was linked from (#14)
  url?: string;
  next?: Step;
  approved?: boolean; // the Spec is labelled ready-for-agent
  roadmap?: string; // its Roadmap group: now, next or later (ADR 0005)
};

// A Ticket in one of these triage roles can be marked ready-for-agent.
const markable = ["needs-info", "needs-triage"];
// Idea matches internal/app's ideaView: an Idea without its Spec yet, and
// the Specs that appeared since it started.
type Idea = {
  session: string;
  name: string;
  suggest: { id: string; title: string; ref: string }[];
};
// Untriaged is an open issue the Software factory can't place
// (GLOSSARY.md), a row of the Needs triage group.
type Untriaged = {
  number?: string; // GitHub only
  ref: string; // "#42", or a local markdown file's path
  title: string;
  labels: string[];
  url?: string;
  note?: string; // e.g. a Ticket whose parent isn't on the board
};
export type BoardData = {
  tracker: string;
  note?: string;
  features: Feature[];
  ideas: Idea[];
  untriaged: Untriaged[]; // newest first
};

// A Needs triage group with more rows than this starts collapsed.
const triageOpenUpTo = 5;

const columns: { stage: Stage; name: string }[] = [
  { stage: "idea", name: "Idea" },
  { stage: "spec", name: "Spec" },
  { stage: "tickets", name: "Tickets" },
  { stage: "implementing", name: "Implementing" },
  { stage: "review", name: "Review" },
  { stage: "shipped", name: "Shipped" },
];
const stageName = Object.fromEntries(columns.map((c) => [c.stage, c.name])) as Record<
  Stage,
  string
>;

const refreshEvery = 60_000;
const lastProjectKey = "fh.board.project";

// boardProject is the Project the Software factory shows: the one last
// picked in its Project picker, or else the first Project. The Switcher
// finds that Project's Tickets (#195).
export function boardProject(projects: Project[]): Project | undefined {
  let stored = "";
  try {
    stored = localStorage.getItem(lastProjectKey) ?? "";
  } catch {
    // storage blocked: the first Project
  }
  return projects.find((p) => p.path === stored) ?? projects[0];
}

function mainTree(p: Project): string {
  return p.worktrees.find((w) => w.main)?.path ?? p.path;
}

// BoardFocus is what the board opens on: a Feature, as the Roadmap's Open
// asks; with ticket, also that Ticket's row (#195); or, with triage, the
// Ref of an Untriaged issue whose Needs triage row a Switcher pick marks
// (#254).
export type BoardFocus = { project: string; feature?: string; ticket?: string; triage?: string };

// Board is the Software factory: one Project's Features by Stage. It reads
// the board while it's shown, every 60 s and on Refresh; nothing is read
// for boards nobody looks at. The boards live in App (reads), so a Project's
// last board shows at once when you come back to it, while the next read
// runs (ADR 0015). Its buttons open the Start dialog (onStart).
// focus comes from the Address (navigation.ts): its Project, else the last
// picked one, and its Feature. Picking a Project or a Feature calls onShow,
// which changes the Address.
export function Board({
  projects,
  reads,
  autopilot,
  onStart,
  focus,
  onShow,
  onOpenSession,
}: {
  projects: Project[];
  reads: LastReads<BoardData>; // one entry per Project path
  autopilot: AutopilotStatus[];
  onStart: (from: StartFrom) => void;
  focus?: BoardFocus;
  onShow: (f: BoardFocus) => void;
  onOpenSession: (id: string) => void;
}) {
  const chosen = projects.find((p) => p.path === focus?.project) ?? boardProject(projects);
  const last = lastRead(reads, chosen?.path ?? "");
  const board = last.data;
  // Nothing kept yet and no read has failed: the first read still runs.
  const loading = !board && last.failedAt === undefined;
  const open = focus?.feature;
  // The Needs triage group's toggle; undefined until clicked, so its size
  // decides. Kept across board refreshes, not across reloads or Projects.
  const [triageOpen, setTriageOpen] = useState<boolean | undefined>();

  // Refresh bumps reloads to read again, past fh's GitHub cache; the ref
  // marks that next read alone, so later Project switches use the cache.
  const [reloads, setReloads] = useState(0);
  const refreshNext = useRef(false);

  // Keyed on the path, not the Project object: every projects event
  // brings new objects, and the board shouldn't be read again for those.
  const chosenPath = chosen?.path;
  const readBoard = reads.read;
  useEffect(() => {
    if (!chosenPath) return;
    const url = boardURL(chosenPath);
    const load = (refresh = false) =>
      void readBoard(chosenPath, refresh ? `${url}&refresh=1` : url);
    load(refreshNext.current);
    refreshNext.current = false;
    const timer = window.setInterval(() => {
      if (document.visibilityState === "visible") load();
    }, refreshEvery);
    return () => window.clearInterval(timer);
  }, [chosenPath, reloads, readBoard]);

  if (!chosen) {
    return (
      <div className="panel">
        <h2>Software factory</h2>
        <p>Add a Project first, with + Add Project in the left rail.</p>
      </div>
    );
  }
  const feature = board?.features.find((f) => f.id === open);
  return (
    <section className="board" aria-label="Software factory">
      <header className="board-head">
        <h2>Software factory</h2>
        <select
          aria-label="Project"
          value={chosen.path}
          onChange={(e) => {
            setTriageOpen(undefined);
            try {
              localStorage.setItem(lastProjectKey, e.target.value);
            } catch {
              // storage blocked: the choice just isn't remembered
            }
            onShow({ project: e.target.value });
          }}
        >
          {projects.map((p) => (
            <option key={p.path} value={p.path}>
              {p.name}
            </option>
          ))}
        </select>
        <button
          type="button"
          className="btn small"
          // Pulses while any read of this board runs: a poll, or Refresh.
          aria-busy={last.reading > 0}
          onClick={() => {
            refreshNext.current = true;
            setReloads((n) => n + 1);
          }}
        >
          Refresh
        </button>
        <button
          className="btn primary"
          type="button"
          onClick={() =>
            onStart({
              title: "Grill new idea",
              project: chosen.path,
              skill: "grill-with-docs",
              idea: true,
            })
          }
        >
          Grill new idea
        </button>
        {(board?.tracker === "github" || board?.tracker === "local") && (
          <button
            className="btn"
            type="button"
            onClick={() =>
              onStart({
                title: "Write spec",
                project: chosen.path,
                worktree: mainTree(chosen),
                skill: "to-spec",
              })
            }
          >
            Write spec
          </button>
        )}
      </header>
      {board?.note && (
        <p className="notice">
          {board.note}
          {board.tracker === "none" && (
            <>
              {" "}
              <button
                className="btn primary"
                type="button"
                onClick={() =>
                  onStart({
                    title: "Set up tracker",
                    project: chosen.path,
                    worktree: mainTree(chosen),
                    skill: "setup-matt-pocock-skills",
                  })
                }
              >
                Set up tracker
              </button>
            </>
          )}
        </p>
      )}
      {last.failedAt !== undefined && (
        <p className="notice bad">{failedNote("Couldn't read the board.", last)}</p>
      )}
      <div className="columns">
        {columns.map((c) => (
          <div key={c.stage} className="column" aria-label={c.name}>
            <h3>{c.name}</h3>
            {loading && <div className="skel" aria-hidden="true" />}
            {c.stage === "idea" && (
              <>
                {board && board.untriaged.length > 0 && (
                  <NeedsTriage
                    issues={board.untriaged}
                    open={
                      triageOpen ?? (!!focus?.triage || board.untriaged.length <= triageOpenUpTo)
                    }
                    focusRef={focus?.triage}
                    onToggle={(o) => setTriageOpen(o)}
                    onTriage={(u) =>
                      onStart({
                        title: `Triage ${u.ref}`,
                        project: chosen.path,
                        worktree: mainTree(chosen),
                        skill: "triage",
                        ref: u.ref,
                      })
                    }
                  />
                )}
                {board?.ideas.length === 0 && (
                  <p className="empty">No Ideas yet: start one with Grill new idea.</p>
                )}
                {board?.ideas.map((i) => (
                  <IdeaCard
                    key={i.session}
                    idea={i}
                    // Past fh's GitHub cache, as Refresh reads.
                    onLinked={() => readBoard(chosen.path, `${boardURL(chosen.path)}&refresh=1`)}
                  />
                ))}
              </>
            )}
            {board?.features
              .filter((f) => f.stage === c.stage)
              .map((f) => {
                const found = autopilot.find(
                  (x) => x.project === chosen.path && x.feature === f.id,
                );
                const ap = showsBadge(found) ? found : undefined;
                return (
                  <div key={f.id} className="fcard-wrap">
                    <button
                      type="button"
                      className="fcard"
                      data-ap={ap?.kind}
                      aria-pressed={f.id === open}
                      onClick={() =>
                        onShow({
                          project: chosen.path,
                          feature: f.id === open ? undefined : f.id,
                        })
                      }
                    >
                      <span className="t">{f.title}</span>
                      {ap && <AutopilotBadge status={ap} />}
                      {ap && <AutopilotLive status={ap} />}
                      {ap?.outsideNow && <OutsideNow />}
                      <span className="s">{breakdown(f)}</span>
                      {f.note && <span className="s note">{f.note}</span>}
                    </button>
                    {/* Outside the card's button: a button can't hold one. */}
                    {ap?.reason === "autopilot-off" && (
                      <button
                        type="button"
                        className="ap-offlink"
                        onClick={() => goToSwitch(chosen.path)}
                      >
                        Autopilot off for {chosen.name} · <u>Turn on</u>
                      </button>
                    )}
                  </div>
                );
              })}
          </div>
        ))}
      </div>
      {loading && (
        <p className="empty" role="status">
          Reading the Issue tracker…
        </p>
      )}
      {open && board && !feature && (
        <Missing
          title="Feature not found"
          text={`${chosen.name} has no Feature ${open}.`}
          back={`Back to the board of ${chosen.name}`}
          to={{ view: "factory", project: projectKey(projects, chosen.path) }}
        />
      )}
      {feature && (
        <FeatureDetail
          // A new highlighted Ticket starts the detail over, so its row
          // scrolls into view and glows again.
          key={`${feature.id}:${focus?.ticket ?? ""}`}
          feature={feature}
          project={chosen.path}
          projectName={chosen.name}
          start={(from) => onStart({ project: chosen.path, ...from })}
          mainTree={mainTree(chosen)}
          github={board?.tracker === "github"}
          autopilot={autopilot.find((x) => x.project === chosen.path && x.feature === feature.id)}
          // fh expired its cached read with the write: a plain read shows it.
          onWritten={() => readBoard(chosen.path, boardURL(chosen.path))}
          focusTicket={focus?.feature === feature.id ? focus.ticket : undefined}
          flow={
            <FeatureFlow
              project={chosen.path}
              feature={feature.id}
              title={feature.title}
              status={autopilot.find((x) => x.project === chosen.path && x.feature === feature.id)}
              boardKey={JSON.stringify([
                feature.stage,
                feature.closed,
                feature.approved,
                feature.tickets,
              ])}
              onOpenSession={onOpenSession}
            />
          }
        />
      )}
    </section>
  );
}

// IdeaCard is one Idea in the Idea column. Once a Spec appears that its
// grilling may have written, it offers to link it: one click (story 74).
// onLinked reads the board again; the button stays busy until that read
// ends, because only the new board takes the button away.
function IdeaCard({ idea, onLinked }: { idea: Idea; onLinked: () => Promise<unknown> }) {
  const [error, setError] = useState("");
  const [busy, run] = useBusy();
  const link = (spec: string) =>
    run(spec, async () => {
      const r = await command(`/api/sessions/${idea.session}/link-spec`, { spec });
      if (r.ok) await onLinked();
      else setError(r.error);
    });
  return (
    <div className="fcard">
      <span className="t">{idea.name}</span>
      {idea.suggest.length === 0 && <span className="s">grilling: no Spec yet</span>}
      {idea.suggest.map((s) => (
        <BusyButton
          key={s.id}
          className="btn small"
          busy={busy === s.id}
          during={`Linking ${s.ref}…`}
          disabled={busy !== ""}
          onClick={() => void link(s.id)}
        >
          Link {s.ref}: {s.title}
        </BusyButton>
      ))}
      {error && (
        <span className="s error" role="alert">
          {error}
        </span>
      )}
    </div>
  );
}

// NeedsTriage lists the Project's Untriaged issues at the top of the Idea
// column. Its count shows while it is collapsed. Triage is the user's to
// start: the button opens the Start dialog, and Autopilot never runs it.
function NeedsTriage({
  issues,
  open,
  focusRef,
  onToggle,
  onTriage,
}: {
  issues: Untriaged[];
  open: boolean;
  focusRef?: string; // the issue a Switcher pick landed on: its row glows
  onToggle: (open: boolean) => void;
  onTriage: (u: Untriaged) => void;
}) {
  const list = useRef<HTMLUListElement>(null);
  const hasFocusRow = issues.some((u) => u.ref === focusRef);
  useEffect(() => {
    if (hasFocusRow) list.current?.querySelector(".sw-flash")?.scrollIntoView({ block: "nearest" });
  }, [hasFocusRow]);
  return (
    <section className="triage" aria-label="Needs triage">
      <button
        type="button"
        className="triage-head"
        aria-expanded={open}
        onClick={() => onToggle(!open)}
      >
        <span className="caret" aria-hidden="true">
          {open ? "▾" : "▸"}
        </span>
        Needs triage <span className="count">{issues.length}</span>
      </button>
      {open && (
        <ul ref={list}>
          {issues.map((u) => (
            <li key={u.ref} className={u.ref === focusRef ? "sw-flash" : undefined}>
              <span className="num">
                <LinkOrText url={u.url}>{u.ref}</LinkOrText>
              </span>
              <span className="t">{u.title}</span>
              {u.labels.map((l) => (
                <span key={l} className="lbl">
                  {l}
                </span>
              ))}
              {u.note && <span className="s note">{u.note}</span>}
              <button className="btn small" type="button" onClick={() => onTriage(u)}>
                Triage
              </button>
            </li>
          ))}
        </ul>
      )}
    </section>
  );
}

// refList names Tickets as the page does: "#12, #13".
const refList = (tickets: Ticket[]) => tickets.map((t) => `#${t.number}`).join(", ");

function breakdown(f: Feature): string {
  if (f.tickets.length === 0) return "no Tickets yet";
  return [...columns]
    .reverse()
    .filter((c) => f.breakdown[c.stage])
    .map((c) => `${f.breakdown[c.stage]} ${c.name.toLowerCase()}`)
    .join(" · ");
}

// MarkReady is Mark ready-for-agent on a Spec or Ticket: fh writes the
// label itself (ADR 0008, #192). A failure shows gh's message beside it.
// onWritten reads the board again; the button stays busy until that read
// ends, because only the new board takes the button away.
function MarkReady({
  project,
  itemRef,
  onWritten,
}: {
  project: string;
  itemRef: string;
  onWritten: () => Promise<unknown>;
}) {
  const [busy, run] = useBusy();
  const [error, setError] = useState("");
  const mark = () =>
    run("mark", async () => {
      setError("");
      const r = await command("/api/tracker/mark-ready", { project, ref: itemRef });
      if (r.ok) await onWritten();
      else setError(r.error);
    });
  return (
    <>
      <BusyButton
        className="btn small"
        busy={busy !== ""}
        during="Marking…"
        onClick={() => void mark()}
      >
        Mark ready-for-agent
      </BusyButton>
      {error && (
        <span className="error" role="alert">
          {error}
        </span>
      )}
    </>
  );
}

function FeatureDetail({
  feature,
  project,
  projectName,
  start,
  mainTree,
  github,
  autopilot,
  onWritten,
  focusTicket,
  flow,
}: {
  feature: Feature;
  project: string;
  projectName: string;
  start: (from: Omit<StartFrom, "project">) => void;
  mainTree: string;
  github: boolean; // the tracker is GitHub: Reopen Spec is GitHub's only
  autopilot?: AutopilotStatus; // the Feature's Autopilot status
  onWritten: () => Promise<unknown>;
  focusTicket?: string; // the Ticket a Switcher pick landed on: its row glows
  flow: ReactNode; // the Feature's flow graph (Flow.tsx)
}) {
  // Bring the picked Ticket's row into view once, when it first shows;
  // the board's later reads leave the scroll alone.
  const tickets = useRef<HTMLUListElement>(null);
  const hasFocusRow = feature.tickets.some((t) => t.number === focusTicket);
  useEffect(() => {
    if (hasFocusRow) {
      tickets.current?.querySelector(".sw-flash")?.scrollIntoView({ block: "nearest" });
    }
  }, [hasFocusRow]);
  // A Spec is never Startable itself; it offers its Stage's next skill.
  const step = feature.next;
  const startStep = (s: Step) =>
    start({
      title: `${s.label}: ${feature.ref}`,
      skill: s.skill,
      ref: feature.ref,
      ...(s.implements
        ? {
            branch: feature.branch,
            note: `(use this Worktree's branch, ${feature.branch}, as the integration branch)`,
            link: { feature: feature.id, allTickets: true },
          }
        : { worktree: mainTree, link: { feature: feature.id } }),
    });
  // Close Spec answered that the retro is Autopilot's next step: until its
  // Session runs, a Start Retro here would start a second one.
  // That holds only while Autopilot can still start it: with Autopilot off
  // for the Project, the Feature out of Now, or a failed start, the page
  // offers Start Retro again.
  const retroComing =
    useRetroComing(project, feature.id) &&
    autopilot?.kind !== "off" &&
    autopilot?.kind !== "failed";
  const openTickets = feature.tickets.filter((t) => !t.closed);
  // Review with every Ticket closed: the next step is the user's Close
  // Spec, not a skill.
  const allClosed = !feature.closed && feature.tickets.length > 0 && openTickets.length === 0;
  const closedEarly = feature.closed && openTickets.length > 0;
  const name = specName(feature);
  const spec: SpecFeature = {
    id: feature.id,
    ref: feature.ref,
    title: feature.title,
    projectName,
    roadmap: feature.roadmap,
    backTo: columns.find((c) => openTickets.some((t) => t.stage === c.stage))?.name,
    tickets: feature.tickets.map((t) => ({
      number: t.number,
      title: t.title,
      closed: t.closed,
      stage: stageName[t.stage],
      merged: t.prs
        .filter((p) => p.state === "merged")
        .map((p) => p.number)
        .sort((a, b) => a - b),
    })),
  };
  // Autopilot's retro of this Feature: running now, or done. Done is
  // Autopilot's status only for a closed Spec whose retro turn ended.
  const retro =
    autopilot?.kind === "done" || (autopilot?.kind === "running" && autopilot.skill === step?.skill)
      ? autopilot.kind
      : "";
  return (
    <section className="fdetail" aria-label={`Feature ${feature.title}`}>
      <h3>{feature.title}</h3>
      <p className="crumb">
        Spec <LinkOrText url={feature.url}>{feature.ref}</LinkOrText> ·{" "}
        <span className={`stage ${feature.stage}`}>{stageName[feature.stage]}</span>
        {!feature.closed && feature.tickets.length > 0 && " (earliest open Ticket)"}
        {feature.idea && ` · from Idea "${feature.idea}"`}
      </p>
      {!feature.closed && !feature.approved && (
        <p>
          <MarkReady
            key={feature.id}
            project={project}
            itemRef={feature.ref}
            onWritten={onWritten}
          />
        </p>
      )}
      {step && !allClosed && !feature.closed && (
        <p>
          <button className="btn primary" type="button" onClick={() => startStep(step)}>
            {step.label}
          </button>
        </p>
      )}
      {closedEarly ? (
        <div className="callout warn">
          <span>
            <strong>
              {name} is closed, but {refList(openTickets)} {openTickets.length === 1 ? "is" : "are"}{" "}
              still open.
            </strong>{" "}
            The Feature counts as Shipped.{" "}
            {github
              ? `Reopen the Spec if ${refList(openTickets)} ${openTickets.length === 1 ? "is" : "are"} still wanted.`
              : `To reopen it, change the Status line of ${feature.ref}.`}
          </span>
          {github && (
            <div className="acts">
              <ReopenSpecButton project={project} feature={spec} onWritten={onWritten} />
            </div>
          )}
        </div>
      ) : allClosed ? (
        <div className="callout">
          <span>
            <strong>All Tickets are closed.</strong> Close {name} to mark this Feature Shipped. fh
            writes this to the tracker.
          </span>
          <div className="acts">
            <CloseSpecButton
              key={feature.id}
              project={project}
              feature={spec}
              onWritten={onWritten}
            />
          </div>
        </div>
      ) : feature.closed && step && (retro === "running" || (retroComing && retro !== "done")) ? (
        <div className="callout live">
          <span>
            <strong>Shipped.</strong> Autopilot {retro === "running" ? "runs" : "starts"}{" "}
            <b className="mono">/{step.skill}</b> for {feature.title}
            {retro === "running" ? "" : " next"}. Its follow-ups come back here as Ideas.
          </span>
        </div>
      ) : feature.closed && step && retro !== "done" ? (
        <div className="callout">
          <span>
            <strong>Shipped.</strong> Run a Retro to capture what to change next. Its follow-ups
            come back here as Ideas.
          </span>
          <div className="acts">
            <button className="btn primary" type="button" onClick={() => startStep(step)}>
              Start {step.label}
            </button>
          </div>
        </div>
      ) : null}
      {flow}
      {feature.tickets.length === 0 && <p className="empty">No Tickets yet.</p>}
      <ul className="ticketlist" ref={tickets}>
        {feature.tickets.map((t) => {
          // The Board offers a Ticket's next step only while it's Startable.
          const next = t.startable ? t.next : undefined;
          const open = t.prs.find((p) => p.state === "open");
          const cls = [t.closed && "closed", t.number === focusTicket && "sw-flash"].filter(
            Boolean,
          );
          return (
            <li key={t.number} className={cls.join(" ") || undefined}>
              <span className="num">
                <LinkOrText url={t.url}>#{t.number}</LinkOrText>
              </span>
              <span className="t">{t.title}</span>
              {t.label && <span className="lbl">{t.label}</span>}
              <span className={`stage ${t.stage}`}>{stageName[t.stage]}</span>
              {/* Startable is not a Stage: its own marker, beside the Stage. */}
              {t.startable && <span className="stage startable">Startable</span>}
              {next && (
                <button
                  className="btn small primary"
                  type="button"
                  onClick={() =>
                    start({
                      title: `${next.label} on ${t.ref}`,
                      branch: t.branch,
                      skill: next.skill,
                      ref: t.ref,
                      link: { feature: feature.id, ticket: t.number },
                    })
                  }
                >
                  {next.label}
                </button>
              )}
              {!t.closed && markable.includes(t.label) && (
                <MarkReady project={project} itemRef={t.ref} onWritten={onWritten} />
              )}
              <span className="prs">
                {t.prs.length === 0
                  ? "No PR yet"
                  : t.prs.map((p) => <PRPart key={p.number} pr={p} />)}
              </span>
              {/* Merge for the Ticket's Open PR, the newest one (#290). */}
              {open && (
                <MergeButton project={project} pr={open} onWritten={() => void onWritten()} />
              )}
              {t.blockers.some((b) => b.open) && (
                <span className="s">
                  blocked by {/* One element per blocker, so each number is its own link. */}
                  {t.blockers
                    .filter((b) => b.open)
                    .map((b, i) => (
                      <Fragment key={b.number}>
                        {i > 0 && ", "}
                        <LinkOrText url={b.url}>#{b.number}</LinkOrText>
                        {!b.known && " (unknown)"}
                      </Fragment>
                    ))}
                </span>
              )}
            </li>
          );
        })}
      </ul>
    </section>
  );
}

function boardURL(project: string): string {
  return `/api/board?project=${encodeURIComponent(project)}`;
}
