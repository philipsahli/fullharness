import { expect, test, type Page } from "@playwright/test";
import { execFileSync } from "node:child_process";
import { writeFileSync } from "node:fs";
import path from "node:path";
import { Fh } from "./fh";
import { gitEnv, tempFolder, tempRepo } from "./repo";

// Remove Worktree in one confirm (#566, #189 brief): on a merged Worktree
// whose Session is Idle, the confirm names the Session, and the one click
// closes it and removes the Worktree.

// mergedSessionWorktree adds repo, starts a Session on a new branch, lands
// one commit on it and merges it into main. It returns the Worktree's row in
// the Projects rail.
async function mergedSessionWorktree(page: Page, fh: Fh, repo: string) {
  await page.goto(fh.launchURL);
  await expect(page.locator("[data-connection]")).toHaveAttribute("data-connection", "open");
  const projects = page.getByRole("region", { name: "Projects" });
  await projects.getByRole("button", { name: "+ Add Project" }).click();
  await projects.getByLabel("Path to a git repository").fill(repo);
  await projects.getByRole("button", { name: "Add", exact: true }).click();
  await expect(projects).toContainText("main tree");
  await page.getByRole("button", { name: "+ New Session" }).click();
  const form = page.getByRole("form", { name: "New Session" });
  await form.getByLabel("New branch name").fill("7-login");
  await form.getByRole("button", { name: "Start Session" }).click();
  await expect(page.getByRole("region", { name: /^Session / }).locator(".mhead .state")).toHaveText(
    "Idle",
  );
  const wt = path.join(path.dirname(repo), path.basename(repo) + ".worktrees", "7-login");
  const git = (cwd: string, ...args: string[]) => execFileSync("git", args, { cwd, env: gitEnv });
  writeFileSync(path.join(wt, "login.txt"), "login\n");
  git(wt, "add", "login.txt");
  git(wt, "commit", "-q", "-m", "Login form");
  git(repo, "merge", "-q", "--ff-only", "7-login");
  return projects.locator(".wt").filter({ hasText: "7-login" });
}

test("Remove on a merged Worktree with an Idle Session takes one confirm that names the Session", async ({
  page,
}) => {
  const fh = await Fh.start({ ghPRs: [], agentScript: {} });
  try {
    const row = await mergedSessionWorktree(page, fh, tempRepo("shop"));
    const remove = row.getByRole("button", { name: /^Remove Worktree .*7-login/ });
    await expect(remove).not.toHaveAttribute("aria-disabled", "true");

    await remove.click();
    const confirm = page.getByRole("dialog", { name: "Remove Worktree?" });
    await expect(confirm).toContainText("Closes the Session 7-login (Idle)");
    await confirm.getByRole("button", { name: "Close Session and remove Worktree" }).click();

    await expect(row).toHaveCount(0);
    await expect(confirm).toHaveCount(0);
    await expect(page.getByText("No Sessions yet.")).toBeVisible();
  } finally {
    await fh.dispose();
  }
});

test("Remove is refused while the Session is Working, and says why", async ({ page }) => {
  const gate = path.join(tempFolder(), "gate");
  const fh = await Fh.start({
    ghPRs: [],
    agentScript: { default: [{ waitFile: gate }] },
  });
  try {
    const row = await mergedSessionWorktree(page, fh, tempRepo("shop"));
    const conversation = page.getByRole("region", { name: /^Session / });
    await conversation.getByLabel("Message").fill("work");
    await conversation.getByRole("button", { name: "Send" }).click();
    await expect(conversation.locator(".mhead .state")).toHaveText("Working");
    const remove = row.getByRole("button", { name: /^Remove Worktree .*7-login/ });
    await expect(remove).toHaveAttribute("aria-disabled", "true");

    // aria-disabled keeps it focusable, so the reason is reachable by a click.
    await remove.click({ force: true });

    await expect(row).toContainText("Can't remove: its Session is working; wait until it is idle");
    await expect(page.getByRole("dialog", { name: "Remove Worktree?" })).toHaveCount(0);
    writeFileSync(gate, "");
  } finally {
    await fh.dispose();
  }
});
