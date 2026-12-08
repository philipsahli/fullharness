import { mkdirSync } from "node:fs";
import path from "node:path";
import { expect, test, type Locator, type Page } from "@playwright/test";
import { Fh } from "./fh";
import { fakeGhMerges, fakeGhPath, type GhCheck, type GhPR } from "./gh";
import { Reads, open } from "./reads";
import { tempRepo, tempRepoWith, withOrigin } from "./repo";

// An answered Inbox item stays where it is, marked with the answer, until
// the user leaves the Inbox (#426). So the next item never moves under the
// pointer, and a double click answers one item only.

const inboxTab = (page: Page) => page.getByRole("tab", { name: /^Inbox/ });
const inbox = (page: Page) => page.getByRole("region", { name: "Inbox" });

// shot saves the page as name.png under $FH_SCREENSHOTS, for the PR's
// Screenshot review; without it, nothing.
async function shot(page: Page, name: string) {
  const dir = process.env.FH_SCREENSHOTS;
  if (!dir) return;
  mkdirSync(dir, { recursive: true });
  await page.screenshot({ path: path.join(dir, `${name}.png`), animations: "disabled" });
}

// leaveAndComeBack opens another tab, then the Inbox again.
async function leaveAndComeBack(page: Page) {
  await page.getByRole("tab", { name: "Sessions" }).click();
  await expect(inbox(page)).toHaveCount(0);
  await inboxTab(page).click();
}

// doubleClick clicks button twice at the same place, gap ms apart, as a
// user's double click does. The gap is the input under test, not a wait.
async function doubleClick(page: Page, button: Locator, gap: number) {
  const box = await button.boundingBox();
  if (!box) throw new Error("the button is not on screen");
  const x = box.x + box.width / 2;
  const y = box.y + box.height / 2;
  await page.mouse.click(x, y);
  await page.waitForTimeout(gap); // the time between the two clicks, not a wait for fh
  await page.mouse.click(x, y);
}

// top is where item's top edge sits once its entry animation (stop-in)
// has ended. Endless ones, such as the Autopilot badge's pulse, move nothing.
async function top(item: Locator): Promise<number | undefined> {
  await item.evaluate((el) =>
    Promise.all(
      el
        .getAnimations({ subtree: true })
        .filter((a) => a.effect?.getComputedTiming().iterations !== Infinity)
        .map((a) => a.finished),
    ),
  );
  return (await item.boundingBox())?.y;
}

// twoAsking starts two Sessions, one per Project, whose Agents both ask
// permission for rm -rf build. After an answer the Agent keeps working, so
// its Session leaves Waiting and the page title drops.
async function twoAsking(page: Page): Promise<Fh> {
  const fh = await Fh.start({
    agentScript: {
      default: [
        {
          permission: { id: "t1", title: "rm -rf build", kind: "execute", command: "rm -rf build" },
        },
        { sleepMs: 60_000 },
      ],
    },
  });
  await page.goto(fh.launchURL);
  await expect(page.locator("[data-connection]")).toHaveAttribute("data-connection", "open");
  const started = await page.evaluate(
    async (repos) => {
      const post = (path: string, body: unknown) =>
        fetch(path, {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify(body),
        });
      const codes: number[] = [];
      for (const repo of repos) {
        const p = await (await post("/api/projects", { path: repo })).json();
        const r = await post("/api/sessions", {
          project: p.path,
          worktree: p.worktrees[0].path,
          agent: "claude",
          prompt: "clean up",
        });
        codes.push(r.status);
      }
      return codes;
    },
    [tempRepo("shop"), tempRepo("billing")],
  );
  expect(started).toEqual([201, 201]);
  await expect(inboxTab(page).locator(".count")).toHaveText("2");
  await expect(page).toHaveTitle("(2) fullharness");
  return fh;
}

for (const gap of [80, 150, 300]) {
  test(`a double click on Allow ${gap} ms apart answers only the first permission request`, async ({
    page,
  }) => {
    const fh = await twoAsking(page);
    try {
      const answers = await Reads.of(page, /\/api\/inbox\/[^/]+\/answer$/);
      await inboxTab(page).click();
      const cards = inbox(page).getByRole("group", { name: "Permission: rm -rf build" });
      await expect(cards).toHaveCount(2);
      const second = await top(cards.nth(1));

      await doubleClick(
        page,
        cards.nth(0).getByRole("button", { name: "Allow", exact: true }),
        gap,
      );

      await expect(cards.nth(0).locator(".resolved")).toHaveText("Allowed");
      await expect(inboxTab(page).locator(".count")).toHaveText("1");
      // The second request still waits, in the same place.
      await expect(cards).toHaveCount(2);
      await expect(cards.nth(1).getByRole("button", { name: "Allow", exact: true })).toBeEnabled();
      expect(await top(cards.nth(1))).toBe(second);
      expect(answers.urls).toHaveLength(1);
    } finally {
      await fh.dispose();
    }
  });
}

test("after Allow the item says Allowed in place, and the counts drop at once", async ({
  page,
}) => {
  const fh = await twoAsking(page);
  try {
    await inboxTab(page).click();
    const cards = inbox(page).getByRole("group", { name: "Permission: rm -rf build" });
    const first = cards.nth(0);
    await first.getByRole("button", { name: "Allow", exact: true }).click();

    await expect(first.locator(".resolved")).toHaveText("Allowed");
    await expect(first.getByRole("button", { name: "Allow", exact: true })).toHaveCount(0);
    await expect(inboxTab(page).locator(".count")).toHaveText("1");
    await expect(page).toHaveTitle("(1) fullharness");
    await expect(inbox(page).locator(".jn")).toHaveCount(0);
    await shot(page, "inbox-allowed-in-place");

    // After the user left the Inbox, the answer is a line under Just now.
    await leaveAndComeBack(page);
    await expect(cards).toHaveCount(1);
    await expect(cards.getByRole("button", { name: "Allow", exact: true })).toBeVisible();
    const line = inbox(page).locator(".justnow .jn");
    await expect(line).toHaveCount(1);
    await expect(line).toContainText("Allowed: rm -rf build");
    await shot(page, "inbox-just-now");
  } finally {
    await fh.dispose();
  }
});

test("an approved Spec stays in the Inbox as Approved until the user leaves", async ({ page }) => {
  const repo = tempRepoWith("shop", {
    ".scratch/search/spec.md": "# Search\n\n**Roadmap:** now\n\n**Status:** needs-triage\n",
    ".scratch/export/spec.md": "# Export\n\n**Roadmap:** now\n\n**Status:** needs-triage\n",
  });
  // The to-tickets turn runs long, so nothing else changes while the test looks.
  const fh = await Fh.start({
    ghPRs: [],
    agentScript: { default: [{ sleepMs: 60_000 }] },
    verdict: "asking",
  });
  try {
    await open(page, fh, repo);
    await page
      .getByRole("region", { name: "Projects" })
      .getByRole("checkbox", { name: "Autopilot" })
      .click();
    await expect(inboxTab(page).locator(".count")).toHaveText("2");
    const approves = await Reads.of(page, /\/api\/autopilot\/approve$/);
    await inboxTab(page).click();
    const items = inbox(page).getByRole("group", { name: /^Approve spec: / });
    await expect(items).toHaveCount(2);
    // The items name their Features once the Roadmap read is back.
    await expect(inbox(page).getByRole("group", { name: "Approve spec: Search" })).toBeVisible();
    await expect(inbox(page).getByRole("group", { name: "Approve spec: Export" })).toBeVisible();
    const first = items.nth(0);
    const name = await first.getAttribute("aria-label");
    const second = await top(items.nth(1));

    await doubleClick(page, first.getByRole("button", { name: "Approve" }), 150);

    await expect(first).toHaveAttribute("aria-label", name!);
    await expect(first.locator(".resolved")).toHaveText("Approved");
    await expect(first.getByRole("button", { name: "Approve" })).toHaveCount(0);
    await expect(inboxTab(page).locator(".count")).toHaveText("1");
    await expect(items.nth(1).getByRole("button", { name: "Approve" })).toBeEnabled();
    expect(await top(items.nth(1))).toBe(second);
    expect(approves.urls).toHaveLength(1);
    await shot(page, "inbox-approved-in-place");

    await leaveAndComeBack(page);
    await expect(items).toHaveCount(1);
    const title = name!.replace("Approve spec: ", "");
    await expect(inbox(page).locator(".justnow .jn")).toContainText(`Approved ${title}`);
  } finally {
    await fh.dispose();
  }
});

const passed = (name: string): GhCheck => ({ name, status: "COMPLETED", conclusion: "SUCCESS" });
const ghPR = (number: number, branch: string, state: GhPR["state"] = "OPEN"): GhPR => ({
  number,
  title: branch,
  headRefName: branch,
  body: "",
  state,
  url: `https://github.com/someone/shop/pull/${number}`,
  headRefOid: "c0ffee5",
  statusCheckRollup: [passed("ubuntu")],
});

test("a merged PR stays in the Inbox as Merged until the user leaves", async ({ page }) => {
  const PATH = fakeGhPath(
    [
      { number: 10, title: "Login", labels: ["ready-for-agent"], subIssues: [11, 12] },
      { number: 11, title: "Login form", labels: ["ready-for-agent"], parent: 10 },
      { number: 12, title: "Logout", labels: ["ready-for-agent"], parent: 10 },
    ],
    {
      prs: [ghPR(5, "11-login-form"), ghPR(6, "12-logout")],
      afterMerge: [ghPR(5, "11-login-form", "MERGED"), ghPR(6, "12-logout")],
    },
  );
  const fh = await Fh.start({ env: { PATH } });
  try {
    await open(page, fh, withOrigin(tempRepo("shop"), "git@github.com:someone/shop.git"));
    await expect(inboxTab(page).locator(".count")).toHaveText("2");
    await inboxTab(page).click();
    const five = inbox(page).getByRole("group", { name: "Merge PR #5: Login form" });
    const six = inbox(page).getByRole("group", { name: "Merge PR #6: Logout" });
    await expect(six).toBeVisible();
    const sixAt = await top(six);

    await five.getByRole("button", { name: "Merge", exact: true }).click();
    const dialog = page.getByRole("dialog", { name: "Merge PR #5" });
    await dialog.getByRole("button", { name: "Merge PR #5" }).click();
    await expect(dialog.getByRole("heading", { name: "Merged PR #5" })).toBeVisible();
    expect(fakeGhMerges(PATH).trim()).toBe("pr merge 5 --squash --match-head-commit c0ffee5");
    await expect(inboxTab(page).locator(".count")).toHaveText("1");
    await dialog.getByRole("button", { name: "Done" }).click();

    await expect(five.locator(".resolved")).toHaveText("Merged");
    await expect(five.getByRole("button", { name: "Merge", exact: true })).toHaveCount(0);
    await expect(six.getByRole("button", { name: "Merge", exact: true })).toBeEnabled();
    expect(await top(six)).toBe(sixAt);
    await shot(page, "inbox-merged-in-place");

    await leaveAndComeBack(page);
    await expect(five).toHaveCount(0);
    await expect(six).toBeVisible();
    await expect(inbox(page).locator(".justnow .jn")).toContainText("Merged PR #5");
  } finally {
    await fh.dispose();
  }
});
