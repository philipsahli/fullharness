import {
  createContext,
  useContext,
  useRef,
  useState,
  useSyncExternalStore,
  type ReactNode,
} from "react";
import { AutopilotBadge, AutopilotLive } from "./Autopilot";
import { addLine, keepInPlace, type JustNowLine } from "./keepInPlace";
import type { AutopilotStatus } from "./events";

// The Inbox's answered items (#426). Each section of the Inbox (Stop
// points, PR items, permission requests) calls useAnswered for its list.
// Its state lives as long as the Inbox is mounted, so leaving the Inbox
// (another tab or screen) drops the answered items; their Just now lines
// stay in a store that outlives the Inbox, in memory until the page
// reloads.

type Line = JustNowLine & { visit: number };
let lines: Line[] = [];
let visits = 0;
const listeners = new Set<() => void>();

function subscribe(l: () => void) {
  listeners.add(l);
  return () => listeners.delete(l);
}

function record(line: Line) {
  lines = addLine(lines, line);
  listeners.forEach((l) => l());
}

// Visit numbers each time the Inbox opens. An answer given in this visit
// shows in place; Just now shows the answers of earlier visits.
const Visit = createContext(0);

export function InboxVisit({ children }: { children: ReactNode }) {
  const [visit] = useState(() => ++visits);
  return <Visit.Provider value={visit}>{children}</Visit.Provider>;
}

// Shown is one item as its section draws it. label is undefined for an
// item that waits; "" while the user's answer is on its way (the item is
// kept, its own button spins); else the answer, shown in place of the
// buttons.
export type Shown<T> = { key: string; item: T; label?: string };

type Answer<T> = { item: T; before: string[]; label: string; gone: boolean };

// Answering is what a section hands to each item; T is the section's item.
export type Answering<T = unknown> = {
  label?: string;
  // keep holds the item in place as item, with no answer, until the user
  // leaves the Inbox, so a refusal it carries stays readable after fh's
  // list drops it: a Discard branch refused because a PR was opened
  // meanwhile, which also ends the item (#565). A method, so an
  // Answering<PRItem> is an Answering.
  keep(item: T): void;
  // begin keeps the item from now on, before fh answers: fh sends the new
  // Inbox before the answer's reply, so the next item would move up in
  // between. It is false when an answer for this item is already on its way.
  begin: () => boolean;
  // finish marks the item with label and records its Just now line.
  finish: (label: string, line: Omit<JustNowLine, "key">) => void;
  // cancel lets the item go again: the answer failed or was not given.
  cancel: () => void;
  // send runs begin, work, then finish on ok or cancel otherwise.
  send: <R extends { ok: boolean }>(
    label: string,
    line: Omit<JustNowLine, "key">,
    work: () => Promise<R>,
  ) => Promise<R | undefined>;
};

export function useAnswered<T>(
  items: T[],
  keyOf: (t: T) => string,
): { shown: Shown<T>[]; answering: (key: string) => Answering<T> } {
  const visit = useContext(Visit);
  const [answers, setAnswers] = useState<Record<string, Answer<T>>>({});
  // Refuses a second answer before React has rendered the first.
  const sending = useRef(new Set<string>());
  const here = new Set(items.map(keyOf));
  // An answered item that left fh's list and comes back is a new one, such
  // as Approve spec again after a Reject: it waits again.
  let next = answers;
  for (const [k, a] of Object.entries(answers)) {
    if (a.gone && here.has(k)) {
      next = { ...next };
      delete next[k];
    } else if (!a.gone && !here.has(k)) next = { ...next, [k]: { ...a, gone: true } };
  }
  if (next !== answers) setAnswers(next);

  const kept = Object.entries(next).map(([key, a]) => ({ key, item: a.item, before: a.before }));
  const list = keepInPlace(items, kept, keyOf);
  const shown = list.map((item) => {
    const key = keyOf(item);
    return { key, item, label: next[key]?.label };
  });

  const answering = (key: string): Answering<T> => {
    const at = shown.findIndex((s) => s.key === key);
    const keep = (item: T) => {
      if (at < 0) return;
      const before = shown.slice(0, at).map((s) => s.key);
      setAnswers((a) => ({
        ...a,
        [key]: { item, before, label: a[key]?.label ?? "", gone: a[key]?.gone ?? !here.has(key) },
      }));
    };
    const begin = () => {
      if (sending.current.has(key) || next[key]?.label || at < 0) return false;
      sending.current.add(key);
      const before = shown.slice(0, at).map((s) => s.key);
      const item = shown[at].item;
      setAnswers((a) => ({ ...a, [key]: { item, before, label: "", gone: !here.has(key) } }));
      return true;
    };
    const finish = (label: string, line: Omit<JustNowLine, "key">) => {
      sending.current.delete(key);
      setAnswers((a) => (a[key] ? { ...a, [key]: { ...a[key], label } } : a));
      record({ ...line, key, visit });
    };
    const cancel = () => {
      sending.current.delete(key);
      setAnswers((a) => {
        if (a[key]?.label !== "") return a;
        const rest = { ...a };
        delete rest[key];
        return rest;
      });
    };
    return {
      label: next[key]?.label,
      keep,
      begin,
      finish,
      cancel,
      send: async (label, line, work) => {
        if (!begin()) return undefined;
        const r = await work();
        if (r.ok) finish(label, line);
        else cancel();
        return r;
      },
    };
  };
  return { shown, answering };
}

// Acts is an Inbox item's row of buttons. Once the item is answered, the
// answer shows over the buttons, which are hidden but keep their room: the
// item keeps its height, so nothing below it moves.
export function Acts({
  label,
  className = "acts",
  children,
}: {
  label?: string;
  className?: string;
  children: ReactNode;
}) {
  return (
    <div className={className} data-answered={label ? "" : undefined}>
      {label && <span className="resolved">{label}</span>}
      {children}
    </div>
  );
}

// JustNow lists the answers the user gave in earlier visits of the Inbox,
// newest first. A line of a Feature keeps its live Autopilot status, so the
// user sees it move on.
export function JustNow({ statuses }: { statuses: AutopilotStatus[] }) {
  const visit = useContext(Visit);
  const all = useSyncExternalStore(subscribe, () => lines);
  const shown = all.filter((l) => l.visit !== visit);
  if (shown.length === 0) return null;
  return (
    <div className="justnow">
      <h3>Just now</h3>
      {shown.map((l) => {
        const st = statuses.find((s) => s.project === l.project && s.feature === l.feature);
        return (
          <div key={l.key} className="jn">
            <span className="ok" aria-hidden="true">
              {l.mark}
            </span>
            <strong>{l.text}</strong>
            {l.what && <span className="what">{l.what}</span>}
            {st && <AutopilotBadge status={st} />}
            {st && <AutopilotLive status={st} />}
          </div>
        );
      })}
    </div>
  );
}
