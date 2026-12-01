import { test, expect } from "@playwright/test";
import path from "node:path";
import { Fh } from "./fh";
import { tempRepo, withWorktree } from "./repo";
import { startWithAgentWorktrees } from "./screens";

// ADR 0019, #345: an Agent worktree inside a Session's Worktree shows under
// that Session, collapsed; one outside every Session's Worktree stays in the
// Projects list as an Agent worktree.
test("Agent worktrees inside a Session's Worktree show under it, collapsed", async ({ page }) => {
  const fh = await Fh.start({ agentScript: {} });
  try {
    const repo = tempRepo("shop");
    withWorktree(repo, "elsewhere", path.join(path.dirname(repo), "elsewhere"));
    await page.goto(fh.launchURL);
    await expect(page.locator("[data-connection]")).toHaveAttribute("data-connection", "open");
    await startWithAgentWorktrees(page, repo);

    const sessions = page.getByRole("region", { name: "Sessions" });
    const toggle = sessions.getByRole("button", { name: /2 Agent worktrees/ });
    await expect(toggle).toHaveAttribute("aria-expanded", "false");
    await expect(toggle).toContainText("from Claude Code");
    const list = sessions.getByRole("list", { name: "Agent worktrees of 10-permission-card" });
    await expect(list).toHaveCount(0);

    // The Projects list no longer shows them; the one outside stays.
    const projects = page.getByRole("region", { name: "Projects" });
    await expect(projects).not.toContainText("worktree-agent-a3f19c");
    await expect(projects.locator(".wt").filter({ hasText: "elsewhere" })).toContainText(
      "Agent worktree",
    );

    await toggle.click();
    await expect(toggle).toHaveAttribute("aria-expanded", "true");
    await expect(list.getByRole("listitem")).toHaveCount(2);
    for (const name of ["agent-a3f19c", "agent-7b20e4"]) {
      await expect(list.getByRole("listitem").filter({ hasText: name })).toContainText("read-only");
    }
    await expect(sessions).toContainText(
      "In 10-permission-card/.claude/worktrees. Claude Code made them; fh offers no Start, Stop or Remove.",
    );
    // fh offers nothing to do on them.
    await expect(list.getByRole("button")).toHaveCount(0);

    await toggle.click();
    await expect(list).toHaveCount(0);
  } finally {
    await fh.dispose();
  }
});
