import { execFileSync } from "node:child_process";
import { writeFileSync } from "node:fs";
import path from "node:path";
import { expect, test, type Page } from "@playwright/test";
import { Fh } from "./fh";
import { gitEnv, tempRepoWith, ticket } from "./repo";

// Autopilot resumes a Branch with no Session (#563, ADR-0017): a Ticket
// whose branch has commits that are not merged, with no live Session and no
// open PR. The flow graph shows the resume as its own dot. Autopilot
// resumes once per head commit: after a resume that made no progress, the
// Feature is idle and its Roadmap card says why. The fake agent and a fake
// classifier stand in for the Agent.

// A test that sets FH_SCREENSHOTS to a folder also saves the changed
// screens there, for the PR's Screenshot review (AGENTS.md, UI changes).
async function shot(page: Page, name: string) {
  const dir = process.env.FH_SCREENSHOTS;
  if (!dir) return;
  await page.screenshot({ path: path.join(dir, `${name}.png`), animations: "disabled" });
}

// loginRepo is shop with Login in Now and its one Ticket 01, whose branch
// 01-form has a commit and no Worktree: work someone left behind.
function loginRepo(): string {
  const repo = tempRepoWith("shop", {
    ".scratch/login/spec.md": "# Login\n\n**Roadmap:** now\n\n**Status:** ready-for-agent\n",
    ".scratch/login/issues/01-form.md": ticket("01", "Login form", "None"),
  });
  const git = (...args: string[]) => execFileSync("git", args, { cwd: repo, env: gitEnv });
  git("checkout", "-q", "-b", "01-form");
  writeFileSync(path.join(repo, "form.txt"), "half a form\n");
  git("add", "form.txt");
  git("commit", "-q", "-m", "Start the login form");
  git("checkout", "-q", "main");
  return repo;
}

test("Autopilot resumes a branch with no Session, and says why once a resume made no progress", async ({
  page,
}) => {
  const repo = loginRepo();
  const fh = await Fh.start({
    ghPRs: [],
    agentScript: { default: [{ say: "Done." }] },
    verdict: "done",
  });
  // Every wait on Autopilot gets 30 s: that only bounds a wait on a busy
  // machine (#220), it isn't what the test checks.
  const autopilotWait = { timeout: 30_000 };
  try {
    await page.goto(fh.launchURL);
    await expect(page.locator("[data-connection]")).toHaveAttribute("data-connection", "open");
    const projects = page.getByRole("region", { name: "Projects" });
    await projects.getByRole("button", { name: "+ Add Project" }).click();
    await projects.getByLabel("Path to a git repository").fill(repo);
    await projects.getByRole("button", { name: "Add", exact: true }).click();
    await expect(projects).toContainText("main tree");
    await projects.getByRole("checkbox", { name: "Autopilot" }).click();

    // The Autopilot history, drawn as the flow graph, shows the resume.
    await page.getByRole("tab", { name: "Software factory" }).click();
    await page
      .locator(".column")
      .getByRole("button", { name: /^Login/ })
      .click();
    const feature = page.getByRole("region", { name: "Feature Login" });
    const graph = feature.getByRole("group", { name: /^Flow graph of/ });
    const resumed = graph.getByRole("button", { name: /^#01 \/implement \(resume\): passed/ });
    await expect(resumed).toBeVisible(autopilotWait);
    await shot(page, "flow-resume");

    // The user closes the resume's Session. Its turn made no commit, so the
    // head is where the resume started: Autopilot doesn't resume again.
    await resumed.click();
    const conversation = page.getByRole("region", { name: "Session 01-form" });
    await expect(conversation.locator(".mhead .state")).toHaveText("Idle");
    await conversation.getByRole("button", { name: "Close" }).click();
    await page
      .getByRole("dialog", { name: /^Close “.+”\?$/ })
      .getByRole("button", { name: "Close Session" })
      .click();

    await page.getByRole("tab", { name: "Roadmap" }).click();
    const card = page
      .getByRole("region", { name: "Roadmap" })
      .getByRole("region", { name: "Now", exact: true })
      .getByRole("listitem")
      .filter({ hasText: "Login" });
    const badge = card.getByRole("img", { name: /^Autopilot status/ });
    await expect(badge).toHaveAccessibleName("Autopilot status: Idle", autopilotWait);
    await expect(badge).toHaveAccessibleDescription("#01 has a branch but no Session");
    await expect(card.locator(".ap-why")).toHaveText("#01 has a branch but no Session");
    await shot(page, "roadmap-no-session");
  } finally {
    await fh.dispose();
  }
});
