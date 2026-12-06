import { navigate, toAddress, type Route } from "./navigation";

// Missing is what a screen shows when its Address names a Session, Project
// or Feature that does not exist (any more): a short message and a link
// back to its list. It looks like the Session list's empty text.
export function Missing(props: { title: string; text: string; back: string; to: Route }) {
  return (
    <div className="mhead-empty" role="status">
      <h2>{props.title}</h2>
      <p>{props.text}</p>
      <p>
        <a
          href={toAddress(props.to)}
          onClick={(e) => {
            // A plain click stays in this tab; ⌘-click opens a new one.
            if (e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
            e.preventDefault();
            navigate(props.to);
          }}
        >
          {props.back}
        </a>
      </p>
    </div>
  );
}
