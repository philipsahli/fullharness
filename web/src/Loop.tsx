import { useEffect, useState } from "react";
import { command, get } from "./api";
import { AutopilotBadge, AutopilotLive, OutsideNow, showsBadge } from "./Autopilot";
import type { AutopilotStatus, Project } from "./events";
import { FlowLegend, FlowSvg, useFlowGraph } from "./Flow";
import { LinkOrText } from "./LinkOrText";

// The Loop view (#114, spec #107): what Autopilot does, on one screen. Per
// Project its Autopilot switch, and per Feature the flow graph the Feature
// page draws (Flow.tsx): the Stages on the main line, a branch per Ticket, a
// dot per skill run. Above them, how the turn-end classifier does
// (ADR-0010).

// These types match internal/app's roadmapView (GET /api/roadmap), which
// lists every Project with a tracker and its open Features.
type LoopProject = { path: string; name: string; note?: string };
type LoopFeature = {
  project: string; // the Project's path
  id: string;
  title: string;
  ref: string;
  url?: string;
  stage: string;
  roadmap: "now" | "next" | "later";
};
type LoopData = { projects: LoopProject[]; features: LoopFeature[] };

// ClassifierStats matches GET /api/classifier (internal/classify Stats).
type ClassifierStats = {
  provider: string;
  calls: number;
  overrides: number;
  meanLatencyMs: number;
  costUsd: number;
};

const stageName: Record<string, string> = {
  idea: "Idea",
  spec: "Spec",
  tickets: "Tickets",
  implementing: "Implementing",
  review: "Review",
  shipped: "Shipped",
};

const refreshEvery = 60_000;

// Loop reads the Features as the Roadmap does: once when shown, then every
// 60 s. Each graph reads itself again when its Feature's Autopilot status
// changes (useFlowGraph), so a turn that starts or ends shows at once.
export function Loop({
  projects,
  autopilot,
  onOpenSession,
}: {
  projects: Project[];
  autopilot: AutopilotStatus[];
  onOpenSession: (id: string) => void;
}) {
  const [data, setData] = useState<LoopData | undefined>();
  const [failed, setFailed] = useState(false);
  // An added or removed Project reads the Features again.
  const projectsKey = projects.map((p) => p.path).join("\n");
  useEffect(() => {
    const read = () =>
      void get<LoopData>("/api/roadmap").then((d) => {
        setFailed(!d);
        if (d) setData(d);
      });
    read();
    const timer = window.setInterval(() => {
      if (document.visibilityState === "visible") read();
    }, refreshEvery);
    return () => window.clearInterval(timer);
  }, [projectsKey]);

  const statusOf = (f: LoopFeature) =>
    autopilot.find((x) => x.project === f.project && x.feature === f.id);
  // Autopilot works on Features in Now. One that left Now while its turn
  // runs stays until that turn ends (ADR-0013).
  const drawn = (f: LoopFeature) => f.roadmap === "now" || statusOf(f)?.kind === "running";

  return (
    <section className="loop-view" aria-label="Loop">
      <header className="board-head">
        <h2>Loop</h2>
        <p className="crumb">
          What Autopilot does with every Feature in Roadmap Now. The Stages are the main line, each
          Ticket's Worktree is a branch that merges back, and each dot is a skill run. A dot that
          ran in a Session opens it.
        </p>
      </header>
      <Classifier autopilot={autopilot} />
      {failed && (
        <p className="notice bad">Couldn't read the Features. fh tries again in a minute.</p>
      )}
      {data && data.projects.length === 0 && (
        <p className="notice">
          No Project has an Issue tracker yet. Add one with + Add Project, or set up its tracker
          from the Software factory.
        </p>
      )}
      {data?.projects.map((p) => {
        const features = data.features.filter((f) => f.project === p.path && drawn(f));
        return (
          <section key={p.path} className="loop-project" aria-label={`Project ${p.name}`}>
            <h3>
              <span>{p.name}</span>
              <AutopilotSwitch project={projects.find((x) => x.path === p.path)} name={p.name} />
            </h3>
            {p.note && <p className="notice">{p.note}</p>}
            {features.length === 0 && !p.note && <p className="rempty">No Features in Now</p>}
            {features.map((f) => (
              <FeatureLoop
                key={f.id}
                feature={f}
                status={statusOf(f)}
                onOpenSession={onOpenSession}
              />
            ))}
          </section>
        );
      })}
      {data && data.features.some(drawn) && <FlowLegend />}
    </section>
  );
}

// AutopilotSwitch is the Project's Autopilot switch, the same setting as
// the rail's: on a phone the rail is a screen away from the graphs. The
// Agent stays the one picked in the rail.
function AutopilotSwitch({ project, name }: { project: Project | undefined; name: string }) {
  const [error, setError] = useState("");
  if (!project || project.missing) return null;
  const set = async (on: boolean) => {
    const r = await command("/api/projects/autopilot", {
      path: project.path,
      on,
      agent: project.agent,
    });
    setError(r.ok ? "" : r.error);
  };
  return (
    <span className="autopilot">
      <label>
        <input
          type="checkbox"
          checked={project.autopilot}
          aria-label={`Autopilot for ${name}`}
          onChange={(e) => void set(e.target.checked)}
        />
        Autopilot
      </label>
      {error && (
        <span className="error" role="alert">
          {error}
        </span>
      )}
    </span>
  );
}

// FeatureLoop is one Feature: its name, Stage and Autopilot status over its
// flow graph.
function FeatureLoop({
  feature,
  status,
  onOpenSession,
}: {
  feature: LoopFeature;
  status: AutopilotStatus | undefined;
  onOpenSession: (id: string) => void;
}) {
  const graph = useFlowGraph(feature.project, feature.id, status, feature.stage);
  return (
    <section className="flow-panel loop-feature" aria-label={`Feature ${feature.title}`}>
      <header>
        <b>{feature.title}</b>
        <span className="ref">
          <LinkOrText url={feature.url}>{feature.ref}</LinkOrText>
        </span>
        <span className={`stage ${feature.stage}`}>
          {stageName[feature.stage] ?? feature.stage}
        </span>
        {showsBadge(status) && (
          <>
            <AutopilotBadge status={status} />
            <AutopilotLive status={status} />
            {status.outsideNow && <OutsideNow />}
          </>
        )}
      </header>
      {graph && (
        <div className="flow-wrap">
          <FlowSvg graph={graph} title={feature.title} onOpen={onOpenSession} />
        </div>
      )}
    </section>
  );
}

// Classifier is how the turn-end classifier does (ADR-0010): how many turn
// ends it was asked about, how often the user decided differently, its mean
// latency and what it cost. Read again whenever an Autopilot status
// changes, which is when a turn end may have been classified.
function Classifier({ autopilot }: { autopilot: AutopilotStatus[] }) {
  const [stats, setStats] = useState<ClassifierStats | undefined>();
  const key = JSON.stringify(autopilot);
  useEffect(() => {
    let live = true;
    void get<ClassifierStats>("/api/classifier").then((s) => {
      if (live && s) setStats(s);
    });
    return () => {
      live = false;
    };
  }, [key]);
  if (!stats) return null;
  return (
    <div className="loop-classifier" role="group" aria-label="Turn-end classifier">
      <span className="bd">Turn-end classifier</span>
      <span className="mono">{stats.provider}</span>
      {stats.calls === 0 ? (
        <span>no calls yet</span>
      ) : (
        <>
          <span>
            <b>{stats.calls}</b> {stats.calls === 1 ? "call" : "calls"}
          </span>
          <span title="Turn ends where you decided differently from the classifier's verdict">
            <b>{stats.overrides}</b> overridden
          </span>
          <span>
            <b>{(stats.meanLatencyMs / 1000).toFixed(1)} s</b> mean latency
          </span>
          <span>
            <b>${stats.costUsd.toFixed(4)}</b> cost
          </span>
        </>
      )}
    </div>
  );
}
