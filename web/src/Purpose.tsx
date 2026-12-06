import { useState, type FormEvent } from "react";
import { command } from "./api";
import type { SessionSummary } from "./events";

// maxPurpose matches session.MaxPurpose: fh refuses a longer Purpose.
const maxPurpose = 200;

// PurposeLine is the Session header's Purpose (#510): one line that says
// what the Session is for. A click turns it into a field; Save sends the
// text to fh, which shows it in every tab through the Session's next
// event, so the line itself keeps no copy. A Session without a Purpose
// shows a placeholder that opens the same field. Saving an empty field
// takes the user's edit back: fh then shows the Ticket's or Idea's again.
//
// Give it key={session.id}: an edit that is open belongs to one Session.
export function PurposeLine({ session }: { session: SessionSummary }) {
  // The text being edited; undefined while the line only shows.
  const [draft, setDraft] = useState<string>();
  const [error, setError] = useState("");

  if (draft === undefined) {
    return (
      <button
        type="button"
        className={`purpose${session.purpose ? "" : " none"}`}
        title={session.purpose ? "Edit the Purpose" : "Say what this Session is for"}
        onClick={() => setDraft(session.purpose ?? "")}
      >
        <span className="k">Purpose</span>
        <span className="v">{session.purpose ?? "None yet. Add one…"}</span>
      </button>
    );
  }

  const stop = () => {
    setDraft(undefined);
    setError("");
  };
  const save = async (e: FormEvent) => {
    e.preventDefault();
    const r = await command(`/api/sessions/${session.id}/purpose`, { text: draft });
    if (r.ok) stop();
    else setError(r.error);
  };
  return (
    <form className="purpose editing" onSubmit={(e) => void save(e)}>
      <span className="k">Purpose</span>
      <input
        aria-label="Purpose"
        autoFocus
        maxLength={maxPurpose}
        placeholder="What is this Session for?"
        value={draft}
        onChange={(e) => setDraft(e.target.value)}
        onKeyDown={(e) => {
          if (e.key === "Escape") stop();
        }}
      />
      <button type="submit" className="btn small">
        Save
      </button>
      <button type="button" className="btn small" onClick={stop}>
        Cancel
      </button>
      {error && (
        <span className="error" role="alert">
          {error}
        </span>
      )}
    </form>
  );
}
