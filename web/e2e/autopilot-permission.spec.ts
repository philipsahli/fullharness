import { mkdtempSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";
import { expect, test } from "@playwright/test";
import { Fh } from "./fh";
import { tempRepoWith, ticket } from "./repo";

// Waiting, not running, while an Autopilot Session asks for permission
// (#561): the badge says what the request asks to run and links to its
// Inbox item; once the user answers, the turn runs on.
//
// Every wait on Autopilot gets 30 s: that only bounds a wait on a busy
// machine (#220), it isn't what the test checks.
const autopilotWait = { timeout: 30_000 };

test("an Autopilot turn asking for permission reads waiting, links to the Inbox item, and runs again after Allow", async ({
  page,
}) => {
  const repo = tempRepoWith("shop", {
    ".scratch/login/spec.md": "# Login\n\n**Roadmap:** now\n\n**Status:** ready-for-agent\n",
    ".scratch/login/issues/01-form.md": ticket("01", "Login form", "None"),
  });
  // The /implement turn asks, then holds on a gate file until the test has
  // seen it running again.
  const gate = path.join(mkdtempSync(path.join(tmpdir(), "fh-gate-")), "gate");
  const fh = await Fh.start({
    ghPRs: [],
    agentScript: {
      default: [
        { permission: { id: "t1", title: "Edit web/src/Board.tsx", kind: "edit" } },
        { waitFile: gate },
        { say: "Opened a PR." },
      ],
    },
    verdict: "asking",
  });
  try {
    await page.goto(fh.launchURL);
    await expect(page.locator("[data-connection]")).toHaveAttribute("data-connection", "open");
    const projects = page.getByRole("region", { name: "Projects" });
    await projects.getByRole("button", { name: "+ Add Project" }).click();
    await projects.getByLabel("Path to a git repository").fill(repo);
    await projects.getByRole("button", { name: "Add", exact: true }).click();
    await expect(projects).toContainText("main tree");
    await projects.getByRole("checkbox", { name: "Autopilot" }).click();

    // The Roadmap card waits on the permission, naming the tool.
    await page.getByRole("tab", { name: "Roadmap" }).click();
    const card = page
      .getByRole("region", { name: "Now", exact: true })
      .getByRole("listitem")
      .filter({ hasText: "Login" });
    const badge = card.getByRole("img", { name: /^Autopilot status/ });
    await expect(badge).toHaveAccessibleName(
      "Autopilot status: Waiting at Permission: allow Edit web/src/Board.tsx",
      autopilotWait,
    );
    await expect(badge).toHaveText(/Waiting · allow Edit web\/src\/Board\.tsx/);
    await expect(card.locator(".ap-live")).toHaveCount(0); // no pulse: nothing runs

    // A click on the badge opens its Inbox item.
    await card.getByRole("link", { name: /Waiting at Permission/ }).click();
    await expect(page).toHaveURL(/\/inbox\?item=/);
    const item = page
      .getByRole("region", { name: "Inbox" })
      .getByRole("group", { name: "Permission: Edit web/src/Board.tsx" });
    await expect(item).toBeVisible();
    await expect(item).toHaveClass(/sw-flash/);

    // Allow: the turn runs on.
    await item.getByRole("button", { name: "Allow", exact: true }).click();
    await page.getByRole("tab", { name: "Roadmap" }).click();
    await expect(badge).toHaveAccessibleName(
      "Autopilot status: Running /implement on #01",
      autopilotWait,
    );
    await expect(card.getByRole("link", { name: /Autopilot status/ })).toHaveCount(0);
    writeFileSync(gate, "");
  } finally {
    await fh.dispose();
  }
});
