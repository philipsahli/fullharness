import { mkdirSync, mkdtempSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";
import { expect, test, type Page } from "@playwright/test";
import { Fh } from "./fh";
import { fakeGhPath } from "./gh";
import { open } from "./reads";
import { tempRepo, withOrigin } from "./repo";
import { threeInNow } from "./screens";

// Autopilot turns at once (#352, ADR 0020): the control beside a Project's
// Autopilot switch, in the Projects rail and on the Feature page, and two
// Features of one Project that run at once.

// A test that sets FH_SCREENSHOTS to a folder also saves the changed
// screens there, light and dark, for the PR's Screenshot review (AGENTS.md,
// UI changes).
async function shot(page: Page, name: string) {
  const dir = process.env.FH_SCREENSHOTS;
  if (!dir) return;
  mkdirSync(dir, { recursive: true });
  for (const colorScheme of ["light", "dark"] as const) {
    await page.emulateMedia({ colorScheme });
    const file = `${name}${colorScheme === "dark" ? "-dark" : ""}.png`;
    await page.screenshot({ path: path.join(dir, file), animations: "disabled" });
  }
  await page.emulateMedia({ colorScheme: null });
}

test("the turns at once show only while Autopilot is on, and a change survives a reload", async ({
  page,
}) => {
  // Nothing is in Now, so no Agent starts.
  const PATH = fakeGhPath([
    { number: 10, title: "Login", labels: ["ready-for-agent", "roadmap:later"] },
  ]);
  const fh = await Fh.start({ env: { PATH }, agentScript: {} });
  try {
    await open(page, fh, withOrigin(tempRepo("shop"), "git@github.com:someone/shop.git"));
    const projects = page.getByRole("region", { name: "Projects" });
    const control = projects.getByRole("combobox", { name: "Autopilot turns at once for shop" });
    const autopilot = projects.getByRole("checkbox", { name: "Autopilot" });
    await expect(projects.locator(".apline small")).toHaveText("GitHub");
    await expect(control).toHaveCount(0);

    await autopilot.click();
    await expect(control).toHaveValue("2");
    await expect(control.getByRole("option")).toHaveText([
      "1 at once",
      "2 at once",
      "3 at once",
      "4 at once",
    ]);
    await control.selectOption("3");
    await expect(control).toHaveValue("3");
    await page.reload();
    await expect(control).toHaveValue("3");

    // Another Agent, and off and on again, keep the 3.
    await projects.getByRole("combobox", { name: "Autopilot Agent" }).selectOption("copilot");
    await expect(projects.getByRole("combobox", { name: "Autopilot Agent" })).toHaveValue(
      "copilot",
    );
    await autopilot.click();
    await expect(control).toHaveCount(0);
    await autopilot.click();
    await expect(control).toHaveValue("3");

    // Outside Now the Feature page shows no Autopilot badge, so its switch
    // line names Autopilot itself.
    await page.getByRole("tab", { name: "Roadmap" }).click();
    await page
      .getByRole("listitem")
      .filter({ hasText: "Login" })
      .getByRole("button", { name: "Open" })
      .click();
    const line = page.getByRole("group", { name: "Autopilot for shop" });
    await expect(line).toContainText("Autopilot on for shop");
    await line.getByRole("button", { name: "Turn off" }).click();
    await expect(line).toContainText("Autopilot off for shop");
  } finally {
    await fh.dispose();
  }
});

test("two Roadmap cards in Now run at once, and the Feature page sets the same turns at once", async ({
  page,
}) => {
  const PATH = fakeGhPath(threeInNow);
  const gate = path.join(mkdtempSync(path.join(tmpdir(), "fh-gate-")), "gate");
  const tool = { id: "t1", title: "Edit web/src/Board.tsx", kind: "edit", status: "in_progress" };
  const fh = await Fh.start({
    env: { PATH },
    agentScript: { default: [{ tool }, { waitFile: gate }, { say: "Which one?" }] },
    verdict: "asking",
  });
  try {
    await open(page, fh, withOrigin(tempRepo("shop"), "git@github.com:someone/shop.git"));
    const projects = page.getByRole("region", { name: "Projects" });
    await projects.getByRole("checkbox", { name: "Autopilot" }).click();
    await page.getByRole("tab", { name: "Roadmap" }).click();
    const card = (title: string) =>
      page
        .getByRole("region", { name: "Now", exact: true })
        .getByRole("listitem")
        .filter({ hasText: title });
    const badge = (title: string) => card(title).getByRole("img", { name: /^Autopilot status/ });
    await expect(badge("Login")).toHaveAccessibleName(
      "Autopilot status: Running /implement on #11",
    );
    await expect(badge("Search")).toHaveAccessibleName(
      "Autopilot status: Running /implement on #21",
    );
    await expect(card("Login").locator(".ap-live")).toHaveText("Edit web/src/Board.tsx");
    await expect(card("Search").locator(".ap-live")).toHaveText("Edit web/src/Board.tsx");
    await expect(badge("Audit")).toHaveAccessibleName("Autopilot status: Idle");
    await expect(card("Audit").locator(".ap-why")).toHaveText("Project busy with #10, #20");
    await shot(page, "app-roadmap-two-running");
    await badge("Audit").hover();
    await expect(card("Audit").getByRole("tooltip")).toBeVisible();
    await shot(page, "app-roadmap-busy-tooltip");

    // The Feature page's control is the rail's: raising it starts Audit.
    await card("Audit").getByRole("button", { name: "Open" }).click();
    const feature = page.getByRole("region", { name: "Feature Audit" });
    const line = feature.getByRole("group", { name: "Autopilot for shop" });
    const control = line.getByRole("combobox", { name: "Autopilot turns at once for shop" });
    await expect(line).toContainText("On for shop");
    await expect(control).toHaveValue("2");
    await expect(feature.getByRole("group", { name: /^Flow graph of Audit/ })).toBeVisible();
    await shot(page, "app-feature-switch-line");
    await control.selectOption("3");
    await expect(feature.getByRole("img", { name: /^Autopilot status/ })).toHaveAccessibleName(
      "Autopilot status: Running /implement on #31",
    );
    const inRail = projects.getByRole("combobox", { name: "Autopilot turns at once for shop" });
    await expect(inRail).toHaveValue("3");

    // The switch there is the rail's too.
    await line.getByRole("button", { name: "Turn off" }).click();
    await expect(line).toContainText("Off for shop");
    await expect(control).toHaveCount(0);
    await expect(projects.getByRole("checkbox", { name: "Autopilot" })).not.toBeChecked();
    await line.getByRole("button", { name: "Turn on" }).click();
    await expect(control).toHaveValue("3");
    writeFileSync(gate, "");
  } finally {
    await fh.dispose();
  }
});

test("the Projects rail draws the switch line of Projects with Autopilot on and off", async ({
  page,
}) => {
  const fh = await Fh.start({ env: { PATH: fakeGhPath([]) }, agentScript: {} });
  try {
    await open(
      page,
      fh,
      withOrigin(tempRepo("shop"), "git@github.com:someone/shop.git"),
      withOrigin(tempRepo("notes"), "git@github.com:someone/notes.git"),
      tempRepo("scripts"),
    );
    const projects = page.getByRole("region", { name: "Projects" });
    await projects.getByRole("checkbox", { name: "Autopilot" }).first().click();
    const control = projects.getByRole("combobox", { name: "Autopilot turns at once for shop" });
    await expect(control).toHaveValue("2");
    await expect(projects.locator(".apline small")).toHaveText(["GitHub", "GitHub", "no tracker"]);
    // The switch, the control and the tracker share one line.
    const middle = async (l: ReturnType<Page["locator"]>) => {
      const b = (await l.boundingBox())!;
      return b.y + b.height / 2;
    };
    const row = projects.locator(".apline").first();
    const at = await middle(row.getByRole("checkbox"));
    expect(Math.abs((await middle(control)) - at)).toBeLessThan(3);
    expect(Math.abs((await middle(row.locator("small"))) - at)).toBeLessThan(3);
    await shot(page, "app-projects-rail");
    await control.focus();
    await shot(page, "app-projects-rail-focus");
  } finally {
    await fh.dispose();
  }
});
