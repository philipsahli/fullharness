import { useState } from "react";
import { command } from "./api";
import type { UpdateNotice } from "./events";

// The Update notice's banner (#390, ADR 0011): fh's Release channel has a
// newer release. Dismiss hides it until fh starts again; "Skip this version"
// hides it for good, and a release newer than the skipped one shows again.
// Both go to fh, which takes the banner away in every tab and the item out
// of the menu-bar menu, so this component only waits for the snapshot to
// lose the notice. The update itself is not here yet (#391).
export function UpdateBanner({ update }: { update: UpdateNotice }) {
  const [busy, setBusy] = useState(false);
  const [failed, setFailed] = useState<string>();

  // Both commands name the release this banner shows, so a click can't
  // answer a notice that came in a moment before it.
  const send = async (what: "dismiss" | "skip") => {
    setBusy(true);
    const r = await command(`/api/update/${what}`, { version: update.version });
    setBusy(false);
    setFailed(r.ok ? undefined : r.error);
  };

  return (
    <div className="banner update" role="status" aria-label="Update notice">
      <p>
        <b>Update to {update.version}</b> is available
        {failed && <span className="update-failed"> · {failed}</span>}
      </p>
      <button className="btn small" type="button" disabled={busy} onClick={() => void send("skip")}>
        Skip this version
      </button>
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
    </div>
  );
}
