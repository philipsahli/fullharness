import { useEffect } from "react";
import { command } from "./api";
import { useConfirm } from "./Confirm";
import { anyRunning, fetchRunning, RunningList, runningCount } from "./Running";

// The Quit warning (#386). In the macOS app, Quit fh and Cmd+Q stop every
// Session. While Sessions or Autopilot turns run, fh refuses the quit, shows
// the window and sends a "quit-warning" event; this dialog lists what runs,
// and its Quit button quits through POST /api/quit.

// The event channel (events.ts) passes the event on to whoever listens:
// it changes nothing in the snapshot.
let listener: (() => void) | undefined;

export function quitWarningAsked() {
  listener?.();
}

async function quit() {
  const r = await command("/api/quit");
  // fh stays open, and the user can pick Quit fh again; the reason goes to
  // the console because the dialog is closed by now.
  if (!r.ok) console.error(`fh could not quit: ${r.error}`);
}

// QuitWarning renders nothing until fh asks. App mounts it once.
export function QuitWarning() {
  const [ask, dialog] = useConfirm();
  useEffect(() => {
    listener = () => {
      // Every tab gets the event, because fh can't tell its window from a
      // tab. The quit was asked of the window, so only the window answers.
      if (!window.fhWindow) return;
      void (async () => {
        const running = await fetchRunning();
        // What made fh ask has ended since: nothing is left to warn of.
        if (running && !anyRunning(running)) return quit();
        const ok = await ask({
          title: "Quit fh?",
          body: running
            ? `Quitting stops ${runningCount(running)}.`
            : "Quitting stops every running Session and Autopilot turn.",
          details: running && <RunningList running={running} />,
          action: "Quit",
        });
        if (ok) await quit();
      })();
    };
    return () => {
      listener = undefined;
    };
  }, [ask]);
  return dialog;
}
