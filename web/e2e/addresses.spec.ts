import { test, expect, type Page } from "@playwright/test";
import { mkdtempSync, realpathSync } from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";
import { Fh } from "./fh";
import { fakeGhPath } from "./gh";
import { tempRepo, withOrigin } from "./repo";

// Every screen has an Address (#497, ADR 0023): the address bar shows where
// the user is, so Back, Forward and a reload work, and dialogs leave the
// Address alone.

const address = (page: Page) => {
  const u = new URL(page.url());
  return decodeURIComponent(u.pathname) + u.search;
};

async function open(page: Page, fh: Fh) {
  await page.goto(fh.launchURL);
  await expect(page.locator("[data-connection]")).toHaveAttribute("data-connection", "open");
}

// addProject adds the repo at dir; count is how many Projects fh then has.
async function addProject(page: Page, dir: string, count = 1) {
  const projects = page.getByRole("region", { name: "Projects" });
  await projects.getByRole("button", { name: "+ Add Project" }).click();
  await projects.getByLabel("Path to a git repository").fill(dir);
  await projects.getByRole("button", { name: "Add", exact: true }).click();
  await expect(projects.getByText("main tree")).toHaveCount(count);
}

const tab = (page: Page, name: string) =>
  page.getByRole("tablist", { name: "Views" }).getByRole("tab", { name, exact: false });

test("each tab has an Address: Back returns to the tab before, reload stays", async ({ page }) => {
  const fh = await Fh.start();
  try {
    await open(page, fh);
    await expect(tab(page, "Sessions")).toHaveAttribute("aria-selected", "true");
    expect(address(page)).toBe("/");

    await tab(page, "Roadmap").click();
    await expect.poll(() => address(page)).toBe("/roadmap");
    await tab(page, "Inbox").click();
    await expect.poll(() => address(page)).toBe("/inbox");
    // The arrow keys move between tabs the same way.
    await page.keyboard.press("ArrowLeft");
    await expect(tab(page, "Loop")).toHaveAttribute("aria-selected", "true");
    await expect.poll(() => address(page)).toBe("/loop");

    await page.goBack();
    await expect(tab(page, "Inbox")).toHaveAttribute("aria-selected", "true");
    await page.goBack();
    await expect(tab(page, "Roadmap")).toHaveAttribute("aria-selected", "true");
    await page.goForward();
    await expect(tab(page, "Inbox")).toHaveAttribute("aria-selected", "true");

    await page.reload();
    await expect(page.locator("[data-connection]")).toHaveAttribute("data-connection", "open");
    await expect(tab(page, "Inbox")).toHaveAttribute("aria-selected", "true");
    expect(address(page)).toBe("/inbox");
  } finally {
    await fh.dispose();
  }
});

test("a Session has an Address that survives a reload and, once closed, says so", async ({
  page,
}) => {
  const fh = await Fh.start({ agentScript: { default: [{ say: "hello" }] } });
  try {
    await open(page, fh);
    await addProject(page, tempRepo("shop"));
    await page.getByRole("button", { name: "+ New Session" }).click();
    // The New Session form has no Address of its own.
    expect(address(page)).toBe("/");
    const form = page.getByRole("form", { name: "New Session" });
    await form.getByRole("radio", { name: /main/ }).check();
    await form.getByRole("button", { name: "Start Session" }).click();
    const conversation = page.getByRole("region", { name: /^Session / });
    await expect(conversation.locator(".mhead .state")).toHaveText("Idle");
    await expect.poll(() => address(page)).toMatch(/^\/sessions\/\w+$/);
    const sessionAddress = address(page);

    // Another screen and Back: the same Session.
    await tab(page, "Software factory").click();
    await expect.poll(() => address(page)).toBe("/board/shop");
    await page.goBack();
    await expect(conversation).toBeVisible();
    expect(address(page)).toBe(sessionAddress);

    await page.reload();
    await expect(conversation.locator(".mhead .state")).toHaveText("Idle");
    expect(address(page)).toBe(sessionAddress);

    // Confirm is a dialog: opening and cancelling it keeps the Address and
    // adds no history entry.
    const confirm = page.getByRole("dialog", { name: /^Close “.+”\?$/ });
    await conversation.getByRole("button", { name: "Close" }).click();
    await expect(confirm).toBeVisible();
    expect(address(page)).toBe(sessionAddress);
    await confirm.getByRole("button", { name: "Close Session" }).click();
    await expect(confirm).toHaveCount(0);

    // The closed Session's Address now names nothing.
    const missing = page.getByRole("status").filter({ hasText: "Session not found" });
    await expect(missing).toBeVisible();
    await page.reload();
    await expect(missing).toBeVisible();
    await missing.getByRole("link", { name: "Back to the Session list" }).click();
    await expect.poll(() => address(page)).toBe("/");
    await expect(page.getByText("Start one with + New Session")).toBeVisible();
  } finally {
    await fh.dispose();
  }
});

test("a Switcher pick of a Ticket has an Address; the Switcher itself has none", async ({
  page,
}) => {
  const PATH = fakeGhPath([
    { number: 10, title: "Login", labels: ["ready-for-agent"], subIssues: [11, 12] },
    { number: 11, title: "Shop login form", labels: ["ready-for-agent"], parent: 10 },
    { number: 12, title: "Shop session cookie", labels: ["ready-for-agent"], parent: 10 },
  ]);
  const fh = await Fh.start({ env: { PATH } });
  try {
    await open(page, fh);
    await addProject(page, withOrigin(tempRepo("shop"), "git@github.com:someone/shop.git"));
    await tab(page, "Software factory").click();
    await expect(page.getByRole("button", { name: /^Login/ })).toBeVisible();
    await tab(page, "Roadmap").click();
    await expect.poll(() => address(page)).toBe("/roadmap");

    // Opening and closing the Switcher changes nothing in the history.
    const dialog = page.getByRole("dialog", { name: "Switcher" });
    const search = dialog.getByLabel("Find a Session, Ticket or number");
    await page.keyboard.press("ControlOrMeta+k");
    await expect(dialog).toBeVisible();
    expect(address(page)).toBe("/roadmap");
    await page.keyboard.press("Escape");
    await expect(dialog).toBeHidden();

    await page.keyboard.press("ControlOrMeta+k");
    await search.fill("#12");
    await expect(dialog.getByRole("option")).toHaveCount(1);
    await page.keyboard.press("Enter");
    await expect.poll(() => address(page)).toBe("/board/shop/10?ticket=12");
    const detail = page.getByRole("region", { name: "Feature Login" });
    const row = (title: string) => detail.getByRole("listitem").filter({ hasText: title });
    await expect(row("Shop session cookie")).toHaveClass(/sw-flash/);

    // Another Ticket of the same Feature replaces the entry.
    await page.keyboard.press("ControlOrMeta+k");
    await search.fill("#11");
    await expect(dialog.getByRole("option")).toHaveCount(1);
    await page.keyboard.press("Enter");
    await expect.poll(() => address(page)).toBe("/board/shop/10?ticket=11");
    await expect(row("Shop login form")).toHaveClass(/sw-flash/);
    await expect(row("Shop session cookie")).not.toHaveClass(/sw-flash/);

    await page.reload();
    await expect(row("Shop login form")).toHaveClass(/sw-flash/);

    // Back goes to the screen before the picks, and no dialog comes back.
    await page.goBack();
    await expect(tab(page, "Roadmap")).toHaveAttribute("aria-selected", "true");
    expect(address(page)).toBe("/roadmap");
    await expect(dialog).toBeHidden();

    // The Feature's page leads back to the board, and a Feature that is
    // not on the board says so.
    await page.goForward();
    await expect(detail).toBeVisible();
    await detail.getByRole("button", { name: "← Software factory" }).click();
    await expect.poll(() => address(page)).toBe("/board/shop");
    await expect(detail).toBeHidden();
    await page.goto(new URL("/board/shop/999", page.url()).href);
    const missing = page.getByRole("status").filter({ hasText: "Feature not found" });
    await expect(missing).toContainText("shop has no Feature 999.");
    await missing.getByRole("link", { name: "Back to the board of shop" }).click();
    await expect.poll(() => address(page)).toBe("/board/shop");
    await expect(page.getByRole("button", { name: /^Login/ })).toBeVisible();
  } finally {
    await fh.dispose();
  }
});

test("two Projects with the same folder name get different Addresses", async ({ page }) => {
  const fh = await Fh.start();
  try {
    await open(page, fh);
    const first = tempRepo("shop");
    const second = tempRepo(
      "shop",
      path.join(realpathSync(mkdtempSync(path.join(tmpdir(), "fh-e2e-"))), "b"),
    );
    await addProject(page, first);
    await addProject(page, second, 2);

    const picker = page.getByLabel("Project", { exact: true });
    await tab(page, "Software factory").click();
    await picker.selectOption(first);
    await expect.poll(() => address(page)).toBe("/board/shop");
    await picker.selectOption(second);
    await expect.poll(() => address(page)).toMatch(/^\/board\/shop~[0-9a-f]{6}$/);
    const secondAddress = address(page);

    // Each Address leads to its own Project's board, also from a fresh load.
    await page.goto(new URL("/board/shop", page.url()).href);
    await expect(picker).toHaveValue(first);
    await page.goto(new URL(secondAddress, page.url()).href);
    await expect(picker).toHaveValue(second);

    // A Project fh doesn't have says so.
    await page.goto(new URL("/board/nothing-here", page.url()).href);
    const missing = page.getByRole("status").filter({ hasText: "Project not found" });
    await expect(missing).toContainText("fh has no Project named nothing-here.");
    await missing.getByRole("link", { name: "Back to the Software factory" }).click();
    await expect(picker).toBeVisible();
    await expect.poll(() => address(page)).toMatch(/^\/board\/shop/);
  } finally {
    await fh.dispose();
  }
});

test("the Merge dialog has no Address and Back does not reopen it", async ({ page }) => {
  const PATH = fakeGhPath(
    [
      { number: 10, title: "Login", labels: ["ready-for-agent"], subIssues: [11] },
      { number: 11, title: "Login form", labels: ["ready-for-agent"], parent: 10 },
    ],
    {
      prs: [
        {
          body: "",
          number: 5,
          title: "Login form",
          headRefName: "11-login-form",
          state: "OPEN",
          url: "https://github.com/someone/shop/pull/5",
          headRefOid: "c0ffee5",
          statusCheckRollup: [{ name: "ubuntu", status: "COMPLETED", conclusion: "SUCCESS" }],
        },
      ],
    },
  );
  const fh = await Fh.start({ env: { PATH } });
  try {
    await open(page, fh);
    await addProject(page, withOrigin(tempRepo("shop"), "git@github.com:someone/shop.git"));
    await tab(page, "Software factory").click();
    await page.locator(".column").getByRole("button", { name: /Login/ }).click();
    await expect.poll(() => address(page)).toBe("/board/shop/10");

    const dialog = page.getByRole("dialog", { name: "Merge PR #5" });
    const row = page
      .getByRole("region", { name: "Feature Login" })
      .getByRole("listitem")
      .filter({ hasText: "Login form" });
    await row.getByRole("button", { name: "Merge" }).click();
    await expect(dialog).toBeVisible();
    expect(address(page)).toBe("/board/shop/10");
    await page.keyboard.press("Escape");
    await expect(dialog).toBeHidden();

    // Back leaves the Feature for the board; no dialog on the way.
    await page.goBack();
    await expect.poll(() => address(page)).toBe("/board/shop");
    await expect(dialog).toBeHidden();
    await expect(page.getByRole("region", { name: "Feature Login" })).toBeHidden();
  } finally {
    await fh.dispose();
  }
});
