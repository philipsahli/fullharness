import { useEffect, useState, type FormEvent } from "react";
import { createPortal } from "react-dom";
import { command, get } from "./api";
import { AutopilotTurns, saveAutopilot } from "./Autopilot";
import { BusyButton, useBusy } from "./Busy";
import {
  DEFAULT_UI_PATHS,
  trackerName,
  type Project,
  type SessionState,
  type SessionSummary,
  type Worktree,
} from "./events";
import { WorktreeDot, mostUrgent, stateNames } from "./Chips";
import { useConfirm } from "./Confirm";
import { LinkOrText } from "./LinkOrText";

// Suggestion matches internal/project.Suggestion.
type Suggestion = { path: string; name: string };

// Projects is the rail's Projects section: every Project with its
// Worktrees, plus adding and removing Projects. Changes come back as
// "projects" events, so nothing here keeps its own copy of the list.
// sessions colour each Worktree's dot.
export function Projects({
  projects,
  sessions,
}: {
  projects: Project[];
  sessions: SessionSummary[];
}) {
  const [busy, run] = useBusy();
  return (
    <section aria-label="Projects">
      <h3>
        <span>Projects</span>
        {/* Pulses like the board's Refresh; useBusy drops a second click. */}
        <button
          type="button"
          className="btn small"
          aria-busy={busy !== ""}
          onClick={() => void run("refresh", () => command("/api/projects/refresh"))}
          title="Re-read every Worktree from git"
        >
          Refresh
        </button>
      </h3>
      {projects.length === 0 && <p className="empty">No Projects yet.</p>}
      <ul className="ptree">
        {projects.map((p) => (
          <ProjectItem key={p.path} project={p} sessions={sessions} />
        ))}
      </ul>
      <AddProject />
    </section>
  );
}

function ProjectItem({ project, sessions }: { project: Project; sessions: SessionSummary[] }) {
  const [error, setError] = useState("");
  const [busy, run] = useBusy();
  const remove = async () => {
    const r = await run("remove", () => command("/api/projects/remove", { path: project.path }));
    if (r) setError(r.ok ? "" : r.error);
  };
  return (
    <li className="proj">
      <div>
        <LinkOrText url={project.url} title={project.path}>
          {project.name}
        </LinkOrText>
        <BusyButton
          className="btn small"
          busy={busy === "remove"}
          during="Removing…"
          onClick={() => void remove()}
          aria-label={`Remove ${project.name}`}
          title="Remove from fh; the folder on disk stays"
        >
          Remove
        </BusyButton>
      </div>
      {!project.missing && (
        <div className="autopilot apline">
          <label title="fh starts the next step of this Project's Features in Roadmap Now by itself, and stops where it needs you">
            <input
              type="checkbox"
              checked={project.autopilot}
              data-autopilot-switch={project.path}
              onChange={(e) => void saveAutopilot(project, { on: e.target.checked }).then(setError)}
            />
            Autopilot
          </label>
          <AutopilotTurns project={project} onError={setError} />
          <small>{trackerName[project.tracker ?? "none"]}</small>
        </div>
      )}
      {!project.missing && project.autopilot && (
        <div className="autopilot apagent">
          <AutopilotAgent
            value={project.agent}
            onChange={(agent) => void saveAutopilot(project, { agent }).then(setError)}
          />
        </div>
      )}
      {!project.missing && <LastFetch project={project} />}
      {/* Screenshot review needs a PR, so only a GitHub Project has UI paths. */}
      {!project.missing && project.url && <UIPaths project={project} />}
      {project.missing ? (
        <p className="warning">
          Folder not found: <code>{project.path}</code>
        </p>
      ) : (
        <ul className="wts">
          {/* Agent worktrees inside a Session's Worktree show under that
              Session in the Sessions list instead (ADR 0019). */}
          {project.worktrees
            .filter((w) => !w.inside)
            .map((w) => (
              <WorktreeItem
                key={w.path}
                project={project.path}
                wt={w}
                state={mostUrgent(
                  sessions.filter((s) => s.worktree === w.path).map((s) => s.state),
                )}
              />
            ))}
        </ul>
      )}
      {error && <p className="error">{error}</p>}
    </li>
  );
}

// UIPaths is the Project's UI paths line under its Autopilot switch, as
// the mockup draws it, and the dialog that edits them (#226, ADR-0014).
function UIPaths({ project }: { project: Project }) {
  const paths = project.uiPaths?.length ? project.uiPaths : DEFAULT_UI_PATHS;
  const [draft, setDraft] = useState<string>();
  const [error, setError] = useState("");
  const save = async (e: FormEvent) => {
    e.preventDefault();
    const uiPaths = (draft ?? "")
      .split("\n")
      .map((p) => p.trim())
      .filter(Boolean);
    const r = await command("/api/projects/ui-paths", { path: project.path, uiPaths });
    setError(r.ok ? "" : r.error);
    if (r.ok) setDraft(undefined);
  };
  return (
    <>
      <button
        type="button"
        className="uipaths"
        title="A PR that touches one of these paths stops at Screenshot review"
        aria-label={`UI paths of ${project.name}: ${paths.join(", ")}`}
        onClick={() => setDraft(paths.join("\n"))}
      >
        UI paths <span className="mono">{paths.join(", ")}</span>
      </button>
      {/* A portal to the page, so the rail's own styles don't reach it. */}
      {draft !== undefined &&
        createPortal(
          <div className="overlay" onClick={() => setDraft(undefined)}>
            <form
              className="modal"
              role="dialog"
              aria-label={`UI paths for ${project.name}`}
              onClick={(e) => e.stopPropagation()}
              onKeyDown={(e) => e.key === "Escape" && setDraft(undefined)}
              onSubmit={(e) => void save(e)}
            >
              <h3>UI paths for {project.name}</h3>
              <p className="hint2">
                A PR that touches one of these paths changes a screen, so Autopilot stops it at
                Screenshot review before merge, unless its description says “No visible UI change”.
                One path per line; <span className="mono">/**</span> at the end covers everything
                under a folder. Leave it empty for{" "}
                <span className="mono">{DEFAULT_UI_PATHS[0]}</span>.
              </p>
              <label className="field">
                <span>Paths</span>
                <textarea
                  className="paths"
                  value={draft}
                  autoFocus
                  onChange={(e) => setDraft(e.target.value)}
                />
              </label>
              {error && (
                <p className="error" role="alert">
                  {error}
                </p>
              )}
              <div className="row">
                <button type="button" className="btn" onClick={() => setDraft(undefined)}>
                  Cancel
                </button>
                <button type="submit" className="btn primary">
                  Save
                </button>
              </div>
            </form>
          </div>,
          document.body,
        )}
    </>
  );
}

// AutopilotAgent picks the Agent Autopilot starts; none picked is Claude
// Code.
function AutopilotAgent({
  value,
  onChange,
}: {
  value?: string;
  onChange: (agent: string) => void;
}) {
  const [agents, setAgents] = useState<{ id: string; name: string }[]>([]);
  useEffect(() => {
    void get<{ id: string; name: string }[]>("/api/agents").then((a) => a && setAgents(a));
  }, []);
  return (
    <select
      aria-label="Autopilot Agent"
      value={value ?? "claude"}
      onChange={(e) => onChange(e.target.value)}
    >
      {agents.map((a) => (
        <option key={a.id} value={a.id}>
          {a.name}
        </option>
      ))}
    </select>
  );
}

function WorktreeItem({
  project,
  wt,
  state,
}: {
  project: string;
  wt: Worktree;
  state?: SessionState;
}) {
  const [error, setError] = useState("");
  const counts = [
    wt.uncommitted > 0 && `${wt.uncommitted} uncommitted`,
    wt.base && (wt.ahead > 0 || wt.behind > 0) && `↑${wt.ahead} ↓${wt.behind} vs ${wt.base}`,
  ].filter(Boolean);
  return (
    <li className="wt" title={`${wt.path}\n${fetchNote(wt)}`}>
      <WorktreeDot state={state} />
      <LinkOrText url={wt.url}>{wt.branch || "(detached)"}</LinkOrText>
      {/* fh's own Worktrees need no tag; the others say why they differ. */}
      {wt.main && <span className="tag">main tree</span>}
      {wt.agent && <span className="tag">Agent worktree</span>}
      {!wt.main && !wt.agent && <RemoveWorktree project={project} wt={wt} onError={setError} />}
      {wt.missing ? (
        <span className="counts warning">Folder not found</span>
      ) : (
        counts.length > 0 && <span className="counts">{counts.join(" · ")}</span>
      )}
      {error && <span className="counts error">{error}</span>}
    </li>
  );
}

// A linked Session the remove request closes, as its confirmation names it.
export type LinkedSession = { id: string; title: string; state: SessionState };

// RemoveWorktree is offered only on fh's own Worktrees, and works only once
// nothing can be lost (#1, story 20); wt.removal says why not, from the
// server. fh asks first and never removes one on its own (story 21). With
// wt.recheck it is offered anyway: the request fetches, checks merged
// again, and the one confirm names the linked Session it closes (#566).
function RemoveWorktree({
  project,
  wt,
  onError,
}: {
  project: string;
  wt: Worktree;
  onError: (e: string) => void;
}) {
  const name = wt.branch || wt.path;
  const state = mergeNote(wt);
  const refused = wt.removal !== "" && !wt.recheck;
  const [ask, confirmDialog] = useConfirm();
  // Two waits, one each side of the question: fh fetches and reads git for
  // the probe, and again around git worktree remove.
  const [busy, run] = useBusy();
  const remove = async () => {
    // The button stays focusable when refused, so the reason is reachable
    // by keyboard and screen reader, not only as a hover tooltip.
    if (refused) {
      onError(`Can't remove: ${wt.removal}`);
      return;
    }
    // Asking without confirm returns what removal would delete that git
    // doesn't track and the Sessions it would close, for the question below.
    const probe = await run("check", () =>
      command("/api/worktrees/remove", { project, path: wt.path }),
    );
    if (!probe) return;
    const body = (probe.ok ? undefined : probe.body) as
      | {
          confirm?: boolean;
          ignored?: string[];
          sessions?: LinkedSession[];
          fetchError?: string;
          merge?: Worktree["merge"];
          base?: string;
        }
      | undefined;
    if (!probe.ok && !body?.confirm) {
      onError(probe.error);
      return;
    }
    const sessions = body?.sessions ?? [];
    // The merge as fh read it after its fetch, not as this tab last saw it.
    const fresh = mergeNote({ ...wt, merge: body?.merge ?? wt.merge, base: body?.base ?? wt.base });
    const ok = await ask({
      title: "Remove Worktree?",
      body: (
        <>
          Deletes <span className="mono">{wt.path}</span>. {fresh} Its branch{" "}
          <span className="mono">{name}</span> stays.
          {body?.ignored?.length ? (
            <>
              {" "}
              Ignored files deleted with it: <span className="mono">{body.ignored.join(", ")}</span>
            </>
          ) : null}
        </>
      ),
      details: <RemoveDetails sessions={sessions} fetchError={body?.fetchError} />,
      action: sessions.length ? "Close Session and remove Worktree" : "Remove Worktree",
      danger: true,
    });
    if (!ok) return;
    const r = await run("remove", () =>
      command("/api/worktrees/remove", {
        project,
        path: wt.path,
        confirm: true,
        sessions: sessions.map((s) => s.id),
      }),
    );
    if (!r) return;
    // A confirm that is asked again means a Session started or went since
    // the dialog named them.
    const again = !r.ok && (r.body as { confirm?: boolean } | undefined)?.confirm;
    onError(
      r.ok ? "" : again ? "Its Sessions changed since you confirmed; remove it again" : r.error,
    );
  };
  return (
    <>
      <BusyButton
        className="btn small"
        busy={busy !== ""}
        during={busy === "check" ? "Checking…" : "Removing…"}
        aria-disabled={refused}
        onClick={() => void remove()}
        aria-label={`Remove Worktree ${name}`}
        title={
          refused
            ? `Can't remove: ${wt.removal}`
            : wt.recheck
              ? recheckNote(wt)
              : `${state} Run git worktree remove; the branch stays`
        }
      >
        Remove
      </BusyButton>
      {confirmDialog}
    </>
  );
}

// RemoveDetails is the part of the Remove confirmation the probe adds: the
// Session that removing closes, and git's message when the fetch before
// the merged check failed. The Discard branch dialog shows it too, for
// the Exited Session it closes with the Worktree.
export function RemoveDetails({
  sessions,
  fetchError,
}: {
  sessions: LinkedSession[];
  fetchError?: string;
}) {
  if (!sessions.length && !fetchError) return null;
  return (
    <ul className="rm-notes">
      {sessions.map((s) => (
        <li key={s.id} className="rm-session">
          <span className={`dot ${s.state}`} aria-hidden="true" />
          <span>
            Closes the Session <b>{s.title || s.id}</b> ({stateNames[s.state]})
          </span>
        </li>
      ))}
      {fetchError && (
        <li className="warning" title={fetchError}>
          Fetch failed: {fetchError.split("\n")[0]}. fh checked against the last fetch.
        </li>
      )}
    </ul>
  );
}

// linkedReason is project.ReasonLinked: only a linked Session keeps the
// Worktree, and Remove closes it.
const linkedReason = "a Session is linked to it; Remove closes the Session";

// recheckNote is the Remove tooltip when the request settles wt.removal
// itself.
function recheckNote(wt: Worktree): string {
  return wt.removal === linkedReason
    ? "A Session is linked to it; the confirmation names it, and Remove closes it"
    : `Not merged into ${wt.base} as of the last fetch; fh fetches and checks again first`;
}

// mergeNote says, for the confirmation and tooltip, why nothing on the
// Worktree's branch is lost.
function mergeNote(wt: Worktree): string {
  switch (wt.merge) {
    case "no-own-commits":
      return "It has no commits of its own.";
    case "in-base":
      return `Everything on it is already in ${wt.base}.`;
    default:
      return `It is merged into ${wt.base}.`;
  }
}

function fetchNote(wt: Worktree): string {
  if (!wt.fetchedAt) return "never fetched";
  return `as of last fetch, ${new Date(wt.fetchedAt).toLocaleString()}`;
}

// LastFetch says when fh last fetched the Project (every 5 minutes, #559),
// and git's message when the last fetch failed: the Worktree counts are as
// old as that fetch. A Project fh doesn't fetch (no GitHub origin) and
// never fetched by hand shows nothing.
function LastFetch({ project }: { project: Project }) {
  const at = project.worktrees[0]?.fetchedAt;
  if (!at && !project.fetchError && !project.url) return null;
  return (
    <>
      <p className="lastfetch">
        {at ? (
          <>
            Last fetch <time dateTime={at}>{fetchTime(at)}</time>
          </>
        ) : (
          "Not fetched yet"
        )}
      </p>
      {project.fetchError && (
        // git's first line names the fault; the rest is advice, kept for
        // the tooltip.
        <p
          className="warning fetcherr"
          role="status"
          aria-label={`Fetch of ${project.name} failed`}
          title={project.fetchError}
        >
          Fetch failed: {project.fetchError.split("\n")[0]}
        </p>
      )}
    </>
  );
}

// fetchTime is the time alone for a fetch today, else date and time.
function fetchTime(at: string): string {
  const d = new Date(at);
  return d.toDateString() === new Date().toDateString()
    ? d.toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" })
    : d.toLocaleString([], { dateStyle: "short", timeStyle: "short" });
}

function AddProject() {
  const [open, setOpen] = useState(false);
  const [path, setPath] = useState("");
  const [error, setError] = useState("");
  const [suggestions, setSuggestions] = useState<Suggestion[]>([]);

  const show = async () => {
    setOpen(true);
    setSuggestions((await get<Suggestion[]>("/api/projects/suggestions")) ?? []);
  };

  // busy is the path being added: the Add button's, or one suggestion's.
  const [busy, run] = useBusy();
  const add = async (p: string) => {
    const r = await run(p, () => command("/api/projects", { path: p }));
    if (!r) return;
    if (!r.ok) {
      setError(r.error);
      return;
    }
    setPath("");
    setError("");
    setOpen(false);
  };

  const submit = (e: FormEvent) => {
    e.preventDefault();
    if (path.trim()) void add(path.trim());
  };

  if (!open) {
    return (
      <button className="addp" type="button" onClick={() => void show()}>
        + Add Project
      </button>
    );
  }
  return (
    <form className="addform" onSubmit={submit} aria-label="Add Project">
      <label>
        Path to a git repository
        <input
          value={path}
          onChange={(e) => setPath(e.target.value)}
          placeholder="/Users/you/work/shop"
          autoFocus
        />
      </label>
      <div className="row">
        <BusyButton
          className="btn small primary"
          type="submit"
          busy={busy !== "" && busy === path.trim()}
          during="Adding…"
          disabled={busy !== ""}
        >
          Add
        </BusyButton>
        <button
          className="btn small"
          type="button"
          disabled={busy !== ""}
          onClick={() => setOpen(false)}
        >
          Cancel
        </button>
      </div>
      {error && (
        <p className="error" role="alert">
          {error}
        </p>
      )}
      {suggestions.length > 0 && (
        <>
          <p className="hint">From your scan folder:</p>
          <ul className="suggest">
            {suggestions.map((s) => (
              <li key={s.path}>
                <BusyButton
                  className="btn small"
                  busy={busy === s.path}
                  during={s.name}
                  disabled={busy !== ""}
                  onClick={() => void add(s.path)}
                  title={s.path}
                >
                  {s.name}
                </BusyButton>
              </li>
            ))}
          </ul>
        </>
      )}
    </form>
  );
}
