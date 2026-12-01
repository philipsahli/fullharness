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

// quit is the Quit button; it returns why fh did not quit, if it didn't.
async function quit(): Promise<string | undefined> {
  const r = await command("/api/quit");
  return r.ok ? undefined : r.error;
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
        // listed is undefined when fh did not answer; the warning then shows
        // without a list.
        const listed = await fetchRunning();
        // What made fh ask has ended since: nothing is left to warn of.
        const nothing = listed !== undefined && !anyRunning(listed);
        let failed = nothing ? await quit() : undefined;
        if (nothing && !failed) return;
        // A quit that failed asks again with the reason, so the user is not
        // left with a closed dialog and an fh that still runs.
        for (;;) {
          const question = failed
            ? { title: "fh could not quit", body: `${failed}.`, action: "Try again" }
            : {
                title: "Quit fh?",
                body: listed
                  ? `Quitting stops ${runningCount(listed)}.`
                  : "Quitting stops every running Session and Autopilot turn.",
                details: listed && <RunningList running={listed} />,
                action: "Quit",
              };
          // Enter cancels: Cmd+Q then Enter must not stop the Sessions.
          if (!(await ask({ ...question, enterCancels: true }))) return;
          failed = await quit();
          if (!failed) return;
        }
      })();
    };
    return () => {
      listener = undefined;
    };
  }, [ask]);
  return dialog;
}
