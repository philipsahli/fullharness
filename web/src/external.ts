import { useEffect } from "react";
import { command } from "./api";

// In fh's own window (the macOS app, ADR 0011) a link that asks for a new
// tab goes nowhere: a webview has no tabs. There, fh opens the link itself,
// in the default browser, through POST /api/open-external. In a browser tab
// nothing here does anything, and the browser opens links as before.

// openExternal opens a web URL from code, where there is no <a> to click.
export function openExternal(url: string, inApp: boolean) {
  if (inApp) void command("/api/open-external", { url });
  else window.open(url, "_blank", "noopener");
}

// useExternalLinks sends clicks on new-tab links, and on vscode://file/
// links, to fh while inApp is true. One listener on the document covers
// every link, also those in an Agent's Markdown.
export function useExternalLinks(inApp: boolean) {
  useEffect(() => {
    if (!inApp) return;
    const onClick = (e: MouseEvent) => {
      if (e.defaultPrevented || e.button !== 0) return;
      const a = e.target instanceof Element ? e.target.closest("a[href]") : null;
      if (!(a instanceof HTMLAnchorElement)) return;
      if (a.target !== "_blank" && !/^vscode:\/\/file\//i.test(a.href)) return;
      e.preventDefault();
      void command("/api/open-external", { url: a.href });
    };
    document.addEventListener("click", onClick);
    return () => document.removeEventListener("click", onClick);
  }, [inApp]);
}
