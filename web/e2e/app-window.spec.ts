import { expect, test } from "@playwright/test";
import { Fh } from "./fh";
import { tempRepo } from "./repo";

// What the UI does in fh's own window (the macOS app, ADR 0011). Chromium
// stands in for the window: the tests do to the page what the app does to
// its window (internal/desktop).

test("in fh's own window the Turn on notifications button does not show", async ({ page }) => {
  // A browser that has not been asked yet, whatever this Chromium says.
  await page.addInitScript(() => {
    class FakeNotification {
      static permission = "default";
      static requestPermission = async () => "default";
    }
    (window as unknown as { Notification: unknown }).Notification = FakeNotification;
  });
  const fh = await Fh.start({});
  try {
    await page.goto(fh.launchURL);
    await expect(page.locator("[data-connection]")).toHaveAttribute("data-connection", "open");
    const button = page.getByRole("button", { name: "Turn on notifications" });
    await expect(button).toBeVisible(); // a browser tab offers it

    // The app marks its window after the page has loaded.
    await page.evaluate(() => {
      window.fhWindow = true;
      window.dispatchEvent(new Event("fh:window"));
    });

    await expect(button).toBeHidden();
  } finally {
    await fh.dispose();
  }
});

test("a click on the app's Notification opens its Session", async ({ page }) => {
  const fh = await Fh.start({ agentScript: { default: [{ say: "done" }] } });
  try {
    await page.goto(fh.launchURL);
    await expect(page.locator("[data-connection]")).toHaveAttribute("data-connection", "open");
    const projects = page.getByRole("region", { name: "Projects" });
    await projects.getByRole("button", { name: "+ Add Project" }).click();
    await projects.getByLabel("Path to a git repository").fill(tempRepo("shop"));
    await projects.getByRole("button", { name: "Add", exact: true }).click();
    await expect(projects).toContainText("main tree");
    await page.getByRole("button", { name: "+ New Session" }).click();
    const form = page.getByRole("form", { name: "New Session" });
    await form.getByRole("radio", { name: /main/ }).check();
    await form.getByRole("button", { name: "Start Session" }).click();
    const session = page.getByRole("region", { name: /^Session / });
    await expect(session).toBeVisible();
    // Look elsewhere: the Sessions view now holds the New Session dialog, not
    // the Session, and another view is in front.
    await page.getByRole("button", { name: "+ New Session" }).click();
    await expect(session).toBeHidden();
    await page.getByRole("tab", { name: /Inbox/ }).click();
    const id = await page.evaluate(async () => {
      const state = (await (await fetch("/api/state")).json()) as { sessions: { id: string }[] };
      return state.sessions[0].id;
    });

    // The app sends this to its window when the user clicks a Notification.
    await page.evaluate(
      (id) => window.dispatchEvent(new CustomEvent("fh:open-session", { detail: id })),
      id,
    );

    await expect(session).toBeVisible();
  } finally {
    await fh.dispose();
  }
});
