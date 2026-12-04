import { useEffect, useRef, useState, useSyncExternalStore } from "react";
import { createPortal } from "react-dom";
import { command, get } from "./api";
import type { Project, SessionSummary } from "./events";
import type { PR } from "./PR";

// MergeView matches GET /api/prs/merge (internal/app/merge.go): what the
// Merge dialog shows, read when the PR's checks passed.
type MergeView = {
  number: number;
  title: string;
  branch: string;
  head: string;
  method: Method;
  allowed: Method[];
  checks: { name: string; result: "passed" | "failed" | "running" }[];
  ticket?: string;
  looksGood?: boolean;
  // For a Ticket PR (#291): closesTicket when its description closes the
  // Ticket, alsoClose when the merge would leave the Ticket open. blocks
  // are the open Tickets that wait for it. tracker says what Also close
  // runs: gh issue close, or the local markdown file's Status line.
  closesTicket?: boolean;
  alsoClose?: boolean;
  tracker?: string;
  blocks?: string[];
};
type Method = "squash" | "merge" | "rebase";

const methodWord: Record<Method, string> = {
  squash: "Squash",
  merge: "Merge commit",
  rebase: "Rebase",
};

// What the server says when it holds Merge back (ADR-0016): only
// Screenshot review shows; for the other reasons no button shows at all.
type Hold = { reason: string; error: string };

// MergeButton is Merge on the Ticket row and in the Session header for an
// Open, non-Draft PR whose checks passed (#290). fh asks the server first,
// because a PR that changes a screen waits for Looks good.
export function MergeButton({
  project,
  pr,
  label = "Merge",
  onMerged,
}: {
  project: string;
  pr: PR;
  label?: string;
  onMerged?: () => void; // e.g. the board reads again, so the row shows Merged
}) {
  const green = pr.state === "open" && pr.checks === "passed";
  // The view is kept with the PR it was read for, so a new head or PR
  // shows nothing until its own read is back.
  const key = `${project}#${pr.number}@${pr.head ?? ""}`;
  const [read, setRead] = useState<{ key: string; view?: MergeView | Hold }>();
  useEffect(() => {
    if (!green) return;
    let live = true;
    void readView(project, pr.number).then((view) => live && setRead({ key, view }));
    return () => {
      live = false;
    };
  }, [green, key, project, pr.number]);
  const view = green && read?.key === key ? read.view : undefined;
  if (!view) return null;
  if ("reason" in view)
    return view.reason === "screenshot-review" ? (
      <span className="chain" title={view.error}>
        Screenshot review first
      </span>
    ) : null;
  return (
    <button
      type="button"
      className="btn primary small"
      onClick={() => showDialog({ project, view, onMerged })}
    >
      {label}
    </button>
  );
}

// The open Merge dialog lives in MergeDialogHost, mounted once in App, not
// beside its button: after a merge the PR reads Merged and the button goes,
// and Close Session removes the Session page the button was on, yet the
// success message must stay until the user closes it.
type Shown = { project: string; view: MergeView; onMerged?: () => void; n: number };
let shown: Shown | undefined;
let opened = 0;
const listeners = new Set<() => void>();

function showDialog(d?: Omit<Shown, "n">) {
  shown = d && { ...d, n: ++opened };
  listeners.forEach((l) => l());
}

function subscribe(l: () => void) {
  listeners.add(l);
  return () => listeners.delete(l);
}

// openMerge opens the Merge dialog for PR number, as the Inbox item Merge
// PR #N does (#292): fh has already said the PR can merge, so the button
// is there before the dialog's own read. It answers why no dialog opened,
// or "" when one did.
export async function openMerge(project: string, number: number): Promise<string> {
  const view = await readView(project, number);
  if (!view) return "fh is not reachable";
  if ("reason" in view) return view.error;
  showDialog({ project, view });
  return "";
}

export function MergeDialogHost() {
  const d = useSyncExternalStore(subscribe, () => shown);
  if (!d) return null;
  return (
    <MergeDialog
      key={d.n}
      project={d.project}
      view={d.view}
      onClose={() => showDialog(undefined)}
      onMerged={d.onMerged}
    />
  );
}

async function readView(project: string, n: number): Promise<MergeView | Hold | undefined> {
  try {
    const resp = await fetch(`/api/prs/merge?project=${encodeURIComponent(project)}&number=${n}`, {
      credentials: "same-origin",
      cache: "no-store",
    });
    const body = await resp.json();
    if (resp.ok) return body as MergeView;
    if (resp.status === 409) return body as Hold;
  } catch {
    // fh unreachable: no button until the next read.
  }
  return undefined;
}

type Phase =
  | { at: "ask" }
  | { at: "run" }
  | { at: "fail"; error: string }
  | {
      at: "ok";
      method: Method;
      closed?: string; // the Ticket fh closed
      closeError?: string; // gh's message when that close failed
      autopilot?: string;
      worktree?: string;
      sessions: string[];
    };

// Cleanup is "Close Session and remove Worktree" after a merge: fh removes
// nothing until the user clicks it (ADR-0016).
type Cleanup = { at: "offer" } | { at: "run" } | { at: "done" } | { at: "fail"; error: string };

const tone: Record<Phase["at"], string | undefined> = {
  ask: undefined,
  run: "running",
  fail: "failed",
  ok: "done",
};

// MergeDialog is the in-app dialog the mockup draws for Merge (not
// window.confirm): it names the PR, the method and the checks, runs the
// merge, shows gh's error unchanged, and after a merge offers to close the
// Session and remove the Worktree.
function MergeDialog({
  project,
  view: first,
  onClose,
  onMerged,
}: {
  project: string;
  view: MergeView;
  onClose: () => void;
  onMerged?: () => void;
}) {
  const [view, setView] = useState(first);
  const [phase, setPhase] = useState<Phase>({ at: "ask" });
  const [cleanup, setCleanup] = useState<Cleanup>({ at: "offer" });
  const form = useRef<HTMLFormElement>(null);
  const busy = phase.at === "run" || cleanup.at === "run";
  const close = () => {
    if (!busy) onClose();
  };
  useEffect(() => {
    form.current?.querySelector<HTMLButtonElement>(".btn.primary:not([disabled])")?.focus();
  }, [phase.at]);
  // Also close starts ticked: the user unticks it when the PR is only one
  // part of the Ticket (ADR-0016).
  const [also, setAlso] = useState(true);
  const closeTicket = !!view.alsoClose && also;
  const local = view.tracker === "local";
  const cmd = `gh pr merge ${view.number} --${view.method} --match-head-commit ${view.head}`;
  const closeCmd = `gh issue close ${view.ticket} --reason completed --comment "Merged in PR #${view.number}."`;

  const merge = async () => {
    const again = phase.at === "fail";
    setPhase({ at: "run" });
    if (again) {
      // Try again reads the PR again first: a PR that moved shows its new
      // commit and asks again, as fh merges only what it showed.
      const fresh = await readView(project, view.number);
      if (!fresh || "reason" in fresh) {
        setPhase({ at: "fail", error: fresh?.error ?? "fh is not reachable" });
        return;
      }
      if (fresh.head !== view.head || fresh.method !== view.method) {
        setView(fresh);
        setPhase({ at: "ask" });
        return;
      }
    }
    const r = await command("/api/prs/merge", {
      project,
      number: view.number,
      head: view.head,
      method: view.method,
      closeTicket,
    });
    if (!r.ok) {
      setPhase({ at: "fail", error: r.error });
      return;
    }
    const { method, closed, closeError } = r.body as {
      method: Method;
      closed?: string;
      closeError?: string;
    };
    onMerged?.();
    // The Worktree on the PR's branch and its Sessions, for the offer.
    const state = await get<{ projects: Project[]; sessions: SessionSummary[] }>("/api/state");
    const p = state?.projects.find((x) => x.path === project);
    const wt = p?.worktrees.find((w) => !w.main && !w.missing && w.branch === view.branch);
    setPhase({
      at: "ok",
      method,
      closed,
      closeError,
      autopilot: p?.autopilot ? p.name : undefined, // the server stepped it
      worktree: wt?.path,
      sessions: wt
        ? (state?.sessions ?? []).filter((s) => s.worktree === wt.path).map((s) => s.id)
        : [],
    });
  };

  const clean = async (worktree: string, sessions: string[]) => {
    setCleanup({ at: "run" });
    for (const id of sessions) {
      const r = await command(`/api/sessions/${id}/close`, { confirm: true });
      if (!r.ok) return setCleanup({ at: "fail", error: r.error });
    }
    const r = await command("/api/worktrees/remove", { project, path: worktree, confirm: true });
    setCleanup(r.ok ? { at: "done" } : { at: "fail", error: r.error });
  };

  return createPortal(
    <div
      className="overlay"
      onClick={(e) => e.target === e.currentTarget && close()}
      onKeyDown={(e) => e.key === "Escape" && close()}
    >
      <div
        className="modal act"
        role="dialog"
        aria-modal="true"
        aria-label={`Merge PR #${view.number}`}
        data-ap={tone[phase.at]}
      >
        <div className="actd-glow" />
        <form
          ref={form}
          onSubmit={(e) => {
            e.preventDefault();
            if (phase.at === "ask" || phase.at === "fail") void merge();
            else if (phase.at === "ok") close();
          }}
        >
          <div className="actd-head">
            <span className="actd-kind">Merge</span>
            <h3>Merge PR #{view.number}</h3>
            <span className="crumb">
              {view.title} · <span className="mono">{view.branch}</span>
            </span>
          </div>
          {phase.at === "ok" ? (
            <div className="actd-ok" role="status">
              <Burst />
              <h4>Merged PR #{view.number}</h4>
              <ul className="actd-steps">
                <li>
                  <i aria-hidden="true">✓</i>
                  <span>
                    Merged <code>{view.head.slice(0, 7)}</code> with{" "}
                    {methodWord[phase.method].toLowerCase()}
                  </span>
                </li>
                {view.closesTicket && (
                  <li>
                    <i aria-hidden="true">✓</i>
                    <span>
                      #{view.ticket} closed by <span className="mono">Closes #{view.ticket}</span>
                    </span>
                  </li>
                )}
                {phase.closed && (
                  <li>
                    <i aria-hidden="true">✓</i>
                    <span>
                      {local
                        ? `Closed #${phase.closed}: its file's Status line says closed`
                        : `Closed #${phase.closed} as completed: “Merged in PR #${view.number}.”`}
                    </span>
                  </li>
                )}
                {phase.closeError !== undefined && (
                  <li className="keep">
                    <i aria-hidden="true">!</i>
                    <span>
                      #{view.ticket} stays open: closing it failed. fh shows the message as it came.
                    </span>
                    <pre role="alert">{phase.closeError}</pre>
                  </li>
                )}
                {view.alsoClose && !phase.closed && phase.closeError === undefined && (
                  <li className="keep">
                    <i aria-hidden="true">!</i>
                    <span>#{view.ticket} stays open: you unticked Also close</span>
                  </li>
                )}
                {(view.closesTicket || phase.closed) && !!view.blocks?.length && (
                  <li>
                    <i aria-hidden="true">✓</i>
                    <span>
                      {refs(view.blocks)} no longer blocked by #{view.ticket}
                    </span>
                  </li>
                )}
                {phase.autopilot && (
                  <li>
                    <i aria-hidden="true">✓</i>
                    <span>Autopilot stepped {phase.autopilot} now</span>
                  </li>
                )}
              </ul>
              {phase.worktree && (
                <CleanupOffer
                  branch={view.branch}
                  state={cleanup}
                  onClean={() => void clean(phase.worktree!, phase.sessions)}
                />
              )}
            </div>
          ) : (
            <>
              <div className={phase.at === "run" ? "dim" : undefined}>
                <dl className="actd-kv">
                  <dt>Method</dt>
                  <dd>
                    {(["squash", "merge", "rebase"] as Method[]).map((m) => (
                      <span
                        key={m}
                        className={`meth${m === view.method ? " on" : view.allowed.includes(m) ? "" : " no"}`}
                        title={view.allowed.includes(m) ? undefined : "Not allowed in this repo"}
                      >
                        {methodWord[m]}
                      </span>
                    ))}
                    <small>
                      The repo allows{" "}
                      {view.allowed.map((m) => methodWord[m].toLowerCase()).join(" and ")}. fh takes
                      squash first, then a merge commit, then rebase.
                    </small>
                  </dd>
                  <dt>Checks</dt>
                  <dd>
                    {view.checks.map((c, i) => (
                      <span key={i} className="chk ok">
                        ✓ {c.name || "check"}
                      </span>
                    ))}
                    {view.looksGood && <span className="chk ok">✓ Looks good</span>}
                  </dd>
                  <dt>Commit</dt>
                  <dd>
                    <code>{view.head.slice(0, 7)}</code>
                    <small>
                      fh merges only this commit. If {view.branch} moved since fh read it, gh
                      refuses and nothing is merged.
                    </small>
                  </dd>
                </dl>
                {view.closesTicket && (
                  <div className="actd-note yes">
                    <span>
                      <b>✓ Merging closes #{view.ticket}.</b> PR #{view.number}&apos;s description
                      says <span className="mono">Closes #{view.ticket}</span>.
                    </span>
                  </div>
                )}
                {view.alsoClose && (
                  <div className="actd-note caution">
                    <span>
                      <b>
                        PR #{view.number} doesn&apos;t close #{view.ticket}.
                      </b>{" "}
                      {local ? (
                        "A PR can't close a local markdown Ticket"
                      ) : (
                        <>
                          Its description has no <span className="mono">Closes #{view.ticket}</span>
                        </>
                      )}
                      , so #{view.ticket} would stay open
                      {view.blocks?.length
                        ? ` and ${refs(view.blocks)}, which it blocks, can't become Startable`
                        : ""}
                      .
                    </span>
                    <label className="toggle">
                      <input
                        type="checkbox"
                        checked={also}
                        onChange={(e) => setAlso(e.target.checked)}
                      />
                      <span>
                        Also close #{view.ticket}
                        <small>
                          {local
                            ? `After the merge, fh sets the Status line of #${view.ticket}'s file to closed.`
                            : `After the merge, fh closes #${view.ticket} as completed with the comment “Merged in PR #${view.number}.”`}{" "}
                          Untick it when the PR is only one part of #{view.ticket}.
                        </small>
                      </span>
                    </label>
                  </div>
                )}
                <pre className="actd-cmd" aria-label="What fh runs">
                  <span>{cmd}</span>
                  {view.alsoClose && !local && (
                    <span className={also ? undefined : "off"}>{closeCmd}</span>
                  )}
                </pre>
              </div>
              {phase.at === "run" && (
                <div className="actd-run" role="status">
                  <span className="actd-spin" aria-hidden="true" />
                  <code>{cmd}</code>
                </div>
              )}
              {phase.at === "fail" && (
                <div className="actd-err" role="alert">
                  <strong>gh pr merge failed</strong>
                  <pre>{phase.error}</pre>
                  <span>
                    fh shows gh&apos;s message as it came. Nothing was merged or closed. Try again
                    reads PR #{view.number} again first.
                  </span>
                </div>
              )}
            </>
          )}
          <div className="row">
            {phase.at === "ok" ? (
              <button type="submit" className="btn primary" disabled={busy}>
                Done
              </button>
            ) : (
              <>
                <button type="button" className="btn" disabled={busy} onClick={close}>
                  {phase.at === "fail" ? "Close" : "Cancel"}
                </button>
                <button
                  type="submit"
                  className={`btn primary${busy ? " busy" : ""}`}
                  disabled={busy}
                >
                  {busy && <span className="bspin" aria-hidden="true" />}
                  {busy
                    ? "Merging…"
                    : phase.at === "fail"
                      ? "Try again"
                      : `Merge PR #${view.number}`}
                </button>
              </>
            )}
          </div>
        </form>
      </div>
    </div>,
    document.body,
  );
}

// refs are Ticket numbers as the dialog names them: "#12, #13".
const refs = (numbers: string[]) => numbers.map((n) => `#${n}`).join(", ");

function CleanupOffer({
  branch,
  state,
  onClean,
}: {
  branch: string;
  state: Cleanup;
  onClean: () => void;
}) {
  if (state.at === "done")
    return (
      <div className="actd-clean done">
        <span>
          ✓ Closed the Session and removed the Worktree <span className="mono">{branch}</span>.
        </span>
      </div>
    );
  return (
    <div className="actd-clean">
      <span>
        The Worktree <span className="mono">{branch}</span> and its Session stay until you remove
        them.
      </span>
      <button type="button" className="btn" disabled={state.at === "run"} onClick={onClean}>
        Close Session and remove Worktree
      </button>
      {state.at === "fail" && (
        <span className="error" role="alert">
          {state.error}
        </span>
      )}
    </div>
  );
}

// Burst is the mockup's success mark: a ring, a tick and eight rays.
function Burst() {
  return (
    <svg className="burst" viewBox="0 0 84 84" aria-hidden="true">
      {[0, 45, 90, 135, 180, 225, 270, 315].map((a) => {
        const r = (Math.PI * a) / 180;
        const c = Math.cos(r);
        const s = Math.sin(r);
        return (
          <line
            key={a}
            className="b-ray"
            x1={(42 + c * 31).toFixed(1)}
            y1={(42 + s * 31).toFixed(1)}
            x2={(42 + c * 39).toFixed(1)}
            y2={(42 + s * 39).toFixed(1)}
          />
        );
      })}
      <circle className="b-ring" cx="42" cy="42" r="24" />
      <path className="b-tick" d="M31 43 L39 51 L54 35" />
    </svg>
  );
}
