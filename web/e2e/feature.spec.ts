import { test, expect, type Page } from "@playwright/test";
import { Fh } from "./fh";
import { Reads, boardReads, open } from "./reads";
import { shopRepo, tempRepo } from "./repo";

// The Feature page (#509, #517): one screen per Feature, opened from a
// Board card, a Roadmap card and the rail's Feature header.

const address = (page: Page) => new URL(page.url()).pathname + new URL(page.url()).search;
const tab = (page: Page, name: string) => page.getByRole("tab", { name });

// startOnTicket starts a Session from Ticket 01 of the Feature login, as the
// board's Start Session does, and returns its Address.
async function startOnTicket(page: Page, project: string): Promise<string> {
  const id = await page.evaluate(async (project) => {
    const r = await fetch("/api/sessions", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({
        project,
        agent: "claude",
        branch: "01-form",
        link: { feature: "login", ticket: "01" },
      }),
    });
    return ((await r.json()) as { id: string }).id;
  }, project);
  return `/sessions/${id}`;
}

test("a Board card, a Roadmap card and the rail header open the same Feature page; Back returns", async ({
  page,
}) => {
  const fh = await Fh.start({ ghPRs: [], agentScript: {} });
  try {
    const repo = shopRepo({ roadmap: "now" });
    await open(page, fh, repo);
    const sessionAddress = await startOnTicket(page, repo);
    const feature = page.getByRole("region", { name: "Feature Login" });
    const rail = page.getByRole("region", { name: "Sessions" });

    // One page: the Spec, the Stage among the six, the Autopilot status, the
    // flow graph, and the Tickets with their Sessions and PRs.
    const isThePage = async () => {
      await expect.poll(() => address(page)).toBe("/board/shop/login");
      await expect(feature.getByRole("heading", { name: "Login" })).toBeVisible();
      await expect(feature).toContainText("Spec .scratch/login/spec.md");
      const stages = feature.getByRole("list", { name: "Stage" }).getByRole("listitem");
      await expect(stages).toHaveCount(6);
      await expect(stages.and(page.locator('[aria-current="step"]'))).toHaveText("Tickets");
      await expect(feature.getByRole("img", { name: /^Autopilot status/ })).toHaveAccessibleName(
        "Autopilot status: Autopilot off",
      );
      await expect(feature.getByRole("group", { name: /^Flow graph of Login/ })).toBeVisible();
      const row = feature.getByRole("listitem").filter({ hasText: "Login form" });
      await expect(row.getByRole("button", { name: /^Session 01-form/ })).toBeVisible();
      await expect(row).toContainText("No PR yet");
      // No board on this screen.
      await expect(page.locator(".column")).toHaveCount(0);
    };

    // From a Board card; Back is the board.
    await tab(page, "Software factory").click();
    await page
      .locator(".column")
      .getByRole("button", { name: /^Login/ })
      .click();
    await isThePage();
    await page.goBack();
    await expect.poll(() => address(page)).toBe("/board/shop");
    await expect(page.locator('.column[aria-label="Tickets"]')).toContainText("Login");

    // From a Roadmap card; Back is the Roadmap.
    await tab(page, "Roadmap").click();
    await page
      .getByRole("region", { name: "Roadmap" })
      .getByRole("region", { name: "Now", exact: true })
      .getByRole("listitem")
      .filter({ hasText: "Login" })
      .getByRole("button", { name: "Open" })
      .click();
    await isThePage();
    await page.goBack();
    await expect.poll(() => address(page)).toBe("/roadmap");

    // From the rail's Feature header, on a Session; Back is that Session.
    await rail.locator(".srow").click();
    await expect.poll(() => address(page)).toBe(sessionAddress);
    const header = rail.getByRole("button", { name: /^Login/ });
    await header.click();
    await isThePage();
    await expect(header).toHaveAttribute("aria-current", "true");
    await page.goBack();
    await expect.poll(() => address(page)).toBe(sessionAddress);
    await expect(page.getByRole("region", { name: "Session 01-form" })).toBeVisible();

    // A reload stays on the Feature.
    await page.goForward();
    await isThePage();
    await page.reload();
    await isThePage();

    // A Session Reference in the Ticket's row opens the Session.
    await feature.getByRole("button", { name: /^Session 01-form/ }).click();
    await expect.poll(() => address(page)).toBe(sessionAddress);
  } finally {
    await fh.dispose();
  }
});

test("a Feature moved by hand, without Autopilot, shows the Stages it reached in its flow graph", async ({
  page,
}) => {
  const fh = await Fh.start({ ghPRs: [] });
  try {
    await open(page, fh, shopRepo());
    await tab(page, "Software factory").click();
    await page
      .locator(".column")
      .getByRole("button", { name: /^Login/ })
      .click();
    const graph = page
      .getByRole("region", { name: "Feature Login" })
      .getByRole("group", { name: /^Flow graph of Login/ });
    await expect(graph).toHaveAccessibleName("Flow graph of Login: 2 Tickets");
    const main = (name: string, state: string) =>
      graph.locator(`.fl-node[data-name="${name}"][data-state="${state}"]:not([data-ticket])`);
    await expect(main("spec", "passed")).toBeVisible();
    await expect(main("tickets", "passed")).toBeVisible();
    // Implementing and Review have no dot of their own: the Ticket lanes are there.
    await expect(main("shipped", "todo")).toBeVisible();
    await expect(graph.locator("text.tn")).toHaveText(["#01", "#02"]);
  } finally {
    await fh.dispose();
  }
});

test("the rail's Feature header shows the Spec's title once the board is read", async ({
  page,
}) => {
  const fh = await Fh.start({ ghPRs: [], agentScript: {} });
  try {
    const repo = shopRepo();
    await open(page, fh, repo);
    const reads = await Reads.of(page, boardReads);
    reads.hold();
    await startOnTicket(page, repo);

    // The Session's link alone names the group; the rail asks for the board
    // itself, without a visit to the Software factory.
    const head = page.getByRole("region", { name: "Sessions" }).locator("button.rhead");
    await expect(head).toHaveText("login1 Session · 0 waiting");
    await reads.started(1);
    reads.release();
    await expect(head).toHaveText("Login1 Session · 0 waiting");
    // One read is enough: the rail doesn't poll.
    expect(reads.urls).toHaveLength(1);
  } finally {
    await fh.dispose();
  }
});

test("closing a Session of a Feature shows the Feature's page", async ({ page }) => {
  const fh = await Fh.start({ ghPRs: [], agentScript: {} });
  try {
    const repo = shopRepo();
    await open(page, fh, repo);
    const sessionAddress = await startOnTicket(page, repo);
    await page.getByRole("region", { name: "Sessions" }).locator(".srow").click();
    await expect.poll(() => address(page)).toBe(sessionAddress);
    const conversation = page.getByRole("region", { name: "Session 01-form" });
    await expect(conversation.locator(".mhead .state")).toHaveText("Idle");

    await conversation.getByRole("button", { name: "Close" }).click();
    await page
      .getByRole("dialog", { name: /^Close “.+”\?$/ })
      .getByRole("button", { name: "Close Session" })
      .click();

    await expect.poll(() => address(page)).toBe("/board/shop/login");
    const feature = page.getByRole("region", { name: "Feature Login" });
    await expect(feature.getByRole("heading", { name: "Login" })).toBeVisible();
    await expect(feature.getByRole("button", { name: /^Session / })).toHaveCount(0);
  } finally {
    await fh.dispose();
  }
});

test("← Software factory opens the board of the Project picked there, not the Feature's", async ({
  page,
}) => {
  const fh = await Fh.start({ ghPRs: [] });
  try {
    // billing is picked on the board; the Feature is shop's.
    await open(page, fh, shopRepo({ roadmap: "now" }), tempRepo("billing"));
    await tab(page, "Software factory").click();
    const picker = page.getByRole("region", { name: "Software factory" }).getByLabel("Project");
    await picker.selectOption({ label: "billing" });
    await expect.poll(() => address(page)).toBe("/board/billing");

    await tab(page, "Roadmap").click();
    await page
      .getByRole("region", { name: "Roadmap" })
      .getByRole("region", { name: "Now", exact: true })
      .getByRole("listitem")
      .filter({ hasText: "Login" })
      .getByRole("button", { name: "Open" })
      .click();
    const feature = page.getByRole("region", { name: "Feature Login" });
    await expect(feature).toContainText("shop");
    await feature.getByRole("button", { name: "← Software factory" }).click();
    await expect.poll(() => address(page)).toBe("/board/billing");
    await expect(picker).toHaveValue(/billing$/);
  } finally {
    await fh.dispose();
  }
});
