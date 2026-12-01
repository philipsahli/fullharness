import { test, expect, type Page } from "@playwright/test";
import { Fh } from "./fh";
import { FakeReleases } from "./releases";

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
