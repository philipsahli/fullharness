import { test, expect, type Page } from "@playwright/test";
import { Fh } from "./fh";
import { tempRepoWith } from "./repo";

// The Software factory and Roadmap tabs show the last read, then update
// (ADR 0015, #272). The tests hold or fail the browser's own reads of
// /api/board and /api/roadmap, so they see what the tab shows while a read
// runs and after one fails.

const boardReads = /\/api\/board\?/;
const roadmapReads = /\/api\/roadmap$/;

// Reads is the browser's requests to one API. While held, a request waits
// for release; while failing, fh's answer is replaced by a 500.
class Reads {
  urls: string[] = [];
  failing = false;
  private held = false;
  private waiting: (() => void)[] = [];

  static async of(page: Page, url: RegExp): Promise<Reads> {
    const reads = new Reads();
    await page.route(url, async (route) => {
      reads.urls.push(route.request().url());
      if (reads.held) await new Promise<void>((go) => reads.waiting.push(go));
      if (reads.failing) await route.fulfill({ status: 500, json: { error: "gh: HTTP 502" } });
      else await route.continue();
    });
    return reads;
  }

  hold() {
    this.held = true;
  }

  release() {
    this.held = false;
    this.waiting.splice(0).forEach((go) => go());
  }

  // started resolves once the browser has sent n requests in all.
  async started(n: number) {
    await expect.poll(() => this.urls.length).toBeGreaterThanOrEqual(n);
  }
}

async function open(page: Page, fh: Fh, ...repos: string[]) {
  await page.goto(fh.launchURL);
  await expect(page.locator("[data-connection]")).toHaveAttribute("data-connection", "open");
  const projects = page.getByRole("region", { name: "Projects" });
  for (const repo of repos) {
    await projects.getByRole("button", { name: "+ Add Project" }).click();
    await projects.getByLabel("Path to a git repository").fill(repo);
    await projects.getByRole("button", { name: "Add", exact: true }).click();
    await expect(projects).toContainText(repo.split("/").pop()!);
  }
}

const shopRepo = () =>
  tempRepoWith("shop", { ".scratch/login/spec.md": "# Login\n\n**Roadmap:** now\n" });
const notesRepo = () =>
  tempRepoWith("notes", { ".scratch/tags/spec.md": "# Tags\n\n**Roadmap:** next\n" });

const tab = (page: Page, name: string) => page.getByRole("tab", { name });

test("the first visit to the Software factory shows the loading state until the board arrives", async ({
  page,
}) => {
  const fh = await Fh.start({ ghPRs: [] });
  try {
    await open(page, fh, shopRepo());
    const reads = await Reads.of(page, boardReads);
    reads.hold();
    await tab(page, "Software factory").click();
    await reads.started(1);

    const board = page.getByRole("region", { name: "Software factory" });
    const loading = board.getByRole("status");
    await expect(loading).toHaveText("Reading the Issue tracker…");
    await expect(board.locator(".column .skel")).toHaveCount(6);
    // Not the empty board: that would say there are no Ideas.
    await expect(board).not.toContainText("No Ideas yet");

    reads.release();
    await expect(board.getByRole("button", { name: /Login/ })).toBeVisible();
    await expect(loading).toHaveCount(0);
    await expect(board.locator(".skel")).toHaveCount(0);
  } finally {
    await fh.dispose();
  }
});

test("coming back to the Software factory shows the last board at once, and Refresh pulses while a read runs", async ({
  page,
}) => {
  const fh = await Fh.start({ ghPRs: [] });
  try {
    await open(page, fh, shopRepo());
    const reads = await Reads.of(page, boardReads);
    await tab(page, "Software factory").click();
    const board = page.getByRole("region", { name: "Software factory" });
    const login = board.getByRole("button", { name: /Login/ });
    const refresh = board.getByRole("button", { name: "Refresh" });
    await expect(login).toBeVisible();
    await expect(refresh).toHaveAttribute("aria-busy", "false");

    // The read that starts on coming back is held, so what shows now is
    // what App kept from the first visit.
    await tab(page, "Sessions").click();
    reads.hold();
    await tab(page, "Software factory").click();
    await reads.started(2);
    await expect(login).toBeVisible();
    await expect(board.getByRole("status")).toHaveCount(0);
    await expect(board.locator(".skel")).toHaveCount(0);
    await expect(refresh).toHaveAttribute("aria-busy", "true");
    reads.release();
    await expect(refresh).toHaveAttribute("aria-busy", "false");

    // Refresh asks for a fresh read and keeps the board until it arrives.
    reads.hold();
    await refresh.click();
    await reads.started(3);
    expect(reads.urls[2]).toMatch(/&refresh=1$/);
    await expect(login).toBeVisible();
    await expect(refresh).toHaveAttribute("aria-busy", "true");
    reads.release();
    await expect(refresh).toHaveAttribute("aria-busy", "false");
    await expect(login).toBeVisible();
  } finally {
    await fh.dispose();
  }
});

test("switching the Project picker from A to B and back shows A's board at once", async ({
  page,
}) => {
  const fh = await Fh.start({ ghPRs: [] });
  try {
    await open(page, fh, shopRepo(), notesRepo());
    const reads = await Reads.of(page, boardReads);
    await tab(page, "Software factory").click();
    const board = page.getByRole("region", { name: "Software factory" });
    const picker = board.getByLabel("Project");
    const login = board.getByRole("button", { name: /Login/ });
    const tags = board.getByRole("button", { name: /Tags/ });
    await picker.selectOption({ label: "shop" });
    await expect(login).toBeVisible();
    await picker.selectOption({ label: "notes" });
    await expect(tags).toBeVisible();
    await expect(login).toHaveCount(0);

    const before = reads.urls.length;
    reads.hold();
    await picker.selectOption({ label: "shop" });
    await reads.started(before + 1);
    await expect(login).toBeVisible();
    await expect(tags).toHaveCount(0);
    await expect(board.getByRole("status")).toHaveCount(0);
    reads.release();
    await expect(board.getByRole("button", { name: "Refresh" })).toHaveAttribute(
      "aria-busy",
      "false",
    );
    await expect(login).toBeVisible();
  } finally {
    await fh.dispose();
  }
});

test("a failed board read keeps the old board and says how old it is", async ({ page }) => {
  const fh = await Fh.start({ ghPRs: [] });
  try {
    // The page's clock, so the test can let three polls pass.
    await page.clock.install();
    await open(page, fh, shopRepo());
    const reads = await Reads.of(page, boardReads);
    await tab(page, "Software factory").click();
    const board = page.getByRole("region", { name: "Software factory" });
    const login = board.getByRole("button", { name: /Login/ });
    await expect(login).toBeVisible();

    // Polls at 1, 2 and 3 min fail; the clock stops before the fourth.
    reads.failing = true;
    await page.clock.runFor(3.5 * 60_000);
    await expect(board).toContainText(
      "Couldn't read the board. Last read 3 min ago. fh tries again in a minute.",
    );
    await expect(login).toBeVisible();
    await expect(board.getByRole("status")).toHaveCount(0);

    // The next good read drops the note.
    reads.failing = false;
    await board.getByRole("button", { name: "Refresh" }).click();
    await expect(board).not.toContainText("Couldn't read the board");
    await expect(login).toBeVisible();
  } finally {
    await fh.dispose();
  }
});

test("a first board read that fails says so, not that it is still reading", async ({ page }) => {
  const fh = await Fh.start({ ghPRs: [] });
  try {
    await open(page, fh, shopRepo());
    const reads = await Reads.of(page, boardReads);
    reads.failing = true;
    await tab(page, "Software factory").click();
    const board = page.getByRole("region", { name: "Software factory" });
    await expect(board).toContainText("Couldn't read the board. fh tries again in a minute.");
    await expect(board).not.toContainText("Last read");
    await expect(board.getByRole("status")).toHaveCount(0);
  } finally {
    await fh.dispose();
  }
});

test("the first visit to the Roadmap shows the loading state, and coming back shows the last Roadmap at once", async ({
  page,
}) => {
  const fh = await Fh.start({ ghPRs: [] });
  try {
    await open(page, fh, shopRepo());
    const reads = await Reads.of(page, roadmapReads);
    reads.hold();
    await tab(page, "Roadmap").click();
    await reads.started(1);

    const roadmap = page.getByRole("region", { name: "Roadmap" });
    const loading = roadmap.getByRole("status");
    const login = roadmap.getByRole("listitem").filter({ hasText: "Login" });
    await expect(loading).toHaveText("Reading every Project's Issue tracker…");
    await expect(roadmap.locator(".rcol .skel")).toHaveCount(3);
    // Not the empty Roadmap: that would say the groups have no Features.
    await expect(roadmap).not.toContainText("No Features in");

    reads.release();
    await expect(login).toBeVisible();
    await expect(loading).toHaveCount(0);
    await expect(roadmap.locator(".skel")).toHaveCount(0);

    // The read that starts on coming back is held, so what shows now is
    // what App kept from the first visit.
    await tab(page, "Sessions").click();
    reads.hold();
    await tab(page, "Roadmap").click();
    await reads.started(2);
    await expect(login).toBeVisible();
    await expect(loading).toHaveCount(0);
    await expect(roadmap.locator(".skel")).toHaveCount(0);
    reads.release();
    await expect(login).toBeVisible();
  } finally {
    await fh.dispose();
  }
});

test("a failed Roadmap read keeps the old Roadmap and says how old it is", async ({ page }) => {
  const fh = await Fh.start({ ghPRs: [] });
  try {
    // The page's clock, so the test can let three polls pass.
    await page.clock.install();
    await open(page, fh, shopRepo());
    const reads = await Reads.of(page, roadmapReads);
    await tab(page, "Roadmap").click();
    const roadmap = page.getByRole("region", { name: "Roadmap" });
    const login = roadmap.getByRole("listitem").filter({ hasText: "Login" });
    await expect(login).toBeVisible();

    // Polls at 1, 2 and 3 min fail; the clock stops before the fourth.
    reads.failing = true;
    await page.clock.runFor(3.5 * 60_000);
    await expect(roadmap).toContainText(
      "Couldn't read the Roadmap. Last read 3 min ago. fh tries again in a minute.",
    );
    await expect(login).toBeVisible();

    // Leaving and coming back reads again; a good read drops the note.
    reads.failing = false;
    await tab(page, "Sessions").click();
    await tab(page, "Roadmap").click();
    await expect(login).toBeVisible();
    await expect(roadmap).not.toContainText("Couldn't read the Roadmap");
  } finally {
    await fh.dispose();
  }
});

// ADR 0015: the last reads are kept in memory only. The one key the board
// already had, the picked Project's path (#195), is not board data.
test("the board and the Roadmap are not written to localStorage, and a reload starts empty", async ({
  page,
}) => {
  const fh = await Fh.start({ ghPRs: [] });
  try {
    await open(page, fh, shopRepo(), notesRepo());
    await tab(page, "Software factory").click();
    const board = page.getByRole("region", { name: "Software factory" });
    await board.getByLabel("Project").selectOption({ label: "shop" });
    await expect(board.getByRole("button", { name: /Login/ })).toBeVisible();
    await tab(page, "Roadmap").click();
    const roadmap = page.getByRole("region", { name: "Roadmap" });
    await expect(roadmap.getByRole("listitem").filter({ hasText: "Login" })).toBeVisible();

    const stored = await page.evaluate(() => ({
      local: Object.keys(localStorage),
      session: Object.keys(sessionStorage),
    }));
    expect(stored.local.filter((k) => k !== "fh.board.project")).toEqual([]);
    expect(stored.session).toEqual([]);

    const reads = await Reads.of(page, roadmapReads);
    reads.hold();
    await page.reload();
    await tab(page, "Roadmap").click();
    await reads.started(1);
    await expect(roadmap.getByRole("status")).toBeVisible();
    await expect(roadmap.getByRole("listitem")).toHaveCount(0);
    reads.release();
  } finally {
    await fh.dispose();
  }
});
