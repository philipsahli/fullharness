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
  // branch and the new checks haven't finished.
  merge?: "behind" | "updated";
};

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
export function PRPart({ pr, labelled }: { pr: PR; labelled?: boolean }) {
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
    </span>
  );
}
