import { expect, type Page } from "@playwright/test";
import { Fh } from "./fh";

// The last read of the board and the Roadmap (ADR 0015, #272): shared by
// its e2e and visual tests.

// open opens fh in the page and adds each repo as a Project.
export async function open(page: Page, fh: Fh, ...repos: string[]) {
  await page.goto(fh.launchURL);
  await expect(page.locator("[data-connection]")).toHaveAttribute("data-connection", "open");
  const projects = page.getByRole("region", { name: "Projects" });
  for (const repo of repos) {
    await projects.getByRole("button", { name: "+ Add Project" }).click();
    await projects.getByLabel("Path to a git repository").fill(repo);
    await projects.getByRole("button", { name: "Add", exact: true }).click();
    await expect(projects).toContainText(repo.split("/").pop()!);
  }
  await expect(projects).toContainText("main tree");
}

export const boardReads = /\/api\/board\?/;
export const roadmapReads = /\/api\/roadmap$/;

// Reads is the browser's requests to one API. While held, a request waits
// for release; while failing, fh's answer is replaced by a 500. So a test
// sees what a tab shows while a read runs and after one fails.
export class Reads {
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

// threePolls lets three 60 s polls pass on the page's clock, which the test
// installed before it opened the page, and stops before the fourth. With
// reads failing, the tab then says "Last read 3 min ago".
export async function threePolls(page: Page) {
  await page.clock.runFor(3.5 * 60_000);
}
