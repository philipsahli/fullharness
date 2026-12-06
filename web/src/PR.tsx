import { createContext, useContext } from "react";
import { LinkOrText } from "./LinkOrText";

// PR is a Pull request with its PR state (internal/tracker/pr.go, PRRecord);
// the server has already turned GitHub's check rollup into one result.
export type PR = {
  number: number;
  url: string;
  state: "draft" | "open" | "merged" | "closed";
  checks: "passed" | "failed" | "running" | "";
  head?: string; // the head commit
  // For an Open PR that waits on its branch (ADR-0016). behind: behind
  // main, so Update branch shows in place of Merge. updated: fh updated the
  // branch and the new checks haven't finished. dirty: it conflicts with
  // main, so Ask the Agent to fix shows and never Merge.
  merge?: "behind" | "updated" | "dirty";
};

// PRFix matches internal/app prFix: a PR whose conflicts the Agent is
// fixing after Ask the Agent to fix (#295).
export type PRFix = { project: string; number: number };

// FixingPRs are the PRs fh says the Agent is fixing, for every place that
// draws a PR: App provides the snapshot's list.
export const FixingPRs = createContext<PRFix[]>([]);

// useFixing reports whether the Agent is fixing the conflicts of a PR.
export function useFixing(): (project: string, number: number) => boolean {
  const all = useContext(FixingPRs);
  return (project, number) => all.some((x) => x.project === project && x.number === number);
}

// The glossary words for PR states and the marks for checks results.
const prStateName: Record<PR["state"], string> = {
  draft: "Draft",
  open: "Open",
  merged: "Merged",
  closed: "Closed",
};
const checksMark: Record<PR["checks"], string> = {
  passed: "✓",
  failed: "✗",
  running: "…",
  "": "",
};

function ChecksMark({ checks }: { checks: PR["checks"] }) {
  return (
    <span className={`checks ${checks}`} title={`checks ${checks}`}>
      {checksMark[checks]}
    </span>
  );
}

// PRPart is one Pull request as `#21 ↗ Open ✓`, as on a Ticket row; the
// number links to GitHub. labelled spells it out for the Session header as
// `PR #21 ↗ Open · checks ✓`. A PR without checks leaves the checks out.
// fixing: the Agent works on Ask the Agent to fix for this PR.
export function PRPart({ pr, labelled, fixing }: { pr: PR; labelled?: boolean; fixing?: boolean }) {
  return (
    <span className={`pr ${pr.state}`}>
      <LinkOrText url={pr.url} title={`Pull request #${pr.number} on GitHub`}>
        {labelled && "PR "}#{pr.number} ↗
      </LinkOrText>{" "}
      {prStateName[pr.state]}
      {pr.checks && (
        <>
          {labelled ? " · checks " : " "}
          <ChecksMark checks={pr.checks} />
        </>
      )}
      {pr.merge === "behind" && <span className="mstate behind">behind main</span>}
      {pr.merge === "dirty" && (
        <span className="mstate dirty">{fixing ? "Agent fixing" : "conflicts with main"}</span>
      )}
    </span>
  );
}
