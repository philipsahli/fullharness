import { useCallback, useEffect, useId, useRef, useState, type ReactNode } from "react";
import { createPortal } from "react-dom";

// fh asks in its own dialog, never with window.confirm: the macOS app shows
// the UI in a webview, which has no such box and answers "no" (#385). The
// look is the mockup's confirmModal.

export type Question = {
  title: string;
  body: ReactNode;
  // More than a sentence, such as a list, between the body and the buttons:
  // the body is a <p>, which can't hold one.
  details?: ReactNode;
  action: string; // the label of the button that goes ahead, e.g. "Close Session"
  // A second way to go ahead that costs less, such as "Update when nothing runs":
  // a button between Cancel and the action. Focus starts on it, so Enter
  // picks it. Only useChoice can tell it from the action.
  other?: string;
  danger?: boolean; // the action deletes something
  // Focus starts on Cancel, so Enter cancels. For a question that a key
  // press can raise by accident, such as the Quit warning after Cmd+Q. The
  // action keeps its look; Tab reaches it.
  enterCancels?: boolean;
};

// Answer is what the user picked: false for Cancel, true for the action,
// "other" for the question's other button.
export type Answer = boolean | "other";

type Pending = Question & { answer: (a: Answer) => void; opener: Element | null };

// lastClicked is the control the user clicked last. WebKit, and so the macOS
// app's window, does not focus a button on a click, so document.activeElement
// can't say which control asked.
let lastClicked: Element | null = null;
if (typeof document !== "undefined") {
  document.addEventListener(
    "click",
    (e) => {
      if (e.target instanceof Element) lastClicked = e.target.closest("button, a, [tabindex]");
    },
    true,
  );
}

// useConfirm gives a component one question at a time. `ask` resolves true
// when the user goes ahead; `dialog` is rendered wherever the component
// likes, since it portals to the page.
//
// subject is what the question is about, such as a Session's ID: when it
// changes while the dialog is open, the question is withdrawn, so the dialog
// never stays up over something else.
//
//   const [ask, dialog] = useConfirm(session.id);
//   if (!(await ask({ title: "Close?", body: "…", action: "Close" }))) return;
export function useConfirm(subject?: unknown): [(q: Question) => Promise<boolean>, ReactNode] {
  const [choose, dialog] = useChoice(subject);
  const ask = useCallback((q: Question) => choose(q).then((a) => a === true), [choose]);
  return [ask, dialog];
}

// useChoice is useConfirm for a question with an other button: `ask`
// resolves to which of the three the user picked.
export function useChoice(subject?: unknown): [(q: Question) => Promise<Answer>, ReactNode] {
  const [pending, setPending] = useState<Pending | undefined>();
  const ask = useCallback(
    (q: Question) =>
      new Promise<Answer>((resolve) => {
        const focused = document.activeElement;
        const opener = focused && focused !== document.body ? focused : lastClicked;
        setPending({ ...q, opener, answer: resolve });
      }),
    [],
  );
  const settle = useCallback(
    (a: Answer) => {
      if (!pending) return;
      setPending(undefined);
      // Back to the control that asked, so a keyboard user is where they
      // were. It may be gone by now; then focus stays where the browser put it.
      if (pending.opener instanceof HTMLElement && pending.opener.isConnected)
        pending.opener.focus();
      pending.answer(a);
    },
    [pending],
  );
  // A question nobody answered (its component went away) counts as "no".
  // After settle this runs too, and does nothing: a promise takes only its
  // first answer.
  useEffect(() => {
    if (!pending) return;
    return () => pending.answer(false);
  }, [pending]);
  // Withdraw the question when its subject changes.
  useEffect(() => () => setPending(undefined), [subject]);
  return [ask, pending ? <ConfirmDialog question={pending} settle={settle} /> : null];
}

function ConfirmDialog({ question, settle }: { question: Question; settle: (a: Answer) => void }) {
  const titleId = useId();
  const bodyId = useId();
  const form = useRef<HTMLFormElement>(null);
  // Escape and Tab are caught on the page, not on the dialog: a click on the
  // dialog's text moves focus to the page, and the keys must still work.
  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        e.preventDefault();
        e.stopPropagation();
        settle(false);
        return;
      }
      if (e.key !== "Tab") return;
      // Tab stays inside: the dialog has two or three buttons, so the ends
      // wrap, and focus that got outside comes back in.
      const buttons = form.current?.querySelectorAll("button");
      if (!buttons?.length) return;
      const first = buttons[0];
      const end = buttons[buttons.length - 1];
      const at = document.activeElement;
      if (!form.current?.contains(at)) {
        e.preventDefault();
        (e.shiftKey ? end : first).focus();
      } else if (e.shiftKey && at === first) {
        e.preventDefault();
        end.focus();
      } else if (!e.shiftKey && at === end) {
        e.preventDefault();
        first.focus();
      }
    };
    // Capture, so an overlay under this one (the Switcher) doesn't take Escape.
    document.addEventListener("keydown", onKeyDown, true);
    return () => document.removeEventListener("keydown", onKeyDown, true);
  }, [settle]);
  // A click outside cancels only when the press started outside too: a drag
  // that selects the path in the text and ends on the scrim is not a cancel.
  const pressedOutside = useRef(false);
  // A portal to the page, so the styles of where it was asked don't reach it.
  return createPortal(
    <div
      className="overlay confirm-overlay"
      onMouseDown={(e) => {
        pressedOutside.current = e.target === e.currentTarget;
      }}
      onClick={(e) => {
        if (pressedOutside.current && e.target === e.currentTarget) settle(false);
      }}
    >
      <form
        ref={form}
        className="modal confirm"
        role="dialog"
        aria-modal="true"
        aria-labelledby={titleId}
        aria-describedby={bodyId}
        onSubmit={(e) => {
          e.preventDefault();
          settle(true);
        }}
      >
        <h3 id={titleId}>{question.title}</h3>
        <p id={bodyId}>{question.body}</p>
        {question.details}
        <div className="row">
          <button
            type="button"
            className="btn"
            autoFocus={question.enterCancels}
            onClick={() => settle(false)}
          >
            Cancel
          </button>
          {question.other && (
            <button type="button" className="btn" autoFocus onClick={() => settle("other")}>
              {question.other}
            </button>
          )}
          {/* Focus starts on the action, as in the mockup, so Enter goes
              ahead; with enterCancels it starts on Cancel, and with an other
              button on that. */}
          <button
            type="submit"
            className={question.danger ? "btn primary danger" : "btn primary"}
            autoFocus={!question.enterCancels && !question.other}
          >
            {question.action}
          </button>
        </div>
      </form>
    </div>,
    document.body,
  );
}
