import { useEffect, useState } from "react";
import { command, get } from "./api";
import { BusyButton, useBusy } from "./Busy";
import { Acts, useAnswered, type Answering } from "./Answered";
import { AutopilotBadge } from "./Autopilot";
import type { AutopilotStatus, RoadmapCandidate, SessionSummary } from "./events";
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

// roadmapCandidates is every Project's Roadmap candidates Stop point
// (#702): a status of the Project, with no Feature.
export function roadmapCandidates(statuses: AutopilotStatus[]): AutopilotStatus[] {
  return statuses.filter((s) => s.kind === "waiting" && s.reason === "roadmap-candidates");
}

// triageProposals is every Project's open Triage proposal (#703): a status
// of the Project, with no Feature, whose ticket is the issue.
export function triageProposals(statuses: AutopilotStatus[]): AutopilotStatus[] {
  return statuses.filter((s) => s.kind === "waiting" && s.reason === "triage-proposal");
}

// awaitingUser is every Stop point item the Inbox shows.
export function awaitingUser(statuses: AutopilotStatus[]): AutopilotStatus[] {
  return [
    ...awaitingApproval(statuses),
    ...awaitingScreens(statuses),
    ...stuckAfterRework(statuses),
    ...roadmapCandidates(statuses),
    ...triageProposals(statuses),
  ];
}

const keyOf = (s: { project: string; feature: string }) => `${s.project}\n${s.feature}`;
// itemKey tells the Stop point items apart, also two of one Feature.
const itemKey = (s: AutopilotStatus) => `${s.reason}\n${keyOf(s)}\n${s.ticket ?? ""}`;

export function StopPoints({
  statuses,
  sessions,
  onOpen,
}: {
  statuses: AutopilotStatus[];
  sessions: SessionSummary[];
  onOpen: (session: string) => void;
}) {
  const [names, setNames] = useState<RoadmapData>();
  const waiting = awaitingUser(statuses);
  // An answered item stays in place until the user leaves the Inbox (#426).
  const { shown, answering } = useAnswered(waiting, itemKey);
  const want = waiting.map(keyOf).join("|");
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
  // An answered item shows its Feature's live Autopilot status, so the user
  // sees it move on; a waiting one shows its own.
  const live = (s: AutopilotStatus) => statuses.find((x) => keyOf(x) === keyOf(s)) ?? s;

  return (
    <>
      {shown.map(({ key, item: s }) => {
        const f = feature(s);
        if (s.reason === "spec-approval")
          return (
            <ApproveSpec
              key={key}
              status={s}
              title={f?.title ?? s.feature}
              specRef={f?.ref ?? s.feature}
              url={f?.url}
              project={projectName(s.project)}
              live={live(s)}
              answering={answering(key)}
            />
          );
        if (s.reason === "screenshot-review")
          return (
            <ScreenshotReview
              key={key}
              status={s}
              title={f?.title ?? s.feature}
              project={projectName(s.project)}
              live={live(s)}
              answering={answering(key)}
            />
          );
        if (s.reason === "roadmap-candidates")
          return (
            <RoadmapCandidates
              key={key}
              status={s}
              project={projectName(s.project)}
              url={(id) => feature({ project: s.project, feature: id })?.url}
              answering={answering(key)}
            />
          );
        // A Session the user closed can't be opened any more.
        const open =
          s.session && sessions.some((x) => x.id === s.session)
            ? () => onOpen(s.session ?? "")
            : undefined;
        if (s.reason === "triage-proposal")
          return (
            <TriageProposalItem
              key={key}
              status={s}
              project={projectName(s.project)}
              onOpen={open}
              answering={answering(key)}
            />
          );
        return (
          <StuckAfterRework
            key={key}
            status={s}
            title={f?.title ?? s.feature}
            project={projectName(s.project)}
            onOpen={open}
          />
        );
      })}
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
  live: AutopilotStatus; // the Feature's Autopilot status now
  answering: Answering; // keeps the item in place once answered (#426)
}) {
  const [busy, run] = useBusy();
  const [error, setError] = useState("");
  // note is the open Reject note box's text; undefined while it is closed.
  const [note, setNote] = useState<string>();
  const feature = { project: props.status.project, feature: props.status.feature };
  const reject = async () => {
    const r = await run("reject", () =>
      props.answering.send(
        "Rejected",
        {
          mark: "↩",
          text: `Rejected ${props.title}`,
          what: `note added to ${props.specRef} · Autopilot revises it with /to-spec`,
          ...feature,
        },
        () =>
          command("/api/autopilot/reject", {
            project: props.status.project,
            feature: props.status.feature,
            note: note ?? "",
          }),
      ),
    );
    // The note stays, read-only, with the answered item: closing it would
    // shrink the item and move the next one up under the pointer (#426).
    if (r) setError(r.ok ? "" : r.error);
  };
  const approve = async () => {
    const r = await run("approve", () =>
      props.answering.send(
        "Approved",
        {
          mark: "✓",
          text: `Approved ${props.title}`,
          what: `ready-for-agent set · Autopilot stepped ${props.project} now`,
          ...feature,
        },
        () =>
          command("/api/autopilot/approve", {
            project: props.status.project,
            feature: props.status.feature,
          }),
      ),
    );
    if (r) setError(r.ok ? "" : r.error);
  };
  return (
    <div
      className="ibox stop"
      data-ap={props.live.kind}
      role="group"
      aria-label={`Approve spec: ${props.title}`}
    >
      <div>
        <div className="meta">
          <AutopilotBadge status={props.live} />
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
              readOnly={!!props.answering.label}
              autoFocus
            />
            <span className="goes">
              Then fh sends it to the Autopilot Session that wrote the Spec, or starts a new one
              with <b className="mono">/to-spec</b>, your note and the Spec. When the revision ends,
              a new Approve spec item comes back here.
            </span>
            <div className="row">
              <button
                type="button"
                className="btn"
                disabled={!!props.answering.label}
                onClick={() => setNote(undefined)}
              >
                Cancel
              </button>
              <BusyButton
                className="btn primary"
                busy={busy === "reject"}
                during="Posting…"
                disabled={busy !== "" || note.trim() === "" || !!props.answering.label}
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
      <Acts label={props.answering.label}>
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
      </Acts>
    </div>
  );
}

// RoadmapCandidates is a Project's "Roadmap candidates" item (#702): with
// nothing Startable in Now, Autopilot proposes up to 3 Features to move to
// Now, each with its reason. Accept on one moves it to Now and steps the
// Project; Dismiss turns the list down until the board changes it.
function RoadmapCandidates(props: {
  status: AutopilotStatus;
  project: string;
  url: (feature: string) => string | undefined; // a GitHub Spec's link
  answering: Answering; // keeps the item in place once answered (#426)
}) {
  const [busy, run] = useBusy();
  const [error, setError] = useState("");
  const list = props.status.candidates ?? [];
  const project = props.status.project;
  const answered = !!props.answering.label;
  const accept = async (c: RoadmapCandidate) => {
    const title = c.title || c.feature;
    const r = await run(`accept ${c.feature}`, () =>
      props.answering.send(
        `Accepted ${title}`,
        {
          mark: "✓",
          text: `Accepted ${title}`,
          what: `moved to Now · Autopilot stepped ${props.project} now`,
          project,
          feature: c.feature,
        },
        () => command("/api/autopilot/accept-candidate", { project, feature: c.feature }),
      ),
    );
    if (r) setError(r.ok ? "" : r.error);
  };
  const dismiss = async () => {
    const r = await run("dismiss", () =>
      props.answering.send(
        "Dismissed",
        {
          mark: "✕",
          text: `Dismissed the Roadmap candidates of ${props.project}`,
          what: "back when the board changes the list",
          project,
        },
        () =>
          command("/api/autopilot/dismiss-candidates", {
            project,
            candidates: list.map((c) => c.feature),
          }),
      ),
    );
    if (r) setError(r.ok ? "" : r.error);
  };
  return (
    <div
      className="ibox stop"
      data-ap="waiting"
      role="group"
      aria-label={`Roadmap candidates: ${props.project}`}
    >
      <div>
        <div className="meta">
          <AutopilotBadge status={props.status} />
          <span>{props.project}</span>
        </div>
        <div className="kind">
          <strong>Roadmap candidates</strong>
        </div>
        <div className="why">
          No Feature in Now has a Ticket Autopilot can start. Accept one to move it to Now, and
          Autopilot starts on it at once.
        </div>
        <ul className="cands">
          {list.map((c) => {
            const url = props.url(c.feature);
            const title = c.title || c.feature;
            return (
              <li key={c.feature}>
                <span className="cand">
                  {url ? (
                    <a className="mono" href={url} target="_blank" rel="noreferrer">
                      {c.ref}
                    </a>
                  ) : (
                    c.ref && <span className="mono">{c.ref}</span>
                  )}
                  <b>{title}</b>
                  <span className="cwhy">{c.why}</span>
                </span>
                <BusyButton
                  className="btn"
                  busy={busy === `accept ${c.feature}`}
                  during="Moving…"
                  disabled={busy !== "" || answered}
                  aria-label={`Accept ${title}`}
                  onClick={() => void accept(c)}
                >
                  Accept
                </BusyButton>
              </li>
            );
          })}
        </ul>
        {error && (
          <p className="error" role="alert">
            {error}
          </p>
        )}
      </div>
      <Acts label={props.answering.label}>
        <BusyButton
          className="btn"
          busy={busy === "dismiss"}
          during="Dismissing…"
          disabled={busy !== ""}
          onClick={() => void dismiss()}
        >
          Dismiss
        </BusyButton>
      </Acts>
    </div>
  );
}

// TriageProposalItem is a Project's "Triage proposal" item (#703): a
// triage turn on an Untriaged issue ended, and this is what it proposes to
// write to the issue. When fh couldn't read the turn's block, it shows why
// and the Agent's last message. Accept writes the proposal to the issue;
// Reject takes a reason, writes nothing, and leaves the issue out of
// Autopilot's triage for 7 days (#704).
function TriageProposalItem(props: {
  status: AutopilotStatus;
  project: string;
  onOpen?: () => void;
  answering: Answering; // keeps the item in place once answered (#426)
}) {
  const [busy, run] = useBusy();
  const [error, setError] = useState("");
  // reason is the open Reject reason box's text; undefined while it is closed.
  const [reason, setReason] = useState<string>();
  const ticket = props.status.ticket ?? "";
  const issue = `#${ticket}`;
  const p = props.status.triage ?? {};
  const answered = !!props.answering.label;
  const target = { project: props.status.project, issue: ticket };
  const accept = async () => {
    const r = await run("accept", () =>
      props.answering.send(
        "Accepted",
        {
          mark: "✓",
          text: `Accepted the Triage proposal for ${issue}`,
          what: `labels${p.parent ? ", parent" : ""} and comment written to ${issue}`,
          project: props.status.project,
        },
        () => command("/api/autopilot/accept-triage", target),
      ),
    );
    if (r) setError(r.ok ? "" : r.error);
  };
  const reject = async () => {
    const r = await run("reject", () =>
      props.answering.send(
        "Rejected",
        {
          mark: "↩",
          text: `Rejected the Triage proposal for ${issue}`,
          what: "nothing written · Autopilot leaves it for 7 days",
          project: props.status.project,
        },
        () => command("/api/autopilot/reject-triage", { ...target, reason: reason ?? "" }),
      ),
    );
    if (r) setError(r.ok ? "" : r.error);
  };
  // A failed write shows here at once, and after a reload from the status.
  const shownError = answered ? "" : error || props.status.error;
  return (
    <div
      className="ibox stop"
      data-ap="waiting"
      role="group"
      aria-label={`Triage proposal: ${props.project} ${issue}`}
    >
      <div>
        <div className="meta">
          <AutopilotBadge status={props.status} />
          <span>{props.project}</span>
        </div>
        <div className="kind">
          <strong>Triage proposal</strong>
          <span className="mono">{issue}</span>
        </div>
        <div className="why">
          Autopilot ran <b className="mono">/triage</b> on {issue} and wrote nothing to GitHub.
        </div>
        {p.error ? (
          <p className="error" role="alert">
            fh couldn&apos;t read the proposal: {p.error}
          </p>
        ) : (
          <>
            <ul className="tlabels" aria-label="Labels">
              {(p.labels ?? []).map((l) => (
                <li key={l} className="lbl">
                  {l}
                </li>
              ))}
            </ul>
            {p.parent && (
              <div className="why">
                Parent <span className="mono">{p.parent}</span>
              </div>
            )}
          </>
        )}
        <p className="comment">{p.error ? p.raw : p.comment}</p>
        {reason !== undefined && (
          <div className="note-box">
            <label htmlFor={`reason-${props.status.project}-${ticket}`}>
              Why reject? fh keeps this in the Autopilot history and posts nothing on {issue}.
            </label>
            <textarea
              id={`reason-${props.status.project}-${ticket}`}
              value={reason}
              placeholder="What the proposal gets wrong"
              onChange={(e) => setReason(e.target.value)}
              readOnly={answered}
              autoFocus
            />
            <span className="goes">Autopilot leaves {issue} out of its triage for 7 days.</span>
            <div className="row">
              <button
                type="button"
                className="btn"
                disabled={answered}
                onClick={() => setReason(undefined)}
              >
                Cancel
              </button>
              <BusyButton
                className="btn primary"
                busy={busy === "reject"}
                during="Rejecting…"
                disabled={busy !== "" || reason.trim() === "" || answered}
                onClick={() => void reject()}
              >
                Reject {issue}
              </BusyButton>
            </div>
          </div>
        )}
        {shownError && (
          <p className="error" role="alert">
            {shownError}
          </p>
        )}
      </div>
      <Acts label={props.answering.label}>
        <BusyButton
          className="btn primary"
          busy={busy === "accept"}
          during="Writing…"
          // A proposal fh couldn't read has nothing to write.
          disabled={busy !== "" || !!p.error}
          onClick={() => void accept()}
        >
          Accept
        </BusyButton>
        <button
          type="button"
          className="btn"
          disabled={busy !== ""}
          aria-expanded={reason !== undefined}
          onClick={() => setReason((n) => (n === undefined ? "" : undefined))}
        >
          Reject
        </button>
        {props.onOpen && (
          <button type="button" className="btn" onClick={props.onOpen}>
            Open Session
          </button>
        )}
      </Acts>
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
