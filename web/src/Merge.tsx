import { useEffect, useRef, useState } from "react";
import { ActDialog, AskActions, Burst, showAct, stepTone } from "./ActDialog";
import { command, get } from "./api";
import { BusyButton } from "./Busy";
import type { Project, SessionSummary } from "./events";
import { useFixing, type PR } from "./PR";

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

// How long the button stays on "Updating…" after gh answered, for fh's
// new read of the PR to arrive. Past it the button is live again, so a
// read that never comes can't lock it.
const updateBridgeMs = 15_000;

// useUpdateBranch runs Update branch for pr (#293, ADR-0016): one click,
// no dialog. updating stays true after gh answered until fh reads the PR
// as no longer behind at that head (at most updateBridgeMs), so the
// button can't run it twice. A failure is gh's message as it came.
// onUpdated runs after gh answered.
export function useUpdateBranch(project: string, pr: PR, onUpdated?: () => void) {
  const [busy, setBusy] = useState(false);
  const [sent, setSent] = useState<string>(); // the head fh updated
  const [error, setError] = useState("");
  // One timer at a time: an earlier click's timer must not end a later
  // click's "Updating…" early.
  const bridge = useRef<ReturnType<typeof setTimeout>>(undefined);
  useEffect(() => () => clearTimeout(bridge.current), []);
  const update = async () => {
    clearTimeout(bridge.current);
    setBusy(true);
    setError("");
    const r = await command("/api/prs/update-branch", { project, number: pr.number });
    setBusy(false);
    if (!r.ok) return setError(r.error);
    setSent(pr.head ?? "");
    bridge.current = setTimeout(() => setSent(undefined), updateBridgeMs);
    onUpdated?.();
  };
  const updating = busy || (pr.merge === "behind" && sent === (pr.head ?? ""));
  return { updating, error, update: () => void update() };
}

// UpdateBranchButton is Update branch, in place of Merge, for a PR that is
// behind main.
function UpdateBranchButton({
  project,
  pr,
  onUpdated,
}: {
  project: string;
  pr: PR;
  onUpdated?: () => void;
}) {
  const { updating, error, update } = useUpdateBranch(project, pr, onUpdated);
  return (
    <>
      <UpdateBranch small number={pr.number} updating={updating} onClick={update} />
      {error && (
        <span className="error" role="alert">
          {error}
        </span>
      )}
    </>
  );
}

// UpdateBranch is the button itself, as the mockup draws it on the Ticket
// row (small) and in the Inbox item.
export function UpdateBranch({
  number,
  updating,
  small,
  onClick,
}: {
  number: number;
  updating: boolean;
  small?: boolean;
  onClick: () => void;
}) {
  const size = small ? " small" : "";
  if (updating)
    return (
      <button type="button" className={`btn primary${size} busy`} disabled>
        <span className="bspin" aria-hidden="true" />
        Updating…
      </button>
    );
  return (
    <button
      type="button"
      className={`btn primary${size}`}
      title={`PR #${number} is behind main. fh runs gh pr update-branch ${number}, which adds a merge commit. Merge shows again once the new checks pass.`}
      onClick={onClick}
    >
      Update branch
    </button>
  );
}

// How long Ask the Agent to fix stays on "Asking…" after fh answered, for
// fh's word that the Agent is fixing to arrive.
const askBridgeMs = 15_000;

// useAskFix runs Ask the Agent to fix for a PR that conflicts with main
// (#295, ADR-0016): one click, no dialog. fh sends the rebase turn to the
// PR's Session, or starts one. asking stays true after fh answered until
// fh says the Agent is fixing (at most askBridgeMs), so the button can't
// send the turn twice. A failure is fh's message as it came. fixing is
// fh's word on the PR (useFixing).
// worktree: the Agent worktree that holds the branch, which the user picked
// for the Session (#645). Without it, a refusal with reason agent-worktree
// names that Worktree, and held is it from then on: the next click is Fix
// in that Worktree (#665). The Inbox item knows it before the click; the
// Ticket row and the Session header learn it from that refusal.
export function useAskFix(
  project: string,
  number: number,
  onAsked?: () => void,
  worktree?: string,
) {
  const fixing = useFixing()(project, number);
  const [asking, setAsking] = useState(false);
  const [error, setError] = useState("");
  const [refusedIn, setRefusedIn] = useState<string>();
  const held = worktree ?? refusedIn;
  const bridge = useRef<ReturnType<typeof setTimeout>>(undefined);
  useEffect(() => () => clearTimeout(bridge.current), []);
  // fh's word is there: the button is live again the moment the fix ends.
  // The bridge timer may still fire later; it sets the same value.
  if (fixing && asking) setAsking(false);
  // ask resolves to whether fh took the request.
  const ask = async () => {
    clearTimeout(bridge.current);
    setAsking(true);
    setError("");
    const r = await command(
      "/api/prs/fix-conflicts",
      held ? { project, number, worktree: held } : { project, number },
    );
    if (!r.ok) {
      setAsking(false);
      setError(r.error);
      setRefusedIn(heldIn(r.body));
      return false;
    }
    bridge.current = setTimeout(() => setAsking(false), askBridgeMs);
    onAsked?.();
    return true;
  };
  return { asking, fixing, error, held, ask: () => void ask(), send: ask };
}

// heldIn is the Worktree a refusal of Ask the Agent to fix names when an
// Agent worktree holds the branch (internal/app conflict_fix.go,
// holdAgentWorktree), or undefined.
function heldIn(body: unknown): string | undefined {
  const b = body as { reason?: unknown; worktree?: unknown } | undefined;
  return b?.reason === "agent-worktree" && typeof b.worktree === "string" ? b.worktree : undefined;
}

// AskFix is the button itself, as the mockup draws it: small and plain on
// the Ticket row, primary in the Inbox item.
export function AskFix({
  number,
  asking,
  small,
  held,
  onClick,
}: {
  number: number;
  asking: boolean;
  small?: boolean;
  held?: string;
  onClick: () => void;
}) {
  const cls = small ? "btn small" : "btn primary";
  if (asking)
    return (
      <button type="button" className={`${cls} busy`} disabled>
        <span className="bspin" aria-hidden="true" />
        Asking…
      </button>
    );
  return (
    <button
      type="button"
      className={cls}
      title={
        held
          ? `PR #${number} conflicts with main. fh starts a Session in ${held} with "${conflictPrompt}".`
          : `PR #${number} conflicts with main. fh sends "${conflictPrompt}" to the PR's Session as its next turn, or starts a Session for it.`
      }
      onClick={onClick}
    >
      {held ? "Fix in that Worktree" : "Ask the Agent to fix"}
    </button>
  );
}

// conflictPrompt is the turn Ask the Agent to fix sends (internal/app
// conflict_fix.go).
export const conflictPrompt = "Rebase onto main and resolve the conflicts";

// AskFixButton is Ask the Agent to fix, in place of Merge, for a PR that
// conflicts with main; while the Agent works on it, a note.
function AskFixButton({ project, pr, onAsked }: { project: string; pr: PR; onAsked?: () => void }) {
  const { asking, fixing, error, held, ask } = useAskFix(project, pr.number, onAsked);
  if (fixing)
    return (
      <span
        className="chain"
        title={`The Agent works on "${conflictPrompt}" for PR #${pr.number}.`}
      >
        Agent fixing…
      </span>
    );
  return (
    <>
      <AskFix small number={pr.number} asking={asking} held={held} onClick={ask} />
      {error && (
        <span className="error below" role="alert">
          {error}
        </span>
      )}
    </>
  );
}

// MergeButton is Merge on the Ticket row and in the Session header for an
// Open, non-Draft PR whose checks passed (#290). fh asks the server first,
// because a PR that changes a screen waits for Looks good. A PR that is
// behind main gets Update branch in its place, and after that update a
// note until the new checks passed (#293). A PR that conflicts with main
// gets Ask the Agent to fix, whatever its checks say (#295).
export function MergeButton({
  project,
  pr,
  label = "Merge",
  onWritten,
}: {
  project: string;
  pr: PR;
  label?: string;
  // After a merge, an Update branch or an ask: e.g. the board reads again, so the
  // row shows the PR as it is now.
  onWritten?: () => void;
}) {
  const passed = pr.state === "open" && pr.checks === "passed";
  // Only a PR fh may merge has a dialog to read.
  const green = passed && !pr.merge;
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
  if (pr.state === "open" && pr.merge === "updated")
    return (
      <span
        className="chain"
        title={`fh updated PR #${pr.number}'s branch. Merge shows again once the new checks pass.`}
      >
        Branch updated · checks running
      </span>
    );
  if (pr.state === "open" && pr.merge === "dirty")
    return <AskFixButton project={project} pr={pr} onAsked={onWritten} />;
  if (passed && pr.merge === "behind")
    return <UpdateBranchButton project={project} pr={pr} onUpdated={onWritten} />;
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
      onClick={() =>
        showAct((close) => (
          <MergeDialog project={project} view={view} onClose={close} onMerged={onWritten} />
        ))
      }
    >
      {label}
    </button>
  );
}

// openMerge opens the Merge dialog for PR number, as the Inbox item Merge
// PR #N does (#292): fh has already said the PR can merge, so the button
// is there before the dialog's own read. It answers why no dialog opened,
// or "" when one did. on.merged runs once the merge went through, on.closed
// when the dialog closes.
export async function openMerge(
  project: string,
  number: number,
  on: { merged?: () => void; closed?: () => void } = {},
): Promise<string> {
  const view = await readView(project, number);
  if (!view) return "fh is not reachable";
  if ("reason" in view) return view.error;
  showAct((close) => (
    <MergeDialog
      project={project}
      view={view}
      onClose={() => {
        close();
        on.closed?.();
      }}
      onMerged={on.merged}
    />
  ));
  return "";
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
  const busy = phase.at === "run" || cleanup.at === "run";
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

  return (
    <ActDialog
      kind="Merge"
      title={`Merge PR #${view.number}`}
      sub={
        <>
          {view.title} · <span className="mono">{view.branch}</span>
        </>
      }
      tone={stepTone[phase.at]}
      busy={busy}
      step={phase.at}
      onClose={onClose}
      onSubmit={() => {
        if (phase.at === "ask" || phase.at === "fail") void merge();
        else if (phase.at === "ok" && !busy) onClose();
      }}
      actions={
        phase.at === "ok" ? (
          <button type="submit" className="btn primary" disabled={busy}>
            Done
          </button>
        ) : (
          <AskActions
            at={phase.at}
            label={`Merge PR #${view.number}`}
            busyLabel="Merging…"
            onClose={onClose}
          />
        )
      }
    >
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
                  fh merges only this commit. If {view.branch} moved since fh read it, gh refuses
                  and nothing is merged.
                </small>
              </dd>
            </dl>
            {view.closesTicket && (
              <div className="actd-note yes">
                <span>
                  <b>✓ Merging closes #{view.ticket}.</b> PR #{view.number}&apos;s description says{" "}
                  <span className="mono">Closes #{view.ticket}</span>.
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
                fh shows gh&apos;s message as it came. Nothing was merged or closed. Try again reads
                PR #{view.number} again first.
              </span>
            </div>
          )}
        </>
      )}
    </ActDialog>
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
      <BusyButton busy={state.at === "run"} during="Closing and removing…" onClick={onClean}>
        Close Session and remove Worktree
      </BusyButton>
      {state.at === "fail" && (
        <span className="error" role="alert">
          {state.error}
        </span>
      )}
    </div>
  );
}
