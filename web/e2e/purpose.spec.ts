import { test, expect } from "@playwright/test";
import { Fh } from "./fh";
import { open } from "./reads";
import { shopRepo, tempRepo } from "./repo";

// A Session has a Purpose (#510, #570): from its Ticket or Idea, shown in
// the Session header, where the user edits it.

// started bounds the wait for a Session's page after Start Session: fh
// creates a Worktree first, which took 5 s on a Mac that ran other checks.
// It only guards against a hang; a passing test goes on at once.
const started = 30_000;

test("a Ticket's Session shows the Ticket as its Purpose; an edit shows in every tab and stays after a restart", async ({
  page,
  context,
}) => {
  const fh = await Fh.start({ agentScript: {} });
  try {
    await open(page, fh, shopRepo());
    await page.getByRole("tab", { name: "Software factory" }).click();
    await page.getByRole("button", { name: /Login/ }).click();
    await page
      .getByRole("region", { name: "Feature Login" })
      .getByRole("button", { name: "Start Session" })
      .click();
    await page
      .getByRole("form", { name: /^Start Session on / })
      .getByRole("button", { name: "Start Session" })
      .click();

    const conversation = page.getByRole("region", { name: "Session 01-form" });
    const purpose = conversation.locator(".mhead .purpose");
    await expect(purpose).toHaveText("PurposeTicket #01: Login form", { timeout: started });
    // Under its Feature's header the row keeps its title.
    const rail = page.getByRole("region", { name: "Sessions" });
    await expect(rail.locator(".srow .t")).toHaveText(["01-form"]);

    // A second tab on the same Session.
    const other = await context.newPage();
    await other.goto(fh.origin);
    await other.getByRole("region", { name: "Sessions" }).locator(".srow").click();
    const otherPurpose = other.locator(".mhead .purpose");
    await expect(otherPurpose).toHaveText("PurposeTicket #01: Login form");

    await purpose.click();
    const field = conversation.getByRole("textbox", { name: "Purpose" });
    await expect(field).toBeFocused();
    await expect(field).toHaveValue("Ticket #01: Login form");
    await field.fill("Make the login form work");
    await conversation.getByRole("button", { name: "Save" }).click();

    await expect(purpose).toHaveText("PurposeMake the login form work");
    await expect(otherPurpose).toHaveText("PurposeMake the login form work");

    // A board read finds the Ticket's title again; the user's edit stays.
    await page.getByRole("tab", { name: "Software factory" }).click();
    await page
      .getByRole("region", { name: "Software factory" })
      .getByRole("button", { name: "Refresh" })
      .click();
    await expect(otherPurpose).toHaveText("PurposeMake the login form work");
    await other.close();

    // A restart is a new launch with a new token.
    await fh.restart();
    await page.goto(fh.launchURL);
    await page.getByRole("region", { name: "Sessions" }).locator(".srow").click();
    await expect(page.locator(".mhead .state")).toContainText("Exited");
    await expect(page.locator(".mhead .purpose")).toHaveText("PurposeMake the login form work");
  } finally {
    await fh.dispose();
  }
});

test("an Idea's Session shows the Idea's name as its Purpose, in the header and on its Loose row", async ({
  page,
}) => {
  const fh = await Fh.start({ agentScript: {} });
  try {
    await open(page, fh, tempRepo("shop"));
    await page.getByRole("tab", { name: "Software factory" }).click();
    await page.getByRole("button", { name: "Grill new idea" }).click();
    const form = page.getByRole("form", { name: "Grill new idea" });
    await form.getByLabel("Idea name").fill("Dark mode");
    await form.getByRole("button", { name: "Start Session" }).click();

    const conversation = page.getByRole("region", { name: "Session idea/dark-mode" });
    await expect(conversation.locator(".mhead .purpose")).toHaveText("PurposeDark mode", {
      timeout: started,
    });
    const loose = page.getByRole("region", { name: "Sessions" }).getByRole("group", {
      name: /^Loose/,
    });
    await expect(loose.locator(".srow .t")).toHaveText(["Dark mode"]);
  } finally {
    await fh.dispose();
  }
});

test("a Session with no Purpose shows a placeholder; typing one names its Loose row", async ({
  page,
}) => {
  const fh = await Fh.start({ agentScript: {} });
  try {
    await open(page, fh, tempRepo("shop"));
    await page.getByRole("button", { name: "+ New Session" }).click();
    const form = page.getByRole("form", { name: "New Session" });
    await form.getByRole("radio", { name: /main/ }).check();
    await form.getByRole("button", { name: "Start Session" }).click();

    const conversation = page.getByRole("region", { name: "Session main" });
    const purpose = conversation.locator(".mhead .purpose");
    const row = page.getByRole("region", { name: "Sessions" }).locator(".srow .t");
    await expect(purpose).toHaveText("PurposeNone yet. Add one…", { timeout: started });
    await expect(row).toHaveText(["main"]);

    // Escape leaves it as it was.
    await purpose.click();
    const field = conversation.getByRole("textbox", { name: "Purpose" });
    await expect(field).toHaveValue("");
    await field.fill("not this");
    await field.press("Escape");
    await expect(purpose).toHaveText("PurposeNone yet. Add one…");

    // Enter saves.
    await purpose.click();
    await field.fill("Tidy the README");
    await field.press("Enter");
    await expect(purpose).toHaveText("PurposeTidy the README");
    await expect(row).toHaveText(["Tidy the README"]);

    // An empty Purpose takes the edit back.
    await purpose.click();
    await field.fill("");
    await field.press("Enter");
    await expect(purpose).toHaveText("PurposeNone yet. Add one…");
    await expect(row).toHaveText(["main"]);
  } finally {
    await fh.dispose();
  }
});
