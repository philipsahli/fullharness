import { expect, test, type Page } from "@playwright/test";
import { execFileSync } from "node:child_process";
import { writeFileSync } from "node:fs";
import path from "node:path";
import { Fh } from "./fh";
import {
  fakeGhCloses,
  fakeGhMerges,
  fakeGhPath,
  fakeGhUpdates,
  setFakeGhAfterMerge,
  setFakeGhPRs,
  type GhCheck,
  type GhPR,
} from "./gh";
import { gitEnv, tempRepo, withOrigin } from "./repo";

// Merge a PR from the Ticket row and the Worktree panel (#290, ADR-0016).

const issues = [
  { number: 10, title: "Login", labels: ["ready-for-agent"], subIssues: [11] },
  { number: 11, title: "Login form", labels: ["ready-for-agent"], parent: 10 },
];

const passed = (name: string): GhCheck => ({ name, status: "COMPLETED", conclusion: "SUCCESS" });

// pr is Ticket #11's PR #5 with checks at head. Its description doesn't
// close #11 unless body says so.
function pr(checks: GhCheck[], head = "c0ffee5", state: GhPR["state"] = "OPEN", body = ""): GhPR {
  return {
    body,
    number: 5,
    title: "Login form",
    headRefName: "11-login-form",
    state,
    url: "https://github.com/someone/shop/pull/5",
    headRefOid: head,
    statusCheckRollup: checks,
  };
}

// openFeature starts fh with the fake gh on PATH, adds a repo with a
// GitHub origin and opens the Feature page of Login. It returns the repo.
async function openFeature(page: Page, fh: Fh): Promise<string> {
  const repo = withOrigin(tempRepo("shop"), "git@github.com:someone/shop.git");
  await page.goto(fh.launchURL);
  const projects = page.getByRole("region", { name: "Projects" });
  await projects.getByRole("button", { name: "+ Add Project" }).click();
  await projects.getByLabel("Path to a git repository").fill(repo);
  await projects.getByRole("button", { name: "Add", exact: true }).click();
  await expect(projects).toContainText("main tree");
  await page.getByRole("tab", { name: "Software factory" }).click();
  await page.locator(".column").getByRole("button", { name: /Login/ }).click();
  return repo;
}

const ticketRow = (page: Page) =>
  page
    .getByRole("region", { name: "Feature Login" })
    .getByRole("listitem")
    .filter({ hasText: "Login form" });

test("no Merge while a check runs; Merge shows once the checks passed", async ({ page }) => {
  const running: GhCheck = { name: "macos", status: "IN_PROGRESS", conclusion: "" };
  const PATH = fakeGhPath(issues, { prs: [pr([passed("ubuntu"), running])] });
  const fh = await Fh.start({ env: { PATH } });
  try {
    await openFeature(page, fh);
    const row = ticketRow(page);
    await expect(row.locator(".checks.running")).toBeVisible();
    await expect(row.getByRole("button", { name: "Merge" })).toHaveCount(0);

    setFakeGhPRs(PATH, [pr([passed("ubuntu"), passed("macos")])]);
    await page
      .getByRole("region", { name: /^Feature / })
      .getByRole("button", { name: "Refresh" })
      .click();

    await expect(row.getByRole("button", { name: "Merge" })).toBeVisible();
  } finally {
    await fh.dispose();
  }
});

test("the Merge dialog names the method and the checks, and shows gh's error", async ({ page }) => {
  const stderr = "GraphQL: Head branch was modified. Review and try the merge again.";
  const PATH = fakeGhPath(issues, {
    prs: [pr([passed("ubuntu"), passed("macos")])],
    mergeFails: stderr,
  });
  const fh = await Fh.start({ env: { PATH } });
  try {
    await openFeature(page, fh);
    await ticketRow(page).getByRole("button", { name: "Merge" }).click();

    const dialog = page.getByRole("dialog", { name: "Merge PR #5" });
    await expect(dialog.locator(".meth.on")).toHaveText("Squash");
    await expect(dialog.locator(".meth.no")).toHaveText("Rebase");
    await expect(dialog.locator(".chk")).toHaveText(["✓ ubuntu", "✓ macos"]);
    await expect(dialog.getByLabel("What fh runs").locator("span").first()).toHaveText(
      "gh pr merge 5 --squash --match-head-commit c0ffee5",
    );

    await dialog.getByRole("button", { name: "Merge PR #5" }).click();

    // gh's message as it came, without fh's own words around it.
    await expect(dialog.getByRole("alert").locator("pre")).toHaveText(stderr);
    await expect(dialog.getByRole("button", { name: "Try again" })).toBeVisible();
    expect(fakeGhMerges(PATH).trim()).toBe("pr merge 5 --squash --match-head-commit c0ffee5");
  } finally {
    await fh.dispose();
  }
});

test("after a merge, Close Session and remove Worktree does both", async ({ page }) => {
  const PATH = fakeGhPath(issues, { prs: [pr([passed("ubuntu")])] });
  const fh = await Fh.start({ env: { PATH }, agentScript: {} });
  try {
    const repo = await openFeature(page, fh);
    // A Session on the PR's branch, with the commit the PR has.
    const status = await page.evaluate(async (project) => {
      const r = await fetch("/api/sessions", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ project, branch: "11-login-form", agent: "claude" }),
      });
      return r.status;
    }, repo);
    expect(status).toBe(201);
    const wt = path.join(path.dirname(repo), path.basename(repo) + ".worktrees", "11-login-form");
    writeFileSync(path.join(wt, "form.txt"), "form\n");
    execFileSync("git", ["-C", wt, "add", "form.txt"], { env: gitEnv });
    execFileSync("git", ["-C", wt, "commit", "-q", "-m", "Login form"], { env: gitEnv });
    const head = execFileSync("git", ["-C", wt, "rev-parse", "HEAD"], { env: gitEnv })
      .toString()
      .trim();
    setFakeGhPRs(PATH, [pr([passed("ubuntu")], head)]);
    setFakeGhAfterMerge(PATH, [pr([passed("ubuntu")], head, "MERGED")]);
    const feature = page.getByRole("region", { name: /^Feature / });
    // The Merge button reads the PR again once the board brings the new head.
    const reread = page.waitForResponse((r) => r.url().includes("/api/prs/merge?"));
    await feature.getByRole("button", { name: "Refresh" }).click();
    await reread;

    await ticketRow(page).getByRole("button", { name: "Merge" }).click();
    const dialog = page.getByRole("dialog", { name: "Merge PR #5" });
    await dialog.getByRole("button", { name: "Merge PR #5" }).click();
    await expect(dialog.getByRole("heading", { name: "Merged PR #5" })).toBeVisible();
    // fh removes nothing by itself.
    const projects = page.getByRole("region", { name: "Projects" });
    await expect(projects).toContainText("11-login-form");

    await dialog.getByRole("button", { name: "Close Session and remove Worktree" }).click();

    await expect(dialog).toContainText("Closed the Session and removed the Worktree");
    await expect(projects).not.toContainText("11-login-form");
    const sessions = await page.evaluate(async () => (await fetch("/api/state")).json());
    expect(sessions.sessions).toHaveLength(0);
  } finally {
    await fh.dispose();
  }
});

test("Merge in the Session header merges the Session's PR", async ({ page }) => {
  const PATH = fakeGhPath(issues, {
    prs: [pr([passed("ubuntu")])],
    afterMerge: [pr([passed("ubuntu")], "c0ffee5", "MERGED")],
  });
  const fh = await Fh.start({ env: { PATH }, agentScript: {} });
  try {
    const repo = await openFeature(page, fh);
    await page.evaluate(async (project) => {
      await fetch("/api/sessions", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ project, branch: "11-login-form", agent: "claude" }),
      });
    }, repo);
    await page.getByRole("tab", { name: "Sessions" }).click();
    await page
      .getByRole("region", { name: "Sessions" })
      .getByRole("button", { name: /^11-login-form/ })
      .click();
    const header = page.getByRole("region", { name: /^Session / }).locator("header");

    await header.getByRole("button", { name: "Merge #5" }).click();
    await page
      .getByRole("dialog", { name: "Merge PR #5" })
      .getByRole("button", { name: "Merge PR #5" })
      .click();

    await expect(page.getByRole("heading", { name: "Merged PR #5" })).toBeVisible();
    expect(fakeGhMerges(PATH).trim()).toBe("pr merge 5 --squash --match-head-commit c0ffee5");

    // Closing the Session takes its page away; the dialog stays to say so.
    const dialog = page.getByRole("dialog", { name: "Merge PR #5" });
    await dialog.getByRole("button", { name: "Close Session and remove Worktree" }).click();
    await expect(dialog).toContainText("Closed the Session and removed the Worktree");
  } finally {
    await fh.dispose();
  }
});

// Also close #N (#291, ADR-0016).

test("a PR that doesn't close its Ticket gets a ticked Also close box", async ({ page }) => {
  const PATH = fakeGhPath(issues, {
    prs: [pr([passed("ubuntu")])],
    afterMerge: [pr([passed("ubuntu")], "c0ffee5", "MERGED")],
  });
  const fh = await Fh.start({ env: { PATH } });
  try {
    await openFeature(page, fh);
    await ticketRow(page).getByRole("button", { name: "Merge" }).click();

    const dialog = page.getByRole("dialog", { name: "Merge PR #5" });
    await expect(dialog).toContainText("PR #5 doesn't close #11.");
    await expect(dialog.getByRole("checkbox", { name: /^Also close #11/ })).toBeChecked();
    await expect(dialog.getByLabel("What fh runs").locator("span")).toHaveText([
      "gh pr merge 5 --squash --match-head-commit c0ffee5",
      'gh issue close 11 --reason completed --comment "Merged in PR #5."',
    ]);

    await dialog.getByRole("button", { name: "Merge PR #5" }).click();

    await expect(dialog.getByRole("heading", { name: "Merged PR #5" })).toBeVisible();
    await expect(dialog).toContainText("Closed #11 as completed");
    expect(fakeGhCloses(PATH).trim()).toBe(
      "issue close 11 --reason completed --comment Merged in PR #5.",
    );
  } finally {
    await fh.dispose();
  }
});

test("an unticked Also close leaves the Ticket open", async ({ page }) => {
  const PATH = fakeGhPath(issues, {
    prs: [pr([passed("ubuntu")])],
    afterMerge: [pr([passed("ubuntu")], "c0ffee5", "MERGED")],
  });
  const fh = await Fh.start({ env: { PATH } });
  try {
    await openFeature(page, fh);
    await ticketRow(page).getByRole("button", { name: "Merge" }).click();
    const dialog = page.getByRole("dialog", { name: "Merge PR #5" });

    await dialog.getByRole("checkbox", { name: /^Also close #11/ }).uncheck();
    await expect(dialog.getByLabel("What fh runs").locator("span.off")).toHaveText(
      'gh issue close 11 --reason completed --comment "Merged in PR #5."',
    );
    await dialog.getByRole("button", { name: "Merge PR #5" }).click();

    await expect(dialog).toContainText("#11 stays open: you unticked Also close");
    expect(fakeGhMerges(PATH).trim()).toBe("pr merge 5 --squash --match-head-commit c0ffee5");
    expect(fakeGhCloses(PATH)).toBe("");
  } finally {
    await fh.dispose();
  }
});

test("a PR with Closes #N says Merging closes #N and shows no box", async ({ page }) => {
  const body = "Adds the form.\n\nCloses #11";
  const PATH = fakeGhPath(issues, {
    prs: [pr([passed("ubuntu")], "c0ffee5", "OPEN", body)],
    afterMerge: [pr([passed("ubuntu")], "c0ffee5", "MERGED", body)],
  });
  const fh = await Fh.start({ env: { PATH } });
  try {
    await openFeature(page, fh);
    await ticketRow(page).getByRole("button", { name: "Merge" }).click();

    const dialog = page.getByRole("dialog", { name: "Merge PR #5" });
    await expect(dialog).toContainText("Merging closes #11.");
    await expect(dialog.getByRole("checkbox")).toHaveCount(0);
    await expect(dialog.getByLabel("What fh runs").locator("span")).toHaveText([
      "gh pr merge 5 --squash --match-head-commit c0ffee5",
    ]);

    await dialog.getByRole("button", { name: "Merge PR #5" }).click();

    await expect(dialog).toContainText("#11 closed by Closes #11");
    expect(fakeGhCloses(PATH)).toBe("");
  } finally {
    await fh.dispose();
  }
});

// Merge PR #N in the Inbox (#292, ADR-0016).

test("the Inbox has Merge PR #5 for a green PR; its Merge merges it and the item goes", async ({
  page,
}) => {
  const PATH = fakeGhPath(issues, {
    prs: [pr([passed("ubuntu"), passed("macos")])],
    afterMerge: [pr([passed("ubuntu"), passed("macos")], "c0ffee5", "MERGED")],
  });
  const fh = await Fh.start({ env: { PATH } });
  try {
    await openFeature(page, fh);
    // The tab counts the item before the Inbox is open.
    await expect(page.getByRole("tab", { name: /^Inbox/ }).locator(".count")).toHaveText("1");
    await page.getByRole("tab", { name: /^Inbox/ }).click();
    const item = page.getByRole("group", { name: "Merge PR #5: Login form" });
    // Nobody started a Session for #11: the PR was opened by hand.
    await expect(item).toContainText("PR opened by hand");
    await expect(item.locator(".chk")).toHaveText(["✓ ubuntu", "✓ macos"]);
    await expect(item).toContainText("The PR doesn't close #11");
    await expect(
      item.getByRole("img", { name: "11-login-form: ready to merge into main" }),
    ).toBeVisible();

    await item.getByRole("button", { name: "Merge", exact: true }).click();
    const dialog = page.getByRole("dialog", { name: "Merge PR #5" });
    await dialog.getByRole("button", { name: "Merge PR #5" }).click();

    await expect(dialog.getByRole("heading", { name: "Merged PR #5" })).toBeVisible();
    expect(fakeGhMerges(PATH).trim()).toBe("pr merge 5 --squash --match-head-commit c0ffee5");
    // The item stays, marked, while the dialog still says what happened (#426).
    await expect(item.locator(".resolved")).toHaveText("Merged");
    await dialog.getByRole("button", { name: "Done" }).click();
    await expect(page.getByRole("region", { name: "Inbox" })).toContainText(
      "Nothing is waiting for your answer.",
    );
  } finally {
    await fh.dispose();
  }
});

test("Open Feature on the Inbox item shows the PR's Feature on the board", async ({ page }) => {
  const PATH = fakeGhPath(issues, { prs: [pr([passed("ubuntu")])] });
  const fh = await Fh.start({ env: { PATH } });
  try {
    await openFeature(page, fh);
    await page.getByRole("tab", { name: /^Inbox/ }).click();

    await page
      .getByRole("group", { name: "Merge PR #5: Login form" })
      .getByRole("button", { name: "Open Feature" })
      .click();

    await expect(ticketRow(page)).toBeVisible();
  } finally {
    await fh.dispose();
  }
});

// Update branch for a PR that is behind main (#293, ADR-0016).

const running = (name: string): GhCheck => ({ name, status: "IN_PROGRESS", conclusion: "" });
const green = [passed("ubuntu"), passed("macos")];
// PR #5 behind main, then with Update branch's merge commit while its
// checks run again, then with those checks passed.
const behind: GhPR = { ...pr(green), mergeStateStatus: "BEHIND" };
const updated: GhPR = {
  ...pr([passed("ubuntu"), running("macos")], "e81d4b3"),
  mergeStateStatus: "BLOCKED",
};
const upToDate: GhPR = { ...pr(green, "e81d4b3"), mergeStateStatus: "CLEAN" };

const refreshBoard = (page: Page) =>
  page.getByRole("region", { name: "Software factory" }).getByRole("button", { name: "Refresh" });

test("a behind PR shows Update branch on its Ticket row; Merge shows again once the new checks passed", async ({
  page,
}) => {
  const PATH = fakeGhPath(issues, { prs: [behind], afterUpdate: [updated] });
  const fh = await Fh.start({ env: { PATH } });
  try {
    await openFeature(page, fh);
    const row = ticketRow(page);
    await expect(row.locator(".mstate.behind")).toHaveText("behind main");
    await expect(row.getByRole("button", { name: "Merge" })).toHaveCount(0);

    // One click, no dialog.
    await row.getByRole("button", { name: "Update branch" }).click();

    await expect(row).toContainText("Branch updated · checks running");
    expect(fakeGhUpdates(PATH).trim()).toBe("pr update-branch 5");
    await expect(page.getByRole("dialog")).toHaveCount(0);
    await expect(row.getByRole("button", { name: /Update branch|Updating|Merge/ })).toHaveCount(0);

    setFakeGhPRs(PATH, [upToDate]);
    await page
      .getByRole("region", { name: /^Feature / })
      .getByRole("button", { name: "Refresh" })
      .click();

    await expect(row.getByRole("button", { name: "Merge" })).toBeVisible();
    await expect(row.locator(".mstate")).toHaveCount(0);
  } finally {
    await fh.dispose();
  }
});

test("a failed Update branch shows gh's error on the Ticket row", async ({ page }) => {
  const stderr = "GraphQL: Resource not accessible by integration (updatePullRequestBranch)";
  const PATH = fakeGhPath(issues, { prs: [behind], updateFails: stderr });
  const fh = await Fh.start({ env: { PATH } });
  try {
    await openFeature(page, fh);
    const row = ticketRow(page);

    await row.getByRole("button", { name: "Update branch" }).click();

    // gh's message as it came, and Update branch to try again.
    await expect(row.getByRole("alert")).toHaveText(stderr);
    await expect(row.getByRole("button", { name: "Update branch" })).toBeEnabled();
  } finally {
    await fh.dispose();
  }
});

test("the Inbox item of a behind PR offers Update branch, waits for the new checks and gets Merge back", async ({
  page,
}) => {
  const PATH = fakeGhPath(issues, { prs: [behind], afterUpdate: [updated] });
  const fh = await Fh.start({ env: { PATH } });
  try {
    await openFeature(page, fh);
    await page.getByRole("tab", { name: /^Inbox/ }).click();
    const item = page.getByRole("group", { name: "Merge PR #5: Login form" });
    await expect(item).toContainText("is behind main");
    await expect(item.getByRole("img", { name: "11-login-form: behind main" })).toBeVisible();
    await expect(item.getByRole("button", { name: "Merge", exact: true })).toHaveCount(0);

    await item.getByRole("button", { name: "Update branch" }).click();

    // The item stays while the checks run again on the merge commit.
    await expect(item).toContainText("The checks run again: 1 of 2 passed.");
    await expect(item.locator(".chk.run")).toHaveText("macos");
    await expect(
      item.getByRole("img", { name: "11-login-form: merge commit · checks running" }),
    ).toBeVisible();
    await expect(item.getByRole("button")).toHaveText(["Open Feature"]);
    expect(fakeGhUpdates(PATH).trim()).toBe("pr update-branch 5");

    setFakeGhPRs(PATH, [upToDate]);
    await page.getByRole("tab", { name: "Software factory" }).click();
    await refreshBoard(page).click();
    await page.getByRole("tab", { name: /^Inbox/ }).click();

    await expect(item.getByRole("button", { name: "Merge", exact: true })).toBeVisible();
    await expect(item).toContainText("Checks passed.");
  } finally {
    await fh.dispose();
  }
});

test("the Worktree panel shows Update branch for the Session's behind PR", async ({ page }) => {
  const PATH = fakeGhPath(issues, { prs: [behind], afterUpdate: [updated] });
  const fh = await Fh.start({ env: { PATH }, agentScript: {} });
  try {
    const repo = await openFeature(page, fh);
    await page.evaluate(async (project) => {
      await fetch("/api/sessions", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ project, branch: "11-login-form", agent: "claude" }),
      });
    }, repo);
    await page.getByRole("tab", { name: "Sessions" }).click();
    await page
      .getByRole("region", { name: "Sessions" })
      .getByRole("button", { name: /^11-login-form/ })
      .click();
    const header = page.getByRole("region", { name: /^Session / }).locator("header");
    await expect(header.locator(".mstate.behind")).toBeVisible();

    await header.getByRole("button", { name: "Update branch" }).click();

    await expect(header).toContainText("Branch updated · checks running");
    expect(fakeGhUpdates(PATH).trim()).toBe("pr update-branch 5");
  } finally {
    await fh.dispose();
  }
});

test("after Update branch the item doesn't count the old commit's checks as the new ones", async ({
  page,
}) => {
  // GitHub still lists the old head, behind and green, right after the update.
  const PATH = fakeGhPath(issues, { prs: [behind], afterUpdate: [behind] });
  const fh = await Fh.start({ env: { PATH } });
  try {
    await openFeature(page, fh);
    await page.getByRole("tab", { name: /^Inbox/ }).click();
    const item = page.getByRole("group", { name: "Merge PR #5: Login form" });

    await item.getByRole("button", { name: "Update branch" }).click();

    await expect(item).toContainText("The new checks haven't started yet.");
    await expect(item.locator(".chk.stale")).toHaveCount(2);
    await expect(item.getByRole("button", { name: /Update branch|Merge/ })).toHaveCount(0);
  } finally {
    await fh.dispose();
  }
});
