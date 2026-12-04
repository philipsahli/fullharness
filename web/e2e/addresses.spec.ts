import { expect, test, type Page } from "@playwright/test";
import { Fh } from "./fh";
import { fakeGhPath, type GhPR } from "./gh";
import { tempRepo, withOrigin } from "./repo";

// Every screen has an Address (#497, ADR 0023): the header tabs, a
// Session, the Board of a Project and a Feature change the address bar, so
// Back, Forward and reload work. Dialogs have none.

const path = (page: Page) => {
  const u = new URL(page.url());
  return u.pathname + u.search;
};

// addProject adds repo and waits until the rail lists count Projects.
async function addProject(page: Page, repo: string, count = 1) {
  const projects = page.getByRole("region", { name: "Projects" });
  await projects.getByRole("button", { name: "+ Add Project" }).click();
  await projects.getByLabel("Path to a git repository").fill(repo);
  await projects.getByRole("button", { name: "Add", exact: true }).click();
  await expect(projects.getByText("main tree")).toHaveCount(count);
}

async function startSession(page: Page): Promise<string> {
  await page.getByRole("button", { name: "+ New Session" }).click();
  const form = page.getByRole("form", { name: "New Session" });
  await form.getByRole("radio", { name: /main/ }).check();
  await form.getByRole("button", { name: "Start Session" }).click();
  await expect(page.getByRole("region", { name: /^Session / })).toBeVisible();
  await expect.poll(() => path(page)).toMatch(/^\/sessions\/[a-z0-9]+$/);
  return path(page);
}

const tab = (page: Page, name: string) => page.getByRole("tab", { name });

test("each tab has an Address: Back returns to the tab before, reload stays", async ({ page }) => {
  const fh = await Fh.start({ ghPRs: [] });
  try {
    await page.goto(fh.launchURL);
    await expect(page.locator("[data-connection]")).toHaveAttribute("data-connection", "open");

    await tab(page, "Roadmap").click();
    expect(path(page)).toBe("/roadmap");
    await tab(page, "Inbox").click();
    expect(path(page)).toBe("/inbox");
    // A second click on the shown tab adds no history entry.
    await tab(page, "Inbox").click();

    await page.goBack();
    expect(path(page)).toBe("/roadmap");
    await expect(tab(page, "Roadmap")).toHaveAttribute("aria-selected", "true");
    await page.goForward();
    await expect(tab(page, "Inbox")).toHaveAttribute("aria-selected", "true");

    // The arrow keys move through the tabs as clicks do.
    await tab(page, "Inbox").focus();
    await page.keyboard.press("ArrowLeft");
    expect(path(page)).toBe("/loop");

    await page.reload();
    await expect(tab(page, "Loop")).toHaveAttribute("aria-selected", "true");
    expect(path(page)).toBe("/loop");
    await page.goBack();
    await expect(tab(page, "Inbox")).toHaveAttribute("aria-selected", "true");
  } finally {
    await fh.dispose();
  }
});

test("a Session has an Address that survives a reload; once closed, it says so", async ({
  page,
}) => {
  const fh = await Fh.start({ ghPRs: [], agentScript: { default: [{ say: "hello" }] } });
  try {
    await page.goto(fh.launchURL);
    await addProject(page, tempRepo("shop"));
    const address = await startSession(page);
    const conversation = page.getByRole("region", { name: /^Session / });
    const title = await conversation.getAttribute("aria-label");

    await page.reload();
    await expect(page.getByRole("region", { name: title! })).toBeVisible();
    expect(path(page)).toBe(address);

    // Another tab returns to it through Sessions.
    await tab(page, "Inbox").click();
    await tab(page, "Sessions").click();
    expect(path(page)).toBe(address);

    // The Confirm dialog has no Address.
    await conversation.getByRole("button", { name: "Close" }).click();
    const confirm = page.getByRole("dialog", { name: /^Close “.+”\?$/ });
    await expect(confirm).toBeVisible();
    expect(path(page)).toBe(address);
    await confirm.getByRole("button", { name: "Close Session" }).click();

    const missing = page.getByRole("status", { name: "Not found" });
    await expect(missing).toContainText("No such Session");
    expect(path(page)).toBe(address);
    await missing.getByRole("link", { name: "All Sessions" }).click();
    expect(path(page)).toBe("/sessions");
    await expect(missing).toHaveCount(0);
  } finally {
    await fh.dispose();
  }
});

test("a Switcher pick of a Ticket has an Address; the Switcher has none", async ({ page }) => {
  const PATH = fakeGhPath([
    { number: 10, title: "Login", labels: ["ready-for-agent"], subIssues: [11, 12] },
    { number: 11, title: "Shop login form", labels: ["ready-for-agent"], parent: 10 },
    { number: 12, title: "Shop session cookie", labels: ["ready-for-agent"], parent: 10 },
  ]);
  const fh = await Fh.start({ env: { PATH }, agentScript: { default: [{ say: "hello" }] } });
  try {
    await page.goto(fh.launchURL);
    await addProject(page, withOrigin(tempRepo("shop"), "git@github.com:someone/shop.git"));
    const session = await startSession(page);

    // Opening and closing the Switcher leaves the Address alone, and Back
    // does not open it again.
    const dialog = page.getByRole("dialog", { name: "Switcher" });
    await page.keyboard.press("ControlOrMeta+k");
    await expect(dialog).toBeVisible();
    expect(path(page)).toBe(session);
    await page.keyboard.press("Escape");
    await expect(dialog).toBeHidden();

    await page.keyboard.press("ControlOrMeta+k");
    await dialog.getByLabel("Find a Session, Ticket or number").fill("#12");
    await expect(dialog.getByRole("option")).toHaveCount(1);
    await page.keyboard.press("Enter");
    await expect(dialog).toBeHidden();
    expect(path(page)).toBe("/factory/shop/10?ticket=12");
    const detail = page.getByRole("region", { name: "Feature Login" });
    const row = (t: string) => detail.getByRole("listitem").filter({ hasText: t });
    await expect(row("Shop session cookie")).toHaveClass(/sw-flash/);

    // Another Ticket of the Feature already shown replaces the entry.
    await page.keyboard.press("ControlOrMeta+k");
    await dialog.getByLabel("Find a Session, Ticket or number").fill("#11");
    await expect(dialog.getByRole("option")).toHaveCount(1);
    await page.keyboard.press("Enter");
    expect(path(page)).toBe("/factory/shop/10?ticket=11");
    await expect(row("Shop login form")).toHaveClass(/sw-flash/);

    await page.reload();
    await expect(row("Shop login form")).toHaveClass(/sw-flash/);

    await page.goBack();
    expect(path(page)).toBe(session);
    await expect(page.getByRole("region", { name: /^Session / })).toBeVisible();
    await expect(dialog).toHaveCount(0);
  } finally {
    await fh.dispose();
  }
});

test("the Merge dialog has no Address", async ({ page }) => {
  const pr: GhPR = {
    body: "",
    number: 5,
    title: "Login form",
    headRefName: "11-login-form",
    state: "OPEN",
    url: "https://github.com/someone/shop/pull/5",
    headRefOid: "c0ffee5",
    statusCheckRollup: [{ name: "ubuntu", status: "COMPLETED", conclusion: "SUCCESS" }],
  };
  const PATH = fakeGhPath(
    [
      { number: 10, title: "Login", labels: ["ready-for-agent"], subIssues: [11] },
      { number: 11, title: "Login form", labels: ["ready-for-agent"], parent: 10 },
    ],
    { prs: [pr] },
  );
  const fh = await Fh.start({ env: { PATH } });
  try {
    await page.goto(fh.launchURL);
    await addProject(page, withOrigin(tempRepo("shop"), "git@github.com:someone/shop.git"));
    await tab(page, "Software factory").click();
    expect(path(page)).toBe("/factory");
    await page.locator(".column").getByRole("button", { name: /Login/ }).click();
    expect(path(page)).toBe("/factory/shop/10");

    await page
      .getByRole("region", { name: "Feature Login" })
      .getByRole("listitem")
      .filter({ hasText: "Login form" })
      .getByRole("button", { name: "Merge" })
      .click();
    const dialog = page.getByRole("dialog", { name: "Merge PR #5" });
    await expect(dialog).toBeVisible();
    expect(path(page)).toBe("/factory/shop/10");
    await page.keyboard.press("Escape");
    await expect(dialog).toBeHidden();

    // Back closes the Feature, not a dialog.
    await page.goBack();
    expect(path(page)).toBe("/factory");
    await expect(page.getByRole("region", { name: "Feature Login" })).toHaveCount(0);
    await expect(dialog).toHaveCount(0);
  } finally {
    await fh.dispose();
  }
});

test("two Projects with the same folder name get different Addresses", async ({ page }) => {
  const fh = await Fh.start({ ghPRs: [] });
  try {
    const first = tempRepo("shop");
    const second = tempRepo("shop");
    await page.goto(fh.launchURL);
    await addProject(page, first);
    await addProject(page, second, 2);

    await tab(page, "Software factory").click();
    const picker = page.getByRole("region", { name: "Software factory" }).getByLabel("Project");
    await picker.selectOption(first);
    expect(path(page)).toBe("/factory/shop");
    await picker.selectOption(second);
    const secondAddress = path(page);
    expect(secondAddress).toMatch(/^\/factory\/shop-[a-z0-9]{4}$/);

    await page.goto(fh.origin + "/factory/shop");
    await expect(picker).toHaveValue(first);
    await page.goto(fh.origin + secondAddress);
    await expect(picker).toHaveValue(second);

    // An Address naming a Project or Feature fh doesn't have says so.
    const missing = page.getByRole("status", { name: "Not found" });
    await page.goto(fh.origin + "/factory/nothing");
    await expect(missing).toContainText("No such Project");
    await missing.getByRole("link", { name: "Software factory" }).click();
    expect(path(page)).toBe("/factory");
    await expect(picker).toBeVisible();
  } finally {
    await fh.dispose();
  }
});
