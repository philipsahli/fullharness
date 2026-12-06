import { readFileSync } from "node:fs";
import { join } from "node:path";
import { expect, test } from "@playwright/test";
import { Fh } from "./fh";
import { fakeGhPath } from "./gh";
import { tempRepo, tempRepoWith, withOrigin } from "./repo";

// Approve spec in the Inbox (#229, ADR 0014): a Feature in Now that waits
// at Approve spec gets an Inbox item; Approve marks the Spec
// ready-for-agent and steps the Project at once, so /to-tickets starts
// without waiting for Autopilot's next look, a minute later.
test("Approve spec in the Inbox starts /to-tickets at once", async ({ page }) => {
  const repo = tempRepoWith("shop", {
    ".scratch/search/spec.md": "# Search\n\n**Roadmap:** now\n\n**Status:** needs-triage\n",
  });
  // The to-tickets turn runs long enough to see it running.
  const fh = await Fh.start({
    ghPRs: [],
    agentScript: { default: [{ sleepMs: 3000 }, { say: "Which labels should the tickets get?" }] },
    verdict: "asking",
  });
  try {
    await page.goto(fh.launchURL);
    await expect(page.locator("[data-connection]")).toHaveAttribute("data-connection", "open");
    const projects = page.getByRole("region", { name: "Projects" });
    await projects.getByRole("button", { name: "+ Add Project" }).click();
    await projects.getByLabel("Path to a git repository").fill(repo);
    await projects.getByRole("button", { name: "Add", exact: true }).click();
    await expect(projects).toContainText("main tree");

    const inboxTab = page.getByRole("tab", { name: /^Inbox/ });
    await expect(inboxTab).toContainText("0");
    await projects.getByRole("checkbox", { name: "Autopilot" }).click();
    await expect(inboxTab).toContainText("1");

    await inboxTab.click();
    const inbox = page.getByRole("region", { name: "Inbox" });
    const item = inbox.getByRole("group", { name: "Approve spec: Search" });
    await expect(item).toContainText(".scratch/search/spec.md");
    await expect(item.getByRole("img", { name: /^Autopilot status/ })).toHaveAccessibleName(
      "Autopilot status: Waiting at Approve spec",
    );

    await item.getByRole("button", { name: "Approve" }).click();

    await expect(item.locator(".resolved")).toHaveText("Approved");
    await expect(inboxTab).toContainText("0");
    // It stays, marked, until the user leaves the Inbox; then it is a line
    // under Just now (#426).
    await page.getByRole("tab", { name: "Sessions" }).click();
    await page.getByRole("tab", { name: /^Inbox/ }).click();
    await expect(item).toHaveCount(0);
    const row = inbox.locator(".jn");
    await expect(row).toContainText("Approved Search");
    await expect(row).toContainText("ready-for-agent set · Autopilot stepped shop now");
    await expect(row.getByRole("img", { name: /^Autopilot status/ })).toHaveAccessibleName(
      "Autopilot status: Running /to-tickets",
    );
  } finally {
    await fh.dispose();
  }
});

// A GitHub Spec reaches Approve spec only with the spec label (#244):
// without it, an unapproved Spec with no Tickets reads as an Untriaged
// issue (#196).
test("a GitHub issue labelled spec waits at Approve spec in the Inbox", async ({ page }) => {
  const repo = withOrigin(tempRepo("shop"), "git@github.com:someone/shop.git");
  const fh = await Fh.start({
    env: {
      PATH: fakeGhPath([
        { number: 30, title: "Search", labels: ["spec", "roadmap:now"] },
        { number: 31, title: "A plain bug", labels: ["needs-triage"] },
      ]),
    },
    agentScript: { default: [{ say: "ok" }] },
    verdict: "asking",
  });
  try {
    await page.goto(fh.launchURL);
    await expect(page.locator("[data-connection]")).toHaveAttribute("data-connection", "open");
    const projects = page.getByRole("region", { name: "Projects" });
    await projects.getByRole("button", { name: "+ Add Project" }).click();
    await projects.getByLabel("Path to a git repository").fill(repo);
    await projects.getByRole("button", { name: "Add", exact: true }).click();
    await expect(projects).toContainText("main tree");

    await projects.getByRole("checkbox", { name: "Autopilot" }).click();
    const inboxTab = page.getByRole("tab", { name: /^Inbox/ });
    // Autopilot's step reads the board through gh first; on a busy machine
    // that takes longer than the default 5 s. 30 s only bounds the wait.
    await expect(inboxTab).toContainText("1", { timeout: 30_000 });
    await inboxTab.click();
    const item = page
      .getByRole("region", { name: "Inbox" })
      .getByRole("group", { name: "Approve spec: Search" });
    await expect(item).toContainText("#30");
    await expect(item.getByRole("img", { name: /^Autopilot status/ })).toHaveAccessibleName(
      "Autopilot status: Waiting at Approve spec",
    );
  } finally {
    await fh.dispose();
  }
});

// Reject a Spec with a note (#225, ADR 0014): the note goes to the Spec,
// a new Autopilot Session revises it with /to-spec, and when that turn
// ends, the Spec waits at Approve spec again.
test("Reject a Spec with a note revises it and brings it back to Approve spec", async ({
  page,
}) => {
  const repo = tempRepoWith("shop", {
    ".scratch/search/spec.md": "# Search\n\n**Roadmap:** now\n\n**Status:** needs-triage\n",
  });
  // The revision turn runs long enough to see it running, and ends done.
  const fh = await Fh.start({
    ghPRs: [],
    agentScript: { default: [{ sleepMs: 2000 }, { say: "Revised the Spec." }] },
    verdict: "done",
  });
  try {
    await page.goto(fh.launchURL);
    await expect(page.locator("[data-connection]")).toHaveAttribute("data-connection", "open");
    const projects = page.getByRole("region", { name: "Projects" });
    await projects.getByRole("button", { name: "+ Add Project" }).click();
    await projects.getByLabel("Path to a git repository").fill(repo);
    await projects.getByRole("button", { name: "Add", exact: true }).click();
    await expect(projects).toContainText("main tree");
    await projects.getByRole("checkbox", { name: "Autopilot" }).click();

    const inboxTab = page.getByRole("tab", { name: /^Inbox/ });
    await expect(inboxTab).toContainText("1");
    await inboxTab.click();
    const inbox = page.getByRole("region", { name: "Inbox" });
    const item = inbox.getByRole("group", { name: "Approve spec: Search" });

    await item.getByRole("button", { name: "Reject" }).click();
    const send = item.getByRole("button", { name: "Post and send" });
    await expect(send).toBeDisabled(); // an empty note can't be sent
    await item.getByLabel(/^Why reject\?/).fill("Split the index work into its own story.");
    await send.click();

    await expect(item.locator(".resolved")).toHaveText("Rejected");
    // It stays, marked, until the user leaves the Inbox; then it is a line
    // under Just now (#426).
    await page.getByRole("tab", { name: "Sessions" }).click();
    await page.getByRole("tab", { name: /^Inbox/ }).click();
    const row = inbox.locator(".jn");
    await expect(row).toContainText("Rejected Search");
    await expect(row.getByRole("img", { name: /^Autopilot status/ })).toHaveAccessibleName(
      "Autopilot status: Running /to-spec",
    );
    expect(readFileSync(join(repo, ".scratch/search/spec.md"), "utf8")).toContain(
      "> Split the index work into its own story.",
    );

    // The revision ended done: the Spec waits at Approve spec again.
    await expect(item).toBeVisible({ timeout: 30_000 });
    await expect(inboxTab).toContainText("1");
  } finally {
    await fh.dispose();
  }
});

// Stuck after rework (#113): a Ticket whose review still found problems
// after 2 Rework rounds gets an Inbox item, and Autopilot starts nothing
// more for it. The history is seeded: no fake turn reaches it quickly.
test("Stuck after rework shows in the Inbox", async ({ page }) => {
  // The origin lets fh read the PRs from the fake gh.
  const repo = withOrigin(
    tempRepoWith("shop", {
      ".scratch/login/spec.md": "# Login\n\n**Roadmap:** now\n\n**Status:** ready-for-agent\n",
      ".scratch/login/issues/01-form.md":
        "# 01: Login form\n\n**Blocked by:** None\n\n**Status:** ready-for-agent\n",
    }),
    "git@github.com:someone/shop.git",
  );
  const at = (skill: string, round?: number) => ({
    project: repo,
    feature: "login",
    ticket: "01",
    skill,
    round,
    time: "2026-11-27T10:00:00Z",
    session: "gone-1",
  });
  const fh = await Fh.start({
    // The Ticket's PR is open, so it is at Review.
    ghPRs: [{ number: 5, headRefName: "01-form", state: "OPEN" }],
    autopilotHistory: [
      { ...at("code-review", 2), kind: "classified", verdict: "changes" },
      { ...at("code-review", 2), kind: "stop", reason: "stuck-after-rework" },
    ],
  });
  try {
    await page.goto(fh.launchURL);
    await expect(page.locator("[data-connection]")).toHaveAttribute("data-connection", "open");
    const projects = page.getByRole("region", { name: "Projects" });
    await projects.getByRole("button", { name: "+ Add Project" }).click();
    await projects.getByLabel("Path to a git repository").fill(repo);
    await projects.getByRole("button", { name: "Add", exact: true }).click();
    await expect(projects).toContainText("main tree");
    await projects.getByRole("checkbox", { name: "Autopilot" }).click();

    const inboxTab = page.getByRole("tab", { name: /^Inbox/ });
    await expect(inboxTab).toContainText("1");
    await inboxTab.click();
    const item = page
      .getByRole("region", { name: "Inbox" })
      .getByRole("group", { name: "Stuck after rework: Login #01" });
    await expect(item).toContainText("still found problems after 2 Rework rounds");
    await expect(item.getByRole("img", { name: /^Autopilot status/ })).toHaveAccessibleName(
      "Autopilot status: Waiting at Stuck after rework",
    );
    // The user closed the Session: there is nothing to open.
    await expect(item).toContainText("Its Session is closed.");
    await expect(item.getByRole("button", { name: "Open Session" })).toHaveCount(0);
  } finally {
    await fh.dispose();
  }
});
