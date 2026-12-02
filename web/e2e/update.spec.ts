import { test, expect, type Page } from "@playwright/test";
import { mkdtempSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";
import { Fh } from "./fh";
import { FakeReleases } from "./releases";
import { tempRepo } from "./repo";

// The Update notice (#390): a banner when fh's Release channel has a newer
// release. The fh here is bin/fh-beta, stamped 0.3.0-beta.2, and it asks a
// Releases server on 127.0.0.1 that lists v0.3.0: the normal release a beta
// fh updates to.

async function open(page: Page, fh: Fh) {
  await page.goto(fh.launchURL);
  await expect(page.locator("[data-connection]")).toHaveAttribute("data-connection", "open");
}

const banner = (page: Page) => page.getByRole("status", { name: "Update notice" });

test("the banner names the newer release, and Dismiss hides it until fh starts again", async ({
  page,
}) => {
  const releases = await FakeReleases.start(["v0.3.0", "v0.3.0-beta.2", "v0.2.2"]);
  const fh = await Fh.start({ beta: true, releasesURL: releases.url });
  try {
    await open(page, fh);
    await expect(banner(page)).toContainText("Update to v0.3.0");

    await banner(page).getByRole("button", { name: "Dismiss" }).click();
    await expect(banner(page)).toHaveCount(0);
    // Hidden in fh, not in this tab alone: a reload does not bring it back.
    await page.reload();
    await expect(page.locator("[data-connection]")).toHaveAttribute("data-connection", "open");
    await expect(page.getByLabel("fh version")).toBeVisible();
    await expect(banner(page)).toHaveCount(0);

    await fh.restart();
    await open(page, fh);
    await expect(banner(page)).toContainText("Update to v0.3.0");
  } finally {
    await fh.dispose();
    await releases.stop();
  }
});

test("Skip this version hides the banner for good", async ({ page }) => {
  const releases = await FakeReleases.start(["v0.3.0"]);
  const fh = await Fh.start({ beta: true, releasesURL: releases.url });
  try {
    await open(page, fh);
    await expect(banner(page)).toContainText("Update to v0.3.0");

    await banner(page).getByRole("button", { name: "Skip this version" }).click();
    await expect(banner(page)).toHaveCount(0);

    const before = releases.requests;
    await fh.restart();
    // fh has asked again and got the same release.
    await expect.poll(() => releases.requests).toBeGreaterThan(before);
    await open(page, fh);
    await expect(page.getByLabel("fh version")).toBeVisible();
    await expect(banner(page)).toHaveCount(0);
  } finally {
    await fh.dispose();
    await releases.stop();
  }
});

test("a second tab loses the banner when the first one dismisses it", async ({ page, context }) => {
  const releases = await FakeReleases.start(["v0.3.0"]);
  const fh = await Fh.start({ beta: true, releasesURL: releases.url });
  try {
    await open(page, fh);
    const second = await context.newPage();
    await second.goto(fh.origin);
    await expect(banner(second)).toContainText("Update to v0.3.0");

    await banner(page).getByRole("button", { name: "Dismiss" }).click();

    await expect(banner(second)).toHaveCount(0);
  } finally {
    await fh.dispose();
    await releases.stop();
  }
});

// The update button (#391). brew here is the fake on fh's PATH (fh.ts): no
// test runs the real Homebrew. This fh was started from a terminal, so
// nobody starts it again after the upgrade: it says that the release is
// installed. The macOS app restarts instead (internal/desktop).

test("with nothing running, Update runs brew on one click; a failed upgrade shows brew's output", async ({
  page,
}) => {
  const releases = await FakeReleases.start(["v0.3.0"]);
  const fh = await Fh.start({ beta: true, releasesURL: releases.url, brew: true });
  try {
    fh.brewFails(1, "==> Upgrading 1 outdated package\nError: Download failed: fh_0.3.0.dmg\n");
    await open(page, fh);
    await expect(banner(page)).toContainText("Update to v0.3.0");

    await banner(page).getByRole("button", { name: "Update", exact: true }).click();

    // No dialog: nothing runs. brew failed, and fh still runs.
    await expect(banner(page)).toContainText("Update to v0.3.0 failed");
    await expect(page.getByRole("dialog")).toHaveCount(0);
    const output = banner(page).getByRole("group", { name: "Homebrew's output" });
    await expect(output).toContainText("==> Upgrading 1 outdated package");
    await expect(output).toContainText("Error: Download failed: fh_0.3.0.dmg");
    // What to do: the command to run by hand. fh is the beta here, so the
    // cask is fh@beta.
    await expect(banner(page)).toContainText("brew upgrade --cask fh@beta");
    expect(fh.brewCalls()).toContain("upgrade --cask fh@beta");
    await expect(page.locator("[data-connection]")).toHaveAttribute("data-connection", "open");

    fh.brewSucceeds();
    await banner(page).getByRole("button", { name: "Try again" }).click();

    await expect(banner(page)).toContainText("v0.3.0 is installed");
    await expect(banner(page)).toContainText("Quit fh and start it again");
    expect(fh.brewCalls().filter((c) => c.startsWith("upgrade"))).toHaveLength(2);
  } finally {
    await fh.dispose();
    await releases.stop();
  }
});

test("with a Session running, Update lists it and offers Update now, Update when nothing runs and Cancel", async ({
  page,
}) => {
  const gate = path.join(mkdtempSync(path.join(tmpdir(), "fh-e2e-gate-")), "gate");
  const releases = await FakeReleases.start(["v0.3.0"]);
  const fh = await Fh.start({
    beta: true,
    releasesURL: releases.url,
    brew: true,
    agentScript: { default: [{ waitFile: gate }, { say: "Done." }] },
  });
  try {
    await open(page, fh);
    const projects = page.getByRole("region", { name: "Projects" });
    await projects.getByRole("button", { name: "+ Add Project" }).click();
    await projects.getByLabel("Path to a git repository").fill(tempRepo("shop"));
    await projects.getByRole("button", { name: "Add", exact: true }).click();
    await expect(projects).toContainText("main tree");
    await page.getByRole("button", { name: "+ New Session" }).click();
    const form = page.getByRole("form", { name: "New Session" });
    await form.getByRole("radio", { name: /main/ }).check();
    await form.getByLabel("Starting prompt (optional)").fill("work");
    await form.getByRole("button", { name: "Start Session" }).click();
    const conversation = page.getByRole("region", { name: /^Session / });
    await expect(conversation.locator(".mhead .state")).toHaveText("Working");

    const update = banner(page).getByRole("button", { name: "Update", exact: true });
    const dialog = page.getByRole("dialog", { name: "Update to v0.3.0?" });

    await update.click();
    await expect(dialog).toContainText("Updating restarts fh and stops 1 Session.");
    const row = dialog.getByRole("listitem");
    await expect(row).toHaveCount(1);
    await expect(row).toContainText("shop");
    await expect(row).toContainText("Working");
    await expect(dialog.getByRole("button", { name: "Update now" })).toBeVisible();
    // Enter picks the way that stops nothing.
    await expect(dialog.getByRole("button", { name: "Update when nothing runs" })).toBeFocused();

    await dialog.getByRole("button", { name: "Cancel" }).click();
    await expect(dialog).toHaveCount(0);
    await expect(banner(page)).toContainText("Update to v0.3.0 is available");

    // Update when nothing runs: the banner says that fh waits, and Cancel ends it.
    await update.click();
    await expect(dialog.getByRole("button", { name: "Update when nothing runs" })).toBeFocused();
    await page.keyboard.press("Enter");
    await expect(dialog).toHaveCount(0);
    await expect(banner(page)).toContainText("Update to v0.3.0 starts when nothing runs");
    await expect(banner(page).getByRole("button", { name: "Skip this version" })).toHaveCount(0);
    await banner(page).getByRole("button", { name: "Cancel" }).click();
    await expect(banner(page)).toContainText("Update to v0.3.0 is available");

    // Again, and this time the Session ends its turn: fh updates.
    await update.click();
    await dialog.getByRole("button", { name: "Update when nothing runs" }).click();
    await expect(banner(page)).toContainText("starts when nothing runs");
    expect(fh.brewCalls().filter((c) => c.startsWith("upgrade"))).toEqual([]);
    await expect(conversation.locator(".mhead .state")).toHaveText("Working");
    writeFileSync(gate, "");

    await expect(banner(page)).toContainText("v0.3.0 is installed");
    expect(fh.brewCalls().filter((c) => c.startsWith("upgrade"))).toEqual([
      "upgrade --cask fh@beta",
    ]);
  } finally {
    await fh.dispose();
    await releases.stop();
  }
});

test("Update now updates while the Session still works", async ({ page }) => {
  const gate = path.join(mkdtempSync(path.join(tmpdir(), "fh-e2e-gate-")), "gate");
  const releases = await FakeReleases.start(["v0.3.0"]);
  const fh = await Fh.start({
    beta: true,
    releasesURL: releases.url,
    brew: true,
    agentScript: { default: [{ waitFile: gate }] },
  });
  try {
    await open(page, fh);
    const projects = page.getByRole("region", { name: "Projects" });
    await projects.getByRole("button", { name: "+ Add Project" }).click();
    await projects.getByLabel("Path to a git repository").fill(tempRepo("shop"));
    await projects.getByRole("button", { name: "Add", exact: true }).click();
    await expect(projects).toContainText("main tree");
    await page.getByRole("button", { name: "+ New Session" }).click();
    const form = page.getByRole("form", { name: "New Session" });
    await form.getByRole("radio", { name: /main/ }).check();
    await form.getByLabel("Starting prompt (optional)").fill("work");
    await form.getByRole("button", { name: "Start Session" }).click();
    const conversation = page.getByRole("region", { name: /^Session / });
    await expect(conversation.locator(".mhead .state")).toHaveText("Working");

    await banner(page).getByRole("button", { name: "Update", exact: true }).click();
    await page
      .getByRole("dialog", { name: "Update to v0.3.0?" })
      .getByRole("button", { name: "Update now" })
      .click();

    await expect(banner(page)).toContainText("v0.3.0 is installed");
    expect(fh.brewCalls()).toContain("upgrade --cask fh@beta");
  } finally {
    await fh.dispose();
    await releases.stop();
  }
});

// brew exits 0 and installs nothing when its tap does not list the release
// yet. fh reads the installed version and does not pretend it updated.
test("an upgrade that installed nothing says Homebrew does not have the release yet", async ({
  page,
}) => {
  const releases = await FakeReleases.start(["v0.3.0"]);
  const fh = await Fh.start({ beta: true, releasesURL: releases.url, brew: true });
  try {
    fh.brewInstalls("");
    await open(page, fh);

    await banner(page).getByRole("button", { name: "Update", exact: true }).click();

    await expect(banner(page)).toContainText("Homebrew does not have v0.3.0 yet");
    expect(fh.brewCalls()).toContain("list --cask --versions fh@beta");
    await expect(page.locator("[data-connection]")).toHaveAttribute("data-connection", "open");

    fh.brewInstalls("0.3.0");
    await banner(page).getByRole("button", { name: "Try again" }).click();
    await expect(banner(page)).toContainText("v0.3.0 is installed");
  } finally {
    await fh.dispose();
    await releases.stop();
  }
});

// While brew runs, the restart is a moment away, so fh takes no new work
// and says why where it says why for any refused command.
test("while brew runs, a new message and a new Session are refused with the reason", async ({
  page,
}) => {
  const releases = await FakeReleases.start(["v0.3.0"]);
  const fh = await Fh.start({
    beta: true,
    releasesURL: releases.url,
    brew: true,
    agentScript: { default: [{ say: "Done." }] },
  });
  const release = fh.brewHold();
  try {
    fh.brewFails(1, "Error: no network\n");
    await open(page, fh);
    const projects = page.getByRole("region", { name: "Projects" });
    await projects.getByRole("button", { name: "+ Add Project" }).click();
    await projects.getByLabel("Path to a git repository").fill(tempRepo("shop"));
    await projects.getByRole("button", { name: "Add", exact: true }).click();
    await expect(projects).toContainText("main tree");
    await page.getByRole("button", { name: "+ New Session" }).click();
    const form = page.getByRole("form", { name: "New Session" });
    await form.getByRole("radio", { name: /main/ }).check();
    await form.getByRole("button", { name: "Start Session" }).click();
    const conversation = page.getByRole("region", { name: /^Session / });
    await expect(conversation.locator(".mhead .state")).toHaveText("Idle");

    await banner(page).getByRole("button", { name: "Update", exact: true }).click();
    await expect(banner(page)).toContainText("Updating to v0.3.0");

    const why = "fh is updating and restarts in a moment";
    await conversation.getByRole("textbox").fill("one more thing");
    await conversation.getByRole("textbox").press("Enter");
    await expect(conversation).toContainText(why);
    await expect(conversation.locator(".mhead .state")).toHaveText("Idle");

    await page.getByRole("button", { name: "+ New Session" }).click();
    await form.getByLabel("New branch name").fill("second");
    await form.getByRole("button", { name: "Start Session" }).click();
    await expect(form).toContainText(why);

    // The upgrade fails, and fh takes the message.
    release();
    await expect(banner(page)).toContainText("Update to v0.3.0 failed");
  } finally {
    release();
    await fh.dispose();
    await releases.stop();
  }
});

// The fake brew knows no fh: the user took the DMG, or has no Homebrew.
test("an fh that Homebrew did not install gets a link to the DMG", async ({ page }) => {
  const releases = await FakeReleases.start(["v0.3.0"]);
  const fh = await Fh.start({ beta: true, releasesURL: releases.url });
  try {
    await open(page, fh);
    await expect(banner(page)).toContainText("Update to v0.3.0");

    const link = banner(page).getByRole("link", { name: "Download" });
    await expect(link).toHaveAttribute(
      "href",
      "https://github.com/philipsahli/fullharness/releases/download/v0.3.0/fh_0.3.0.dmg",
    );
    await expect(link).toHaveAttribute("target", "_blank");
    await expect(banner(page).getByRole("button", { name: "Update", exact: true })).toHaveCount(0);
  } finally {
    await fh.dispose();
    await releases.stop();
  }
});

// Every other e2e test starts fh with update_check = false (fh.ts), so a
// bin/fh built on a release tag asks nobody either.
test("fh with the update check off shows no banner", async ({ page }) => {
  const fh = await Fh.start({ beta: true });
  try {
    await open(page, fh);
    await expect(page.getByLabel("fh version")).toBeVisible();
    await expect(banner(page)).toHaveCount(0);
  } finally {
    await fh.dispose();
  }
});
