import { chmodSync, mkdtempSync, readFileSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";

// GhIssue is one issue as fh's GraphQL query reads it (internal/tracker).
export type GhIssue = {
  number: number;
  title: string;
  state?: "OPEN" | "CLOSED";
  body?: string;
  labels?: string[];
  parent?: number;
  subIssues?: number[];
  blockedBy?: Record<number, "OPEN" | "CLOSED">;
  // blockedByRepo puts a blocker in another repository ("owner/repo");
  // the others are in the fake's repo.
  blockedByRepo?: Record<number, string>;
};

// GhPR is one PR, in any state, as `gh pr list --json number,headRefName,body` gives it.
export type GhPR = {
  number: number;
  title?: string;
  headRefName: string;
  body?: string;
  state?: "OPEN" | "CLOSED" | "MERGED";
  url?: string;
  isDraft?: boolean;
  headRefOid?: string; // the head commit fh merges (#290)
  // BEHIND shows Update branch (#293), DIRTY Ask the Agent to fix (#295).
  mergeStateStatus?: "BEHIND" | "BLOCKED" | "CLEAN" | "DIRTY";
  statusCheckRollup?: GhCheck[];
};

// GhCheck is one GitHub Actions check of a PR's statusCheckRollup.
export type GhCheck = { name: string; status: "COMPLETED" | "IN_PROGRESS"; conclusion: string };

// setFakeGhAfterMerge sets the PRs `pr list` answers with once a `pr
// merge` ran, as GitHub would show them.
export function setFakeGhAfterMerge(PATH: string, prs: GhPR[]) {
  writeFileSync(
    path.join(fakeGhDir(PATH), "prs-after-merge.json"),
    JSON.stringify(prs.map((p) => ({ ...p, body: p.body ?? "" }))),
  );
}

// fakeGhMerges are the `gh pr merge` commands the fake got, one per line.
export function fakeGhMerges(PATH: string): string {
  try {
    return readFileSync(path.join(fakeGhDir(PATH), "merges"), "utf8");
  } catch {
    return ""; // no file yet means none
  }
}

// fakeGhUpdates are the `gh pr update-branch` commands the fake got, one
// per line (#293).
export function fakeGhUpdates(PATH: string): string {
  try {
    return readFileSync(path.join(fakeGhDir(PATH), "updates"), "utf8");
  } catch {
    return ""; // no file yet means none
  }
}

// fakeGhCloses are the `gh issue close` commands the fake got, one per
// line (#291). The shell drops the quotes around the comment.
export function fakeGhCloses(PATH: string): string {
  try {
    return readFileSync(path.join(fakeGhDir(PATH), "closes"), "utf8");
  } catch {
    return ""; // no file yet means none
  }
}

// fakeGhReopens are the `gh issue reopen` commands the fake got, one per
// line (#297).
export function fakeGhReopens(PATH: string): string {
  try {
    return readFileSync(path.join(fakeGhDir(PATH), "reopens"), "utf8");
  } catch {
    return ""; // no file yet means none
  }
}

// GhPRView is what `gh pr view <n> --json files,body` answers (#226).
export type GhPRView = { files: string[]; body?: string };

// GhNumbered is what `gh api repos/{owner}/{repo}/issues/<n>` answers: an
// issue, or a PR when merged is set (true for merged, false for closed
// unmerged). The Switcher asks it for closed items (#255).
export type GhNumbered = { title: string; state: "open" | "closed"; url: string; merged?: boolean };

// fakeGhDir is the fake gh's folder of a PATH fakeGhPath returned.
const fakeGhDir = (PATH: string) => PATH.split(path.delimiter)[0];

// setFakeGhPRs changes the PRs `pr list` answers with from now on, as when
// a skill opens a PR during its turn.
export function setFakeGhPRs(PATH: string, prs: GhPR[]) {
  writeFileSync(
    path.join(fakeGhDir(PATH), "prs.json"),
    JSON.stringify(prs.map((p) => ({ ...p, body: p.body ?? "" }))),
  );
}

// fakeGhComments are the `gh pr comment` commands the fake got, one per line.
export function fakeGhComments(PATH: string): string {
  return fakeGhLog(PATH, "comments");
}

// fakeGhTriageWrites are the `issue comment` and sub-issue (`api --method
// POST`) commands the fake got, one per line: what an accepted Triage
// proposal writes besides its labels (#704).
export function fakeGhTriageWrites(PATH: string): string {
  return fakeGhLog(PATH, "sub-issues") + fakeGhLog(PATH, "issue-comments");
}

function fakeGhLog(PATH: string, name: string): string {
  try {
    return readFileSync(path.join(fakeGhDir(PATH), name), "utf8");
  } catch {
    return ""; // no file yet means none
  }
}

function issuesPage(issues: GhIssue[], repo: string) {
  const nodes = issues.map((i) => ({
    number: i.number,
    title: i.title,
    state: i.state ?? "OPEN",
    body: i.body ?? "",
    labels: { nodes: (i.labels ?? []).map((name) => ({ name })) },
    parent: i.parent ? { number: i.parent } : null,
    subIssues: { nodes: (i.subIssues ?? []).map((number) => ({ number })) },
    blockedBy: {
      nodes: Object.entries(i.blockedBy ?? {}).map(([n, state]) => ({
        number: Number(n),
        state,
        repository: { nameWithOwner: i.blockedByRepo?.[Number(n)] ?? repo },
      })),
    },
  }));
  return [
    {
      data: {
        repository: { issues: { nodes, pageInfo: { hasNextPage: false, endCursor: null } } },
      },
    },
  ];
}

// fakeGhPath writes a gh that is logged in, answers fh's issues query with
// issues and `pr list` with prs, and returns a PATH with it first. Pass it
// to Fh.start({ env: { PATH } }), as the Go tests' fakeGh does. repo is the
// "owner/repo" the issues are in; match it to the test repo's origin.
// An `issue edit` succeeds and makes the issues read afterEdit from then
// on, as GitHub would show them; with editFails it fails with that
// message on stderr instead. numbered answers the REST read of one number;
// any other number is GitHub's 404. A `pr merge` succeeds and makes the
// PRs read afterMerge from then on; with mergeFails it fails with that
// message on stderr instead. `repo view` allows squash and merge commits.
// An `issue close` succeeds (fakeGhCloses lists them) and makes the issues
// read afterClose from then on; with closeFails it fails with that message
// on stderr instead. An `issue reopen` succeeds (fakeGhReopens) and makes
// the issues read afterReopen. A `pr update-branch` succeeds
// (fakeGhUpdates) and makes the PRs read afterUpdate; with updateFails it
// fails with that message on stderr instead.
export function fakeGhPath(
  issues: GhIssue[],
  {
    repo = "someone/shop",
    prs = [] as GhPR[],
    afterEdit = undefined as GhIssue[] | undefined,
    editFails = undefined as string | undefined,
    prViews = {} as Record<number, GhPRView>,
    numbered = {} as Record<number, GhNumbered>,
    afterMerge = undefined as GhPR[] | undefined,
    mergeFails = undefined as string | undefined,
    afterClose = undefined as GhIssue[] | undefined,
    closeFails = undefined as string | undefined,
    afterReopen = undefined as GhIssue[] | undefined,
    afterUpdate = undefined as GhPR[] | undefined,
    updateFails = undefined as string | undefined,
  } = {},
): string {
  const dir = mkdtempSync(path.join(tmpdir(), "fh-e2e-gh-"));
  for (const [n, v] of Object.entries(numbered))
    writeFileSync(
      path.join(dir, `issue-${n}.json`),
      JSON.stringify({
        number: Number(n),
        title: v.title,
        state: v.state,
        html_url: v.url,
        ...(v.merged === undefined
          ? {}
          : { pull_request: { merged_at: v.merged ? "2026-01-02T03:04:05Z" : null } }),
      }),
    );
  for (const [n, v] of Object.entries(prViews))
    writeFileSync(
      path.join(dir, `pr-${n}.json`),
      JSON.stringify({ files: v.files.map((p) => ({ path: p })), body: v.body ?? "" }),
    );
  writeFileSync(path.join(dir, "issues.json"), JSON.stringify(issuesPage(issues, repo)));
  if (afterEdit)
    writeFileSync(path.join(dir, "after.json"), JSON.stringify(issuesPage(afterEdit, repo)));
  if (afterClose)
    writeFileSync(path.join(dir, "after-close.json"), JSON.stringify(issuesPage(afterClose, repo)));
  if (afterReopen)
    writeFileSync(
      path.join(dir, "after-reopen.json"),
      JSON.stringify(issuesPage(afterReopen, repo)),
    );
  if (closeFails !== undefined) writeFileSync(path.join(dir, "close-fails"), closeFails + "\n");
  if (editFails !== undefined) writeFileSync(path.join(dir, "edit-fails"), editFails + "\n");
  if (afterMerge)
    writeFileSync(
      path.join(dir, "prs-after-merge.json"),
      JSON.stringify(afterMerge.map((p) => ({ ...p, body: p.body ?? "" }))),
    );
  if (mergeFails !== undefined) writeFileSync(path.join(dir, "merge-fails"), mergeFails + "\n");
  if (afterUpdate)
    writeFileSync(
      path.join(dir, "prs-after-update.json"),
      JSON.stringify(afterUpdate.map((p) => ({ ...p, body: p.body ?? "" }))),
    );
  if (updateFails !== undefined) writeFileSync(path.join(dir, "update-fails"), updateFails + "\n");
  writeFileSync(
    path.join(dir, "repo.json"),
    JSON.stringify({
      squashMergeAllowed: true,
      mergeCommitAllowed: true,
      rebaseMergeAllowed: false,
    }),
  );
  writeFileSync(
    path.join(dir, "prs.json"),
    JSON.stringify(prs.map((p) => ({ ...p, body: p.body ?? "" }))),
  );
  const gh = path.join(dir, "gh");
  writeFileSync(
    gh,
    [
      "#!/bin/sh",
      'case "$*" in',
      '  *"auth status"*) exit 0 ;;',
      `  *graphql*) cat "${dir}/issues.json" ;;`,
      `  *"pr list"*) cat "${dir}/prs.json" ;;`,
      `  "pr view "*) if [ -f "${dir}/pr-$3.json" ]; then cat "${dir}/pr-$3.json"; else echo '{"files":[],"body":""}'; fi ;;`,
      `  "pr comment "*) echo "$*" >> "${dir}/comments" ;;`,
      `  "repo view "*) cat "${dir}/repo.json" ;;`,
      `  "pr merge "*) echo "$*" >> "${dir}/merges"`,
      `    if [ -f "${dir}/merge-fails" ]; then cat "${dir}/merge-fails" >&2; exit 1; fi`,
      `    if [ -f "${dir}/prs-after-merge.json" ]; then mv "${dir}/prs-after-merge.json" "${dir}/prs.json"; fi ;;`,
      `  "pr update-branch "*) echo "$*" >> "${dir}/updates"`,
      `    if [ -f "${dir}/update-fails" ]; then cat "${dir}/update-fails" >&2; exit 1; fi`,
      `    if [ -f "${dir}/prs-after-update.json" ]; then mv "${dir}/prs-after-update.json" "${dir}/prs.json"; fi ;;`,
      `  "issue close "*) echo "$*" >> "${dir}/closes"`,
      `    if [ -f "${dir}/close-fails" ]; then cat "${dir}/close-fails" >&2; exit 1; fi`,
      `    if [ -f "${dir}/after-close.json" ]; then mv "${dir}/after-close.json" "${dir}/issues.json"; fi ;;`,
      `  "issue reopen "*) echo "$*" >> "${dir}/reopens"`,
      `    if [ -f "${dir}/after-reopen.json" ]; then mv "${dir}/after-reopen.json" "${dir}/issues.json"; fi ;;`,
      `  "issue comment "*) echo "$*" >> "${dir}/issue-comments" ;;`,
      `  "api --method POST "*) echo "$*" >> "${dir}/sub-issues" ;;`,
      `  "api repos/"*) n="\${2##*/}"; if [ -f "${dir}/issue-$n.json" ]; then cat "${dir}/issue-$n.json"; else echo 'gh: Not Found (HTTP 404)' >&2; exit 1; fi ;;`,
      `  "issue edit "*) if [ -f "${dir}/edit-fails" ]; then cat "${dir}/edit-fails" >&2; exit 1; fi`,
      `    if [ -f "${dir}/after.json" ]; then mv "${dir}/after.json" "${dir}/issues.json"; fi ;;`,
      '  *) echo "fake gh: unexpected $*" >&2; exit 2 ;;',
      "esac",
      "",
    ].join("\n"),
  );
  chmodSync(gh, 0o755);
  return `${dir}${path.delimiter}${process.env.PATH ?? ""}`;
}
