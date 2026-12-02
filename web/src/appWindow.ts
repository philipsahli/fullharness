import { useEffect, useSyncExternalStore } from "react";

// What fh's own window (the macOS app, ADR 0011) tells the page. The app
// can only run script in its window, so it talks through events on `window`
// (internal/desktop). A browser tab never gets them, also not a tab on the
// fh the app runs.

// The app marks its window (window.fhWindow, see external.ts) after the page
// has loaded, which is after the first render, and sends this event with it.
const windowMarked = "fh:window";

// The app sends this when the user clicks a Notification; detail is the
// Session's ID.
const openSession = "fh:open-session";

function onMarked(changed: () => void) {
  window.addEventListener(windowMarked, changed);
  return () => window.removeEventListener(windowMarked, changed);
}

// useInAppWindow reports whether the page runs in fh's own window.
export function useInAppWindow(): boolean {
  return useSyncExternalStore(onMarked, () => window.fhWindow === true);
}

// useOpenSessionFromApp calls open with a Session's ID when the user clicked
// that Session's Notification. The app shows these Notifications itself; the
// page only has to show the Session.
export function useOpenSessionFromApp(open: (session: string) => void) {
  useEffect(() => {
    const onOpen = (e: Event) => {
      const id: unknown = (e as CustomEvent).detail;
      if (typeof id === "string" && id !== "") open(id);
    };
    window.addEventListener(openSession, onOpen);
    return () => window.removeEventListener(openSession, onOpen);
  }, [open]);
}
