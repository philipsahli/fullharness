import path from "node:path";
import { expect, test, type Page } from "@playwright/test";
import { Fh } from "./fh";
import { fakeGhPath } from "./gh";
import { tempRepo, tempRepoWith, ticket, withLeftoverBranch, withOrigin } from "./repo";

// The Inbox item "#N has a branch but no Session" with Resume (#564,
// ADR-0017). Spec #10 is outside Now, so Autopilot doesn't resume #11's
// branch by itself: the Inbox offers Resume, which starts /implement #11
// with the continue note in a new Worktree on the branch. The fake gh and
// the fake agent stand in for GitHub and the Agent.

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

// shop has a GitHub origin and Ticket #11's branch 11-login-form, one
// commit ahead of main and in no Worktree: work someone left behind.
const shop = () =>
  withLeftoverBranch(
    withOrigin(tempRepo("shop"), "git@github.com:someone/shop.git"),
    "11-login-form",
  );

test("the Inbox offers Resume for a branch with no Session; Resume starts a Session there and the item goes", async ({
  page,
}) => {
  const fh = await Fh.start({
    env: { PATH: fakeGhPath(issues, { prs: [] }) },
    agentScript: { default: [{ say: "Done." }] },
  });
  try {
    await page.goto(fh.launchURL);
    const projects = page.getByRole("region", { name: "Projects" });
    await projects.getByRole("button", { name: "+ Add Project" }).click();
    await projects.getByLabel("Path to a git repository").fill(shop());
    await projects.getByRole("button", { name: "Add", exact: true }).click();
    await expect(projects).toContainText("main tree");

    // The tab counts the item before the Inbox is open.
    const inboxTab = page.getByRole("tab", { name: /^Inbox/ });
    await expect(inboxTab.locator(".count")).toHaveText("1");
    await inboxTab.click();
    const item = page.getByRole("group", {
      name: "#11 has a branch but no Session: Login form",
    });
    await expect(item).toContainText(
      "11-login-form has commits that are not merged, and no Session works on it.",
    );
    await expect(item).toContainText(
      "Resume starts /implement #11 with “continue from the commits already on this branch” and the Project's Agent, Claude Code, in a new Worktree on 11-login-form.",
    );
    await shot(page, "inbox-no-session");

    await item.getByRole("button", { name: "Resume" }).click();
    await expect(item.locator(".resolved")).toHaveText("Resumed");
    await expect(inboxTab.locator(".count")).toHaveText("0");
    // The Session runs on the branch, in a new Worktree fh made for it.
    await expect(page.getByRole("navigation").getByText("11-login-form").first()).toBeVisible();
  } finally {
    await fh.dispose();
  }
});

// A local markdown board numbers Tickets per Spec folder, so Login and
// Search both have Ticket 01. Their items are two, each with its own id
// (#664 review).
test("two Features' Tickets with the same number get items with their own ids", async ({
  page,
}) => {
  const fh = await Fh.start({ agentScript: { default: [{ say: "Done." }] } });
  try {
    const repo = tempRepoWith("shop", {
      ".scratch/login/spec.md": "# Login\n",
      ".scratch/login/issues/01-form.md": ticket("01", "Login form", "None"),
      ".scratch/search/spec.md": "# Search\n",
      ".scratch/search/issues/01-box.md": ticket("01", "Search box", "None"),
    });
    withLeftoverBranch(repo, "01-form");
    withLeftoverBranch(repo, "01-box");
    await page.goto(fh.launchURL);
    const projects = page.getByRole("region", { name: "Projects" });
    await projects.getByRole("button", { name: "+ Add Project" }).click();
    await projects.getByLabel("Path to a git repository").fill(repo);
    await projects.getByRole("button", { name: "Add", exact: true }).click();
    await expect(projects).toContainText("main tree");

    await page.getByRole("tab", { name: /^Inbox/ }).click();
    const items = page.locator('[data-kind="nosession"]');
    await expect(items).toHaveCount(2);
    const ids = await items.evaluateAll((els) => els.map((e) => e.id));
    expect(new Set(ids).size).toBe(2);
  } finally {
    await fh.dispose();
  }
});
