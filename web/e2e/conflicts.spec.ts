import { expect, test, type Page } from "@playwright/test";
import { execFileSync } from "node:child_process";
import { writeFileSync } from "node:fs";
import path from "node:path";
import { Fh } from "./fh";
import { fakeGhPath, setFakeGhPRs, type GhPR } from "./gh";
import { gitEnv, tempFolder, tempRepo, withOrigin } from "./repo";

// Conflicts with main and Ask the Agent to fix (#295, ADR-0016): the Inbox
// item and the Ticket row of a PR that conflicts with main, and what the
// button does. The fake agent stands in for the Project's Agent.

const issues = [
  { number: 10, title: "Login", labels: ["ready-for-agent"], subIssues: [11] },
  { number: 11, title: "Login form", labels: ["ready-for-agent"], parent: 10 },
];

const rebase = "Rebase onto main and resolve the conflicts";

// Ticket #11's PR #5, opened by hand, its checks passed.
const green: GhPR = {
  number: 5,
  title: "Login form",
  headRefName: "11-login-form",
  state: "OPEN",
  url: "https://github.com/someone/shop/pull/5",
  headRefOid: "c0ffee5",
  statusCheckRollup: [{ name: "ubuntu", status: "COMPLETED", conclusion: "SUCCESS" }],
};
const conflicting: GhPR = { ...green, mergeStateStatus: "DIRTY" };

// start runs fh with the conflicting PR. The Agent's rebase turn holds
// until the returned gate file is written, so "Agent fixing" stays on
// screen as long as a test looks at it.
async function start(): Promise<{ fh: Fh; PATH: string; gate: string }> {
  const gate = path.join(tempFolder(), "gate");
  const PATH = fakeGhPath(issues, { prs: [conflicting] });
  const fh = await Fh.start({
    env: { PATH },
    agentScript: { default: [{ waitFile: gate }, { say: "Rebased onto main." }] },
  });
  return { fh, PATH, gate };
}

// addShop adds a repo with a GitHub origin as a Project.
async function addShop(page: Page, fh: Fh) {
  const repo = withOrigin(tempRepo("shop"), "git@github.com:someone/shop.git");
  await page.goto(fh.launchURL);
  const projects = page.getByRole("region", { name: "Projects" });
  await projects.getByRole("button", { name: "+ Add Project" }).click();
  await projects.getByLabel("Path to a git repository").fill(repo);
  await projects.getByRole("button", { name: "Add", exact: true }).click();
  await expect(projects).toContainText("main tree");
}

// addHeldShop adds shop with the PR's branch checked out in a Worktree fh
// didn't create, and returns that Worktree's path.
async function addHeldShop(page: Page, fh: Fh): Promise<string> {
  const repo = withOrigin(tempRepo("shop"), "git@github.com:someone/shop.git");
  const held = path.join(tempFolder(), "other-name");
  execFileSync("git", ["worktree", "add", "-q", "-b", "11-login-form", held], {
    cwd: repo,
    env: gitEnv,
  });
  await page.goto(fh.launchURL);
  const projects = page.getByRole("region", { name: "Projects" });
  await projects.getByRole("button", { name: "+ Add Project" }).click();
  await projects.getByLabel("Path to a git repository").fill(repo);
  await projects.getByRole("button", { name: "Add", exact: true }).click();
  await expect(projects).toContainText("main tree");
  return held;
}

const ticketRow = (page: Page) =>
  page
    .getByRole("region", { name: "Feature Login" })
    .getByRole("listitem")
    .filter({ hasText: "Login form" });

test("the Conflicts with main item starts the rebase turn, goes while the Agent works, and Merge PR comes after the fix", async ({
  page,
}) => {
  const { fh, PATH, gate } = await start();
  try {
    await addShop(page, fh);
    await page.getByRole("tab", { name: /^Inbox/ }).click();
    const item = page.getByRole("group", { name: "Conflicts with main: PR #5, Login form" });
    await expect(item).toContainText("PR #5 can't merge: it conflicts with main.");
    await expect(
      item.getByRole("img", { name: "11-login-form: conflicts with main" }),
    ).toBeVisible();
    // No Session runs on the PR's branch: the item says what the button starts.
    await expect(item).toContainText(
      `No Session runs in 11-login-form, so Ask the Agent to fix starts a new one there with the Project's Agent, Claude Code, and the prompt ${rebase}.`,
    );
    // A PR that conflicts gets no Merge, though its checks passed.
    await expect(page.getByRole("group", { name: "Merge PR #5: Login form" })).toHaveCount(0);

    await item.getByRole("button", { name: "Ask the Agent to fix" }).click();

    // The item stays, marked, until the user leaves the Inbox (#426); the
    // Ticket row says the Agent works.
    await expect(item.locator(".resolved")).toHaveText("Asked the Agent to fix");
    await page.getByRole("tab", { name: "Software factory" }).click();
    await page.locator(".column").getByRole("button", { name: /Login/ }).click();
    const row = ticketRow(page);
    await expect(row.locator(".mstate")).toHaveText("Agent fixing");
    await expect(row).toContainText("Agent fixing…");
    await expect(row.getByRole("button", { name: "Ask the Agent to fix" })).toHaveCount(0);

    // The new Session runs in a Worktree on the PR's branch, with the turn.
    await page.getByRole("tab", { name: "Sessions" }).click();
    await page
      .getByRole("region", { name: "Sessions" })
      .getByRole("button", { name: /11-login-form/ })
      .first()
      .click();
    await expect(page.locator(".conversation")).toContainText(rebase);

    // The Agent pushed its rebase: the turn ends, fh reads the PR again,
    // and the PR is back at Merge.
    setFakeGhPRs(PATH, [{ ...green, headRefOid: "f1x3d00" }]);
    writeFileSync(gate, "");
    await page.getByRole("tab", { name: /^Inbox/ }).click();
    await expect(page.getByRole("group", { name: "Merge PR #5: Login form" })).toBeVisible();
    await expect(item).toHaveCount(0);
  } finally {
    await fh.dispose();
  }
});

test("the Ticket row of a conflicting PR offers Ask the Agent to fix, and it starts the turn", async ({
  page,
}) => {
  const { fh, gate } = await start();
  try {
    await addShop(page, fh);
    await page.getByRole("tab", { name: "Software factory" }).click();
    await page.locator(".column").getByRole("button", { name: /Login/ }).click();
    const row = ticketRow(page);
    await expect(row.locator(".mstate")).toHaveText("conflicts with main");
    await expect(row.getByRole("button", { name: "Merge", exact: true })).toHaveCount(0);

    await row.getByRole("button", { name: "Ask the Agent to fix" }).click();
    await expect(row).toContainText("Agent fixing…");
    await expect(row.locator(".mstate")).toHaveText("Agent fixing");

    // The turn ends with the PR still conflicting: the button is back.
    writeFileSync(gate, "");
    await expect(row.getByRole("button", { name: "Ask the Agent to fix" })).toBeVisible();
    await expect(row.locator(".mstate")).toHaveText("conflicts with main");
  } finally {
    await fh.dispose();
  }
});

test("a failed Ask the Agent to fix shows fh's message on the item", async ({ page }) => {
  const { fh, PATH } = await start();
  try {
    await addShop(page, fh);
    await page.getByRole("tab", { name: /^Inbox/ }).click();
    const item = page.getByRole("group", { name: "Conflicts with main: PR #5, Login form" });
    await expect(item).toBeVisible();
    // Someone resolved the conflict since fh read the PR.
    setFakeGhPRs(PATH, [green]);
    await item.getByRole("button", { name: "Ask the Agent to fix" }).click();
    await expect(item.getByRole("alert")).toHaveText("PR #5 doesn't conflict with main");
  } finally {
    await fh.dispose();
  }
});

test("a branch checked out in a Worktree fh didn't create: the item names it, and Fix in that Worktree starts the Session there (#645)", async ({
  page,
}) => {
  const { fh, gate } = await start();
  try {
    const held = await addHeldShop(page, fh);
    await page.getByRole("tab", { name: /^Inbox/ }).click();
    const item = page.getByRole("group", { name: "Conflicts with main: PR #5, Login form" });
    await expect(item).toContainText(
      `11-login-form is checked out in ${held}, a Worktree fh didn't create. Fix in that Worktree starts a Session there with the Project's Agent and the prompt ${rebase}.`,
    );
    await expect(item.getByRole("button", { name: "Ask the Agent to fix" })).toHaveCount(0);

    await item.getByRole("button", { name: "Fix in that Worktree" }).click();
    await expect(item.locator(".resolved")).toHaveText("Asked the Agent to fix");
    await expect(item.getByRole("alert")).toHaveCount(0);
    writeFileSync(gate, "");
  } finally {
    await fh.dispose();
  }
});

// The Ticket row knows of the Worktree fh didn't create only from fh's
// refusal: Ask the Agent to fix shows fh's reason, and the button becomes
// Fix in that Worktree, which starts the Session there (#665). The Session
// header uses the same button.
test("on the Ticket row, Ask the Agent to fix refused for a Worktree fh didn't create turns into Fix in that Worktree (#665)", async ({
  page,
}) => {
  const { fh, gate } = await start();
  try {
    const held = await addHeldShop(page, fh);
    await page.getByRole("tab", { name: "Software factory" }).click();
    await page.locator(".column").getByRole("button", { name: /Login/ }).click();
    const row = ticketRow(page);
    await expect(row.locator(".mstate")).toHaveText("conflicts with main");

    await row.getByRole("button", { name: "Ask the Agent to fix" }).click();
    await expect(row.getByRole("alert")).toHaveText(
      `the PR's branch is checked out in ${held}, a Worktree fh didn't create`,
    );
    await expect(row.getByRole("button", { name: "Ask the Agent to fix" })).toHaveCount(0);

    await row.getByRole("button", { name: "Fix in that Worktree" }).click();
    await expect(row).toContainText("Agent fixing…");
    await expect(row.getByRole("alert")).toHaveCount(0);
    writeFileSync(gate, "");
  } finally {
    await fh.dispose();
  }
});
