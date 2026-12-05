import { useEffect, useState } from "react";
import { command, get } from "./api";
import { BusyButton, useBusy } from "./Busy";
import { AutopilotBadge, AutopilotLive } from "./Autopilot";
import type { AutopilotStatus, SessionSummary } from "./events";
import { ScreenshotReview, awaitingScreens } from "./ScreenshotReview";

// Autopilot's Stop points in the Inbox (#199, ADR-0014), as the mockup
// draws them. fh works out which Feature waits where (the Autopilot
// status); this draws an item for each and sends the user's action.

// The Feature names a Stop point item shows, from GET /api/roadmap: every
// open Feature with a Spec, so every Spec that can wait at Approve spec.
type RoadmapData = {
  projects: { path: string; name: string }[];
  features: { project: string; id: string; title: string; ref: string; url?: string }[];
};

// awaitingApproval is every Feature that waits at Approve spec.
export function awaitingApproval(statuses: AutopilotStatus[]): AutopilotStatus[] {
  return statuses.filter((s) => s.kind === "waiting" && s.reason === "spec-approval");
}

// stuckAfterRework is every Feature whose Ticket's review still found
// problems after 2 Rework rounds (#113): Autopilot starts nothing more for
// that Ticket.
export function stuckAfterRework(statuses: AutopilotStatus[]): AutopilotStatus[] {
  return statuses.filter((s) => s.kind === "waiting" && s.reason === "stuck-after-rework");
}

// awaitingUser is every Stop point item the Inbox shows.
export function awaitingUser(statuses: AutopilotStatus[]): AutopilotStatus[] {
  return [
    ...awaitingApproval(statuses),
    ...awaitingScreens(statuses),
    ...stuckAfterRework(statuses),
  ];
}

// What the user did just now, under the items: the row keeps the Feature's
// live Autopilot status, so the user sees it move on.
type Done = {
  key: string;
  project: string;
  feature: string;
  text: string;
  what: string;
  mark?: string;
};

const keyOf = (s: { project: string; feature: string }) => `${s.project}\n${s.feature}`;

export function StopPoints({
  statuses,
  sessions,
  onOpen,
}: {
  statuses: AutopilotStatus[];
  sessions: SessionSummary[];
  onOpen: (session: string) => void;
}) {
  const waiting = awaitingApproval(statuses);
  const screens = awaitingScreens(statuses);
  const stuck = stuckAfterRework(statuses);
  const [names, setNames] = useState<RoadmapData>();
  const [done, setDone] = useState<Done[]>([]);
  const want = awaitingUser(statuses).map(keyOf).join("|");
  // Read the names again whenever another Feature starts to wait.
  useEffect(() => {
    if (!want) return;
    void get<RoadmapData>("/api/roadmap").then((d) => {
      if (d) setNames(d);
    });
  }, [want]);

  const feature = (s: { project: string; feature: string }) =>
    names?.features.find((f) => f.project === s.project && f.id === s.feature);
  const projectName = (path: string) =>
    names?.projects.find((p) => p.path === path)?.name ?? path.split("/").pop() ?? path;
  const statusOf = (d: Done) => statuses.find((s) => keyOf(s) === d.key);

  if (awaitingUser(statuses).length === 0 && done.length === 0) return null;
  return (
    <>
      {waiting.map((s) => {
        const f = feature(s);
        return (
          <ApproveSpec
            key={keyOf(s)}
            status={s}
            title={f?.title ?? s.feature}
            specRef={f?.ref ?? s.feature}
            url={f?.url}
            project={projectName(s.project)}
            onApproved={() =>
              setDone((d) => [
                {
                  key: keyOf(s),
                  project: s.project,
                  feature: s.feature,
                  text: `Approved ${f?.title ?? s.feature}`,
                  what: `ready-for-agent set · Autopilot stepped ${projectName(s.project)} now`,
                },
                ...d.filter((x) => x.key !== keyOf(s)),
              ])
            }
            onRejected={() =>
              setDone((d) => [
                {
                  key: keyOf(s),
                  project: s.project,
                  feature: s.feature,
                  mark: "↩",
                  text: `Rejected ${f?.title ?? s.feature}`,
                  what: `note added to ${f?.ref ?? s.feature} · Autopilot revises it with /to-spec`,
                },
                ...d.filter((x) => x.key !== keyOf(s)),
              ])
            }
          />
        );
      })}
      {screens.map((s) => {
        const title = feature(s)?.title ?? s.feature;
        return (
          <ScreenshotReview
            key={`${keyOf(s)}\n${s.ticket ?? ""}`}
            status={s}
            title={title}
            project={projectName(s.project)}
            onLooksGood={(pr) =>
              setDone((d) => [
                {
                  key: keyOf(s),
                  project: s.project,
                  feature: s.feature,
                  text: `Looks good: ${pr ? `PR #${pr}` : `#${s.ticket ?? ""}`}`,
                  what: "Screen reviewed in fh, posted on the PR · now at merge",
                },
                ...d.filter((x) => x.key !== keyOf(s)),
              ])
            }
            onRequestedChanges={(pr) =>
              setDone((d) => [
                {
                  key: keyOf(s),
                  project: s.project,
                  feature: s.feature,
                  mark: "↩",
                  text: `Changes requested on ${pr ? `PR #${pr}` : `#${s.ticket ?? ""}`}`,
                  what: `note posted on the PR · sent to #${s.ticket ?? ""}'s Session as its next turn`,
                },
                ...d.filter((x) => x.key !== keyOf(s)),
              ])
            }
          />
        );
      })}
      {stuck.map((s) => (
        <StuckAfterRework
          key={keyOf(s)}
          status={s}
          title={feature(s)?.title ?? s.feature}
          project={projectName(s.project)}
          // A Session the user closed can't be opened any more.
          onOpen={
            s.session && sessions.some((x) => x.id === s.session)
              ? () => onOpen(s.session ?? "")
              : undefined
          }
        />
      ))}
      {done.length > 0 && (
        <div className="justnow">
          <h3>Just now</h3>
          {done.map((d) => {
            const st = statusOf(d);
            return (
              <div key={d.key} className="jn">
                <span className="ok" aria-hidden="true">
                  {d.mark ?? "✓"}
                </span>
                <strong>{d.text}</strong>
                <span className="what">{d.what}</span>
                {st && <AutopilotBadge status={st} />}
                {st && <AutopilotLive status={st} />}
              </div>
            );
          })}
        </div>
      )}
    </>
  );
}

// ApproveSpec is one "Approve spec" item: Approve, or Reject with a note
// (#225).
function ApproveSpec(props: {
  status: AutopilotStatus;
  title: string;
  specRef: string;
  url?: string;
  project: string;
  onApproved: () => void;
  onRejected: () => void;
}) {
  const [busy, run] = useBusy();
  const [error, setError] = useState("");
  // note is the open Reject note box's text; undefined while it is closed.
  const [note, setNote] = useState<string>();
  const reject = async () => {
    const r = await run("reject", () =>
      command("/api/autopilot/reject", {
        project: props.status.project,
        feature: props.status.feature,
        note: note ?? "",
      }),
    );
    if (!r) return;
    setError(r.ok ? "" : r.error);
    if (r.ok) {
      setNote(undefined);
      props.onRejected();
    }
  };
  const approve = async () => {
    const r = await run("approve", () =>
      command("/api/autopilot/approve", {
        project: props.status.project,
        feature: props.status.feature,
      }),
    );
    if (!r) return;
    setError(r.ok ? "" : r.error);
    // The item goes away by itself once fh's Autopilot status moves on.
    if (r.ok) props.onApproved();
  };
  return (
    <div
      className="ibox stop"
      data-ap="waiting"
      role="group"
      aria-label={`Approve spec: ${props.title}`}
    >
      <div>
        <div className="meta">
          <AutopilotBadge status={props.status} />
          <span>
            {props.project} · {props.title}
          </span>
        </div>
        <div className="kind">
          <strong>Approve spec</strong>
          {props.url ? (
            <a className="mono" href={props.url} target="_blank" rel="noreferrer">
              {props.specRef}
            </a>
          ) : (
            <span className="mono">{props.specRef}</span>
          )}
        </div>
        <div className="why">
          Autopilot stops here before it makes Tickets. Approve labels the Spec{" "}
          <span className="mono">ready-for-agent</span> and starts{" "}
          <b className="mono">/{props.status.skill ?? "to-tickets"}</b> at once.
        </div>
        {note !== undefined && (
          <div className="note-box">
            <label htmlFor={`note-${props.status.feature}`}>
              {/* A GitHub ref is "#N"; a local one is a path, with a VS Code url. */}
              {props.specRef.startsWith("#")
                ? `Why reject? fh posts this on Spec ${props.specRef}.`
                : `Why reject? fh adds this to ${props.specRef} under Review notes.`}
            </label>
            <textarea
              id={`note-${props.status.feature}`}
              value={note}
              placeholder="What the Spec gets wrong or leaves out"
              onChange={(e) => setNote(e.target.value)}
              autoFocus
            />
            <span className="goes">
              Then fh sends it to the Autopilot Session that wrote the Spec, or starts a new one
              with <b className="mono">/to-spec</b>, your note and the Spec. When the revision ends,
              a new Approve spec item comes back here.
            </span>
            <div className="row">
              <button type="button" className="btn" onClick={() => setNote(undefined)}>
                Cancel
              </button>
              <BusyButton
                className="btn primary"
                busy={busy === "reject"}
                during="Posting…"
                disabled={busy !== "" || note.trim() === ""}
                onClick={() => void reject()}
              >
                Post and send
              </BusyButton>
            </div>
          </div>
        )}
        {error && (
          <p className="error" role="alert">
            {error}
          </p>
        )}
      </div>
      <div className="acts">
        <BusyButton
          className="btn primary"
          busy={busy === "approve"}
          during="Approving…"
          disabled={busy !== ""}
          onClick={() => void approve()}
        >
          Approve
        </BusyButton>
        <button
          type="button"
          className="btn"
          disabled={busy !== ""}
          aria-expanded={note !== undefined}
          onClick={() => setNote((n) => (n === undefined ? "" : undefined))}
        >
          Reject
        </button>
      </div>
    </div>
  );
}

// StuckAfterRework is one "Stuck after rework" item (#113): the review of a
// Ticket still found problems after 2 Rework rounds. It has nothing to
// click but the Session, where the user takes the Ticket over.
function StuckAfterRework(props: {
  status: AutopilotStatus;
  title: string;
  project: string;
  onOpen?: () => void;
}) {
  const ticket = props.status.ticket ? `#${props.status.ticket}` : "";
  return (
    <div
      className="ibox stop"
      data-ap="waiting"
      role="group"
      aria-label={`Stuck after rework: ${props.title} ${ticket}`.trim()}
    >
      <div>
        <div className="meta">
          <AutopilotBadge status={props.status} />
          <span>
            {props.project} · {props.title}
          </span>
        </div>
        <div className="kind">
          <strong>Stuck after rework</strong>
          <span className="mono">{ticket}</span>
        </div>
        <div className="why">
          The review of {ticket} still found problems after 2 Rework rounds, so Autopilot starts
          nothing more for this Ticket. Take it over in its Session, then merge or close its PR.
        </div>
        {!props.onOpen && <div className="why">Its Session is closed.</div>}
      </div>
      {props.onOpen && (
        <div className="acts">
          <button type="button" className="btn primary" onClick={props.onOpen}>
            Open Session
          </button>
        </div>
      )}
    </div>
  );
}
