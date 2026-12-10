import { useEffect, useRef, useState } from "react";
import { Acts, useAnswered, type Answering } from "./Answered";
import { command } from "./api";
import { useConfirm } from "./Confirm";
import { AutopilotBadge, closeSpecItemId, mergeItemId } from "./Autopilot";
import type {
  CloseSpecItem,
  ConflictItem,
  MergeItem,
  NoDiscard,
  NoSessionItem,
  PRItem,
  Project,
  SessionSummary,
} from "./events";
import { LinkOrText } from "./LinkOrText";
import {
  AskFix,
  conflictPrompt,
  openMerge,
  UpdateBranch,
  useAskFix,
  useUpdateBranch,
} from "./Merge";
import { RemoveDetails, type LinkedSession } from "./Projects";
import { openCloseSpec, specName } from "./SpecDialog";

// The Inbox items fh works out for Ticket PRs (#292) and for Specs (#298,
// ADR-0016), as the mockup draws them. fh decides which PRs and Specs get
// one (internal/app pr_items.go); this draws each, opens its dialog and
// runs Update branch (#293) and Ask the Agent to fix (#295).

export function PRItems({
  items,
  projects,
  sessions,
  onOpen,
  onOpenFeature,
}: {
  items: PRItem[];
  projects: Project[];
  sessions: SessionSummary[];
  onOpen: (session: string) => void;
  onOpenFeature: (project: string, feature: string) => void;
}) {
  const projectName = (path: string) =>
    projects.find((p) => p.path === path)?.name ?? path.split("/").pop() ?? path;
  // A Session the user closed can't be opened any more.
  const opens = (id?: string) =>
    id && sessions.some((s) => s.id === id) ? () => onOpen(id) : undefined;
  // An answered item stays in place until the user leaves the Inbox (#426).
  const { shown, answering } = useAnswered(items, itemKey);
  return (
    <>
      {shown.map(({ key, item: it }) =>
        it.kind === "noSession" ? (
          <NoSession
            key={key}
            item={it}
            project={projectName(it.project)}
            onOpenFeature={() => onOpenFeature(it.project, it.feature)}
            answering={answering(key)}
          />
        ) : it.kind === "closeSpec" ? (
          <CloseSpec
            key={key}
            item={it}
            project={projectName(it.project)}
            onOpenFeature={() => onOpenFeature(it.project, it.feature)}
            answering={answering(key)}
          />
        ) : it.kind === "conflict" ? (
          <ConflictPR
            key={key}
            item={it}
            project={projectName(it.project)}
            onOpen={opens(it.session)}
            onOpenFeature={() => onOpenFeature(it.project, it.feature)}
            answering={answering(key)}
          />
        ) : (
          <MergePR
            key={key}
            item={it}
            project={projectName(it.project)}
            onOpen={opens(it.session)}
            onOpenFeature={() => onOpenFeature(it.project, it.feature)}
            answering={answering(key)}
          />
        ),
      )}
    </>
  );
}

// itemKey tells the items apart. A PR's Conflicts with main and Merge PR #N
// items share it: the second is the same PR, after its conflict was fixed.
const itemKey = (it: PRItem) =>
  it.kind === "closeSpec"
    ? `${it.project}\nspec ${it.feature}`
    : it.kind === "noSession"
      ? `${it.project}\nbranch ${it.branch}`
      : `${it.project}\n${it.pr.number}`;

// The prompt Resume adds to /implement #N (internal/app resumeNote).
const continueNote = "continue from the commits already on this branch";
// A local markdown board numbers Tickets per Spec, so the id names the
// Feature too.
const noSessionItemId = (item: NoSessionItem) =>
  `inbox-nosession:${item.project}:${item.feature}:${item.ticket}`;

// NoSession is one "#N has a branch but no Session" item (#564, ADR-0017):
// the Ticket's branch has commits that are not merged and nobody works on
// it, and Autopilot won't resume it by itself. Resume starts /implement #N
// with the continue note in the branch's Worktree, as Autopilot's resume
// does; fh takes the item out once the Session runs. A branch in an Agent
// worktree gets no Resume. Discard branch (#565) asks fh what would be
// lost, lists it in a dialog, and on Discard removes the Worktree and the
// local branch at the head the dialog showed. When fh won't discard the
// branch (noDiscard, or a refusal of the click) the item says why and the
// button is disabled.
function NoSession({
  item,
  project,
  onOpenFeature,
  answering,
}: {
  item: NoSessionItem;
  project: string;
  onOpenFeature: () => void;
  answering: Answering;
}) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const n = item.ticket;
  const where = item.worktree ? item.worktree.split("/").pop() : undefined;
  const resume = async () => {
    setBusy(true);
    setError("");
    const r = await answering.send(
      "Resumed",
      {
        mark: "↻",
        text: `Resumed #${n}`,
        what: `a Session started in ${item.branch} with ${item.starts}`,
        project: item.project,
        feature: item.feature,
      },
      () =>
        command("/api/branches/resume", {
          project: item.project,
          feature: item.feature,
          ticket: n,
        }),
    );
    setBusy(false);
    if (r && !r.ok) setError(r.error);
  };
  const [ask, dialog] = useConfirm(noSessionItemId(item));
  // A refusal of the click with a reason, such as a PR opened since fh
  // last looked, disables the button. The item stays in place with it
  // until the user leaves the Inbox, although that PR also ends the item.
  const [refused, setRefused] = useState<NoDiscard | undefined>();
  const noDiscard = item.noDiscard ?? refused;
  const discardBody = (head?: string, confirm = false, sessions: LinkedSession[] = []) => ({
    project: item.project,
    feature: item.feature,
    ticket: n,
    branch: item.branch,
    head: head ?? "",
    confirm,
    sessions: sessions.map((s) => s.id),
  });
  const refusal = (r: { ok: false; error: string; body?: unknown }) => {
    const reason = (r.body as { reason?: string } | undefined)?.reason;
    // A new commit or a changed Session asks the user to look again; the
    // other reasons hold until the item changes.
    if (!reason || reason === "moved" || reason === "sessions") return setError(r.error);
    const why = { reason, message: r.error };
    setRefused(why);
    answering.keep({ ...item, noDiscard: why });
  };
  const discard = async () => {
    setBusy(true);
    setError("");
    const r = await command("/api/branches/discard", discardBody());
    setBusy(false);
    if (!r.ok) return refusal(r);
    const lost = r.body as DiscardPreview;
    const go = await ask({
      title: `Discard ${item.branch}?`,
      body: (
        <>
          fh removes {lost.worktree ? "the Worktree and " : ""}the local branch{" "}
          <span className="mono">{item.branch}</span>. These commits are not in origin/main and are
          lost on this machine:
        </>
      ),
      details: (
        <>
          <div className="running">
            <ul aria-label="Commits that would be lost">
              {lost.commits.map((c) => (
                <li key={c.sha}>
                  <span className="mono">{c.sha}</span>
                  <b>{c.subject}</b>
                </li>
              ))}
            </ul>
          </div>
          <RemoveDetails sessions={lost.sessions} />
          <p>The branch on GitHub stays.</p>
        </>
      ),
      action: lost.sessions.length ? "Close Session and discard" : "Discard",
      danger: true,
    });
    if (!go) return;
    const done = await answering.send(
      "Discarded",
      {
        mark: "✕",
        text: `Discarded ${item.branch}`,
        what: `${lost.commits.length} commit${lost.commits.length === 1 ? "" : "s"} of #${n}; the branch on GitHub stays`,
        project: item.project,
        feature: item.feature,
      },
      () => command("/api/branches/discard", discardBody(lost.head, true, lost.sessions)),
    );
    if (done && !done.ok) refusal(done);
  };
  return (
    <div
      className="ibox stop"
      data-kind="nosession"
      data-ap="waiting"
      id={noSessionItemId(item)}
      tabIndex={-1}
      role="group"
      aria-label={`#${n} has a branch but no Session: ${item.ticketTitle}`}
    >
      <div>
        <div className="meta">
          <span>
            {project} · {item.featureTitle} · #{n}
          </span>
          <button type="button" className="btn small" onClick={onOpenFeature}>
            Open Feature
          </button>
        </div>
        <div className="kind">
          <strong>#{n} has a branch but no Session</strong>
          <span className="mono">{item.branch}</span>
          <span className="crumb">{item.ticketTitle}</span>
        </div>
        <div className="why">
          {item.agentWorktree ? (
            <>
              #{n}&apos;s branch is in an Agent worktree. fh starts no Session there, so it offers
              no Resume.
            </>
          ) : (
            <>
              <span className="mono">{item.branch}</span> has commits that are not merged, and no
              Session works on it.
            </>
          )}
        </div>
        {!item.agentWorktree && (
          <div className="goes2">
            Resume starts <span className="mono">/implement #{n}</span> with &ldquo;{continueNote}
            &rdquo; and the Project&apos;s Agent, {item.starts},{" "}
            {where ? (
              <>
                in the Worktree <span className="mono">{where}</span>.
              </>
            ) : (
              <>
                in a new Worktree on <span className="mono">{item.branch}</span>.
              </>
            )}
          </div>
        )}
        {noDiscard && (
          <div className="goes2 no-discard">Can&apos;t discard: {noDiscard.message}.</div>
        )}
        {error && (
          <p className="error" role="alert">
            {error}
          </p>
        )}
      </div>
      <Acts label={answering.label}>
        <button
          type="button"
          className="btn"
          disabled={busy || noDiscard !== undefined}
          title={noDiscard?.message}
          onClick={() => void discard()}
        >
          Discard branch
        </button>
        {!item.agentWorktree && (
          <button
            type="button"
            className="btn primary"
            disabled={busy}
            onClick={() => void resume()}
          >
            Resume
          </button>
        )}
      </Acts>
      {dialog}
    </div>
  );
}

// DiscardPreview is what Discard branch would lose, as fh answers before
// the confirm (internal/app registerDiscardRoute).
type DiscardPreview = {
  branch: string;
  worktree: string; // "" when the branch has no Worktree
  head: string;
  commits: { sha: string; subject: string }[];
  // The Exited Sessions in the Worktree, which Discard closes with it.
  sessions: LinkedSession[];
};

// ConflictPR is one "Conflicts with main" item: the PR can't merge until
// its branch is rebased. Ask the Agent to fix sends that turn to the PR's
// Session, or starts one; fh takes the item out while the Agent works,
// and for good once it reads the PR as no longer conflicting.
function ConflictPR({
  item,
  project,
  onOpen,
  onOpenFeature,
  answering,
}: {
  item: ConflictItem;
  project: string;
  onOpen?: () => void;
  onOpenFeature: () => void;
  answering: Answering;
}) {
  const n = item.pr.number;
  const { asking, error, send } = useAskFix(item.project, n, undefined, item.held);
  const ask = async () => {
    if (!answering.begin()) return;
    if (await send())
      answering.finish("Asked the Agent to fix", {
        mark: "↻",
        text: `Asked the Agent to fix PR #${n}`,
        what: item.held
          ? `a new Session started in ${item.held}`
          : item.starts
            ? `a new Session started in ${item.branch} with ${item.starts}`
            : `queued as the next turn of #${item.ticket}'s Session`,
        project: item.project,
        feature: item.feature,
      });
    else answering.cancel();
  };
  return (
    <div
      className="ibox stop"
      data-kind="conflict"
      data-ap="waiting"
      role="group"
      aria-label={`Conflicts with main: PR #${n}, ${item.ticketTitle}`}
    >
      <div>
        <div className="meta">
          {item.autopilot ? (
            <AutopilotBadge
              status={{
                project: item.project,
                feature: item.feature,
                kind: "waiting",
                reason: "conflicts",
              }}
            />
          ) : (
            <span className="pill-hand" title="Not opened by Autopilot">
              PR opened by hand
            </span>
          )}
          <span>
            {project} · {item.featureTitle} · #{item.ticket}
          </span>
          <button type="button" className="btn small" onClick={onOpenFeature}>
            Open Feature
          </button>
          {onOpen && (
            <button type="button" className="btn small" onClick={onOpen}>
              Open Session
            </button>
          )}
        </div>
        <div className="kind">
          <strong>Conflicts with main</strong>
          <span className="mono">
            <LinkOrText url={item.pr.url} title={`Pull request #${n} on GitHub`}>
              PR #{n} ↗
            </LinkOrText>
          </span>
          <span className="crumb">{item.ticketTitle}</span>
        </div>
        <div className="why">
          PR #{n} can&apos;t merge: it conflicts with main.
          {item.tried &&
            " Autopilot asked its Agent twice to rebase. Both turns ended with the PR still conflicting, so it stops here."}
        </div>
        <div className="prstrip">
          <span className="goes2">
            {item.held ? (
              <>
                <span className="mono">{item.branch}</span> is checked out in{" "}
                <span className="mono">{item.held}</span>, a Worktree fh didn&apos;t create. Fix in
                that Worktree starts a Session there with the Project&apos;s Agent and the prompt
              </>
            ) : item.starts ? (
              <>
                No Session runs in <span className="mono">{item.branch}</span>, so Ask the Agent to
                fix starts a new one there with the Project&apos;s Agent, {item.starts}, and the
                prompt
              </>
            ) : (
              <>fh sends this to #{item.ticket}&apos;s Session as its next turn:</>
            )}{" "}
            <span className="mono">{conflictPrompt}</span>.
          </span>
          <BranchGraph branch={item.branch} state="dirty" />
        </div>
        {error && (
          <p className="error" role="alert">
            {error}
          </p>
        )}
      </div>
      <Acts label={answering.label}>
        <AskFix number={n} asking={asking} held={item.held} onClick={() => void ask()} />
      </Acts>
    </div>
  );
}

// What a Merge PR #N item shows, as the mockup's prItem names it. ready:
// Merge. behind: Update branch. upd: gh pr update-branch runs. run: the
// branch is updated and its checks run again.
type ItemState = "ready" | "behind" | "upd" | "run";

// MergePR is one "Merge PR #N" item. Its Merge opens the dialog the Ticket
// row opens; the item goes by itself once fh reads the PR as Merged. While
// the PR is behind main it offers Update branch in place of Merge, and it
// stays while the new checks run, so Merge comes back in the same place.
function MergePR({
  item,
  project,
  onOpen,
  onOpenFeature,
  answering,
}: {
  item: MergeItem;
  project: string;
  onOpen?: () => void;
  onOpenFeature: () => void;
  answering: Answering;
}) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const n = item.pr.number;
  // The item is kept from the click: fh drops it as soon as it reads the
  // PR as Merged, which can come before the dialog's own answer.
  const merge = async () => {
    if (!answering.begin()) return;
    setBusy(true);
    const why = await openMerge(item.project, n, {
      merged: () =>
        answering.finish("Merged", {
          mark: "✓",
          text: `Merged PR #${n}`,
          what: `${project} · ${item.ticketTitle}`,
          project: item.project,
          feature: item.feature,
        }),
      closed: answering.cancel,
    });
    setBusy(false);
    setError(why);
    if (why) answering.cancel();
  };
  const upd = useUpdateBranch(item.project, item.pr);
  const state: ItemState =
    item.pr.merge === "updated"
      ? "run"
      : upd.updating
        ? "upd"
        : item.pr.merge === "behind"
          ? "behind"
          : "ready";
  // Merge is back after an update: the item flashes once.
  const was = useRef(item.pr.merge);
  const [flip, setFlip] = useState(false);
  useEffect(() => {
    if (was.current !== item.pr.merge) setFlip(was.current === "updated" && !item.pr.merge);
    was.current = item.pr.merge;
  }, [item.pr.merge]);
  const passed = item.checks.filter((c) => c.result === "passed").length;
  // After an update GitHub can still list the old commit's checks, all
  // passed, for a moment. They are not the new ones: the item says so and
  // dims them, as while gh runs.
  const old = state === "upd" || (state === "run" && passed === item.checks.length);
  const shown = error || upd.error;
  return (
    <div
      className={`ibox stop${state === "run" || state === "upd" ? " is-run" : ""}${flip ? " flip" : ""}`}
      data-kind="merge"
      data-ap="waiting"
      // The idle reason "PR #N waits for your merge" opens this item (#560).
      id={mergeItemId(item.project, n)}
      tabIndex={-1}
      role="group"
      aria-label={`Merge PR #${n}: ${item.ticketTitle}`}
    >
      <div>
        <div className="meta">
          {item.autopilot ? (
            <AutopilotBadge
              status={{
                project: item.project,
                feature: item.feature,
                kind: "waiting",
                reason: "merge",
              }}
            />
          ) : (
            <span className="pill-hand" title="Not opened by Autopilot">
              PR opened by hand
            </span>
          )}
          <span>
            {project} · {item.featureTitle} · #{item.ticket}
          </span>
          <button type="button" className="btn small" onClick={onOpenFeature}>
            Open Feature
          </button>
          {onOpen && (
            <button type="button" className="btn small" onClick={onOpen}>
              Open Session
            </button>
          )}
        </div>
        <div className="kind">
          <strong>Merge PR #{n}</strong>
          <span className="mono">
            <LinkOrText url={item.pr.url} title={`Pull request #${n} on GitHub`}>
              PR #{n} ↗
            </LinkOrText>
          </span>
          <span className="crumb">{item.ticketTitle}</span>
        </div>
        <div className="why" aria-live="polite">
          {state === "ready" && (
            <>
              Checks passed.
              {item.looksGood && " You said Looks good at Screenshot review."}
              {item.closesTicket && ` Merging closes #${item.ticket}.`}
              {item.alsoClose &&
                ` The PR doesn't close #${item.ticket}; the Merge dialog offers to close it.`}
            </>
          )}
          {state === "behind" && (
            <>
              <span className="mono">{item.branch}</span> is behind main, and {project} merges only
              up-to-date branches. Update branch adds a merge commit, GitHub&apos;s default; Merge
              shows again once the new checks pass.
            </>
          )}
          {state === "upd" && (
            <>
              Running <span className="mono">gh pr update-branch {n}</span>…
            </>
          )}
          {state === "run" &&
            (old
              ? "Branch updated with a merge commit. The new checks haven't started yet. Merge shows once all of them pass."
              : `Branch updated with a merge commit. The checks run again: ${passed} of ${item.checks.length} passed. Merge shows once all of them pass.`)}
        </div>
        <div className="prstrip">
          <span
            className="chks"
            role="img"
            aria-label={
              old
                ? "Checks: the new ones haven't started yet"
                : `Checks: ${passed} of ${item.checks.length} passed`
            }
          >
            {item.checks.map((c, i) =>
              state === "run" && c.result !== "passed" ? (
                <span key={i} className="chk run">
                  <i aria-hidden="true" />
                  {c.name || "check"}
                </span>
              ) : (
                <span key={i} className={`chk ok${old ? " stale" : ""}`}>
                  ✓ {c.name || "check"}
                </span>
              ),
            )}
          </span>
          <BranchGraph branch={item.branch} state={state} />
        </div>
        {shown && (
          <p className="error" role="alert">
            {shown}
          </p>
        )}
      </div>
      <Acts label={answering.label}>
        {state === "ready" && (
          <button
            type="button"
            className="btn primary"
            disabled={busy}
            onClick={() => void merge()}
          >
            Merge
          </button>
        )}
        {(state === "behind" || state === "upd") && (
          <UpdateBranch number={n} updating={state === "upd"} onClick={upd.update} />
        )}
        {state === "run" && <span className="chain">Checks running…</span>}
      </Acts>
    </div>
  );
}

// CloseSpec is one "Close Spec #N" item: every Ticket of an open Spec is
// closed. Its button opens the dialog the Feature page opens; fh takes the
// item out once it has closed the Spec.
function CloseSpec({
  item,
  project,
  onOpenFeature,
  answering,
}: {
  item: CloseSpecItem;
  project: string;
  onOpenFeature: () => void;
  answering: Answering;
}) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const name = specName({ id: item.feature, ref: item.ref });
  // Kept from the click, as Merge PR #N is.
  const close = async () => {
    if (!answering.begin()) return;
    setBusy(true);
    const why = await openCloseSpec(
      item.project,
      {
        id: item.feature,
        ref: item.ref,
        title: item.featureTitle,
        projectName: project,
        tickets: item.tickets,
      },
      {
        openFeature: onOpenFeature,
        written: () =>
          answering.finish("Closed", {
            mark: "✓",
            text: `Closed ${name}`,
            what: `${item.featureTitle} is Shipped${item.retro ? " · Autopilot started the retro now" : ""}`,
            project: item.project,
            feature: item.feature,
          }),
        closed: answering.cancel,
      },
    );
    setBusy(false);
    setError(why);
    if (why) answering.cancel();
  };
  return (
    <div
      className="ibox stop"
      data-kind="closespec"
      data-ap="waiting"
      // The idle reason "All Tickets closed: close the Spec" opens it (#560).
      id={closeSpecItemId(item.project, item.feature)}
      tabIndex={-1}
      role="group"
      aria-label={`Close ${name}: ${item.featureTitle}`}
    >
      <div>
        <div className="meta">
          <AutopilotBadge
            status={{
              project: item.project,
              feature: item.feature,
              kind: "waiting",
              reason: "close-spec",
            }}
          />
          <span>
            {project} · {item.featureTitle}
          </span>
          <button type="button" className="btn small" onClick={onOpenFeature}>
            Open Feature
          </button>
        </div>
        <div className="kind">
          <strong>Close {name}</strong>
          <span className="mono">
            <LinkOrText
              url={item.url}
              title={item.ref.startsWith("#") ? `${name} on GitHub` : item.ref}
            >
              {name} ↗
            </LinkOrText>
          </span>
        </div>
        <div className="why">
          Every Ticket of {name} is closed.{" "}
          {item.retro ? (
            <>
              {item.featureTitle} is in Now, so closing the Spec starts Autopilot's{" "}
              <b className="mono">/retro</b> at once.
            </>
          ) : (
            "After you close it, Start Retro shows on the Feature page."
          )}
        </div>
        <div className="spec-done">
          <Ring done={item.tickets.length} of={item.tickets.length} />
          <ul aria-label="Tickets">
            {item.tickets.map((t) => (
              <li key={t.number}>
                <i aria-hidden="true">✓</i>
                <span className="mono">#{t.number}</span>
                {t.title}
                {t.merged.length > 0 && (
                  <span className="crumb">
                    · merged in {t.merged.map((n) => `PR #${n}`).join(", ")}
                  </span>
                )}
              </li>
            ))}
          </ul>
        </div>
        {error && (
          <p className="error" role="alert">
            {error}
          </p>
        )}
      </div>
      <Acts label={answering.label}>
        <button type="button" className="btn primary" disabled={busy} onClick={() => void close()}>
          Close {name}
        </button>
      </Acts>
    </div>
  );
}

// Ring is the mockup's ring: how many of the Spec's Tickets are closed.
// The list beside it says the same in words, so it is hidden from a
// screen reader.
function Ring({ done, of }: { done: number; of: number }) {
  return (
    <svg className="ring" viewBox="0 0 46 46" aria-hidden="true">
      <circle className="ring-bg" cx="23" cy="23" r="18" />
      <circle
        className="ring-fg"
        cx="23"
        cy="23"
        r="18"
        pathLength="100"
        strokeDasharray={`${of ? (done / of) * 100 : 0} 100`}
        transform="rotate(-90 23 23)"
      />
      <text x="23" y="27" textAnchor="middle">
        {done}/{of}
      </text>
    </svg>
  );
}

const graphTone = {
  ready: "done",
  behind: "waiting",
  upd: "running",
  run: "running",
  dirty: "failed",
} as const;
const graphLabel = {
  ready: "ready to merge into main",
  behind: "behind main",
  upd: "adding a merge commit",
  run: "merge commit · checks running",
  dirty: "conflicts with main",
} as const;

// BranchGraph is the mockup's gitGraph: main below, the PR's branch above,
// and what happens next. ready: a dashed line flows from the branch's head
// into main, where the merge lands. behind: main's new commits pulse, and
// a dotted line shows the merge commit Update branch adds. upd and run:
// that merge commit, drawn in. GitHub doesn't say how many commits the
// branch is behind, so the graph always draws three. dirty: the branch
// runs into main and stops at a ✖.
function BranchGraph({ branch, state }: { branch: string; state: ItemState | "dirty" }) {
  const label = graphLabel[state];
  const updated = state === "upd" || state === "run";
  return (
    <svg
      className="gg"
      viewBox="0 0 256 64"
      data-ap={graphTone[state]}
      role="img"
      aria-label={`${branch}: ${label}`}
    >
      <path className="gg-main" d="M6 44 H250" />
      <path className="gg-br" d="M30 44 C46 44 40 16 58 16 H154" />
      {state === "ready" && (
        <>
          <path className="gg-go" d="M154 16 H170 C190 16 184 44 206 44" />
          <circle className="gg-halo" cx="206" cy="44" r="10" />
          <circle className="gg-tgt" cx="206" cy="44" r="4.5" />
        </>
      )}
      {state === "dirty" && (
        <>
          <path className="gg-go" d="M154 16 H170 C190 16 184 44 206 44" />
          <circle className="gg-halo" cx="206" cy="44" r="11" />
          <path className="gg-x" d="M201 39 L211 49 M211 39 L201 49" />
        </>
      )}
      {state === "behind" && (
        <>
          <path className="gg-ghost" d="M148 44 C166 44 160 16 182 16" />
          <path className="gg-ghost" d="M154 16 H176" />
          <circle className="gg-ghostc" cx="182" cy="16" r="4.5" />
        </>
      )}
      {updated && (
        <>
          <path
            className={`gg-sync${state === "upd" ? " draw" : ""}`}
            d="M148 44 C166 44 160 16 182 16"
          />
          <path className="gg-sync" d="M154 16 H182" />
        </>
      )}
      <circle className="gg-cm" cx="14" cy="44" r="4" />
      <circle className="gg-cm" cx="30" cy="44" r="4.5" />
      {state !== "ready" &&
        (state === "dirty" ? [92, 120] : [92, 120, 148]).map((x) => (
          <circle
            key={x}
            className={state === "behind" ? "gg-new" : "gg-cm"}
            cx={x}
            cy="44"
            r="4.5"
          />
        ))}
      {[76, 104, 132].map((x) => (
        <circle key={x} className="gg-bc" cx={x} cy="16" r="4" />
      ))}
      <circle className={updated ? "gg-bc" : "gg-head"} cx="154" cy="16" r="5.5" />
      {updated && (
        <>
          <circle className="gg-ring" cx="182" cy="16" r="5.5" />
          <circle className="gg-head" cx="182" cy="16" r="5.5" />
        </>
      )}
      <text x="58" y="7">
        {branch}
      </text>
      <text x="6" y="61">
        main
      </text>
      {state === "behind" ? (
        <text className="c" x="120" y="61" textAnchor="middle">
          {label}
        </text>
      ) : (
        <text className="c" x="250" y="61" textAnchor="end">
          {label}
        </text>
      )}
    </svg>
  );
}
