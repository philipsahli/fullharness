import { test, expect, type Page, type WebSocketRoute } from "@playwright/test";
import { mkdtempSync } from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";
import { Fh } from "./fh";
import { tempRepo } from "./repo";

// The Quit warning (#386). In the macOS app, Quit fh and Cmd+Q make fh send a
// "quit-warning" event while Sessions or Autopilot turns run. Only the app
// sends it and only the app has POST /api/quit, so here, against fh from a
// terminal, the test sends the event on the page's event channel and answers
// the quit command itself. The list in the dialog comes from the real fh.

// asFhWindow marks the page as fh's own window, as the app does, and returns
// a way to send it the event and the quit commands the page posted.
async function asFhWindow(page: Page) {
  let channel: WebSocketRoute | undefined;
  await page.routeWebSocket(/\/ws/, (ws) => {
    channel = ws;
    const server = ws.connectToServer();
    server.onMessage((msg) => ws.send(msg));
  });
  const quits: string[] = [];
  // refuse makes the next quit commands fail with this reason.
  const answer = { refuse: undefined as string | undefined };
  await page.route("**/api/quit", (route) => {
    quits.push(route.request().method());
    if (answer.refuse) return route.fulfill({ status: 500, json: { error: answer.refuse } });
    return route.fulfill({ status: 204 });
  });
  await page.addInitScript(() => {
    window.fhWindow = true;
  });
  return {
    quits,
    answer,
    quitFh: () => channel!.send(JSON.stringify({ type: "quit-warning" })),
  };
}

test("Quit fh lists the running Sessions and quits only on Quit", async ({ page }) => {
  // The turn never ends: the gate file is never written.
  const gate = path.join(mkdtempSync(path.join(tmpdir(), "fh-e2e-gate-")), "gate");
  const fh = await Fh.start({ agentScript: { default: [{ waitFile: gate }] } });
  try {
    const app = await asFhWindow(page);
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
    await form.getByLabel("Starting prompt (optional)").fill("work");
    await form.getByRole("button", { name: "Start Session" }).click();
    const conversation = page.getByRole("region", { name: /^Session / });
    await expect(conversation.locator(".mhead .state")).toHaveText("Working");

    const warning = page.getByRole("dialog", { name: "Quit fh?" });

    app.quitFh();
    await expect(warning).toContainText("Quitting stops 1 Session.");
    const row = warning.getByRole("listitem");
    await expect(row).toHaveCount(1);
    await expect(row).toContainText("main");
    await expect(row).toContainText("shop");
    await expect(row).toContainText("Working");

    // Enter cancels: Cmd+Q then Enter must not stop the Sessions. The
    // dialog is there to stop a quit nobody meant.
    await expect(warning.getByRole("button", { name: "Cancel" })).toBeFocused();
    await page.keyboard.press("Enter");
    await expect(warning).toHaveCount(0);
    expect(app.quits).toEqual([]);
    // fh still runs, and so does the Session.
    await expect(page.locator("[data-connection]")).toHaveAttribute("data-connection", "open");
    await expect(conversation.locator(".mhead .state")).toHaveText("Working");

    app.quitFh();
    await warning.getByRole("button", { name: "Cancel" }).click();
    await expect(warning).toHaveCount(0);
    expect(app.quits).toEqual([]);

    app.quitFh();
    await warning.getByRole("button", { name: "Quit", exact: true }).click();
    await expect(warning).toHaveCount(0);
    await expect.poll(() => app.quits).toEqual(["POST"]);
  } finally {
    await fh.dispose();
  }
});

test("the Quit warning names each Feature whose Autopilot turn runs", async ({ page }) => {
  const fh = await Fh.start();
  try {
    const app = await asFhWindow(page);
    // What fh answers while Autopilot runs /implement on Ticket #11 of
    // Feature #10 (internal/app/running_test.go covers the real answer).
    await page.route("**/api/running", (route) =>
      route.fulfill({
        json: {
          sessions: [
            {
              id: "s1",
              title: "11-form",
              project: "/p/shop",
              projectName: "shop",
              state: "working",
            },
            {
              id: "s2",
              title: "Grill: search",
              project: "/p/docs",
              projectName: "docs",
              state: "waiting",
            },
          ],
          autopilot: [
            {
              project: "/p/shop",
              projectName: "shop",
              feature: "10",
              title: "Login",
              skill: "implement",
              ticket: "11",
            },
          ],
        },
      }),
    );
    await page.goto(fh.launchURL);
    await expect(page.locator("[data-connection]")).toHaveAttribute("data-connection", "open");

    app.quitFh();

    const warning = page.getByRole("dialog", { name: "Quit fh?" });
    await expect(warning).toContainText("Quitting stops 2 Sessions and 1 Autopilot turn.");
    const sessions = warning.getByRole("list", { name: "Sessions" }).getByRole("listitem");
    await expect(sessions).toHaveText([/11-form.*shop.*Working/, /Grill: search.*docs.*Waiting/]);
    const turns = warning.getByRole("list", { name: "Autopilot turns" }).getByRole("listitem");
    await expect(turns).toHaveText([/Login.*shop · #10.*\/implement.*#11/]);
  } finally {
    await fh.dispose();
  }
});

// Every tab gets the event, because fh can't tell its window from a tab. The
// quit was asked of the window, so a tab shows nothing.
test("a browser tab on the app's fh shows no Quit warning", async ({ page }) => {
  const fh = await Fh.start();
  try {
    let channel: WebSocketRoute | undefined;
    await page.routeWebSocket(/\/ws/, (ws) => {
      channel = ws;
      const server = ws.connectToServer();
      server.onMessage((msg) => ws.send(msg));
    });
    const asked: string[] = [];
    page.on("request", (r) => {
      if (/\/api\/(running|quit)$/.test(r.url())) asked.push(r.url());
    });
    await page.goto(fh.launchURL);
    await expect(page.locator("[data-connection]")).toHaveAttribute("data-connection", "open");

    channel!.send(JSON.stringify({ type: "quit-warning" }));
    // Events apply in order, so once this Project shows, the page has
    // handled the event before it.
    channel!.send(
      JSON.stringify({
        type: "projects",
        projects: [{ path: "/p/after", name: "after-the-event", missing: true, worktrees: [] }],
      }),
    );

    await expect(page.getByRole("region", { name: "Projects" })).toContainText("after-the-event");
    await expect(page.getByRole("dialog", { name: "Quit fh?" })).toHaveCount(0);
    expect(asked).toEqual([]);
  } finally {
    await fh.dispose();
  }
});

test("with nothing running any more, the Quit warning quits without asking", async ({ page }) => {
  const fh = await Fh.start();
  try {
    const app = await asFhWindow(page);
    await page.goto(fh.launchURL);
    await expect(page.locator("[data-connection]")).toHaveAttribute("data-connection", "open");

    // The Session that made fh ask ended before the window read the list.
    app.quitFh();

    await expect.poll(() => app.quits).toEqual(["POST"]);
    await expect(page.getByRole("dialog", { name: "Quit fh?" })).toHaveCount(0);
  } finally {
    await fh.dispose();
  }
});

test("a quit that fails says why and can be tried again", async ({ page }) => {
  const fh = await Fh.start();
  try {
    const app = await asFhWindow(page);
    app.answer.refuse = "the app is still starting";
    await page.goto(fh.launchURL);
    await expect(page.locator("[data-connection]")).toHaveAttribute("data-connection", "open");

    app.quitFh();

    const failed = page.getByRole("dialog", { name: "fh could not quit" });
    await expect(failed).toContainText("the app is still starting.");
    app.answer.refuse = undefined;
    await failed.getByRole("button", { name: "Try again" }).click();
    await expect(failed).toHaveCount(0);
    await expect.poll(() => app.quits).toEqual(["POST", "POST"]);
  } finally {
    await fh.dispose();
  }
});
