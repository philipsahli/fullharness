import { useState, type FormEvent } from "react";
import { command } from "./api";
import type { SessionSummary } from "./events";

// maxPurpose matches session.MaxPurpose: fh refuses a longer Purpose or
// addition.
const maxPurpose = 200;

// PurposeLine is the Session header's Purpose (#510): one line that says
// what the Session is for. A click turns it into a field; Save sends the
// text to fh, which shows it in every tab through the Session's next
// event, so the line itself keeps no copy. A Session without a Purpose
// shows a placeholder that opens the same field. Saving an empty field
// takes the user's edit back: fh then shows the Ticket's or Idea's again.
//
// Beside a Ticket's or Feature's Purpose it shows what Do it here added to
// the scope (#575), "+ <addition>", which the user edits the same way;
// saving it empty removes it.
//
// Give it key={session.id}: an edit that is open belongs to one Session.
export function PurposeLine({ session }: { session: SessionSummary }) {
  // Which of the two lines is being edited, and its text.
  const [edit, setEdit] = useState<{ what: "purpose" | "addition"; draft: string }>();
  const [error, setError] = useState("");

  if (edit === undefined) {
    return (
      <div className="purpose-line">
        <button
          type="button"
          className={`purpose${session.purpose ? "" : " none"}`}
          title={session.purpose ? "Edit the Purpose" : "Say what this Session is for"}
          onClick={() => setEdit({ what: "purpose", draft: session.purpose ?? "" })}
        >
          <span className="k">Purpose</span>
          <span className="v">{session.purpose ?? "None yet. Add one…"}</span>
        </button>
        {session.purposeAddition && (
          <button
            type="button"
            className="purpose-add"
            title="Added by Do it here. Edit the addition"
            onClick={() => setEdit({ what: "addition", draft: session.purposeAddition ?? "" })}
          >
            + {session.purposeAddition}
          </button>
        )}
      </div>
    );
  }

  const stop = () => {
    setEdit(undefined);
    setError("");
  };
  const save = async (e: FormEvent) => {
    e.preventDefault();
    const route = edit.what === "purpose" ? "purpose" : "purpose-addition";
    const r = await command(`/api/sessions/${session.id}/${route}`, { text: edit.draft });
    if (r.ok) stop();
    else setError(r.error);
  };
  return (
    <form className="purpose editing" onSubmit={(e) => void save(e)}>
      <span className="k">{edit.what === "purpose" ? "Purpose" : "Purpose +"}</span>
      <input
        aria-label={edit.what === "purpose" ? "Purpose" : "Addition to the Purpose"}
        autoFocus
        maxLength={maxPurpose}
        placeholder={
          edit.what === "purpose" ? "What is this Session for?" : "What else is this Session for?"
        }
        value={edit.draft}
        onChange={(e) => setEdit({ ...edit, draft: e.target.value })}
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
