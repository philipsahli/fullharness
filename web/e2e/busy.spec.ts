import { test, expect } from "@playwright/test";
import { Fh } from "./fh";
import { Reads, open } from "./reads";
import { shopRepo } from "./repo";

// A button whose command takes seconds shows that it runs and takes no
// second click. The tests hold the browser's own POST, so they see the
// button while fh has not answered yet.

test("Start Session and Close spin and are disabled until fh answers", async ({ page }) => {
  const fh = await Fh.start({ ghPRs: [] });
  try {
    await open(page, fh, shopRepo({ roadmap: "now" }));
    const starts = await Reads.of(page, /\/api\/sessions$/);
    const closes = await Reads.of(page, /\/api\/sessions\/[^/]+\/close$/);

    await page.getByRole("button", { name: "+ New Session" }).click();
    const form = page.getByRole("form", { name: "New Session" });
    await form.getByLabel("New branch name").fill("10-busy-button");
    starts.hold();
    await form.getByRole("button", { name: "Start Session" }).click();
    await starts.started(1);

    const starting = form.getByRole("button", { name: "Starting…" });
    await expect(starting).toBeDisabled();
    await expect(starting.locator(".bspin")).toBeVisible();
    await expect(form.getByRole("button", { name: "Cancel" })).toBeDisabled();
    // The form's submit is refused too: Enter in a field sends nothing.
    await form.getByLabel("New branch name").press("Enter");
    starts.release();

    const conversation = page.getByRole("region", { name: /^Session / });
    const close = conversation.getByRole("button", { name: "Close" });
    await expect(close).toBeEnabled();
    expect(starts.urls).toHaveLength(1);

    // fh asks before it closes a live Session only. The fake Agent can be
    // Idle or, on a loaded machine, already Exited: wait until it is one of
    // the two, so the question either comes or does not.
    const state = conversation.locator(".mhead .state");
    await expect(state).toHaveText(/^(Idle|Exited)$/);
    const live = (await state.innerText()) === "Idle";
    closes.hold();
    await close.click();
    if (live) await page.getByRole("dialog").getByRole("button", { name: "Close Session" }).click();
    await closes.started(1);
    const closing = conversation.getByRole("button", { name: "Closing…" });
    await expect(closing).toBeDisabled();
    await expect(closing.locator(".bspin")).toBeVisible();
    closes.release();
    await expect(conversation).toHaveCount(0);
  } finally {
    await fh.dispose();
  }
});

test("Add Project spins until fh has read the repository", async ({ page }) => {
  const fh = await Fh.start({ ghPRs: [] });
  try {
    await page.goto(fh.launchURL);
    await expect(page.locator("[data-connection]")).toHaveAttribute("data-connection", "open");
    const adds = await Reads.of(page, /\/api\/projects$/);
    const projects = page.getByRole("region", { name: "Projects" });
    const repo = shopRepo({ roadmap: "now" });
    await projects.getByRole("button", { name: "+ Add Project" }).click();
    await projects.getByLabel("Path to a git repository").fill(repo);
    adds.hold();
    await projects.getByRole("button", { name: "Add", exact: true }).click();
    await adds.started(1);
    await expect(projects.getByRole("button", { name: "Adding…" })).toBeDisabled();
    await expect(projects.getByRole("button", { name: "Cancel" })).toBeDisabled();
    adds.release();
    await expect(projects).toContainText("main tree");
  } finally {
    await fh.dispose();
  }
});
