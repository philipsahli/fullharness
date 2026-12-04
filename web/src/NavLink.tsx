import type { ReactNode } from "react";
import { go, toAddress, type Screen } from "./nav";

// NavLink is a link to a screen of fh: a real <a> with the screen's
// Address, so it can be copied or opened in another tab, while a plain
// click moves inside the page through go().
export function NavLink(props: { to: Screen; children: ReactNode; className?: string }) {
  return (
    <a
      href={toAddress(props.to)}
      className={props.className}
      onClick={(e) => {
        if (e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
        e.preventDefault();
        go(props.to);
      }}
    >
      {props.children}
    </a>
  );
}

// Missing is what a screen shows when its Address names a Session, Project
// or Feature that fh doesn't have: one line, and the way back to its list.
export function Missing(props: { title: string; text: string; back: Screen; backLabel: string }) {
  return (
    <div className="mhead-empty" role="status" aria-label="Not found">
      <h2>{props.title}</h2>
      <p>
        {props.text} <NavLink to={props.back}>{props.backLabel}</NavLink>
      </p>
    </div>
  );
}
