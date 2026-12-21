import { useState, useSyncExternalStore, type ReactNode } from "react";
import { ActDialog, AskActions, Burst, showAct, stepTone } from "./ActDialog";
import { command } from "./api";
import { AutopilotBadge } from "./Autopilot";

// Close Spec and Reopen Spec (#297, ADR-0016), in the dialog Merge uses.
// Both are on the Feature page; Close Spec is also the button of the
// Inbox item Close Spec #N (#298).

// SpecFeature is what the two dialogs show of a Feature, from the board.
export type SpecFeature = {
  id: string;
  ref: string; // "#87", or a local markdown spec.md's path
  title: string;
  projectName: string; // the dialogs name the Project: the Inbox spans Projects
  roadmap?: string;
  // The Stage a reopened Spec puts the Feature back at: the earliest among
  // its open Tickets, by name.
  backTo?: string;
  tickets: {
    number: string;
    title: string;
    closed: boolean;
    stage: string; // its Stage's name, as the board shows it
    merged: number[]; // its merged PRs
  }[];
};

// CloseView matches GET /api/specs/close (internal/app/spec_close.go).
type CloseView = {
  ref: string;
  title: string;
  tracker: string;
  comment: string; // "" when no PR was merged, and for local markdown
  retro: boolean; // once the Spec is closed, the retro is Autopilot's next step
  noRetro: string; // why it doesn't
};

// specName is how the page names a Feature's Spec: "Spec #87" on GitHub;
// a local Spec has no number, so its Feature's folder.
export function specName(f: { id: string; ref: string }): string {
  return f.ref.startsWith("#") ? `Spec ${f.ref}` : `Spec ${f.id}`;
}

type Phase<Ok> =
  { at: "ask" } | { at: "run" } | { at: "fail"; error: string } | ({ at: "ok" } & Ok);

// The Features whose Close Spec answered that the retro is Autopilot's
// next step. Until its Session runs, a Start Retro on the Feature page
// would start a second one. They are kept here, not on the Feature page:
// the Spec may be closed from the Inbox, before that page is open. An
// entry stays for the tab's life, so the Feature page believes it only
// while the Feature's Autopilot status still allows the retro (Board.tsx).
const retroComing = new Set<string>();
const retroListeners = new Set<() => void>();
const retroKey = (project: string, feature: string) => `${project}\n${feature}`;

function setRetroComing(project: string, feature: string, coming: boolean) {
  if (coming) retroComing.add(retroKey(project, feature));
  else retroComing.delete(retroKey(project, feature));
  retroListeners.forEach((l) => l());
}

// useRetroComing: closing the Spec of feature made the retro Autopilot's
// next step.
export function useRetroComing(project: string, feature: string): boolean {
  return useSyncExternalStore(
    (l) => {
      retroListeners.add(l);
      return () => retroListeners.delete(l);
    },
    () => retroComing.has(retroKey(project, feature)),
  );
}

// CloseFeature is the part of a Feature the Close Spec dialog shows.
export type CloseFeature = Pick<SpecFeature, "id" | "ref" | "title" | "projectName"> & {
  tickets: Pick<SpecFeature["tickets"][number], "number" | "title" | "merged">[];
};

// openCloseSpec opens the Close Spec dialog for feature. It asks the
// server first what the dialog shows, and answers why no dialog opened (a
// Spec fh won't close, say), or "" when one did. on.written runs once the
// Spec is closed. on.openFeature shows the Feature, for the closed
// dialog's Open Feature; the Feature page passes none, it shows the
// Feature already.
export async function openCloseSpec(
  project: string,
  feature: CloseFeature,
  on: { written?: () => void; openFeature?: () => void; closed?: () => void } = {},
): Promise<string> {
  let view: CloseView | undefined;
  let why = "fh is not reachable";
  try {
    const resp = await fetch(
      `/api/specs/close?project=${encodeURIComponent(project)}&feature=${encodeURIComponent(feature.id)}`,
      { credentials: "same-origin", cache: "no-store" },
    );
    const body = await resp.json();
    if (resp.ok) view = body as CloseView;
    else why = (body as { error?: string }).error ?? `fh answered ${resp.status}`;
  } catch {
    // fh unreachable: why says so
  }
  if (!view) return why;
  const v = view;
  showAct((close) => (
    <CloseSpecDialog
      project={project}
      feature={feature}
      view={v}
      onClose={() => {
        close();
        on.closed?.();
      }}
      onWritten={on.written}
      onOpenFeature={on.openFeature}
    />
  ));
  return "";
}

// CloseSpecButton is Close Spec in a Feature page callout. A Spec fh won't
// close shows the reason beside the button.
export function CloseSpecButton({
  project,
  feature,
  onWritten,
}: {
  project: string;
  feature: CloseFeature;
  onWritten: () => void; // the board reads again
}) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const open = async () => {
    setBusy(true);
    setError(await openCloseSpec(project, feature, { written: onWritten }));
    setBusy(false);
  };
  return (
    <>
      <button type="button" className="btn primary" disabled={busy} onClick={() => void open()}>
        Close {specName(feature)}
      </button>
      {error && (
        <span className="error" role="alert">
          {error}
        </span>
      )}
    </>
  );
}

export function ReopenSpecButton({
  project,
  feature,
  onWritten,
}: {
  project: string;
  feature: SpecFeature;
  onWritten: () => void;
}) {
  return (
    <button
      type="button"
      className="btn primary"
      onClick={() =>
        showAct((close) => (
          <ReopenSpecDialog
            project={project}
            feature={feature}
            onClose={close}
            onWritten={onWritten}
          />
        ))
      }
    >
      Reopen {specName(feature)}
    </button>
  );
}

// Done is the list of what happened, under the success mark. keep marks a
// step that leaves something for the user.
function Done({ head, steps }: { head: string; steps: { text: ReactNode; keep?: boolean }[] }) {
  return (
    <div className="actd-ok" role="status">
      <Burst />
      <h4>{head}</h4>
      <ul className="actd-steps">
        {steps.map((s, i) => (
          <li key={i} className={s.keep ? "keep" : undefined}>
            <i aria-hidden="true">{s.keep ? "!" : "✓"}</i>
            <span>{s.text}</span>
          </li>
        ))}
      </ul>
    </div>
  );
}

// Failed shows a failed write's message as it came.
function Failed({ what, error, note }: { what: string; error: string; note: string }) {
  return (
    <div className="actd-err" role="alert">
      <strong>{what} failed</strong>
      <pre>{error}</pre>
      <span>{note}</span>
    </div>
  );
}

// DoneActions are the buttons of a dialog whose write is done: Open
// Feature, then Done. Open Feature closes the dialog and shows the
// Feature; on the Feature page, which passes no onOpenFeature, that page
// is under the dialog already.
function DoneActions({
  onClose,
  onOpenFeature,
}: {
  onClose: () => void;
  onOpenFeature?: () => void;
}) {
  return (
    <>
      <button
        type="button"
        className="btn"
        onClick={() => {
          onClose();
          onOpenFeature?.();
        }}
      >
        Open Feature
      </button>
      <button type="submit" className="btn primary">
        Done
      </button>
    </>
  );
}

function CloseSpecDialog({
  project,
  feature,
  view,
  onClose,
  onWritten,
  onOpenFeature,
}: {
  project: string;
  feature: CloseFeature;
  view: CloseView;
  onClose: () => void;
  onWritten?: () => void;
  onOpenFeature?: () => void;
}) {
  const [phase, setPhase] = useState<Phase<{ comment: string; retro: boolean }>>({ at: "ask" });
  const name = specName(feature);
  const local = view.tracker === "local";
  const number = feature.ref.replace(/^#/, "");
  const cmd = local
    ? `Status: closed in ${feature.ref}`
    : `gh issue close ${number} --reason completed${view.comment ? ` --comment "${view.comment}"` : ""}`;

  const run = async () => {
    setPhase({ at: "run" });
    const r = await command("/api/specs/close", { project, feature: feature.id });
    if (!r.ok) return setPhase({ at: "fail", error: r.error });
    const done = r.body as { comment: string; retro: boolean };
    setRetroComing(project, feature.id, done.retro);
    onWritten?.();
    setPhase({ at: "ok", ...done });
  };

  return (
    <ActDialog
      kind="Close Spec"
      title={`Close ${name}`}
      sub={`${feature.title} · ${feature.projectName}`}
      tone={stepTone[phase.at]}
      busy={phase.at === "run"}
      step={phase.at}
      onClose={onClose}
      onSubmit={() => (phase.at === "ok" ? onClose() : phase.at !== "run" && void run())}
      actions={
        phase.at === "ok" ? (
          <DoneActions onClose={onClose} onOpenFeature={onOpenFeature} />
        ) : (
          <AskActions
            at={phase.at}
            label={`Close ${name}`}
            busyLabel="Closing…"
            onClose={onClose}
          />
        )
      }
    >
      {phase.at === "ok" ? (
        <Done
          head={`Closed ${name}`}
          steps={[
            {
              text: local
                ? `Closed ${name}: the Status line of spec.md says closed`
                : `Closed ${name} as completed`,
            },
            ...(phase.comment ? [{ text: `Commented “${phase.comment}”` }] : []),
            { text: `${feature.title} is Shipped` },
            phase.retro
              ? { text: `Autopilot looks at ${feature.title} now: the retro is its next step` }
              : { text: "Start Retro is on the Feature page", keep: true },
          ]}
        />
      ) : (
        <>
          <div className={phase.at === "run" ? "dim" : undefined}>
            <ul className="actd-list" aria-label="Tickets">
              {feature.tickets.map((t) => (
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
            <p className="hint2">
              Every Ticket is closed.{" "}
              {local
                ? `fh sets the Status line of ${feature.ref} to closed`
                : `fh closes ${name} as completed${view.comment ? " with this comment" : ""}`}
              , and {feature.title} moves to Shipped.
            </p>
            {view.comment && <blockquote className="actd-quote">{view.comment}</blockquote>}
            {view.retro ? (
              <div className="actd-note live">
                <AutopilotBadge
                  status={{ project, feature: feature.id, kind: "running", skill: "retro" }}
                />
                <span>
                  {feature.title} is in Now, so Autopilot takes it up at once, without waiting for
                  its next one-minute tick. It starts the retro, unless it waits at a Stop point or
                  runs another turn first.
                </span>
              </div>
            ) : (
              <div className="actd-note caution">
                <span>{view.noRetro} Start Retro shows on the Feature page.</span>
              </div>
            )}
            {!local && (
              <pre className="actd-cmd" aria-label="What fh runs">
                <span>{cmd}</span>
              </pre>
            )}
          </div>
          {phase.at === "run" && (
            <div className="actd-run" role="status">
              <span className="actd-spin" aria-hidden="true" />
              <code>{cmd}</code>
            </div>
          )}
          {phase.at === "fail" && (
            <Failed
              what={local ? "Writing spec.md" : "gh issue close"}
              error={phase.error}
              note={
                local
                  ? "fh shows the message as it came. Nothing was closed."
                  : "fh shows gh's message as it came. Nothing was closed."
              }
            />
          )}
        </>
      )}
    </ActDialog>
  );
}

// ReopenSpecDialog is for a Spec on GitHub that was closed while a Ticket
// is still open; local markdown has no reopen (ADR 0008).
function ReopenSpecDialog({
  project,
  feature,
  onClose,
  onWritten,
}: {
  project: string;
  feature: SpecFeature;
  onClose: () => void;
  onWritten: () => void;
}) {
  const [phase, setPhase] = useState<Phase<{ stage: string }>>({ at: "ask" });
  const name = specName(feature);
  const cmd = `gh issue reopen ${feature.ref.replace(/^#/, "")}`;
  const open = feature.tickets.filter((t) => !t.closed);

  const run = async () => {
    setPhase({ at: "run" });
    const r = await command("/api/specs/reopen", { project, feature: feature.id });
    if (!r.ok) return setPhase({ at: "fail", error: r.error });
    onWritten();
    setPhase({ at: "ok", ...(r.body as { stage: string }) });
  };

  return (
    <ActDialog
      kind="Reopen Spec"
      title={`Reopen ${name}`}
      sub={`${feature.title} · ${feature.projectName}`}
      tone={stepTone[phase.at]}
      busy={phase.at === "run"}
      step={phase.at}
      onClose={onClose}
      onSubmit={() => (phase.at === "ok" ? onClose() : phase.at !== "run" && void run())}
      actions={
        phase.at === "ok" ? (
          <DoneActions onClose={onClose} />
        ) : (
          <AskActions
            at={phase.at}
            label={`Reopen ${name}`}
            busyLabel="Reopening…"
            onClose={onClose}
          />
        )
      }
    >
      {phase.at === "ok" ? (
        <Done
          head={`Reopened ${name}`}
          steps={[
            { text: `Reopened ${name}` },
            {
              text: `${feature.title} is at ${phase.stage.charAt(0).toUpperCase()}${phase.stage.slice(1)} again`,
            },
            ...open.map((t) => ({
              text: `#${t.number} ${t.title} is open and part of ${name}`,
              keep: true,
            })),
          ]}
        />
      ) : (
        <>
          <div className={phase.at === "run" ? "dim" : undefined}>
            <p className="hint2">
              {name} is closed, but {open.length === 1 ? "a Ticket is" : "Tickets are"} still open:
            </p>
            <ul className="actd-list" aria-label="Tickets">
              {feature.tickets.map((t) => (
                <li key={t.number}>
                  <i className={t.closed ? undefined : "open"} aria-hidden="true">
                    {t.closed ? "✓" : "○"}
                  </i>
                  <span className="mono">#{t.number}</span>
                  {t.title}
                  <span className="crumb">· {t.closed ? "closed" : `open, at ${t.stage}`}</span>
                </li>
              ))}
            </ul>
            <div className="actd-note caution">
              <span>
                Reopening moves {feature.title} back to {feature.backTo}, the earliest Stage of its
                open Tickets.
                {feature.roadmap !== "now" && " It isn't in Now, so Autopilot starts nothing."}
              </span>
            </div>
            <pre className="actd-cmd" aria-label="What fh runs">
              <span>{cmd}</span>
            </pre>
          </div>
          {phase.at === "run" && (
            <div className="actd-run" role="status">
              <span className="actd-spin" aria-hidden="true" />
              <code>{cmd}</code>
            </div>
          )}
          {phase.at === "fail" && (
            <Failed
              what="gh issue reopen"
              error={phase.error}
              note="fh shows gh's message as it came. Nothing was reopened."
            />
          )}
        </>
      )}
    </ActDialog>
  );
}

// CloseTicket is the part of a Ticket the Close Ticket dialog shows: an
// open Ticket whose PR is merged, which is never Startable (#442).
export type CloseTicket = { number: string; ref: string; title: string; merged: number[] };

// CloseTicketButton is Close Ticket on a Ticket row of the Feature page.
export function CloseTicketButton({
  project,
  feature,
  ticket,
  github,
  onWritten,
}: {
  project: string;
  feature: Pick<SpecFeature, "id" | "title" | "projectName">;
  ticket: CloseTicket;
  github: boolean; // GitHub closes with a comment; local markdown sets the Status line
  onWritten: () => void;
}) {
  return (
    <button
      type="button"
      className="btn small"
      onClick={() =>
        showAct((close) => (
          <CloseTicketDialog
            project={project}
            feature={feature}
            ticket={ticket}
            github={github}
            onClose={close}
            onWritten={onWritten}
          />
        ))
      }
    >
      Close Ticket #{ticket.number}
    </button>
  );
}

function CloseTicketDialog({
  project,
  feature,
  ticket,
  github,
  onClose,
  onWritten,
}: {
  project: string;
  feature: Pick<SpecFeature, "id" | "title" | "projectName">;
  ticket: CloseTicket;
  github: boolean;
  onClose: () => void;
  onWritten: () => void;
}) {
  const [phase, setPhase] = useState<Phase<object>>({ at: "ask" });
  const name = `Ticket #${ticket.number}`;
  // The server names the newest merged PR, as Also close does.
  const pr = Math.max(...ticket.merged);
  const comment = `Merged in PR #${pr}.`;
  const cmd = github
    ? `gh issue close ${ticket.number} --reason completed --comment "${comment}"`
    : `Status: closed in ${ticket.ref}`;

  const run = async () => {
    setPhase({ at: "run" });
    const r = await command("/api/tickets/close", {
      project,
      feature: feature.id,
      ticket: ticket.number,
    });
    if (!r.ok) return setPhase({ at: "fail", error: r.error });
    onWritten();
    setPhase({ at: "ok" });
  };

  return (
    <ActDialog
      kind="Close Ticket"
      title={`Close ${name}`}
      sub={`${feature.title} · ${feature.projectName}`}
      tone={stepTone[phase.at]}
      busy={phase.at === "run"}
      step={phase.at}
      onClose={onClose}
      onSubmit={() => (phase.at === "ok" ? onClose() : phase.at !== "run" && void run())}
      actions={
        phase.at === "ok" ? (
          <DoneActions onClose={onClose} />
        ) : (
          <AskActions
            at={phase.at}
            label={`Close ${name}`}
            busyLabel="Closing…"
            onClose={onClose}
          />
        )
      }
    >
      {phase.at === "ok" ? (
        <Done
          head={`Closed ${name}`}
          steps={[
            {
              text: github
                ? `Closed ${name} as completed`
                : `Closed ${name}: its Status line says closed`,
            },
            ...(github ? [{ text: `Commented “${comment}”` }] : []),
          ]}
        />
      ) : (
        <>
          <div className={phase.at === "run" ? "dim" : undefined}>
            <p className="hint2">
              {ticket.title} is merged in {ticket.merged.map((n) => `PR #${n}`).join(", ")}, but the
              Ticket is still open. Autopilot doesn&apos;t start it again; closing it moves{" "}
              {feature.title} on.
            </p>
            <pre className="actd-cmd" aria-label="What fh runs">
              <span>{cmd}</span>
            </pre>
          </div>
          {phase.at === "run" && (
            <div className="actd-run" role="status">
              <span className="actd-spin" aria-hidden="true" />
              <code>{cmd}</code>
            </div>
          )}
          {phase.at === "fail" && (
            <Failed
              what={github ? "gh issue close" : "Close Ticket"}
              error={phase.error}
              note="fh shows the message as it came. Nothing was closed."
            />
          )}
        </>
      )}
    </ActDialog>
  );
}
