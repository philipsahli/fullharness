import { useId } from "react";
import { get } from "./api";
import { AutopilotBadge } from "./Autopilot";
import { stateNames } from "./Chips";
import type { SessionState } from "./events";

// What a quit of fh would stop right now (#386): GET /api/running, matching
// internal/app Running. The Quit warning lists it, and so does the update
// dialog (Update.tsx), because an update restarts fh.
export type Running = {
  sessions: {
    id: string;
    title: string;
    project: string;
    projectName: string;
    state: SessionState; // starting, working or waiting
  }[];
  // The Features whose Autopilot turn runs. A turn's Session is in sessions
  // too; this says which Feature stops moving.
  autopilot: {
    project: string;
    projectName: string;
    feature: string;
    title?: string; // missing until a board read has listed the Feature
    skill?: string;
    ticket?: string;
  }[];
};

// fetchRunning is undefined when fh did not answer.
export function fetchRunning(): Promise<Running | undefined> {
  return get<Running>("/api/running");
}

export function anyRunning(r: Running): boolean {
  return r.sessions.length + r.autopilot.length > 0;
}

const count = (n: number, one: string) => `${n} ${one}${n === 1 ? "" : "s"}`;

// runningCount words what runs for a sentence: "2 Sessions and 1 Autopilot
// turn".
export function runningCount(r: Running): string {
  return [
    r.sessions.length > 0 && count(r.sessions.length, "Session"),
    r.autopilot.length > 0 && count(r.autopilot.length, "Autopilot turn"),
  ]
    .filter(Boolean)
    .join(" and ");
}

// A Feature's ID is the Spec's number on GitHub and a folder name on local
// markdown (internal/tracker Feature).
const featureRef = (id: string) => (/^\d+$/.test(id) ? `#${id}` : id);

// RunningList names each running Session with its Project and Session
// state, and each Feature whose Autopilot turn runs.
export function RunningList({ running }: { running: Running }) {
  const sessionsId = useId();
  const turnsId = useId();
  return (
    <div className="running">
      {running.sessions.length > 0 && (
        <section>
          <h4 id={sessionsId}>Sessions</h4>
          <ul aria-labelledby={sessionsId}>
            {running.sessions.map((s) => (
              <li key={s.id}>
                <span className={`dot ${s.state}`} aria-hidden="true" />
                <b>{s.title}</b>
                <span className="running-project">{s.projectName}</span>
                <span className={`state ${s.state}`}>{stateNames[s.state]}</span>
              </li>
            ))}
          </ul>
        </section>
      )}
      {running.autopilot.length > 0 && (
        <section>
          <h4 id={turnsId}>Autopilot turns</h4>
          <ul aria-labelledby={turnsId}>
            {running.autopilot.map((t) => (
              <li key={`${t.project}\n${t.feature}`}>
                <b>{t.title ?? featureRef(t.feature)}</b>
                <span className="running-project">
                  {t.title ? `${t.projectName} · ${featureRef(t.feature)}` : t.projectName}
                </span>
                <AutopilotBadge status={{ ...t, kind: "running" }} />
              </li>
            ))}
          </ul>
        </section>
      )}
    </div>
  );
}
