import { useState } from "react";
import { AutopilotBadge } from "./Autopilot";
import type { CloseSpecItem, MergeItem, PRItem, Project, SessionSummary } from "./events";
import { LinkOrText } from "./LinkOrText";
import { openMerge } from "./Merge";
import { openCloseSpec, specName } from "./SpecDialog";

// The Inbox items fh works out for Ticket PRs (#292) and for Specs (#298,
// ADR-0016), as the mockup draws them. fh decides which PRs and Specs get
// one (internal/app pr_items.go); this draws each and opens its dialog.

export function PRItems({
  items,
  projects,
  sessions,
  onOpen,
  onOpenFeature,
}: {
  items: PRItem[];
  projects: Project[];
  sessions: SessionSummary[];
  onOpen: (session: string) => void;
  onOpenFeature: (project: string, feature: string) => void;
}) {
  const projectName = (path: string) =>
    projects.find((p) => p.path === path)?.name ?? path.split("/").pop() ?? path;
  return (
    <>
      {items.map((it) =>
        it.kind === "closeSpec" ? (
          <CloseSpec
            key={`${it.project}\nspec ${it.feature}`}
            item={it}
            project={projectName(it.project)}
            onOpenFeature={() => onOpenFeature(it.project, it.feature)}
          />
        ) : (
          <MergePR
            key={`${it.project}\n${it.pr.number}`}
            item={it}
            project={projectName(it.project)}
            // A Session the user closed can't be opened any more.
            onOpen={
              it.session && sessions.some((s) => s.id === it.session)
                ? () => onOpen(it.session ?? "")
                : undefined
            }
            onOpenFeature={() => onOpenFeature(it.project, it.feature)}
          />
        ),
      )}
    </>
  );
}

// MergePR is one "Merge PR #N" item. Its Merge opens the dialog the Ticket
// row opens; the item goes by itself once fh reads the PR as Merged.
function MergePR({
  item,
  project,
  onOpen,
  onOpenFeature,
}: {
  item: MergeItem;
  project: string;
  onOpen?: () => void;
  onOpenFeature: () => void;
}) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const n = item.pr.number;
  const merge = async () => {
    setBusy(true);
    setError(await openMerge(item.project, n));
    setBusy(false);
  };
  return (
    <div
      className="ibox stop"
      data-kind="merge"
      data-ap="waiting"
      role="group"
      aria-label={`Merge PR #${n}: ${item.ticketTitle}`}
    >
      <div>
        <div className="meta">
          {item.autopilot ? (
            <AutopilotBadge
              status={{
                project: item.project,
                feature: item.feature,
                kind: "waiting",
                reason: "merge",
              }}
            />
          ) : (
            <span className="pill-hand" title="Not opened by Autopilot">
              PR opened by hand
            </span>
          )}
          <span>
            {project} · {item.featureTitle} · #{item.ticket}
          </span>
          <button type="button" className="btn small" onClick={onOpenFeature}>
            Open Feature
          </button>
          {onOpen && (
            <button type="button" className="btn small" onClick={onOpen}>
              Open Session
            </button>
          )}
        </div>
        <div className="kind">
          <strong>Merge PR #{n}</strong>
          <span className="mono">
            <LinkOrText url={item.pr.url} title={`Pull request #${n} on GitHub`}>
              PR #{n} ↗
            </LinkOrText>
          </span>
          <span className="crumb">{item.ticketTitle}</span>
        </div>
        <div className="why">
          Checks passed.
          {item.looksGood && " You said Looks good at Screenshot review."}
          {item.closesTicket && ` Merging closes #${item.ticket}.`}
          {item.alsoClose &&
            ` The PR doesn't close #${item.ticket}; the Merge dialog offers to close it.`}
        </div>
        <div className="prstrip">
          <span className="chks" role="img" aria-label={`Checks: ${item.checks.length} passed`}>
            {item.checks.map((c, i) => (
              <span key={i} className="chk ok">
                ✓ {c.name || "check"}
              </span>
            ))}
          </span>
          <BranchGraph branch={item.branch} />
        </div>
        {error && (
          <p className="error" role="alert">
            {error}
          </p>
        )}
      </div>
      <div className="acts">
        <button type="button" className="btn primary" disabled={busy} onClick={() => void merge()}>
          Merge
        </button>
      </div>
    </div>
  );
}

// CloseSpec is one "Close Spec #N" item: every Ticket of an open Spec is
// closed. Its button opens the dialog the Feature page opens; the item
// goes by itself once fh reads the Spec as closed.
function CloseSpec({
  item,
  project,
  onOpenFeature,
}: {
  item: CloseSpecItem;
  project: string;
  onOpenFeature: () => void;
}) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  // The Spec is closed: the item goes now, as in the mockup, and not only
  // when fh has read the tracker again and sends the items without it.
  const [closed, setClosed] = useState(false);
  const name = specName({ id: item.feature, ref: item.ref });
  const close = async () => {
    setBusy(true);
    setError(
      await openCloseSpec(
        item.project,
        {
          id: item.feature,
          ref: item.ref,
          title: item.featureTitle,
          projectName: project,
          tickets: item.tickets,
        },
        { written: () => setClosed(true), openFeature: onOpenFeature },
      ),
    );
    setBusy(false);
  };
  if (closed) return null;
  return (
    <div
      className="ibox stop"
      data-kind="closespec"
      data-ap="waiting"
      role="group"
      aria-label={`Close ${name}: ${item.featureTitle}`}
    >
      <div>
        <div className="meta">
          <AutopilotBadge
            status={{
              project: item.project,
              feature: item.feature,
              kind: "waiting",
              reason: "close-spec",
            }}
          />
          <span>
            {project} · {item.featureTitle}
          </span>
          <button type="button" className="btn small" onClick={onOpenFeature}>
            Open Feature
          </button>
        </div>
        <div className="kind">
          <strong>Close {name}</strong>
          <span className="mono">
            <LinkOrText
              url={item.url}
              title={item.ref.startsWith("#") ? `${name} on GitHub` : item.ref}
            >
              {name} ↗
            </LinkOrText>
          </span>
        </div>
        <div className="why">
          Every Ticket of {name} is closed.{" "}
          {item.retro ? (
            <>
              {item.featureTitle} is in Now, so closing the Spec starts Autopilot's{" "}
              <b className="mono">/retro</b> at once.
            </>
          ) : (
            "After you close it, Start Retro shows on the Feature page."
          )}
        </div>
        <div className="spec-done">
          <Ring done={item.tickets.length} of={item.tickets.length} />
          <ul aria-label="Tickets">
            {item.tickets.map((t) => (
              <li key={t.number}>
                <i aria-hidden="true">✓</i>
                <span className="mono">#{t.number}</span>
                {t.title}
                {t.merged.length > 0 && (
                  <span className="crumb">
                    · merged in {t.merged.map((n) => `PR #${n}`).join(", ")}
                  </span>
                )}
              </li>
            ))}
          </ul>
        </div>
        {error && (
          <p className="error" role="alert">
            {error}
          </p>
        )}
      </div>
      <div className="acts">
        <button type="button" className="btn primary" disabled={busy} onClick={() => void close()}>
          Close {name}
        </button>
      </div>
    </div>
  );
}

// Ring is the mockup's ring: how many of the Spec's Tickets are closed.
// The list beside it says the same in words, so it is hidden from a
// screen reader.
function Ring({ done, of }: { done: number; of: number }) {
  return (
    <svg className="ring" viewBox="0 0 46 46" aria-hidden="true">
      <circle className="ring-bg" cx="23" cy="23" r="18" />
      <circle
        className="ring-fg"
        cx="23"
        cy="23"
        r="18"
        pathLength="100"
        strokeDasharray={`${of ? (done / of) * 100 : 0} 100`}
        transform="rotate(-90 23 23)"
      />
      <text x="23" y="27" textAnchor="middle">
        {done}/{of}
      </text>
    </svg>
  );
}

// BranchGraph is the mockup's gitGraph for a PR that is ready: main below,
// the PR's branch above, and a dashed line that flows from the branch's
// head into main, where the merge lands.
function BranchGraph({ branch }: { branch: string }) {
  const label = "ready to merge into main";
  return (
    <svg
      className="gg"
      viewBox="0 0 256 64"
      data-ap="done"
      role="img"
      aria-label={`${branch}: ${label}`}
    >
      <path className="gg-main" d="M6 44 H250" />
      <path className="gg-br" d="M30 44 C46 44 40 16 58 16 H154" />
      <path className="gg-go" d="M154 16 H170 C190 16 184 44 206 44" />
      <circle className="gg-halo" cx="206" cy="44" r="10" />
      <circle className="gg-tgt" cx="206" cy="44" r="4.5" />
      <circle className="gg-cm" cx="14" cy="44" r="4" />
      <circle className="gg-cm" cx="30" cy="44" r="4.5" />
      {[76, 104, 132].map((x) => (
        <circle key={x} className="gg-bc" cx={x} cy="16" r="4" />
      ))}
      <circle className="gg-head" cx="154" cy="16" r="5.5" />
      <text x="58" y="7">
        {branch}
      </text>
      <text x="6" y="61">
        main
      </text>
      <text className="c" x="250" y="61" textAnchor="end">
        {label}
      </text>
    </svg>
  );
}
