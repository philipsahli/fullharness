import { test, expect, type Page } from "@playwright/test";
import { Fh } from "./fh";
import { tempRepoWith } from "./repo";

// The Loop view (#114, spec #107): every Feature in Roadmap Now as its flow
// graph, under its Project's Autopilot switch, with the turn-end
// classifier's totals. fh works the graph out (internal/autopilot/flow) and
// flow.spec.ts checks how each node is drawn; these check the Loop view
// shows it, switches Autopilot, and opens a dot's Session.

const ticket = (n: string, title: string, status: string, blockedBy = "None") =>
  `# ${n}: ${title}\n\n**Blocked by:** ${blockedBy}\n\n**Status:** ${status}\n`;

async function openLoop(page: Page, fh: Fh, repo: string) {
  await page.goto(fh.launchURL);
  await expect(page.locator("[data-connection]")).toHaveAttribute("data-connection", "open");
  const projects = page.getByRole("region", { name: "Projects" });
  await projects.getByRole("button", { name: "+ Add Project" }).click();
  await projects.getByLabel("Path to a git repository").fill(repo);
  await projects.getByRole("button", { name: "Add", exact: true }).click();
  await expect(projects).toContainText("main tree");
  await page.getByRole("tab", { name: "Loop" }).click();
  return page.getByRole("region", { name: "Loop", exact: true });
}

const node = (graph: ReturnType<Page["locator"]>, ticketNo: string, name: string, state: string) =>
  graph.locator(`.fl-node[data-ticket="${ticketNo}"][data-name="${name}"][data-state="${state}"]`);

test("the Loop view draws a Feature in Now with a branch per Ticket, and a dot opens its Session", async ({
  page,
}) => {
  const repo = tempRepoWith("shop", {
    ".scratch/search/spec.md": "# Search\n\n**Roadmap:** now\n\n**Status:** ready-for-agent\n",
    ".scratch/search/issues/01-index.md": ticket("01", "Index", "ready-for-agent"),
    ".scratch/search/issues/02-query.md": ticket("02", "Query", "ready-for-agent", "01"),
    // Not in Now: Autopilot doesn't work on it, so the Loop doesn't draw it.
    ".scratch/billing/spec.md": "# Billing\n\n**Roadmap:** next\n",
  });
  const fh = await Fh.start({
    ghPRs: [],
    agentScript: { default: [{ say: "Which fields go in the index?" }] },
    verdict: "asking",
  });
  try {
    const loop = await openLoop(page, fh, repo);
    const shop = loop.getByRole("region", { name: "Project shop" });
    await expect(shop.getByRole("region", { name: /^Feature / })).toHaveCount(1);
    const feature = shop.getByRole("region", { name: "Feature Search" });
    const graph = feature.getByRole("group", { name: /^Flow graph of/ });
    await expect(graph).toHaveAccessibleName("Flow graph of Search: 2 Tickets");
    // The main line with its Stages, and a branch per Ticket.
    await expect(graph.locator("text.cap")).toHaveText([
      "Idea",
      "Spec",
      "Approve spec",
      "Tickets",
      "Implementing",
      "Review",
      "Shipped",
    ]);
    await expect(graph.locator("text.tn")).toHaveText(["#01", "#02"]);
    await expect(graph.locator("path.fl-bridge")).toHaveCount(2);
    const classifier = loop.getByRole("group", { name: "Turn-end classifier" });
    await expect(classifier).toContainText("no calls yet");

    // The Project's Autopilot switch is here too, and is the rail's.
    const inRail = page
      .getByRole("region", { name: "Projects" })
      .getByRole("checkbox", { name: "Autopilot" });
    await expect(inRail).not.toBeChecked();
    await shop.getByRole("checkbox", { name: "Autopilot for shop" }).click();
    await expect(inRail).toBeChecked();

    // implement on 01 ends asking: Autopilot waits there, ◉, without a reload.
    const asking = node(graph, "01", "asking", "waiting");
    await expect(asking).toHaveAttribute("data-current", "true", { timeout: 10_000 });
    await expect(asking).toContainText("◉");
    await expect(feature.getByRole("img", { name: /^Autopilot status/ })).toHaveAccessibleName(
      "Autopilot status: Waiting at Agent asking",
    );
    // That turn end went to the classifier, whose totals follow.
    await expect(classifier).toContainText("fake");
    await expect(classifier).toContainText("1 call");
    await expect(classifier).toContainText("0 overridden");

    // The implement dot ran in a Session: clicking it opens that Session.
    await graph.getByRole("button", { name: /^#01 \/implement: passed/ }).click();
    await expect(page.getByRole("tab", { name: "Sessions" })).toHaveAttribute(
      "aria-selected",
      "true",
    );
    const conversation = page.getByRole("region", { name: /^Session / });
    await expect(conversation).toContainText("Which fields go in the index?");
  } finally {
    await fh.dispose();
  }
});

test("the Loop view marks a failed start ✖ and a waiting Stop point ◉", async ({ page }) => {
  const repo = tempRepoWith("shop", {
    ".scratch/login/spec.md": "# Login\n\n**Roadmap:** now\n\n**Status:** ready-for-agent\n",
    ".scratch/login/issues/01-form.md": ticket("01", "Login form", "ready-for-agent"),
    ".scratch/login/issues/02-cookie.md": ticket("02", "Session cookie", "ready-for-agent"),
  });
  const at = (ticketNo: string, skill: string) => ({
    project: repo,
    feature: "login",
    ticket: ticketNo,
    skill,
    time: "2026-11-27T10:00:00Z",
  });
  const fh = await Fh.start({
    ghPRs: [],
    autopilotHistory: [
      { ...at("02", "implement"), kind: "failed", error: "the Agent didn't start" },
      { ...at("01", "implement"), kind: "skill", session: "gone-1" },
      { ...at("01", "implement"), kind: "classified", session: "gone-1", verdict: "asking" },
      { ...at("01", "implement"), kind: "stop", session: "gone-1", reason: "asking" },
    ],
  });
  try {
    const loop = await openLoop(page, fh, repo);
    const graph = loop
      .getByRole("region", { name: "Feature Login" })
      .getByRole("group", { name: /^Flow graph of/ });
    await expect(graph.locator("text.tn")).toHaveText(["#01", "#02"]);
    const fail = node(graph, "02", "implement", "failed");
    await expect(fail).toHaveAccessibleName("#02 /implement: failed (the Agent didn't start)");
    await expect(fail.locator("path.fl-fail")).toBeVisible();
    // Autopilot is off, so nothing is current: the Stop point is the ring
    // with a dot, not the glowing glyph.
    await expect(node(graph, "01", "asking", "waiting").locator(".fl-stop-dot")).toBeVisible();
    // One legend for the whole view says what the marks mean.
    await expect(loop.locator(".flow-legend")).toHaveCount(1);
    await expect(loop.locator(".flow-legend")).toContainText("✖ failed");
  } finally {
    await fh.dispose();
  }
});

test("the Loop view fits a phone: the graph scrolls sideways, the page doesn't", async ({
  page,
}) => {
  await page.setViewportSize({ width: 390, height: 800 });
  const repo = tempRepoWith("shop", {
    ".scratch/login/spec.md": "# Login\n\n**Roadmap:** now\n\n**Status:** ready-for-agent\n",
    ".scratch/login/issues/01-form.md": ticket("01", "Login form", "ready-for-agent"),
    ".scratch/login/issues/02-cookie.md": ticket("02", "Session cookie", "ready-for-agent", "01"),
  });
  const fh = await Fh.start({ ghPRs: [] });
  try {
    const loop = await openLoop(page, fh, repo);
    const feature = loop.getByRole("region", { name: "Feature Login" });
    await expect(feature.getByRole("group", { name: /^Flow graph of/ })).toBeVisible();
    await expect(loop.getByRole("checkbox", { name: "Autopilot for shop" })).toBeVisible();
    await expect(loop.getByRole("group", { name: "Turn-end classifier" })).toBeVisible();
    const { scroll, client } = await feature.locator(".flow-wrap").evaluate((el) => ({
      scroll: el.scrollWidth,
      client: el.clientWidth,
    }));
    expect(scroll).toBeGreaterThan(client); // the graph keeps its size; its box scrolls
    expect(client).toBeLessThanOrEqual(390);
    // Nothing else is wider than the phone.
    const page_ = await page.evaluate(() => ({
      scroll: document.documentElement.scrollWidth,
      client: document.documentElement.clientWidth,
    }));
    expect(page_.scroll).toBeLessThanOrEqual(page_.client);
  } finally {
    await fh.dispose();
  }
});
