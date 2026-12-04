import { useMemo, useSyncExternalStore } from "react";
import type { Project } from "./events";

// Every screen of fh has an Address (GLOSSARY.md, ADR 0023): a path in the
// browser's history, so Back, Forward and reload work. This module is the
// one place that maps a Screen to its Address and back; App reads the
// Screen from here, and every move between screens goes through go().
// Dialogs have no Address and never call go().
//
//   /sessions                     the Session list ("/" too)
//   /sessions/<id>                one Session
//   /factory                      the Board of the last picked Project
//   /factory/<project>            the Board of one Project
//   /factory/<project>/<feature>  one Feature; ?ticket=<n> highlights a
//                                 Ticket, ?triage=<ref> an Untriaged issue
//   /roadmap, /loop, /inbox
//
// None of these collide with the server's own paths: /api/, /auth, /ws.

export type View = "sessions" | "factory" | "roadmap" | "loop" | "inbox";

export type Screen =
  | { view: "sessions"; session?: string }
  | { view: "factory"; project?: string; feature?: string; ticket?: string; triage?: string }
  | { view: "roadmap" }
  | { view: "loop" }
  | { view: "inbox" };

const seg = encodeURIComponent;

export function toAddress(s: Screen): string {
  switch (s.view) {
    case "sessions":
      return s.session ? `/sessions/${seg(s.session)}` : "/sessions";
    case "factory": {
      if (!s.project) return "/factory";
      let a = `/factory/${seg(s.project)}`;
      if (s.feature) a += `/${seg(s.feature)}`;
      const q = new URLSearchParams();
      if (s.feature && s.ticket) q.set("ticket", s.ticket);
      if (s.triage) q.set("triage", s.triage);
      const qs = q.toString();
      return qs ? `${a}?${qs}` : a;
    }
    default:
      return `/${s.view}`;
  }
}

// fromAddress reads a Screen from a path and query. Anything it doesn't
// know is the Session list, as "/" is.
export function fromAddress(pathname: string, search = ""): Screen {
  let parts: string[];
  try {
    parts = pathname.split("/").filter(Boolean).map(decodeURIComponent);
  } catch {
    return { view: "sessions" }; // a malformed %-escape
  }
  const q = new URLSearchParams(search);
  switch (parts[0]) {
    case "sessions":
      return parts[1] ? { view: "sessions", session: parts[1] } : { view: "sessions" };
    case "factory": {
      const s: Screen = { view: "factory" };
      if (parts[1]) s.project = parts[1];
      if (parts[1] && parts[2]) {
        s.feature = parts[2];
        const ticket = q.get("ticket");
        if (ticket) s.ticket = ticket;
      }
      const triage = q.get("triage");
      if (parts[1] && triage) s.triage = triage;
      return s;
    }
    case "roadmap":
    case "loop":
    case "inbox":
      return { view: parts[0] };
    default:
      return { view: "sessions" };
  }
}

// projectNames gives each Project the name its Address uses: the Project's
// own name, which is its folder's base name. When two Projects share it,
// the later ones get "-" and 4 characters derived from their path. Projects
// keep the order they were added in, so adding a Project never changes the
// Address of one that is already there.
export function projectNames(projects: Project[]): Map<string, string> {
  const taken = new Set<string>();
  const out = new Map<string, string>();
  for (const p of projects) {
    let name = p.name;
    if (taken.has(name)) name = `${p.name}-${pathSuffix(p.path)}`;
    taken.add(name);
    out.set(p.path, name);
  }
  return out;
}

// projectByName finds the Project an Address names.
export function projectByName(projects: Project[], name: string): Project | undefined {
  const names = projectNames(projects);
  return projects.find((p) => names.get(p.path) === name);
}

// pathSuffix is FNV-1a of the path in base 36: short, and the same for the
// same path in every tab and after every restart.
function pathSuffix(path: string): string {
  let h = 0x811c9dc5;
  for (let i = 0; i < path.length; i++) {
    h ^= path.charCodeAt(i);
    h = Math.imul(h, 0x01000193) >>> 0;
  }
  return h.toString(36).padStart(4, "0").slice(-4);
}

// The current Address is the store; popstate (Back, Forward) and go()
// change it.
const listeners = new Set<() => void>();

function subscribe(onChange: () => void) {
  listeners.add(onChange);
  window.addEventListener("popstate", onChange);
  return () => {
    listeners.delete(onChange);
    window.removeEventListener("popstate", onChange);
  };
}

function current(): string {
  return window.location.pathname + window.location.search;
}

// useAddress is the current Address; useScreen the Screen it names.
export function useAddress(): string {
  return useSyncExternalStore(subscribe, current);
}

export function useScreen(): Screen {
  const address = useAddress();
  return useMemo(() => {
    const q = address.indexOf("?");
    return q < 0 ? fromAddress(address) : fromAddress(address.slice(0, q), address.slice(q));
  }, [address]);
}

// onMove calls f after each move to another Address: go(), Back or
// Forward. It returns the function that stops it.
export function onMove(f: () => void): () => void {
  return subscribe(f);
}

// go shows a Screen: it pushes its Address, or with replace swaps the
// current entry, so Back skips it. Going to the Address already shown does
// nothing, so a second click on a tab adds no entry.
export function go(s: Screen, opts?: { replace?: boolean }) {
  const to = toAddress(s);
  if (to === current()) return;
  if (opts?.replace) window.history.replaceState(null, "", to);
  else window.history.pushState(null, "", to);
  for (const f of listeners) f();
}
