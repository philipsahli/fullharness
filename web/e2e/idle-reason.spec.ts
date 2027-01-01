import { execFileSync } from "node:child_process";
import { writeFileSync } from "node:fs";
import path from "node:path";
import { expect, test, type Locator, type Page } from "@playwright/test";
import { Fh } from "./fh";
import { fakeGhPath, type GhIssue, type GhPR } from "./gh";
import { open } from "./reads";
import { gitEnv, tempRepo, withOrigin } from "./repo";
import { autopilotOn, machineBusy, shot, startMachineBusy, threeInNow } from "./screens";

// Idle says why (#560, ADR 0017): an idle Feature in Now says why in its
// badge's tooltip and on its Roadmap card, and its Feature page lists every
// reason that applies. The merge reason and the close-the-Spec reason open
// their Inbox items. Autopilot is on, but nothing here is Startable, so it
// starts no Agent; the fake agent stands in should it try.

// Spec #10, Login, in Now. Ticket #11 has PR #5, opened by hand, with its
// checks passed; Ticket #12 waits for #11.
const loginInNow: GhIssue[] = [
  {
    number: 10,
    title: "Login",
    labels: ["ready-for-agent", "roadmap:now"],
    subIssues: [11, 12],
  },
  { number: 11, title: "Login form", labels: ["ready-for-agent"], parent: 10 },
  {
    number: 12,
    title: "Error messages",
    labels: ["ready-for-agent"],
    parent: 10,
    blockedBy: { 11: "OPEN" },
  },
];

const greenPR: GhPR = {
  number: 5,
  title: "Login form",
  headRefName: "11-login-form",
  state: "OPEN",
  url: "https://github.com/someone/shop/pull/5",
  headRefOid: "c0ffee5",
  statusCheckRollup: [{ name: "ubuntu", status: "COMPLETED", conclusion: "SUCCESS" }],
};

// start opens fh with the fake gh, adds shop with a GitHub origin and turns
// Autopilot on.
async function start(page: Page, issues: GhIssue[], prs: GhPR[]): Promise<Fh> {
  const PATH = fakeGhPath(issues, { prs });
  const fh = await Fh.start({ env: { PATH }, agentScript: {} });
  await open(page, fh, withOrigin(tempRepo("shop"), "git@github.com:someone/shop.git"));
  const autopilot = page
    .getByRole("region", { name: "Projects" })
    .getByRole("checkbox", { name: "Autopilot" });
  await autopilot.click();
  await expect(autopilot).toBeChecked();
  return fh;
}

function loginCard(page: Page) {
  return page
    .getByRole("region", { name: "Roadmap" })
    .getByRole("region", { name: "Now", exact: true })
    .getByRole("listitem")
    .filter({ hasText: "Login" });
}

test("an idle Feature says why: the first reason on the badge and the Roadmap card, every reason on the Feature page", async ({
  page,
}) => {
  const fh = await start(page, loginInNow, [greenPR]);
  try {
    await page.getByRole("tab", { name: "Roadmap" }).click();
    const card = loginCard(page);
    const badge = card.getByRole("img", { name: /^Autopilot status/ });
    await expect(badge).toHaveAccessibleName("Autopilot status: Idle");
    await expect(badge).toHaveAccessibleDescription("PR #5 waits for your merge");
    await badge.hover();
    await expect(card.getByRole("tooltip")).toBeVisible();
    await expect(card.getByRole("tooltip")).toHaveText("PR #5 waits for your merge");
    await expect(card.getByRole("button", { name: "PR #5 waits for your merge" })).toBeVisible();
    await shot(page, "roadmap-idle-reason");

    await card.getByRole("button", { name: "Open" }).click();
    const feature = page.getByRole("region", { name: "Feature Login" });
    await expect(
      feature.getByRole("list", { name: "Why Autopilot is idle" }).getByRole("listitem"),
    ).toHaveText([/PR #5 waits for your merge/, /Ticket #12 blocked by #11/]);
    await shot(page, "feature-idle-reasons");

    // The merge reason opens its Merge PR #5 item in the Inbox.
    await feature
      .getByRole("button", { name: "PR #5 waits for your merge: open in Inbox" })
      .click();
    await expect(page.getByRole("tab", { name: /^Inbox/ })).toHaveAttribute(
      "aria-selected",
      "true",
    );
    await expect(page.getByRole("group", { name: "Merge PR #5: Login form" })).toBeFocused();

    await page.getByRole("tab", { name: "Roadmap" }).click();
    await loginCard(page).getByRole("button", { name: "PR #5 waits for your merge" }).click();
    await expect(page.getByRole("group", { name: "Merge PR #5: Login form" })).toBeFocused();
  } finally {
    await fh.dispose();
  }
});

test("with every Ticket closed and the Spec open, the Roadmap card says close the Spec and opens its Inbox item", async ({
  page,
}) => {
  const closed: GhIssue[] = [
    { number: 10, title: "Login", labels: ["ready-for-agent", "roadmap:now"], subIssues: [11] },
    { number: 11, title: "Login form", state: "CLOSED", labels: ["ready-for-agent"], parent: 10 },
  ];
  const fh = await start(page, closed, [
    { number: 5, headRefName: "11-login-form", state: "MERGED" },
  ]);
  try {
    await page.getByRole("tab", { name: "Roadmap" }).click();
    const card = loginCard(page);
    await expect(card.getByRole("img", { name: /^Autopilot status/ })).toHaveAccessibleDescription(
      "All Tickets closed: close the Spec",
    );
    await card.getByRole("button", { name: "All Tickets closed: close the Spec" }).click();
    await expect(page.getByRole("group", { name: "Close Spec #10: Login" })).toBeFocused();
  } finally {
    await fh.dispose();
  }
});

// Project busy with #N (#562): Spec #10 Login and Spec #20 Search are both
// in Now, each with a Startable Ticket. The Project runs one Autopilot turn
// at once, so while Login's /implement #11 runs, Search waits and says why. Each turn holds on a gate file in its own Worktree (the
// fake agent's folder) until the test opens it, so the wait lasts as long
// as the test looks.
const twoInNow: GhIssue[] = [
  { number: 10, title: "Login", labels: ["ready-for-agent", "roadmap:now"], subIssues: [11] },
  { number: 11, title: "Login form", labels: ["ready-for-agent"], parent: 10 },
  { number: 20, title: "Search", labels: ["ready-for-agent", "roadmap:now"], subIssues: [21] },
  { number: 21, title: "Search box", labels: ["ready-for-agent"], parent: 20 },
];

const gate = "fh-e2e-gate";

// openGate ends the turn that runs in repo's Worktree on Ticket n's branch.
function openGate(repo: string, n: number) {
  const list = execFileSync("git", ["worktree", "list", "--porcelain"], {
    cwd: repo,
    env: gitEnv,
    encoding: "utf8",
  });
  const wt = list
    .split("\n\n")
    .find((block) => block.includes(`branch refs/heads/${n}-`))
    ?.match(/^worktree (.+)$/m)?.[1];
  if (!wt) throw new Error(`no Worktree on Ticket #${n}'s branch in:\n${list}`);
  writeFileSync(path.join(wt, gate), "");
}

function cardIn(page: Page, title: string) {
  return page
    .getByRole("region", { name: "Roadmap" })
    .getByRole("region", { name: "Now", exact: true })
    .getByRole("listitem")
    .filter({ hasText: title });
}

test("while one Feature's Autopilot turn runs, the other Feature in Now says Project busy with #N until that turn ends", async ({
  page,
}) => {
  const PATH = fakeGhPath(twoInNow);
  const fh = await Fh.start({
    env: { PATH },
    agentScript: { default: [{ waitFile: gate }, { say: "Done." }] },
    verdict: "done",
  });
  const repo = withOrigin(tempRepo("shop"), "git@github.com:someone/shop.git");
  try {
    await open(page, fh, repo);
    await autopilotOn(page, repo, 1);
    await page.getByRole("tab", { name: "Roadmap" }).click();

    const login = cardIn(page, "Login").getByRole("img", { name: /^Autopilot status/ });
    const search = cardIn(page, "Search");
    const searchBadge = search.getByRole("img", { name: /^Autopilot status/ });
    await expect(login).toHaveAccessibleName("Autopilot status: Running /implement on #11");
    // The badge stays idle, in the idle colour; the tooltip and the line
    // under it say why.
    await expect(searchBadge).toHaveAccessibleName("Autopilot status: Idle");
    await expect(searchBadge).toHaveAttribute("data-ap", "idle");
    await expect(searchBadge).toHaveAccessibleDescription("Project busy with #10");
    await expect(search.locator(".ap-why")).toHaveText("Project busy with #10");
    // The badge reads as fh words the status (ADR 0013), the words fh
    // status prints: the UI draws only its bold parts around fh's names.
    const words = await page.evaluate(async () => {
      const snap = (await (await fetch("/api/state")).json()) as {
        autopilot: { feature: string; text: string }[];
      };
      return Object.fromEntries(snap.autopilot.map((s) => [s.feature, s.text]));
    });
    expect(words).toMatchObject({ "10": "Running /implement · #11", "20": "Idle" });
    await expect(login.locator(":scope > span").first()).toHaveText(words["10"]);
    await expect(searchBadge.locator(":scope > span").first()).toHaveText(words["20"]);
    await shot(page, "roadmap-project-busy");

    await search.getByRole("button", { name: "Open" }).click();
    await expect(
      page
        .getByRole("region", { name: "Feature Search" })
        .getByRole("list", { name: "Why Autopilot is idle" })
        .getByRole("listitem"),
    ).toHaveText([/Project busy with #10/]);
    await page.getByRole("tab", { name: "Roadmap" }).click();

    // Login's turn ends done: the Project goes to Search, whose reason goes.
    openGate(repo, 11);
    await expect(searchBadge).toHaveAccessibleName("Autopilot status: Running /implement on #21");
    await expect(search.getByText("Project busy with #10")).toHaveCount(0);
    openGate(repo, 21);
  } finally {
    await fh.dispose();
  }
});

// Two turns at once (#353): Login and Search run, and Audit names both,
// lowest issue number first, until one of the two turns ends.
test("while two Features run, a third says Project busy with #N, #M and starts when one turn ends", async ({
  page,
}) => {
  const PATH = fakeGhPath(threeInNow);
  const fh = await Fh.start({
    env: { PATH },
    agentScript: { default: [{ waitFile: gate }, { say: "Done." }] },
    verdict: "done",
  });
  const repo = withOrigin(tempRepo("shop"), "git@github.com:someone/shop.git");
  const both = "Project busy with #10, #20";
  try {
    await open(page, fh, repo);
    await autopilotOn(page, repo, 2);
    await page.getByRole("tab", { name: "Roadmap" }).click();
    const badge = (title: string) =>
      cardIn(page, title).getByRole("img", { name: /^Autopilot status/ });
    const audit = cardIn(page, "Audit");
    await expect(badge("Login")).toHaveAccessibleName(
      "Autopilot status: Running /implement on #11",
    );
    await expect(badge("Search")).toHaveAccessibleName(
      "Autopilot status: Running /implement on #21",
    );
    await expect(badge("Audit")).toHaveAccessibleName("Autopilot status: Idle");
    await expect(badge("Audit")).toHaveAccessibleDescription(both);
    await expect(audit.locator(".ap-why")).toHaveText(both);

    await audit.getByRole("button", { name: "Open" }).click();
    await expect(
      page
        .getByRole("region", { name: "Feature Audit" })
        .getByRole("list", { name: "Why Autopilot is idle" })
        .getByRole("listitem"),
    ).toHaveText([both]);
    await page.getByRole("tab", { name: "Roadmap" }).click();

    // Search's turn ends, Login's runs on.
    openGate(repo, 21);
    await expect(badge("Audit")).toHaveAccessibleName(
      "Autopilot status: Running /implement on #31",
    );
    await expect(audit.locator(".ap-why")).toHaveCount(0);
    await expect(badge("Login")).toHaveAccessibleName(
      "Autopilot status: Running /implement on #11",
    );
    openGate(repo, 11);
    openGate(repo, 31);
  } finally {
    await fh.dispose();
  }
});

// covered lists the corners of a tooltip that something hides: the card that
// cuts it off, or one drawn over it. The tooltip lets the pointer through,
// so it takes the pointer while the test asks what is on top.
function covered(tip: Locator): Promise<string[]> {
  return tip.evaluate((el: HTMLElement) => {
    el.style.pointerEvents = "auto";
    const b = el.getBoundingClientRect();
    const corners = {
      "top left": [b.left + 8, b.top + 3],
      "top right": [b.right - 8, b.top + 3],
      "bottom left": [b.left + 8, b.bottom - 3],
      "bottom right": [b.right - 8, b.bottom - 3],
    };
    const hidden = Object.entries(corners)
      .filter(([, [x, y]]) => document.elementFromPoint(x, y) !== el)
      .map(([name]) => name);
    el.style.pointerEvents = "";
    return hidden;
  });
}

// The badge sits at the bottom of a short card, so its tooltip reaches past
// the card, over the next one.
test("the whole idle reason tooltip shows on a Board card and on a Roadmap card", async ({
  page,
}) => {
  const PATH = fakeGhPath(threeInNow);
  const fh = await Fh.start({
    env: { PATH },
    agentScript: { default: [{ waitFile: gate }, { say: "Done." }] },
    verdict: "done",
  });
  const repo = withOrigin(tempRepo("shop"), "git@github.com:someone/shop.git");
  try {
    await open(page, fh, repo);
    await autopilotOn(page, repo, 1);
    const wholeTooltips = async (cards: (title: string) => Locator) => {
      for (const title of ["Search", "Audit"]) {
        const badge = cards(title).getByRole("img", { name: "Autopilot status: Idle" });
        await badge.hover();
        const tip = badge.getByRole("tooltip");
        await expect(tip).toHaveText("Project busy with #10");
        await expect(tip).toHaveCSS("opacity", "1");
        expect(await covered(tip), `hidden corners of ${title}'s tooltip`).toEqual([]);
      }
    };
    await page.getByRole("tab", { name: "Software factory" }).click();
    const board = page.getByRole("region", { name: "Software factory" });
    await wholeTooltips((title) => board.getByRole("button", { name: title }));
    await page.getByRole("tab", { name: "Roadmap" }).click();
    await wholeTooltips((title) => cardIn(page, title));
  } finally {
    await fh.dispose();
  }
});

// The cap across Projects (#354): with max_turns = 1, Login's turn in shop
// keeps Audit in notes waiting, though notes runs nothing itself. Audit
// starts as soon as Login's turn ends, not at notes' next look a minute
// later.
test("with a cap of 1, a Feature of the second Project says Machine busy until the first Project's turn ends", async ({
  page,
}) => {
  const fh = await startMachineBusy(gate);
  try {
    const shop = await machineBusy(page, fh);
    const audit = cardIn(page, "Audit");
    const badge = audit.getByRole("img", { name: /^Autopilot status/ });
    await expect(badge).toHaveAccessibleName("Autopilot status: Idle");
    await expect(badge).toHaveAttribute("data-ap", "idle");
    await expect(badge).toHaveAccessibleDescription("Machine busy");
    await expect(audit.locator(".ap-why")).toHaveText("Machine busy");
    await badge.hover();
    await expect(audit.getByRole("tooltip")).toBeVisible();
    await expect(audit.getByRole("tooltip")).toHaveText("Machine busy");
    await shot(page, "app-machine-busy-roadmap-tooltip");

    await page.getByRole("tab", { name: "Software factory" }).click();
    const board = page.getByRole("region", { name: "Software factory" });
    await board.getByRole("combobox", { name: "Project" }).selectOption({ label: "notes" });
    const onBoard = board.getByRole("img", { name: "Autopilot status: Idle" });
    await onBoard.hover();
    await expect(onBoard.getByRole("tooltip")).toHaveText("Machine busy");
    await shot(page, "app-machine-busy-board-tooltip");
    await page.getByRole("tab", { name: "Roadmap" }).click();

    await audit.getByRole("button", { name: "Open" }).click();
    await expect(
      page
        .getByRole("region", { name: "Feature Audit" })
        .getByRole("list", { name: "Why Autopilot is idle" })
        .getByRole("listitem"),
    ).toHaveText(["Machine busy"]);
    await shot(page, "app-machine-busy-feature");
    await page.getByRole("tab", { name: "Roadmap" }).click();

    openGate(shop, 11);
    await expect(badge).toHaveAccessibleName("Autopilot status: Running /implement on #01");
    await expect(audit.locator(".ap-why")).toHaveCount(0);
  } finally {
    await fh.dispose();
  }
});

// A Stop point holds only its Feature (#351): Login's turn ends at a
// question, and Search starts at once, not at Autopilot's next look a
// minute later. Both cards show their own Autopilot status.
test("while one Feature waits at a question, the other Feature in Now runs", async ({ page }) => {
  const PATH = fakeGhPath(twoInNow);
  const fh = await Fh.start({
    env: { PATH },
    agentScript: { default: [{ waitFile: gate }, { say: "Which login method?" }] },
    verdict: "asking",
  });
  const repo = withOrigin(tempRepo("shop"), "git@github.com:someone/shop.git");
  try {
    await open(page, fh, repo);
    await autopilotOn(page, repo, 1);
    await page.getByRole("tab", { name: "Roadmap" }).click();
    const badge = (title: string) =>
      cardIn(page, title).getByRole("img", { name: /^Autopilot status/ });
    await expect(badge("Login")).toHaveAccessibleName(
      "Autopilot status: Running /implement on #11",
    );
    await expect(badge("Search")).toHaveAccessibleName("Autopilot status: Idle");

    openGate(repo, 11);
    await expect(badge("Search")).toHaveAccessibleName(
      "Autopilot status: Running /implement on #21",
    );
    await expect(badge("Login")).toHaveAccessibleName("Autopilot status: Waiting at Agent asking");
    await shot(page, "roadmap-one-waits-one-runs");

    // Search asks too: both wait, each on its own card.
    openGate(repo, 21);
    await expect(badge("Search")).toHaveAccessibleName("Autopilot status: Waiting at Agent asking");
    await expect(badge("Login")).toHaveAccessibleName("Autopilot status: Waiting at Agent asking");
  } finally {
    await fh.dispose();
  }
});
