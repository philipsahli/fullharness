import { execFileSync } from "node:child_process";
import { existsSync } from "node:fs";
import path from "node:path";
import { expect, test, type Page } from "@playwright/test";
import { Fh } from "./fh";
import { fakeGhPath, setFakeGhPRs } from "./gh";
import { gitEnv, tempRepo, withFhWorktree, withLeftoverBranch, withOrigin } from "./repo";

// Discard branch on the Inbox item "#N has a branch but no Session" (#565,
// ADR-0017). Spec #10 is outside Now, so the item is there for Ticket #11's
// branch, which has one commit and a Worktree fh made. Discard branch lists
// the commits that would be lost; Discard removes the Worktree and the
// local branch. The fake gh and the fake agent stand in for GitHub and the
// Agent.

// A test that sets FH_SCREENSHOTS to a folder also saves the changed
// screens there, for the PR's Screenshot review (AGENTS.md, UI changes).
async function shot(page: Page, name: string) {
  const dir = process.env.FH_SCREENSHOTS;
  if (!dir) return;
  await page.screenshot({ path: path.join(dir, `${name}.png`), animations: "disabled" });
}

const issues = [
  { number: 10, title: "Login", labels: ["ready-for-agent"], subIssues: [11] },
  { number: 11, title: "Login form", labels: ["ready-for-agent"], parent: 10 },
];

const hasBranch = (repo: string, branch: string) => {
  try {
    execFileSync("git", ["rev-parse", "--verify", "-q", `refs/heads/${branch}`], {
      cwd: repo,
      env: gitEnv,
    });
    return true;
  } catch {
    return false;
  }
};

// shop has a GitHub origin and Ticket #11's branch 11-login-form, one
// commit ahead of main, checked out in a Worktree fh made.
function shop() {
  const repo = withLeftoverBranch(
    withOrigin(tempRepo("shop"), "git@github.com:someone/shop.git"),
    "11-login-form",
  );
  return { repo, wt: withFhWorktree(repo, "11-login-form") };
}

async function openItem(page: Page, fh: Fh, repo: string) {
  await page.goto(fh.launchURL);
  const projects = page.getByRole("region", { name: "Projects" });
  await projects.getByRole("button", { name: "+ Add Project" }).click();
  await projects.getByLabel("Path to a git repository").fill(repo);
  await projects.getByRole("button", { name: "Add", exact: true }).click();
  await expect(projects).toContainText("main tree");
  await page.getByRole("tab", { name: /^Inbox/ }).click();
  const item = page.getByRole("group", { name: "#11 has a branch but no Session: Login form" });
  await expect(item).toBeVisible();
  return item;
}

test("Discard branch lists the commits; Cancel keeps all, Discard removes the Worktree, the branch and the item", async ({
  page,
}) => {
  const { repo, wt } = shop();
  const fh = await Fh.start({
    env: { PATH: fakeGhPath(issues, { prs: [] }) },
    agentScript: { default: [{ say: "Done." }] },
    createdWorktrees: [wt],
  });
  try {
    const item = await openItem(page, fh, repo);
    const button = item.getByRole("button", { name: "Discard branch" });
    await expect(button).toBeEnabled();

    await button.click();
    const dialog = page.getByRole("dialog", { name: "Discard 11-login-form?" });
    await expect(dialog.getByRole("list", { name: "Commits that would be lost" })).toContainText(
      "Start the login form",
    );
    await expect(dialog).toContainText("The branch on GitHub stays.");
    await shot(page, "inbox-discard-branch-dialog");
    await dialog.getByRole("button", { name: "Cancel" }).click();
    await expect(dialog).toBeHidden();
    expect(existsSync(wt)).toBe(true);
    expect(hasBranch(repo, "11-login-form")).toBe(true);
    await expect(button).toBeEnabled();

    await button.click();
    await dialog.getByRole("button", { name: "Discard", exact: true }).click();
    await expect(item.locator(".resolved")).toHaveText("Discarded");
    await expect(page.getByRole("tab", { name: /^Inbox/ }).locator(".count")).toHaveText("0");
    expect(existsSync(wt)).toBe(false);
    expect(hasBranch(repo, "11-login-form")).toBe(false);
  } finally {
    await fh.dispose();
  }
});

test("the dialog names the Exited Session in the Worktree, and Discard closes it", async ({
  page,
}) => {
  const { repo, wt } = shop();
  const fh = await Fh.start({
    env: { PATH: fakeGhPath(issues, { prs: [] }) },
    agentScript: { onStart: [{ exit: 1 }] }, // the Session exits as it starts
    createdWorktrees: [wt],
  });
  try {
    const item = await openItem(page, fh, repo);
    const id = await page.evaluate(
      async ({ project, worktree }) => {
        const r = await fetch("/api/sessions", {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({ project, worktree, agent: "claude" }),
        });
        return ((await r.json()) as { id: string }).id;
      },
      { project: repo, worktree: wt },
    );
    await expect
      .poll(() =>
        page.evaluate(
          async (id) =>
            ((await (await fetch(`/api/sessions/${id}`)).json()) as { state: string }).state,
          id,
        ),
      )
      .toBe("exited");

    await item.getByRole("button", { name: "Discard branch" }).click();
    const dialog = page.getByRole("dialog", { name: "Discard 11-login-form?" });
    await expect(dialog).toContainText("Closes the Session 11-login-form (Exited)");
    await shot(page, "inbox-discard-branch-dialog-session");
    await dialog.getByRole("button", { name: "Close Session and discard" }).click();

    await expect(item.locator(".resolved")).toHaveText("Discarded");
    expect(existsSync(wt)).toBe(false);
    expect(hasBranch(repo, "11-login-form")).toBe(false);
    const status = await page.evaluate(
      async (id) => (await fetch(`/api/sessions/${id}`)).status,
      id,
    );
    expect(status).toBe(404);
  } finally {
    await fh.dispose();
  }
});

test("with an open PR on the branch, Discard branch is disabled and the item says why", async ({
  page,
}) => {
  const { repo, wt } = shop();
  const PATH = fakeGhPath(issues, { prs: [] });
  const fh = await Fh.start({
    env: { PATH },
    agentScript: { default: [{ say: "Done." }] },
    createdWorktrees: [wt],
  });
  try {
    const item = await openItem(page, fh, repo);
    // Someone opens a PR on the branch on GitHub after fh's last look.
    setFakeGhPRs(PATH, [
      {
        number: 5,
        title: "Login form",
        headRefName: "11-login-form",
        state: "OPEN",
        url: "https://github.com/someone/shop/pull/5",
      },
    ]);
    const button = item.getByRole("button", { name: "Discard branch" });
    await button.click();

    await expect(item).toContainText(
      "Can't discard: PR #5 uses 11-login-form, so fh keeps the branch.",
    );
    await expect(button).toBeDisabled();
    await expect(page.getByRole("dialog")).toHaveCount(0);
    expect(existsSync(wt)).toBe(true);
    expect(hasBranch(repo, "11-login-form")).toBe(true);
  } finally {
    await fh.dispose();
  }
});
