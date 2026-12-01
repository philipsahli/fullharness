import { useEffect } from "react";
import { command } from "./api";

// In fh's own window (the macOS app, ADR 0011) a link that asks for a new
// tab goes nowhere: a webview has no tabs. There, fh opens the link itself,
// in the default browser, through POST /api/open-external. In a browser tab
// nothing here does anything, and the browser opens links as before.

declare global {
  interface Window {
    // Set by the app in its own window after each page load
    // (internal/desktop). A browser tab never has it, also not a tab on the
    // fh the app runs.
    fhWindow?: boolean;
  }
}

// vscode://file/ opens a file in VS Code; LinkOrText renders such links.
// fh refuses any other URL that is not http(s) (internal/app/external_api.go).
const vscodeFile = /^vscode:\/\/file\//i;

function open(url: string) {
  void command("/api/open-external", { url }).then((r) => {
    // Nothing on screen belongs to this click, so the reason goes to the
    // console; the link stays where it is and can be copied.
    if (!r.ok) console.error(`fh could not open ${url}: ${r.error}`);
  });
}

// openExternal opens a web URL from code, where there is no <a> to click.
export function openExternal(url: string) {
  if (window.fhWindow) open(url);
  else window.open(url, "_blank", "noopener");
}

// useExternalLinks sends clicks on new-tab links, and on vscode://file/
// links, to fh when the page runs in fh's own window. One listener on the
// document covers every link, also those in an Agent's Markdown. The mark
// is read at each click, because the app sets it after the page has loaded.
export function useExternalLinks() {
  useEffect(() => {
    const onClick = (e: MouseEvent) => {
      if (!window.fhWindow || e.defaultPrevented || e.button !== 0) return;
      const a = e.target instanceof Element ? e.target.closest("a[href]") : null;
      if (!(a instanceof HTMLAnchorElement)) return;
      if (a.target !== "_blank" && !vscodeFile.test(a.href)) return;
      e.preventDefault();
      open(a.href);
    };
    document.addEventListener("click", onClick);
    return () => document.removeEventListener("click", onClick);
  }, []);
}
