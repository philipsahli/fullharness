import { useState } from "react";
import { command, get } from "./api";
import { boardURL, type BoardData, type Feature } from "./Board";
import { BusyButton, useBusy } from "./Busy";
import type { SessionSummary } from "./events";

// AttachFeature is the Session header's "Attach to a Feature…" on a Loose
// Session, and "Detach" on a Session the user attached (#571). A Session
// started from a Ticket or a Spec shows neither: it keeps its Feature. An
// Idea's Session shows neither too: the board links it to its Spec.
//
// The caller gives it key={session.id}: the picker must not stay open over
// another Session.
export function AttachFeature({ session }: { session: SessionSummary }) {
  // undefined: the picker is closed. "reading": fh reads the board.
  const [features, setFeatures] = useState<Feature[] | "reading" | undefined>();
  const [error, setError] = useState("");
  const [busy, run] = useBusy();

  const act = async (what: "attach" | "detach", body?: { feature: string }) => {
    const r = await run(what, () => command(`/api/sessions/${session.id}/${what}`, body));
    if (!r) return;
    setError(r.ok ? "" : r.error);
    if (r.ok) setFeatures(undefined);
  };

  if (session.link?.attached) {
    return (
      <span className="attach">
        <BusyButton
          className="btn small"
          busy={busy === "detach"}
          during="Detaching…"
          title="Make this a Loose Session again. Its Worktree and branch stay."
          onClick={() => void act("detach")}
        >
          Detach
        </BusyButton>
        {error && <Refusal text={error} />}
      </span>
    );
  }
  if (session.link || session.idea) return null;

  const openPicker = async () => {
    setError("");
    setFeatures("reading");
    // The board of the Session's own Project: only its Features can be
    // picked. A Shipped Feature takes no more work, so it is left out.
    const board = await get<BoardData>(boardURL(session.project));
    if (!board) {
      setFeatures(undefined);
      setError("Couldn't read the Project's Features. Try again.");
      return;
    }
    setFeatures(board.features.filter((f) => !f.closed));
  };

  if (features === undefined) {
    return (
      <span className="attach">
        <button className="btn small" type="button" onClick={() => void openPicker()}>
          Attach to a Feature…
        </button>
        {error && <Refusal text={error} />}
      </span>
    );
  }
  return (
    <span className="attach">
      {features === "reading" ? (
        <span role="status">Reading the Project's Features…</span>
      ) : features.length === 0 ? (
        <span role="status">This Project has no open Feature.</span>
      ) : (
        <select
          aria-label="Feature to attach to"
          value=""
          autoFocus
          disabled={busy !== ""}
          onChange={(e) => void act("attach", { feature: e.target.value })}
        >
          <option value="" disabled>
            Pick a Feature…
          </option>
          {features.map((f) => (
            <option key={f.id} value={f.id}>
              {/^\d+$/.test(f.id) ? `#${f.id} ${f.title}` : f.title}
            </option>
          ))}
        </select>
      )}
      <button className="btn small" type="button" onClick={() => setFeatures(undefined)}>
        Cancel
      </button>
      {error && <Refusal text={error} />}
    </span>
  );
}

function Refusal({ text }: { text: string }) {
  return (
    <span className="error" role="alert">
      {text}
    </span>
  );
}
