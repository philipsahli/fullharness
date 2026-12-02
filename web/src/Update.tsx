import { useState } from "react";
import { command } from "./api";
import { useChoice } from "./Confirm";
import type { UpdateNotice } from "./events";
import { anyRunning, fetchRunning, RunningList, runningCount } from "./Running";

// The Update notice's banner (#390, ADR 0011): fh's Release channel has a
// newer release. Dismiss hides it until fh starts again; "Skip this version"
// hides it for good, and a release newer than the skipped one shows again.
//
// Update (#391) has fh run `brew upgrade --cask` and start again, which
// stops every Session. So while something runs, a dialog lists it first and
// offers "Update when nothing runs": fh then waits until no Session works
// or has a permission request open and no Autopilot turn runs, and the
// banner says so. While brew runs, fh takes no new Session and no new
// message. An fh that Homebrew did not install gets a link to the release's
// DMG in the button's place.
//
// Every command goes to fh, which keeps the notice and tells every tab and
// the menu-bar menu, so this component draws what the snapshot holds and
// keeps only what a click is doing right now.
export function UpdateBanner({ update }: { update: UpdateNotice }) {
  const [busy, setBusy] = useState(false);
  const [refused, setRefused] = useState<string>();
  const [choose, dialog] = useChoice();
  const v = update.version;

  // Each command names the release this banner shows, so a click can't
  // answer a notice that came in a moment before it.
  const send = async (
    what: "dismiss" | "skip" | "cancel" | "start",
    when?: "now" | "nothing-runs",
  ) => {
    setBusy(true);
    const r = await command(`/api/update/${what}`, { version: v, when });
    setBusy(false);
    setRefused(r.ok ? undefined : r.error);
  };

  const start = async () => {
    setBusy(true);
    const running = await fetchRunning();
    setBusy(false);
    if (!running) {
      // Without the list fh can't say what the update stops, so it does
      // not start one.
      setRefused("fh is not reachable");
      return;
    }
    if (!anyRunning(running)) {
      await send("start", "now");
      return;
    }
    const picked = await choose({
      title: `Update to ${v}?`,
      body: `Updating restarts fh and stops ${runningCount(running)}.`,
      details: <RunningList running={running} />,
      action: "Update now",
      other: "Update when nothing runs",
    });
    if (picked) await send("start", picked === "other" ? "nothing-runs" : "now");
  };

  const dismiss = (
    <button
      className="update-x"
      type="button"
      aria-label="Dismiss"
      title="Hide until fh starts again"
      disabled={busy}
      onClick={() => void send("dismiss")}
    >
      ×
    </button>
  );
  const why = refused && <span className="update-failed"> · {refused}</span>;

  let content;
  switch (update.status) {
    case "waiting":
      content = (
        <>
          <span className="update-busy waiting" aria-hidden="true" />
          <p>
            <b>Update to {v}</b> starts when nothing runs{why}
          </p>
          <button
            className="btn small"
            type="button"
            disabled={busy}
            onClick={() => void send("cancel")}
          >
            Cancel
          </button>
        </>
      );
      break;
    case "upgrading":
      content = (
        <>
          <span className="update-busy" aria-hidden="true" />
          <p>
            <b>Updating to {v}</b> · Homebrew is installing it
          </p>
        </>
      );
      break;
    case "failed":
      content = (
        <>
          <p>
            <b>Update to {v} failed</b> · fh still runs{why}
          </p>
          <button
            className="btn small primary"
            type="button"
            disabled={busy}
            onClick={() => void start()}
          >
            Try again
          </button>
          {dismiss}
          <pre className="update-output" role="group" aria-label="Homebrew's output">
            {update.output}
          </pre>
          <p className="update-hint">
            Try again, or run <code>{update.command}</code> in a terminal to see why. The release is
            also on GitHub as a{" "}
            <a href={update.dmg} target="_blank" rel="noopener">
              DMG
            </a>
            .
          </p>
        </>
      );
      break;
    case "not-yet":
      // brew ran and the release is not installed: Homebrew's tap gets a
      // release some time after GitHub has it.
      content = (
        <>
          <p>
            <b>Homebrew does not have {v} yet</b> · fh still runs{why}
          </p>
          <button
            className="btn small primary"
            type="button"
            disabled={busy}
            onClick={() => void start()}
          >
            Try again
          </button>
          {dismiss}
        </>
      );
      break;
    case "updated":
      content = (
        <>
          <p>
            <b>{v} is installed</b> · Quit fh and start it again to run it{why}
          </p>
          {dismiss}
        </>
      );
      break;
    default:
      content = (
        <>
          <p>
            <b>Update to {v}</b> is available{why}
          </p>
          {update.brew ? (
            <button
              className="btn small primary"
              type="button"
              disabled={busy}
              onClick={() => void start()}
            >
              Update
            </button>
          ) : (
            // A link, not a command: fh installs nothing itself, and a new
            // tab link also works in fh's own window (external.ts).
            <a
              className="btn small primary"
              href={update.dmg}
              target="_blank"
              rel="noopener"
              title={`Download the DMG of ${v} from GitHub`}
            >
              Download
            </a>
          )}
          <button
            className="btn small"
            type="button"
            disabled={busy}
            onClick={() => void send("skip")}
          >
            Skip this version
          </button>
          {dismiss}
        </>
      );
  }

  return (
    <div
      className={update.status === "failed" ? "banner update failed" : "banner update"}
      role="status"
      aria-label="Update notice"
    >
      {content}
      {dialog}
    </div>
  );
}
