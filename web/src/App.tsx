import {
  useCallback,
  useEffect,
  useRef,
  useState,
  type KeyboardEvent as ReactKeyboardEvent,
  type ReactNode,
} from "react";
import {
  shortcutLabel,
  useEventChannel,
  type Connection,
  type Notify,
  type Snapshot,
} from "./events";
import { Projects } from "./Projects";
import { Conversation, Inbox, NewSession, SessionList, type StartFrom } from "./Sessions";
import { Switcher } from "./Switcher";
import { MergeDialogHost } from "./Merge";
import { Board, boardProject, type BoardData, type BoardFocus } from "./Board";
import { Roadmap, type RoadmapData } from "./Roadmap";
import { useLastReads } from "./lastRead";
import { go, projectByName, projectNames, onMove, useScreen, type View } from "./nav";
import { Missing } from "./NavLink";
import { Loop } from "./Loop";
import { awaitingUser } from "./StopPoints";
import { openExternal, useExternalLinks } from "./external";
import { useInAppWindow, useOpenSessionFromApp } from "./appWindow";
import { QuitWarning } from "./Quit";
import { UpdateBanner } from "./Update";

// The header tabs in screen order: the header renders them from this list,
// ArrowLeft/ArrowRight step through it, and View comes from it, so a new
// view is one line here.
const tabs = [
  { view: "sessions", label: "Sessions" },
  { view: "factory", label: "Software factory" },
  { view: "roadmap", label: "Roadmap" },
  { view: "loop", label: "Loop" },
  { view: "inbox", label: "Inbox" },
] as const satisfies readonly { view: View; label: string }[];
const views: View[] = tabs.map((t) => t.view);

export function App() {
  // The screen comes from the Address (nav.ts), so Back, Forward and
  // reload work; every move between screens below goes through go().
  const screen = useScreen();
  const view = screen.view;
  // The Session the Sessions tab returns to: the last one shown.
  const lastSession = useRef<string | undefined>(undefined);
  const shownSession = screen.view === "sessions" ? screen.session : undefined;
  useEffect(() => {
    if (shownSession) lastSession.current = shownSession;
  }, [shownSession]);
  // The New Session form has no Address of its own: it shows on
  // /sessions, and any move to another screen, Back included, closes it.
  const [newOpen, setNewOpen] = useState(false);
  const [started, setStarted] = useState<string | undefined>();
  useEffect(() => onMove(() => setNewOpen(false)), []);
  const opened = newOpen && view === "sessions" ? "new" : shownSession;
  // A board button's prefill for the New Session dialog (#13).
  const [startFrom, setStartFrom] = useState<StartFrom | undefined>();
  const newSession = (from?: StartFrom) => {
    setStartFrom(from);
    go({ view: "sessions" });
    setNewOpen(true);
  };
  const [notifyPermission, setNotifyPermission] = useState(() =>
    "Notification" in window ? Notification.permission : "denied",
  );
  // A Session started Waiting while nobody looks at it. Every open tab shows
  // it; the tag makes the browser keep one per Session, not one per tab.
  // A click on a Notification shows its Session.
  const openSession = useCallback((session: string) => {
    go({ view: "sessions", session });
  }, []);
  const showNotification = useCallback(
    (n: Notify) => {
      if (!("Notification" in window) || Notification.permission !== "granted") return;
      const note = new Notification(n.title, { body: n.body, tag: n.session });
      note.onclick = () => {
        window.focus();
        openSession(n.session);
        note.close();
      };
    },
    [openSession],
  );
  const [conn, update, reconnect] = useEventChannel(showNotification);
  // In fh's own window the app shows the Notifications, under fh's name. The
  // webview has a Notification API too, so without this the button would
  // offer a second, browser-style permission that nothing uses.
  const inAppWindow = useInAppWindow();
  useOpenSessionFromApp(openSession);

  // The last board of each Project, by its path, and the last Roadmap, for
  // this page load: both tabs unmount on a tab switch, and show these at
  // once when they open again (ADR 0015).
  const boards = useLastReads<BoardData>();
  const roadmaps = useLastReads<RoadmapData>();

  const [switcher, setSwitcher] = useState(false);
  // showOnBoard shows a Feature, as the Roadmap's Open asks, or a Ticket's
  // or Untriaged issue's row, as a Switcher pick asks. Another Ticket of
  // the Feature already shown replaces the entry instead of adding one.
  const showOnBoard = (f: BoardFocus) => {
    const name = projectNames(snapshot?.projects ?? []).get(f.project);
    if (!name) return;
    const same =
      screen.view === "factory" &&
      screen.project === name &&
      !!f.feature &&
      screen.feature === f.feature;
    go(
      { view: "factory", project: name, feature: f.feature, ticket: f.ticket, triage: f.triage },
      { replace: same },
    );
  };
  // A tab opens its screen as you left it: the Board on the last picked
  // Project, Sessions on the last shown Session while it is still there.
  const pickTab = (v: View) => {
    if (v === "sessions") {
      const last = lastSession.current;
      const there = last && snapshot?.sessions.some((s) => s.id === last);
      go(there ? { view: "sessions", session: last } : { view: "sessions" });
    } else {
      go({ view: v });
    }
  };
  // ARIA tabs pattern: arrows select the next/previous tab, wrapping at the
  // ends, and focus follows because only the selected tab is focusable.
  const onTabKey = (e: ReactKeyboardEvent<HTMLDivElement>) => {
    if (e.key !== "ArrowRight" && e.key !== "ArrowLeft") return;
    e.preventDefault();
    const step = e.key === "ArrowRight" ? 1 : -1;
    const next = views[(views.indexOf(view) + step + views.length) % views.length];
    pickTab(next);
    document.getElementById(`tab-${next}`)?.focus();
  };

  // ⌘K on macOS, Ctrl+K elsewhere, from anywhere in the page.
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === "k") {
        e.preventDefault();
        setSwitcher((open) => !open);
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, []);
  const snapshot = conn.status === "open" ? conn.snapshot : undefined;
  const inboxCount = (snapshot?.inbox.length ?? 0) + awaitingUser(snapshot?.autopilot ?? []).length;
  const waitingCount = snapshot?.sessions.filter((s) => s.state === "waiting").length ?? 0;
  useWaitingIndicator(waitingCount);
  useExternalLinks();

  return (
    <div className="app" data-connection={conn.status}>
      <header className="top">
        <div className="brand">
          <b>fh</b>
          <span>fullharness</span>
        </div>
        {notifyPermission === "default" && !inAppWindow && (
          <button
            className="notify-on"
            type="button"
            onClick={() =>
              void Notification.requestPermission().then((p) => {
                setNotifyPermission(p);
                if (p === "granted") reconnect(); // tell fh this tab can notify now
              })
            }
            title="Get a notification when a Session needs you and no fh tab shows it"
          >
            Turn on notifications
          </button>
        )}
        <button className="jump" type="button" onClick={() => setSwitcher(true)}>
          Find a Session, Ticket or number… <kbd>{shortcutLabel}</kbd>
        </button>
        <div className="tabs" role="tablist" aria-label="Views" onKeyDown={onTabKey}>
          {tabs.map((t) => (
            <Tab key={t.view} view={t.view} current={view} onSelect={pickTab}>
              {t.label}
              {t.view === "inbox" && (
                <>
                  {" "}
                  <span className="count" data-zero={inboxCount === 0 || undefined}>
                    {inboxCount}
                  </span>
                </>
              )}
            </Tab>
          ))}
        </div>
      </header>
      <ConnectionBanner conn={conn} />
      {snapshot?.update && <UpdateBanner key={snapshot.update.version} update={snapshot.update} />}
      <MergeDialogHost />
      <QuitWarning />
      {switcher && snapshot && (
        <Switcher
          sessions={snapshot.sessions}
          projects={snapshot.projects}
          boardProject={boardProject(snapshot.projects)}
          onOpen={openSession}
          onOpenResult={(r) => {
            const o = r.opens;
            if (o.place === "github") {
              if (o.url) openExternal(o.url);
            } else if (o.place === "triage") {
              showOnBoard({ project: r.project, triage: o.ref });
            } else {
              showOnBoard({ project: r.project, feature: o.feature, ticket: o.ticket });
            }
          }}
          onNew={() => newSession()}
          onClose={() => setSwitcher(false)}
        />
      )}
      <div className="shell" data-view={view}>
        <nav className="rail" aria-label="Sessions and Projects">
          {snapshot && (
            <SessionList
              sessions={snapshot.sessions}
              projects={snapshot.projects}
              current={opened}
              onOpen={openSession}
              onNew={() => newSession()}
            />
          )}
          {snapshot && <Projects projects={snapshot.projects} sessions={snapshot.sessions} />}
          {snapshot && <Version version={snapshot.version} channel={snapshot.channel} />}
        </nav>
        <main className="main" role="tabpanel" aria-labelledby={`tab-${view}`}>
          {view === "sessions" && sessionsView()}
          {view === "factory" && snapshot && boardView()}
          {view === "roadmap" && (
            <Roadmap
              reads={roadmaps}
              autopilot={snapshot?.autopilot ?? []}
              onOpen={(project, feature) => showOnBoard({ project, feature })}
            />
          )}
          {view === "loop" && snapshot && (
            <Loop
              projects={snapshot.projects}
              autopilot={snapshot.autopilot}
              onOpenSession={openSession}
            />
          )}
          {view === "inbox" && snapshot && (
            <Inbox
              inbox={snapshot.inbox}
              autopilot={snapshot.autopilot}
              sessions={snapshot.sessions}
              onOpen={openSession}
            />
          )}
        </main>
      </div>
    </div>
  );

  // boardView is the Board of the Project the Address names, or of the
  // last picked one when it names none.
  function boardView() {
    if (!snapshot || screen.view !== "factory") return null;
    let project: string | undefined;
    if (screen.project) {
      const p = projectByName(snapshot.projects, screen.project);
      if (!p) {
        return (
          <Missing
            title="No such Project"
            text={`fh has no Project named ${screen.project}.`}
            back={{ view: "factory" }}
            backLabel="Software factory"
          />
        );
      }
      project = p.path;
    }
    const names = projectNames(snapshot.projects);
    const show = (path: string, feature?: string) => {
      const name = names.get(path);
      if (name) go({ view: "factory", project: name, feature });
    };
    return (
      <Board
        // A new Project, or a new Untriaged pick, starts the board over.
        key={`${project ?? ""}|${screen.triage ?? ""}`}
        projects={snapshot.projects}
        reads={boards}
        autopilot={snapshot.autopilot}
        onStart={newSession}
        project={project}
        feature={screen.feature}
        ticket={screen.ticket}
        triage={screen.triage}
        onShow={show}
        onOpenSession={openSession}
      />
    );
  }

  // sessionsView is a plain function, not a component, so the New Session
  // form keeps its input when an event re-renders App.
  function sessionsView() {
    if (!snapshot) return null;
    if (opened === "new") {
      return (
        <NewSession
          // A new prefill starts the form over.
          key={startFrom ? JSON.stringify(startFrom) : "new"}
          projects={snapshot.projects}
          sessions={snapshot.sessions}
          from={startFrom}
          onStarted={(id) => {
            setStarted(id);
            openSession(id);
          }}
          onCancel={() => setNewOpen(false)}
        />
      );
    }
    const session = snapshot.sessions.find((s) => s.id === opened);
    if (session) return <Conversation session={session} snapshot={snapshot} update={update} />;
    // A Session just started can show here before the event that lists it.
    if (opened && opened !== started) {
      return (
        <Missing
          title="No such Session"
          text={`fh has no Session ${opened}. It may have been closed.`}
          back={{ view: "sessions" }}
          backLabel="All Sessions"
        />
      );
    }
    return (
      <Empty title="Sessions" text="Start one with + New Session, or open one from the list." />
    );
  }
}

// Both icons are in web/public; index.html links the plain one, which is
// what a tab shows before the event channel opens.
const appTitle = "fullharness";
const plainIcon = "/favicon.svg";
const waitingIcon = "/favicon-waiting.svg";

// useWaitingIndicator puts the Waiting count in the page title and swaps
// the favicon for the variant with the Waiting indicator (#251), so the tab
// alone tells you a Session needs you. It is not a Notification: those are
// the desktop alerts.
function useWaitingIndicator(waitingCount: number) {
  useEffect(() => {
    document.title = waitingCount > 0 ? `(${waitingCount}) ${appTitle}` : appTitle;
    const icon = document.querySelector<HTMLLinkElement>('link[rel="icon"]');
    icon?.setAttribute("href", waitingCount > 0 ? waitingIcon : plainIcon);
  }, [waitingCount]);
}

function Tab(props: {
  view: View;
  current: View;
  onSelect: (v: View) => void;
  children: ReactNode;
}) {
  return (
    <button
      className="tab"
      role="tab"
      id={`tab-${props.view}`}
      aria-selected={props.view === props.current}
      tabIndex={props.view === props.current ? 0 : -1}
      onClick={() => props.onSelect(props.view)}
    >
      {props.children}
    </button>
  );
}

// Version is the one place the UI says which fh runs: the line a bug report
// quotes. Only the beta Release channel is named; stable is the default, and
// a source build's version already says what it is.
function Version(props: { version: string; channel: Snapshot["channel"] }) {
  return (
    <p className="version" aria-label="fh version">
      fh {props.version}
      {props.channel === "beta" && <span className="tag">beta</span>}
    </p>
  );
}

function Empty(props: { title: string; text: string }) {
  return (
    <div className="mhead-empty">
      <h2>{props.title}</h2>
      <p>{props.text}</p>
    </div>
  );
}

function ConnectionBanner({ conn }: { conn: Connection }) {
  switch (conn.status) {
    case "open":
      return null;
    case "connecting":
      return <div className="banner">Connecting to fh…</div>;
    case "lost":
      return <div className="banner">Lost connection to fh. Retrying…</div>;
    case "restarted":
      return (
        <div className="banner bad" role="alert">
          fh restarted. Run <code>fh</code> to open it again.
        </div>
      );
  }
}
