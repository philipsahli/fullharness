import { execFileSync } from "node:child_process";
import path from "node:path";
import { test, expect } from "@playwright/test";
import { Fh } from "./fh";

// The rail's last line names the fh that runs (#389). `make build` stamps the
// binary from git, so the test asks the binary itself what it is and expects
// the page to say the same; a build nothing stamped would say "dev" in both
// places, which the second check rules out.
test("the rail shows the version that fh --version prints", async ({ page }) => {
  const binary = path.resolve(import.meta.dirname, "../../bin/fh");
  const printed = execFileSync(binary, ["--version"], { encoding: "utf8" }).trim();
  expect(printed).toMatch(/^fh \S+$/);
  expect(printed, "make build stamps the version from git").not.toBe("fh dev");

  const fh = await Fh.start();
  try {
    await page.goto(fh.launchURL);
    await expect(page.locator("[data-connection]")).toHaveAttribute("data-connection", "open");
    await expect(page.getByLabel("fh version")).toHaveText(printed);
  } finally {
    await fh.dispose();
  }
});
