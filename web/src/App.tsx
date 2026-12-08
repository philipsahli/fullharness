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
import { ActDialogHost } from "./ActDialog";
import { Board, boardProject, boardURL, type BoardData, type BoardFocus } from "./Board";
import { FeaturePage } from "./Feature";
import { Roadmap, type RoadmapData } from "./Roadmap";
import { useLastReads } from "./lastRead";
import { Loop } from "./Loop";
import { awaitingUser } from "./StopPoints";
import { openExternal, useExternalLinks } from "./external";
import { useInAppWindow, useOpenSessionFromApp } from "./appWindow";
import { QuitWarning } from "./Quit";
import { UpdateBanner } from "./Update";
import {
  findProject,
  navigate,
  projectKey,
  toAddress,
  useRoute,
  type Route,
  type View,
} from "./navigation";
import { Missing } from "./Missing";
import { FixingPRs, type PRFix } from "./PR";

// One list for every render without a snapshot, so the context's readers
// don't render again for nothing.
const noFixing: PRFix[] = [];

// The header tabs in screen order: the header renders them from this list,
// and ArrowLeft/ArrowRight step through it. A new view is a line here and a
// View and Address in navigation.ts.
const tabs: { view: View; label: string }[] = [
  { view: "sessions", label: "Sessions" },
  { view: "factory", label: "Software factory" },
  { view: "roadmap", label: "Roadmap" },
  { view: "loop", label: "Loop" },
  { view: "inbox", label: "Inbox" },
];
const views = tabs.map((t) => t.view);

export function App() {
  // The screen comes from the Address (navigation.ts); every move between
  // screens is a navigate.
  const route = useRoute();
  const view = route.view;
  const session = route.view === "sessions" ? route.session : undefined;
  // The last Session shown: the rail keeps it marked on other tabs, and the
  // Sessions tab goes back to it.
  // State adjusted during render, as React's docs do for derived state.
  const [lastSession, setLastSession] = useState<string | undefined>();
  if (route.view === "sessions" && session !== lastSession) setLastSession(session);
  // The New Session form has no Address, like a dialog: it shows on the
  // Session list's Address and closes when the Address changes. from is a
  // board button's prefill (#13).
  const [newForm, setNewForm] = useState<{ from?: StartFrom } | undefined>();
  if (newForm && toAddress(route) !== toAddress({ view: "sessions" })) setNewForm(undefined);
  const newSession = (from?: StartFrom) => {
    navigate({ view: "sessions" });
    setNewForm({ from });
  };
  // A Session just started shows once fh sends it, without the
  // missing-Session message before that.
  const [started, setStarted] = useState<string | undefined>();
  const [notifyPermission, setNotifyPermission] = useState(() =>
    "Notification" in window ? Notification.permission : "denied",
  );
  // A Session started Waiting while nobody looks at it. Every open tab shows
  // it; the tag makes the browser keep one per Session, not one per tab.
  // A click on a Notification shows its Session.
  const openSession = useCallback((id: string) => {
    navigate({ view: "sessions", session: id });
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
  const snapshot = conn.status === "open" ? conn.snapshot : undefined;
  const projects = snapshot?.projects;
  // showOnBoard shows a Project's board, a Feature's page, or a Ticket's
  // row on that page. Another Ticket of the Feature already shown replaces the history
  // entry instead of adding one.
  const showOnBoard = (f: BoardFocus) => {
    const to: Route = {
      view: "factory",
      project: projectKey(projects ?? [], f.project),
      feature: f.feature,
      ticket: f.ticket,
      triage: f.triage,
    };
    const sameFeature =
      route.view === "factory" &&
      !!f.feature &&
      route.project === to.project &&
      route.feature === f.feature;
    navigate(to, { replace: sameFeature });
  };
  // The rail's Feature headers show the Spec's title, which is in the
  // Project's board. A Project whose board this page load hasn't read yet
  // gets one read, through fh's cache, so the titles show without a visit
  // to the Software factory. Board and Feature page keep it current while
  // they are open; the rail alone never reads again.
  const railProjects = [
    ...new Set((snapshot?.sessions ?? []).filter((s) => s.link).map((s) => s.project)),
  ].join("\n");
  const railRead = useRef(new Set<string>());
  const readBoard = boards.read;
  const boardEntries = boards.entries;
  useEffect(() => {
    for (const path of railProjects ? railProjects.split("\n") : []) {
      if (railRead.current.has(path) || boardEntries[path]) continue;
      railRead.current.add(path);
      void readBoard(path, boardURL(path));
    }
  }, [railProjects, readBoard, boardEntries]);
  const featureTitle = (project: string, feature: string) =>
    boards.entries[project]?.data?.features.find((f) => f.id === feature)?.title;
  // A tab goes to its screen as you left it: the Sessions tab to the last
  // Session, the Software factory to the last picked Project's board.
  const pickTab = (v: View) => {
    if (v === "sessions") {
      const exists = !!snapshot?.sessions.some((s) => s.id === lastSession);
      navigate(exists ? { view: "sessions", session: lastSession } : { view: "sessions" });
    } else if (v === "factory") {
      const p = projects && boardProject(projects);
      navigate(p ? { view: "factory", project: projectKey(projects, p.path) } : { view: v });
    } else {
      navigate({ view: v });
    }
  };
  // /board names no Project; once the Projects are known it names the one
  // the board shows, so a reload or a copied Address shows that board.
  const bare = route.view === "factory" && !route.project;
  const shown = bare && projects ? boardProject(projects) : undefined;
  useEffect(() => {
    if (shown && projects) {
      navigate({ view: "factory", project: projectKey(projects, shown.path) }, { replace: true });
    }
  }, [shown, projects]);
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
  if (started && snapshot?.sessions.some((s) => s.id === started)) setStarted(undefined);
  const inboxCount =
    (snapshot?.inbox.length ?? 0) +
    awaitingUser(snapshot?.autopilot ?? []).length +
    (snapshot?.prItems.length ?? 0);
  const waitingCount = snapshot?.sessions.filter((s) => s.state === "waiting").length ?? 0;
  useWaitingIndicator(waitingCount);
  useExternalLinks();

  // Kept as a value so the provider below adds no indent to the page.
  const page = (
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
      <ActDialogHost />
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
              current={newForm ? "new" : (session ?? lastSession)}
              currentFeature={
                route.view === "factory" && route.project && route.feature
                  ? {
                      project: findProject(snapshot.projects, route.project)?.path,
                      id: route.feature,
                    }
                  : undefined
              }
              featureTitle={featureTitle}
              onOpen={openSession}
              onOpenFeature={(project, feature) => showOnBoard({ project, feature })}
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
              marked={route.view === "inbox" ? route.item : undefined}
              autopilot={snapshot.autopilot}
              prItems={snapshot.prItems}
              projects={snapshot.projects}
              sessions={snapshot.sessions}
              onOpen={openSession}
              onOpenFeature={(project, feature) => showOnBoard({ project, feature })}
            />
          )}
        </main>
      </div>
    </div>
  );
  return <FixingPRs.Provider value={snapshot?.prFixing ?? noFixing}>{page}</FixingPRs.Provider>;

  // sessionsView is a plain function, not a component, so the New Session
  // form keeps its input when an event re-renders App.
  function sessionsView() {
    if (!snapshot) return null;
    if (newForm) {
      const { from } = newForm;
      return (
        <NewSession
          // A new prefill starts the form over.
          key={from ? JSON.stringify(from) : "new"}
          projects={snapshot.projects}
          sessions={snapshot.sessions}
          from={from}
          onStarted={(id) => {
            setStarted(id);
            openSession(id);
          }}
          onCancel={() => setNewForm(undefined)}
        />
      );
    }
    const shown = snapshot.sessions.find((s) => s.id === session);
    if (shown) return <Conversation session={shown} snapshot={snapshot} update={update} />;
    if (session && session !== started) {
      return (
        <Missing
          title="Session not found"
          text="This Session was closed, or it ran in an earlier launch of fh."
          back="Back to the Session list"
          to={{ view: "sessions" }}
        />
      );
    }
    return (
      <Empty title="Sessions" text="Start one with + New Session, or open one from the list." />
    );
  }

  function boardView() {
    if (!snapshot || route.view !== "factory") return null;
    const key = route.project;
    const project = key ? findProject(snapshot.projects, key) : undefined;
    if (key && !project) {
      return (
        <Missing
          title="Project not found"
          text={`fh has no Project named ${key}.`}
          back="Back to the Software factory"
          to={{ view: "factory" }}
        />
      );
    }
    if (project && route.feature) {
      return (
        <FeaturePage
          projects={snapshot.projects}
          project={project}
          feature={route.feature}
          ticket={route.ticket}
          reads={boards}
          autopilot={snapshot.autopilot}
          sessions={snapshot.sessions}
          onStart={newSession}
          onOpenSession={openSession}
        />
      );
    }
    return (
      <Board
        projects={snapshot.projects}
        reads={boards}
        autopilot={snapshot.autopilot}
        onStart={newSession}
        focus={project && { project: project.path, triage: route.triage }}
        onShow={showOnBoard}
      />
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
