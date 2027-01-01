import { useId, useState, type MouseEvent, type ReactNode } from "react";
import { command } from "./api";
import type { AutopilotKind, AutopilotReason, AutopilotStatus, IdleWhy, Project } from "./events";
import { navigate, toAddress } from "./navigation";

// The Autopilot status badge (#203), as the mockup draws it (ADR-0012,
// ADR-0013). fh works the Autopilot status out; this only words and
// colours it.

// What the user reads for each Stop point and reason comes from fh
// (internal/autopilot/status text.go, ADR 0013), so fh status and every
// screen use the same words. Each snapshot brings the names; they are
// kept here, not in React state, because a badge the UI builds for an
// Inbox item and the flow graph name Stop points too, and every status
// they name arrives with or after the snapshot.
let names: Record<string, string> = {};

export function setReasonNames(n: Record<string, string>) {
  names = n;
}

// reasonName is r as the user reads it; an unknown reason reads as itself.
export function reasonName(r: AutopilotReason | string): string {
  return names[r] ?? r;
}

// whyText is one idle reason as the user reads it, with its numbers, as fh
// words it.
const whyText = (w: IdleWhy): string => w.text;

// The ids of the Inbox items an idle reason opens (PRItems.tsx): Merge
// PR #N and Close Spec #N.
export const mergeItemId = (project: string, pr: number) => `inbox-merge:${project}:${pr}`;
export const closeSpecItemId = (project: string, feature: string) =>
  `inbox-closespec:${project}:${feature}`;

// whyItem is the id of the Inbox item idle reason w of project's Feature
// leads to, or undefined when it has none (ADR 0023: a Reference leads
// into fh).
function whyItem(project: string, feature: string, w: IdleWhy): string | undefined {
  if (w.reason === "merge-waits" && w.pr) return mergeItemId(project, w.pr);
  if (w.reason === "all-tickets-closed") return closeSpecItemId(project, feature);
  return undefined;
}

// openInboxItem shows the Inbox and moves to the item with id once the
// Inbox has drawn it.
function openInboxItem(id: string) {
  navigate({ view: "inbox" });
  let frames = 0;
  const find = () => {
    const el = document.getElementById(id);
    if (el) {
      el.scrollIntoView({ block: "center" });
      el.focus({ preventScroll: true });
    } else if (++frames < 30) {
      requestAnimationFrame(find);
    }
  };
  requestAnimationFrame(find);
}

// IdleWhyLine is the idle reason under the badge on a Roadmap card: a
// button to its Inbox item when it has one, else plain text.
export function IdleWhyLine({ status }: { status: AutopilotStatus }) {
  if (status.kind !== "idle" || !status.why) return null;
  const item = whyItem(status.project, status.feature, status.why);
  const text = whyText(status.why);
  if (!item) return <span className="ap-why">{text}</span>;
  return (
    <button type="button" className="ap-why" onClick={() => openInboxItem(item)}>
      {text}
    </button>
  );
}

// IdleReasons lists every idle reason that applies, on the Feature page;
// the first is the one the badge shows.
export function IdleReasons({ status }: { status: AutopilotStatus }) {
  if (status.kind !== "idle" || !status.reasons?.length) return null;
  return (
    <ul className="ap-reasons" aria-label="Why Autopilot is idle">
      {status.reasons.map((w) => {
        const item = whyItem(status.project, status.feature, w);
        const text = whyText(w);
        return (
          <li key={`${w.reason}:${w.ticket ?? ""}:${w.pr ?? ""}`} data-ap="idle">
            <i aria-hidden="true" />
            <span>{text}</span>
            {item && (
              <button
                type="button"
                className="btn small"
                aria-label={`${text}: open in Inbox`}
                onClick={() => openInboxItem(item)}
              >
                Open in Inbox
              </button>
            )}
          </li>
        );
      })}
    </ul>
  );
}

type Words = {
  glyph: string;
  shown: (s: AutopilotStatus) => ReactNode; // what the badge shows
  read: (s: AutopilotStatus) => string; // what a screen reader says
};

const skill = (s: AutopilotStatus) => <b className="mono">/{s.skill}</b>;
const reason = (s: AutopilotStatus) => (s.reason ? (s.reasonText ?? reasonName(s.reason)) : "");

// One entry per Autopilot status kind.
const words: Record<AutopilotKind, Words> = {
  running: {
    glyph: "",
    shown: (s) => (
      <>
        Running {skill(s)}
        {s.ticket && ` · #${s.ticket}`}
      </>
    ),
    read: (s) => `Running /${s.skill ?? ""}${s.ticket ? ` on #${s.ticket}` : ""}`,
  },
  // A permission wait names the tool it asks for, as its Inbox item does
  // (#561): "Waiting · allow Edit web/src/Board.tsx".
  waiting: {
    glyph: "◉",
    shown: (s) =>
      s.reason === "permission" && s.tool ? (
        <>
          Waiting · allow <b>{s.tool}</b>
        </>
      ) : (
        <>
          Waiting · <b>{reason(s)}</b>
        </>
      ),
    read: (s) =>
      s.reason === "permission" && s.tool
        ? `Waiting at Permission: allow ${s.tool}`
        : `Waiting at ${reason(s)}`,
  },
  failed: {
    glyph: "✖",
    shown: (s) => <>Failed to start {skill(s)}</>,
    read: (s) => `Failed to start /${s.skill ?? ""}`,
  },
  off: { glyph: "", shown: (s) => reason(s) || "Off", read: (s) => reason(s) || "Off" },
  // Idle always has a reason (#560); the badge has room for one only
  // while fh is updating, when Autopilot starts no turn though one may be
  // Startable. The tooltip says every other reason.
  idle: {
    glyph: "",
    shown: (s) => (s.reason === "updating" ? `Idle · ${reason(s)}` : "Idle"),
    read: (s) => (s.reason === "updating" ? `Idle, ${reason(s)}` : "Idle"),
  },
  done: { glyph: "✓", shown: () => "Done", read: () => "Done" },
};

// AutopilotBadge draws one Feature's Autopilot status. When it changes
// while shown, the new badge springs in (.changed); the first draw doesn't.
export function AutopilotBadge({ status }: { status: AutopilotStatus }) {
  const key = `${status.kind}:${status.skill ?? ""}:${status.reason ?? ""}`;
  // The previous key lives in state, not a ref, so the change is seen
  // during render (React's "storing information from previous renders").
  const [prev, setPrev] = useState(key);
  const [changed, setChanged] = useState(false);
  if (prev !== key) {
    setPrev(key);
    setChanged(true);
  }
  const tipId = useId();
  const w = words[status.kind];
  const cls = ["ap", status.reason === "autopilot-off" ? "in-now" : "", changed ? "changed" : ""]
    .filter(Boolean)
    .join(" ");
  // An idle badge says why in its tooltip, on hover; a screen reader reads
  // it as the badge's description. The badge takes no focus: on the Board
  // it sits inside the card's button, and the Roadmap card and the Feature
  // page show the reason as text.
  const tip = status.kind === "idle" && status.why ? whyText(status.why) : "";
  return (
    // Keyed on the Autopilot status, so the spring-in plays again on every change.
    <span
      key={key}
      className={cls}
      data-ap={status.kind}
      role="img"
      aria-label={`Autopilot status: ${w.read(status)}`}
      aria-describedby={tip ? tipId : undefined}
    >
      <i className="ap-mark" aria-hidden="true">
        {w.glyph}
      </i>
      <span>{w.shown(status)}</span>
      {tip && (
        <span className="ap-tip" id={tipId} role="tooltip">
          {tip}
        </span>
      )}
    </span>
  );
}

// AutopilotLink is the badge, as a link to the Inbox item when the
// Feature waits on a permission request (#561): the user answers it there.
// Every other Autopilot status draws the plain badge. Not for a card that
// is itself a button (Board.tsx): a link can't sit inside one.
export function AutopilotLink({ status }: { status: AutopilotStatus }) {
  const item = status.kind === "waiting" && status.reason === "permission" ? status.request : "";
  if (!item) return <AutopilotBadge status={status} />;
  const to = { view: "inbox", item } as const;
  const open = (e: MouseEvent) => {
    // A plain click stays in the app; a modified one opens a new tab.
    if (e.metaKey || e.ctrlKey || e.shiftKey || e.button !== 0) return;
    e.preventDefault();
    navigate(to);
  };
  return (
    <a className="ap-link" href={toAddress(to)} onClick={open} title="Answer in the Inbox">
      <AutopilotBadge status={status} />
    </a>
  );
}

// AutopilotLive is the live pulse (#205): the tool call a running turn is
// on, under its badge. fh puts the tool call in the Autopilot status; each
// new one slides in (keyed on it). Nothing shows when the Feature isn't
// running or its Agent is between tool calls.
export function AutopilotLive({ status }: { status: AutopilotStatus }) {
  if (status.kind !== "running" || !status.tool) return null;
  return (
    <span className="ap-live" data-ap="running">
      <span className="ap-eq" aria-hidden="true">
        <span />
        <span />
        <span />
      </span>
      {/* Not a live region: a busy Agent would talk over the screen reader. */}
      <span key={status.tool} className="ap-tool tick">
        {status.tool}
      </span>
    </span>
  );
}

// OutsideNow is the warning beside a running Feature that left Roadmap Now
// (#204, ADR-0013): its turn finishes, and Autopilot starts nothing new
// for it.
export function OutsideNow() {
  return <span className="ap-outside">Session running outside Now</span>;
}

// showsBadge: a Feature outside Now that nothing runs for gets no badge on
// its card; its Roadmap group already says why (the mockup).
export function showsBadge(s: AutopilotStatus | undefined): s is AutopilotStatus {
  return !!s && !(s.kind === "off" && s.reason === "not-in-now");
}

// goToSwitch takes the user to a Project's Autopilot switch in the rail:
// scrolled into view, focused, and flashed. It doesn't turn Autopilot on.
export function goToSwitch(project: string) {
  const box = document.querySelector<HTMLInputElement>(
    `input[data-autopilot-switch="${CSS.escape(project)}"]`,
  );
  if (!box) return;
  box.scrollIntoView({ block: "nearest" });
  box.focus();
  const label = box.closest("label");
  label?.classList.remove("flash");
  void label?.offsetWidth; // restarts the animation when clicked twice
  label?.classList.add("flash");
}

// saveAutopilot sends change, and only that: fh keeps the Autopilot settings
// a request doesn't name, and this tab's copy of them can be out of date.
// It returns why fh refused, "" when it didn't. The new settings come back
// as a "projects" event.
export async function saveAutopilot(
  project: Project,
  change: { on?: boolean; agent?: string; autopilotTurns?: number },
): Promise<string> {
  const r = await command("/api/projects/autopilot", { path: project.path, ...change });
  return r.ok ? "" : r.error;
}

// AutopilotTurns picks how many Autopilot turns the Project runs at once
// (#352, ADR 0020). It is there only while Autopilot is on. A native
// select, so the arrow keys and a typed digit work.
export function AutopilotTurns({
  project,
  onError,
}: {
  project: Project;
  onError: (e: string) => void;
}) {
  if (!project.autopilot) return null;
  return (
    <span className="apturns">
      <select
        aria-label={`Autopilot turns at once for ${project.name}`}
        title={`How many Autopilot turns ${project.name} runs at once, one per Feature`}
        value={project.autopilotTurns}
        onChange={(e) =>
          void saveAutopilot(project, { autopilotTurns: Number(e.target.value) }).then(onError)
        }
      >
        {/* 1 to MaxAutopilotTurns in internal/project/project.go; fh refuses any other. */}
        {[1, 2, 3, 4].map((n) => (
          <option key={n} value={n}>
            {n} at once
          </option>
        ))}
      </select>
    </span>
  );
}

// AutopilotSwitchLine is the Project's Autopilot switch on the Feature
// page: the same settings as the rail's. Beside no Autopilot badge (named)
// it says "Autopilot" itself, as "Off for shop" alone names nothing.
export function AutopilotSwitchLine({ project, named }: { project: Project; named: boolean }) {
  const [error, setError] = useState("");
  const on = project.autopilot;
  return (
    <span className="ap-switchline" role="group" aria-label={`Autopilot for ${project.name}`}>
      {error && (
        <span className="error" role="alert">
          {error}
        </span>
      )}
      {named ? (on ? "Autopilot on" : "Autopilot off") : on ? "On" : "Off"} for {project.name}
      <AutopilotTurns project={project} onError={setError} />
      <button
        type="button"
        className="btn small"
        onClick={() => void saveAutopilot(project, { on: !on }).then(setError)}
      >
        {on ? "Turn off" : "Turn on"}
      </button>
    </span>
  );
}
