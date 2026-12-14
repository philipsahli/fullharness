import { useEffect, useRef, useState } from "react";
import { command } from "./api";
import { BusyButton, useBusy } from "./Busy";
import type { AutopilotStatus, Project } from "./events";
import { AutopilotBadge, AutopilotLive, goToSwitch, OutsideNow, showsBadge } from "./Autopilot";
import type { PR } from "./PR";
import { LinkOrText } from "./LinkOrText";
import { failedNote, lastRead, type LastReads } from "./lastRead";
import type { StartFrom } from "./Sessions";

// These types match internal/tracker. A url opens the item in its tracker;
// the server leaves it out where it can't build one (#86).
export type Stage = "idea" | "spec" | "tickets" | "implementing" | "review" | "shipped";
type Blocker = { number: string; known: boolean; open: boolean; url?: string };
// Step is one row of the server's next-step rule (internal/tracker/next.go).
export type Step = { skill: string; label: string; implements?: boolean };
export type Ticket = {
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
export type Feature = {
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

export const columns: { stage: Stage; name: string }[] = [
  { stage: "idea", name: "Idea" },
  { stage: "spec", name: "Spec" },
  { stage: "tickets", name: "Tickets" },
  { stage: "implementing", name: "Implementing" },
  { stage: "review", name: "Review" },
  { stage: "shipped", name: "Shipped" },
];
export const stageName = Object.fromEntries(columns.map((c) => [c.stage, c.name])) as Record<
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

export function mainTree(p: Project): string {
  return p.worktrees.find((w) => w.main)?.path ?? p.path;
}

// useBoardReads reads one Project's board into reads while a screen shows
// it: at once, every 60 s while the tab is visible, and on refresh, which
// reads past fh's GitHub cache. The Board and the Feature page both use it.
// readNow reads once more, for a button whose write changed the board.
export function useBoardReads(reads: LastReads<BoardData>, path: string | undefined) {
  // Refresh bumps reloads to read again, past fh's GitHub cache; the ref
  // marks that next read alone, so later Project switches use the cache.
  const [reloads, setReloads] = useState(0);
  const refreshNext = useRef(false);
  // Keyed on the path, not the Project object: every projects event
  // brings new objects, and the board shouldn't be read again for those.
  const readBoard = reads.read;
  useEffect(() => {
    if (!path) return;
    const url = boardURL(path);
    const load = (refresh = false) => void readBoard(path, refresh ? `${url}&refresh=1` : url);
    load(refreshNext.current);
    refreshNext.current = false;
    const timer = window.setInterval(() => {
      if (document.visibilityState === "visible") load();
    }, refreshEvery);
    return () => window.clearInterval(timer);
  }, [path, reloads, readBoard]);
  return {
    refresh: () => {
      refreshNext.current = true;
      setReloads((n) => n + 1);
    },
    readNow: (pastCache = false) =>
      path
        ? readBoard(path, pastCache ? `${boardURL(path)}&refresh=1` : boardURL(path))
        : Promise.resolve(undefined),
  };
}

// BoardFocus is what an Address under /board names: a Project's board; with
// feature, that Feature's page (Feature.tsx), and with ticket also that
// Ticket's row (#195); or, with triage, the Ref of an Untriaged issue whose
// Needs triage row a Switcher pick marks (#254).
export type BoardFocus = { project: string; feature?: string; ticket?: string; triage?: string };

// Board is the Software factory: one Project's Features by Stage. It reads
// the board while it's shown, every 60 s and on Refresh; nothing is read
// for boards nobody looks at. The boards live in App (reads), so a Project's
// last board shows at once when you come back to it, while the next read
// runs (ADR 0015). Its buttons open the Start dialog (onStart).
// focus comes from the Address (navigation.ts): its Project, else the last
// picked one. Picking a Project or a Feature calls onShow, which changes the
// Address; a Feature has its own page (Feature.tsx).
export function Board({
  projects,
  reads,
  autopilot,
  onStart,
  focus,
  onShow,
}: {
  projects: Project[];
  reads: LastReads<BoardData>; // one entry per Project path
  autopilot: AutopilotStatus[];
  onStart: (from: StartFrom) => void;
  focus?: BoardFocus;
  onShow: (f: BoardFocus) => void;
}) {
  const chosen = projects.find((p) => p.path === focus?.project) ?? boardProject(projects);
  const last = lastRead(reads, chosen?.path ?? "");
  const board = last.data;
  // Nothing kept yet and no read has failed: the first read still runs.
  const loading = !board && last.failedAt === undefined;
  // The Needs triage group's toggle; undefined until clicked, so its size
  // decides. Kept across board refreshes, not across reloads or Projects.
  const [triageOpen, setTriageOpen] = useState<boolean | undefined>();

  const chosenPath = chosen?.path;
  const { refresh, readNow } = useBoardReads(reads, chosenPath);

  if (!chosen) {
    return (
      <div className="panel">
        <h2>Software factory</h2>
        <p>Add a Project first, with + Add Project in the left rail.</p>
      </div>
    );
  }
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
          onClick={refresh}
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
                    onLinked={() => readNow(true)}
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
                      onClick={() => onShow({ project: chosen.path, feature: f.id })}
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
// column. Its count shows while it is collapsed. The button opens the Start
// dialog; Autopilot also triages one issue at a time when it has nothing to
// build, ending at a Triage proposal in the Inbox (#703).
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

function breakdown(f: Feature): string {
  if (f.tickets.length === 0) return "no Tickets yet";
  return [...columns]
    .reverse()
    .filter((c) => f.breakdown[c.stage])
    .map((c) => `${f.breakdown[c.stage]} ${c.name.toLowerCase()}`)
    .join(" · ");
}

export function boardURL(project: string): string {
  return `/api/board?project=${encodeURIComponent(project)}`;
}
