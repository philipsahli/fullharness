import { execFileSync } from "node:child_process";
import path from "node:path";
import { test, expect } from "@playwright/test";
import { Fh, betaVersion } from "./fh";

// The rail's last line names the fh that runs (#389). `make build` stamps the
// binary from git, so the test asks the binary itself what it is and expects
// the page to say the same. A build that nothing stamped would say "dev" in
// both places, which the second check rules out.
test("the rail shows the version that fh --version prints", async ({ page }) => {
  const binary = path.resolve(import.meta.dirname, "../../bin/fh");
  const printed = execFileSync(binary, ["--version"], { encoding: "utf8" }).trim();
  expect(printed).toMatch(/^fh \S+$/);
  expect(printed, "make build stamps the version from git").not.toBe("fh dev");

  const fh = await Fh.start();
  try {
    await page.goto(fh.launchURL);
    await expect(page.locator("[data-connection]")).toHaveAttribute("data-connection", "open");
    // Not toHaveText: on a beta tag the line also holds the beta tag.
    await expect(page.getByLabel("fh version")).toContainText(printed);
  } finally {
    await fh.dispose();
  }
});

// A release with a prerelease suffix is on the beta Release channel, and the
// rail says so. bin/fh-beta is fh stamped as one (make e2e-bins).
test("the rail names the beta Release channel", async ({ page }) => {
  const fh = await Fh.start({ beta: true });
  try {
    await page.goto(fh.launchURL);
    const version = page.getByLabel("fh version");
    await expect(version).toContainText(`fh ${betaVersion}`);
    await expect(version.locator(".tag")).toHaveText("beta");
  } finally {
    await fh.dispose();
  }
});
