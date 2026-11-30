import { useCallback, useEffect, useId, useRef, useState, type ReactNode } from "react";
import { createPortal } from "react-dom";

// fh asks in its own dialog, never with window.confirm: the macOS app shows
// the UI in a webview, which has no such box and answers "no" (#385). The
// look is the mockup's confirmModal.

export type Question = {
  title: string;
  body: ReactNode;
  action: string; // the label of the button that goes ahead, e.g. "Close Session"
  danger?: boolean; // the action deletes something
};

type Pending = Question & { answer: (ok: boolean) => void; opener: Element | null };

// useConfirm gives a component one question at a time. `ask` resolves true
// when the user goes ahead; `dialog` is rendered wherever the component
// likes, since it portals to the page.
//
//   const [ask, dialog] = useConfirm();
//   if (!(await ask({ title: "Close?", body: "…", action: "Close" }))) return;
export function useConfirm(): [(q: Question) => Promise<boolean>, ReactNode] {
  const [pending, setPending] = useState<Pending | undefined>();
  const ask = useCallback(
    (q: Question) =>
      new Promise<boolean>((resolve) => {
        const opener = document.activeElement;
        setPending({ ...q, opener, answer: resolve });
      }),
    [],
  );
  const settle = (ok: boolean) => {
    if (!pending) return;
    setPending(undefined);
    // Back to the control that asked, so a keyboard user is where they were.
    if (pending.opener instanceof HTMLElement) pending.opener.focus();
    pending.answer(ok);
  };
  // A question nobody answered (its component went away) counts as "no".
  // After settle this runs too, and does nothing: a promise takes only its
  // first answer.
  useEffect(() => {
    if (!pending) return;
    return () => pending.answer(false);
  }, [pending]);
  return [ask, pending ? <ConfirmDialog q={pending} settle={settle} /> : null];
}

function ConfirmDialog({ q, settle }: { q: Question; settle: (ok: boolean) => void }) {
  const title = useId();
  const body = useId();
  const form = useRef<HTMLFormElement>(null);
  // Tab stays inside while the dialog is open: it has two buttons, so the
  // ends wrap to each other.
  const keepFocus = (e: React.KeyboardEvent) => {
    if (e.key === "Escape") {
      e.stopPropagation();
      settle(false);
      return;
    }
    if (e.key !== "Tab") return;
    const buttons = form.current?.querySelectorAll("button");
    if (!buttons?.length) return;
    const first = buttons[0];
    const end = buttons[buttons.length - 1];
    if (e.shiftKey && document.activeElement === first) {
      e.preventDefault();
      end.focus();
    } else if (!e.shiftKey && document.activeElement === end) {
      e.preventDefault();
      first.focus();
    }
  };
  // A portal to the page, so the styles of where it was asked don't reach it.
  return createPortal(
    <div className="overlay confirm-overlay" onClick={() => settle(false)}>
      <form
        ref={form}
        className="modal confirm"
        role="alertdialog"
        aria-modal="true"
        aria-labelledby={title}
        aria-describedby={body}
        onClick={(e) => e.stopPropagation()}
        onKeyDown={keepFocus}
        onSubmit={(e) => {
          e.preventDefault();
          settle(true);
        }}
      >
        <h3 id={title}>{q.title}</h3>
        <p id={body}>{q.body}</p>
        <div className="row">
          <button type="button" className="btn" onClick={() => settle(false)}>
            Cancel
          </button>
          {/* Focus starts on the action, as in the mockup, so Enter goes ahead. */}
          <button
            type="submit"
            className={q.danger ? "btn primary danger" : "btn primary"}
            autoFocus
          >
            {q.action}
          </button>
        </div>
      </form>
    </div>,
    document.body,
  );
}
