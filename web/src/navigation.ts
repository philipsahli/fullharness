import { useSyncExternalStore } from "react";
import type { Project } from "./events";

// navigation owns the Address of each screen (GLOSSARY.md, Navigation;
// ADR 0023): it maps a Route to a path in the browser's history and back.
// App reads its view, opened Session and Board focus from useRoute, and
// every move between screens goes through navigate, so Back, Forward and a
// reload work. Dialogs have no Route and never call navigate.
//
// The Addresses:
//   /                         the Session list
//   /sessions/<id>            one Session
//   /board                    the Board of the last picked Project
//   /board/<project>          the Board of one Project
//   /board/<project>?triage=R the Board with Untriaged issue R marked
//   /board/<project>/<id>     one Feature's page (Feature.tsx)
//   /board/<project>/<id>?ticket=N  that page with Ticket N highlighted
//   /roadmap, /loop, /inbox   those tabs
//   /inbox?item=R             the Inbox with item R marked
//
// None starts with /api/, /auth or /ws, the server's own paths; the
// server's SPA fallback (internal/server/ui.go) serves the app for all.

// View is a header tab. "factory" is the Board's tab.
export type View = "sessions" | "factory" | "roadmap" | "loop" | "inbox";

export type Route =
  | { view: "sessions"; session?: string }
  | {
      view: "factory";
      // project is a Project's key (projectKey), not its path: the Address
      // is read before fh has sent the Projects.
      project?: string;
      feature?: string;
      ticket?: string;
      triage?: string;
    }
  | { view: "roadmap" }
  | { view: "loop" }
  | { view: "inbox"; item?: string };

const seg = encodeURIComponent;

// toAddress is the path and query of route.
export function toAddress(route: Route): string {
  switch (route.view) {
    case "sessions":
      return route.session ? `/sessions/${seg(route.session)}` : "/";
    case "factory": {
      if (!route.project) return "/board";
      let p = `/board/${seg(route.project)}`;
      if (route.feature) p += `/${seg(route.feature)}`;
      const q = new URLSearchParams();
      if (route.feature && route.ticket) q.set("ticket", route.ticket);
      if (!route.feature && route.triage) q.set("triage", route.triage);
      const qs = q.toString();
      return qs ? `${p}?${qs}` : p;
    }
    case "inbox":
      return route.item
        ? `/inbox?${new URLSearchParams({ item: route.item }).toString()}`
        : "/inbox";
    default:
      return `/${route.view}`;
  }
}

// fromAddress reads a Route from a path and query. An unknown path is the
// Session list, the screen fh opens on.
export function fromAddress(pathname: string, search = ""): Route {
  const parts = pathname
    .split("/")
    .filter(Boolean)
    .map((s) => {
      try {
        return decodeURIComponent(s);
      } catch {
        return s; // a malformed escape: keep it as typed
      }
    });
  const q = new URLSearchParams(search);
  const [head, a, b] = parts;
  switch (head) {
    case "sessions":
      return a ? { view: "sessions", session: a } : { view: "sessions" };
    case "board": {
      const r: Route = { view: "factory" };
      if (a) r.project = a;
      if (a && b) {
        r.feature = b;
        const t = q.get("ticket");
        if (t) r.ticket = t;
      } else if (a) {
        const t = q.get("triage");
        if (t) r.triage = t;
      }
      return r;
    }
    case "inbox": {
      const item = q.get("item");
      return item ? { view: "inbox", item } : { view: "inbox" };
    }
    case "roadmap":
    case "loop":
      return { view: head };
    default:
      return { view: "sessions" };
  }
}

// Subscribers hear every change of the Address: navigate's own, and
// popstate for Back and Forward.
const listeners = new Set<() => void>();
function subscribe(changed: () => void) {
  listeners.add(changed);
  window.addEventListener("popstate", changed);
  return () => {
    listeners.delete(changed);
    window.removeEventListener("popstate", changed);
  };
}
const current = () => location.pathname + location.search;

// navigate shows route. It pushes a history entry, so Back returns to the
// screen before, unless replace is set or route is the screen shown now.
export function navigate(route: Route, { replace = false } = {}) {
  const to = toAddress(route);
  if (to === current()) return;
  if (replace) history.replaceState(null, "", to);
  else history.pushState(null, "", to);
  for (const l of listeners) l();
}

// useRoute is the Route of the Address shown now.
export function useRoute(): Route {
  const address = useSyncExternalStore(subscribe, current);
  return parsed(address);
}

// One Route object per Address, so a re-render with the same Address hands
// out the same object.
let last: { address: string; route: Route } | undefined;
function parsed(address: string): Route {
  if (last?.address !== address) {
    const i = address.indexOf("?");
    const route = i < 0 ? fromAddress(address) : fromAddress(address.slice(0, i), address.slice(i));
    last = { address, route };
  }
  return last.route;
}

// projectKey is how an Address names the Project at path: its name, the
// base name of its folder. When an earlier Project in the list has the same
// name, the key gets "~" and a short hash of the path. The list is in the
// order Projects were added, so adding a Project never changes the key of
// one already there.
export function projectKey(projects: Project[], path: string): string {
  const p = projects.find((x) => x.path === path);
  if (!p) return suffixed(baseName(path), path);
  const first = projects.find((x) => x.name === p.name);
  return first === p ? p.name : suffixed(p.name, p.path);
}

// findProject is the Project a key names. A suffixed key still finds its
// Project after the earlier namesake was removed and the plain name became
// its key.
export function findProject(projects: Project[], key: string): Project | undefined {
  return (
    projects.find((p) => projectKey(projects, p.path) === key) ??
    projects.find((p) => suffixed(p.name, p.path) === key)
  );
}

function baseName(path: string): string {
  return path.split("/").filter(Boolean).pop() ?? path;
}

function suffixed(name: string, path: string): string {
  return `${name}~${shortHash(path)}`;
}

// shortHash is 6 hex digits of the 32-bit FNV-1a hash of s: stable across
// launches and short enough to read in an Address.
function shortHash(s: string): string {
  let h = 0x811c9dc5;
  for (const c of new TextEncoder().encode(s)) {
    h ^= c;
    h = Math.imul(h, 0x01000193) >>> 0;
  }
  return h.toString(16).padStart(8, "0").slice(0, 6);
}
