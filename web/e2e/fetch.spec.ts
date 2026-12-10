import { expect, test } from "@playwright/test";
import { execFileSync } from "node:child_process";
import { Fh } from "./fh";
import { fetchedRepos } from "./repo";
import { open } from "./reads";

// fh fetches each GitHub Project at start and every 5 minutes (#559,
// ADR-0017). The Projects view shows when the last fetch was, and git's
// message when it failed.

test("the Projects view shows the last fetch and git's message for a failed one", async ({
  page,
}) => {
  const { good, broken } = fetchedRepos();
  const fh = await Fh.start({ ghPRs: [] });
  try {
    await open(page, fh, good, broken);
    // fh fetches at start, so the Projects it has then.
    await fh.restart();
    await page.goto(fh.launchURL);
    const projects = page.getByRole("region", { name: "Projects" });
    const shop = projects.locator("li.proj").filter({ hasText: "shop" });
    const tools = projects.locator("li.proj").filter({ hasText: "tools" });

    await expect(shop.locator(".lastfetch time")).toBeVisible();
    const at = await shop.locator(".lastfetch time").getAttribute("datetime");
    expect(Date.now() - Date.parse(at!)).toBeLessThan(5 * 60_000);
    await expect(shop.getByRole("status")).toHaveCount(0);
    await expect(tools.getByRole("status", { name: "Fetch of tools failed" })).toContainText(
      "does not appear to be a git repository",
    );
    await expect(tools.locator(".lastfetch")).toHaveText("Not fetched yet");
    // The failed fetch left tools' refs as they were.
    expect(
      execFileSync("git", ["rev-parse", "origin/main"], { cwd: broken }).toString().trim(),
    ).not.toBe("");
  } finally {
    await fh.dispose();
  }
});
