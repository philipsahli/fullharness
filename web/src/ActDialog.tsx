import { useEffect, useRef, useSyncExternalStore, type ReactNode } from "react";
import { createPortal } from "react-dom";

// The one in-app dialog for Merge, Close Spec and Reopen Spec (ADR-0016),
// as the mockup's actDialog draws it; never window.confirm.

// The open dialog lives in ActDialogHost, mounted once in App, not beside
// its button: after the write the board reads again and the button goes
// (the PR reads Merged, the Spec closed), yet the success message must stay
// until the user closes it.
type Shown = { render: (close: () => void) => ReactNode; n: number };
let shown: Shown | undefined;
let opened = 0;
const listeners = new Set<() => void>();

// showAct opens the dialog render draws; close, which render gets, closes it.
export function showAct(render?: Shown["render"]) {
  shown = render && { render, n: ++opened };
  listeners.forEach((l) => l());
}

function subscribe(l: () => void) {
  listeners.add(l);
  return () => listeners.delete(l);
}

export function ActDialogHost() {
  const d = useSyncExternalStore(subscribe, () => shown);
  if (!d) return null;
  // Keyed, so a dialog opened after another starts over.
  return <Host key={d.n}>{d.render(() => showAct(undefined))}</Host>;
}

function Host({ children }: { children: ReactNode }) {
  return children;
}

// Tone is the Autopilot status colour the dialog's glow takes: none while
// the user decides, running while the write runs, failed, or done.
export type Tone = "running" | "failed" | "done" | undefined;

// stepTone is the tone of each step of a dialog: ask (what fh will run),
// run, then fail (the error, unchanged) or ok (what happened).
export const stepTone: Record<"ask" | "run" | "fail" | "ok", Tone> = {
  ask: undefined,
  run: "running",
  fail: "failed",
  ok: "done",
};

// ActDialog is the dialog's frame: the head, the body (children) and the
// row of buttons (actions). A click outside or Escape closes it, unless
// busy. step names the dialog's step; on each new one the primary button
// takes the focus.
export function ActDialog({
  kind,
  title,
  sub,
  tone,
  busy,
  step,
  onClose,
  onSubmit,
  actions,
  children,
}: {
  kind: string; // "Merge", "Close Spec", "Reopen Spec"
  title: string;
  sub: ReactNode;
  tone: Tone;
  busy: boolean;
  step: string;
  onClose: () => void;
  onSubmit: () => void; // Enter, or the primary button
  actions: ReactNode;
  children: ReactNode;
}) {
  const form = useRef<HTMLFormElement>(null);
  const close = () => {
    if (!busy) onClose();
  };
  useEffect(() => {
    form.current?.querySelector<HTMLButtonElement>(".btn.primary:not([disabled])")?.focus();
  }, [step]);
  return createPortal(
    <div
      className="overlay"
      onClick={(e) => e.target === e.currentTarget && close()}
      onKeyDown={(e) => e.key === "Escape" && close()}
    >
      <div className="modal act" role="dialog" aria-modal="true" aria-label={title} data-ap={tone}>
        <div className="actd-glow" />
        <form
          ref={form}
          onSubmit={(e) => {
            e.preventDefault();
            onSubmit();
          }}
        >
          <div className="actd-head">
            <span className="actd-kind">{kind}</span>
            <h3>{title}</h3>
            <span className="crumb">{sub}</span>
          </div>
          {children}
          <div className="row">{actions}</div>
        </form>
      </div>
    </div>,
    document.body,
  );
}

// AskActions are the buttons of a dialog before its write worked: Cancel
// and the write; while it runs both are disabled; after a failure, Close
// and Try again.
export function AskActions({
  at,
  label,
  busyLabel,
  onClose,
}: {
  at: "ask" | "run" | "fail";
  label: string; // "Merge PR #5"
  busyLabel: string; // "Merging…"
  onClose: () => void;
}) {
  const busy = at === "run";
  return (
    <>
      <button type="button" className="btn" disabled={busy} onClick={onClose}>
        {at === "fail" ? "Close" : "Cancel"}
      </button>
      <button type="submit" className={`btn primary${busy ? " busy" : ""}`} disabled={busy}>
        {busy && <span className="bspin" aria-hidden="true" />}
        {busy ? busyLabel : at === "fail" ? "Try again" : label}
      </button>
    </>
  );
}

// Burst is the mockup's success mark: a ring, a tick and eight rays.
export function Burst() {
  return (
    <svg className="burst" viewBox="0 0 84 84" aria-hidden="true">
      {[0, 45, 90, 135, 180, 225, 270, 315].map((a) => {
        const r = (Math.PI * a) / 180;
        const c = Math.cos(r);
        const s = Math.sin(r);
        return (
          <line
            key={a}
            className="b-ray"
            x1={(42 + c * 31).toFixed(1)}
            y1={(42 + s * 31).toFixed(1)}
            x2={(42 + c * 39).toFixed(1)}
            y2={(42 + s * 39).toFixed(1)}
          />
        );
      })}
      <circle className="b-ring" cx="42" cy="42" r="24" />
      <path className="b-tick" d="M31 43 L39 51 L54 35" />
    </svg>
  );
}
