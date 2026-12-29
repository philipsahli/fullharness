import { expect, test, type Page } from "@playwright/test";
import { mkdirSync } from "node:fs";
import path from "node:path";
import { Fh } from "./fh";
import { fakeGhCloses, fakeGhPath, type GhIssue, type GhPR } from "./gh";
import { tempRepo, withOrigin } from "./repo";

// Close Ticket on the Feature page (#442, ADR 0008): an open Ticket whose PR
// is merged is never Startable, so its row offers Close Ticket.

// A test that sets FH_SCREENSHOTS to a folder also saves the changed
// screens there, for the PR's Screenshot review (AGENTS.md, UI changes).
async function shot(page: Page, name: string) {
  const dir = process.env.FH_SCREENSHOTS;
  if (!dir) return;
  mkdirSync(dir, { recursive: true });
  await page.screenshot({ path: path.join(dir, `${name}.png`), animations: "disabled" });
}

// issues are Spec #10, Login, with Ticket #11 in state form and the open #12.
const issues = (form: "OPEN" | "CLOSED"): GhIssue[] => [
  { number: 10, title: "Login", state: "OPEN", labels: ["ready-for-agent"], subIssues: [11, 12] },
  { number: 11, title: "Login form", state: form, labels: ["ready-for-agent"], parent: 10 },
  { number: 12, title: "Error messages", state: "OPEN", labels: ["ready-for-agent"], parent: 10 },
];

// #11's PR #5 had no closing keyword, so #11 stayed open after the merge.
const prs: GhPR[] = [
  {
    number: 5,
    headRefName: "11-login-form",
    state: "MERGED",
    url: "https://github.com/someone/shop/pull/5",
  },
];

test("an open Ticket with a merged PR is not Startable, and Close Ticket closes it", async ({
  page,
}) => {
  const PATH = fakeGhPath(issues("OPEN"), { prs, afterClose: issues("CLOSED") });
  const fh = await Fh.start({ env: { PATH } });
  try {
    await page.goto(fh.launchURL);
    const projects = page.getByRole("region", { name: "Projects" });
    await projects.getByRole("button", { name: "+ Add Project" }).click();
    await projects
      .getByLabel("Path to a git repository")
      .fill(withOrigin(tempRepo("shop"), "git@github.com:someone/shop.git"));
    await projects.getByRole("button", { name: "Add", exact: true }).click();
    await expect(projects).toContainText("main tree");
    await page.getByRole("tab", { name: "Software factory" }).click();
    await page.locator(".column").getByRole("button", { name: /Login/ }).click();
    const feature = page.getByRole("region", { name: "Feature Login" });

    // #11 is merged: not Startable, Close Ticket. #12 has nothing merged:
    // Startable, no Close Ticket.
    await expect(feature.getByText("Startable", { exact: true })).toHaveCount(1);
    await expect(feature.getByRole("button", { name: "Start Session" })).toHaveCount(1);
    await expect(feature.getByRole("button", { name: /Close Ticket/ })).toHaveText([
      "Close Ticket #11",
    ]);
    await shot(page, "feature-close-ticket");

    await feature.getByRole("button", { name: "Close Ticket #11" }).click();
    const dialog = page.getByRole("dialog", { name: "Close Ticket #11" });
    const cmd = 'gh issue close 11 --reason completed --comment "Merged in PR #5."';
    await expect(dialog.getByLabel("What fh runs")).toHaveText(cmd);
    await expect(dialog).toContainText(
      "Login form is merged in PR #5, but the Ticket is still open.",
    );
    expect(fakeGhCloses(PATH)).toBe("");
    await shot(page, "close-ticket-dialog");

    await dialog.getByRole("button", { name: "Close Ticket #11" }).click();

    await expect(dialog.getByRole("heading", { name: "Closed Ticket #11" })).toBeVisible();
    expect(fakeGhCloses(PATH).trim()).toBe(cmd.slice(3).replaceAll('"', ""));
    await shot(page, "close-ticket-done");
    await dialog.getByRole("button", { name: "Done" }).click();
    await expect(dialog).toHaveCount(0);
    await expect(feature.getByRole("button", { name: /Close Ticket/ })).toHaveCount(0);
  } finally {
    await fh.dispose();
  }
});
