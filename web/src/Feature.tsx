import { Fragment, useEffect, useRef, useState, type ReactNode } from "react";
import { command } from "./api";
import { BusyButton, useBusy } from "./Busy";
import {
  boardProject,
  columns,
  mainTree,
  stageName,
  useBoardReads,
  type BoardData,
  type Feature,
  type Step,
  type Ticket,
} from "./Board";
import { stateNames } from "./Chips";
import { byListOrder, type AutopilotStatus, type Project, type SessionSummary } from "./events";
import {
  AutopilotLink,
  AutopilotLive,
  AutopilotSwitchLine,
  IdleReasons,
  OutsideNow,
  showsBadge,
} from "./Autopilot";
import { FeatureFlow } from "./Flow";
import { PRPart, useFixing } from "./PR";
import { MergeButton } from "./Merge";
import {
  CloseSpecButton,
  CloseTicketButton,
  ReopenSpecButton,
  specName,
  useRetroComing,
  type SpecFeature,
} from "./SpecDialog";
import { LinkOrText } from "./LinkOrText";
import { failedNote, lastRead, type LastReads } from "./lastRead";
import { Missing } from "./Missing";
import { navigate, projectKey } from "./navigation";
import type { StartFrom } from "./Sessions";

// A Ticket in one of these triage roles can be marked ready-for-agent.
const markable = ["needs-info", "needs-triage"];

// FeaturePage is one Feature's own screen (#509): its Spec, its Stage among
// the six, its Autopilot status, the flow graph, and its Tickets with their
// Sessions and PRs. A Board card, a Roadmap card and the rail's Feature
// header all open it, at the Address /board/<project>/<feature>.
//
// The Feature comes from its Project's board, which the page reads like the
// Board does (useBoardReads), so a reload or a copied Address shows it
// without the Board having been open.
export function FeaturePage({
  projects,
  project,
  feature: id,
  ticket,
  reads,
  autopilot,
  sessions,
  onStart,
  onOpenSession,
}: {
  projects: Project[];
  project: Project;
  feature: string; // the Feature's id
  ticket?: string; // the Ticket a Switcher pick landed on: its row glows
  reads: LastReads<BoardData>; // one entry per Project path
  autopilot: AutopilotStatus[];
  sessions: SessionSummary[];
  onStart: (from: StartFrom) => void;
  onOpenSession: (id: string) => void;
}) {
  const { refresh, readNow } = useBoardReads(reads, project.path);
  const last = lastRead(reads, project.path);
  const board = last.data;
  const feature = board?.features.find((f) => f.id === id);
  // Back to the Board as the user left it: the Project picked there, which
  // opening a Feature of another Project doesn't change.
  const toBoard = () => {
    const p = boardProject(projects) ?? project;
    navigate({ view: "factory", project: projectKey(projects, p.path) });
  };
  if (!feature) {
    if (!board && last.failedAt === undefined) {
      return (
        <p className="empty" role="status">
          Reading the Issue tracker…
        </p>
      );
    }
    if (!board) return <p className="notice bad">{failedNote("Couldn't read the board.", last)}</p>;
    return (
      <Missing
        title="Feature not found"
        text={`${project.name} has no Feature ${id}.`}
        back={`Back to the board of ${project.name}`}
        to={{ view: "factory", project: projectKey(projects, project.path) }}
      />
    );
  }
  const status = autopilot.find((x) => x.project === project.path && x.feature === feature.id);
  return (
    <>
      {last.failedAt !== undefined && (
        <p className="notice bad">{failedNote("Couldn't read the board.", last)}</p>
      )}
      <FeatureDetail
        // A new highlighted Ticket starts the detail over, so its row
        // scrolls into view and glows again.
        key={`${feature.id}:${ticket ?? ""}`}
        feature={feature}
        project={project.path}
        projectName={project.name}
        start={(from) => onStart({ project: project.path, ...from })}
        mainTree={mainTree(project)}
        github={board?.tracker === "github"}
        autopilot={status}
        autopilotSwitch={<AutopilotSwitchLine project={project} named={!showsBadge(status)} />}
        sessions={sessions
          .filter((s) => s.project === project.path && s.link?.feature === feature.id)
          .sort(byListOrder)}
        onOpenSession={onOpenSession}
        onBack={toBoard}
        onRefresh={refresh}
        reading={last.reading > 0}
        // fh expired its cached read with the write: a plain read shows it.
        onWritten={() => readNow()}
        focusTicket={ticket}
        flow={
          <FeatureFlow
            project={project.path}
            feature={feature.id}
            title={feature.title}
            status={status}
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
    </>
  );
}

// SessionRef is a Reference to a Session of the Feature: its state and
// title; a click opens the Session.
function SessionRef({
  session,
  onOpen,
}: {
  session: SessionSummary;
  onOpen: (id: string) => void;
}) {
  return (
    <button
      type="button"
      className="sref"
      aria-label={`Session ${session.title}, ${stateNames[session.state]}`}
      onClick={() => onOpen(session.id)}
    >
      <span className={`dot ${session.state}`} aria-hidden="true" />
      {session.title}
    </button>
  );
}

// refList names Tickets as the page does: "#12, #13".
const refList = (tickets: Ticket[]) => tickets.map((t) => `#${t.number}`).join(", ");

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
  autopilotSwitch,
  sessions,
  onOpenSession,
  onBack,
  onRefresh,
  reading,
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
  autopilotSwitch: ReactNode; // the Project's Autopilot switch
  sessions: SessionSummary[]; // the Feature's Sessions, in list order
  onOpenSession: (id: string) => void;
  onBack: () => void;
  onRefresh: () => void; // read the board again, past fh's GitHub cache
  reading: boolean; // a read of the board runs
  onWritten: () => Promise<unknown>;
  focusTicket?: string; // the Ticket a Switcher pick landed on: its row glows
  flow: ReactNode; // the Feature's flow graph (Flow.tsx)
}) {
  // Bring the picked Ticket's row into view once, when it first shows;
  // the board's later reads leave the scroll alone.
  const tickets = useRef<HTMLUListElement>(null);
  const fixing = useFixing();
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
  const ap = showsBadge(autopilot) ? autopilot : undefined;
  const at = columns.findIndex((c) => c.stage === feature.stage);
  // The Feature's Sessions that no Ticket row shows: started on the Spec
  // itself, or on a Ticket the tracker no longer lists.
  const own = sessions.filter((s) => !feature.tickets.some((t) => t.number === s.link?.ticket));
  return (
    <section className="fpage fdetail" aria-label={`Feature ${feature.title}`}>
      <p className="crumb">
        <button className="btn small" type="button" onClick={onBack}>
          ← Software factory
        </button>{" "}
        {projectName} {/* Pulses while any read of the board runs: a poll, or Refresh. */}
        <button type="button" className="btn small" aria-busy={reading} onClick={onRefresh}>
          Refresh
        </button>
      </p>
      <h2>{feature.title}</h2>
      <p className="crumb">
        Spec <LinkOrText url={feature.url}>{feature.ref}</LinkOrText> ·{" "}
        <span className={`stage ${feature.stage}`}>{stageName[feature.stage]}</span>
        {!feature.closed && feature.tickets.length > 0 && " (earliest open Ticket)"}
        {feature.idea && ` · from Idea "${feature.idea}"`}
      </p>
      {/* Where the Feature is among the six Stages; not a control. */}
      <ol className="stepper" aria-label="Stage">
        {columns.map((c, i) => (
          <li
            key={c.stage}
            className={i < at ? "done" : i === at ? "cur" : undefined}
            aria-current={i === at ? "step" : undefined}
          >
            {i < at && "✓ "}
            {c.name}
          </li>
        ))}
      </ol>
      <div className="fp-ap">
        {ap && (
          <>
            <AutopilotLink status={ap} />
            <AutopilotLive status={ap} />
            {ap.outsideNow && <OutsideNow />}
          </>
        )}
        {autopilotSwitch}
      </div>
      {ap && <IdleReasons status={ap} />}
      {own.length > 0 && (
        <p className="fp-sessions">
          Sessions:{" "}
          {own.map((s) => (
            <SessionRef key={s.id} session={s} onOpen={onOpenSession} />
          ))}
        </p>
      )}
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
          // Open, merged, nothing unmerged: done although open, so never
          // Startable; the user closes it here (#442).
          const merged =
            t.closed || t.prs.some((p) => p.state === "open" || p.state === "draft")
              ? []
              : t.prs.filter((p) => p.state === "merged").map((p) => p.number);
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
              {sessions
                .filter((s) => s.link?.ticket === t.number)
                .map((s) => (
                  <SessionRef key={s.id} session={s} onOpen={onOpenSession} />
                ))}
              <span className="prs">
                {t.prs.length === 0
                  ? "No PR yet"
                  : t.prs.map((p) => (
                      <PRPart key={p.number} pr={p} fixing={fixing(project, p.number)} />
                    ))}
              </span>
              {/* Merge for the Ticket's Open PR, the newest one (#290). */}
              {open && (
                <MergeButton project={project} pr={open} onWritten={() => void onWritten()} />
              )}
              {merged.length > 0 && (
                <CloseTicketButton
                  project={project}
                  feature={spec}
                  ticket={{ number: t.number, ref: t.ref, title: t.title, merged }}
                  github={github}
                  onWritten={() => void onWritten()}
                />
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
