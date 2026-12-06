import { useCallback, useRef, useState, type ButtonHTMLAttributes, type ReactNode } from "react";

// A command can take seconds: Close waits for the Agent to stop, Start
// Session runs git. Until fh answers, the button that sent it spins, says
// what runs, and takes no second click.

// useBusy tracks the one command a component has running. `busy` is the
// name given to `run`, or "" when nothing runs. The name tells apart two
// buttons of one component, or the same button for two Sessions.
//
//   const [busy, run] = useBusy();
//   const close = () => run("close", () => command("/api/…/close"));
//   <BusyButton busy={busy === "close"} during="Closing…">Close</BusyButton>
//
// run resolves to what the work returned, or to undefined when another
// command of this component still runs: that click is dropped.
export function useBusy(): [
  string,
  <T>(what: string, work: () => Promise<T>) => Promise<T | undefined>,
] {
  const [busy, setBusy] = useState("");
  // The ref refuses a second click that comes before React has rendered
  // the disabled button.
  const running = useRef(false);
  const run = useCallback(async <T,>(what: string, work: () => Promise<T>) => {
    if (running.current) return undefined;
    running.current = true;
    setBusy(what);
    try {
      return await work();
    } finally {
      running.current = false;
      setBusy("");
    }
  }, []);
  return [busy, run];
}

// BusyButton is a .btn that, while busy, is disabled and shows a spinner
// with `during` in place of its label. No aria-busy: on a .btn that means
// the pulse of a Refresh that stays clickable.
export function BusyButton({
  busy,
  during,
  className = "btn",
  disabled,
  children,
  ...rest
}: ButtonHTMLAttributes<HTMLButtonElement> & { busy: boolean; during: ReactNode }) {
  return (
    <button
      type="button"
      {...rest}
      className={`${className}${busy ? " busy" : ""}`}
      disabled={busy || disabled}
    >
      {busy && <span className="bspin" aria-hidden="true" />}
      {busy ? during : children}
    </button>
  );
}
