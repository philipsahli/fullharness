import { expect, test, type Page } from "@playwright/test";
import { mkdirSync, mkdtempSync, readFileSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";
import { Fh } from "./fh";
import { fakeGhCloses, fakeGhPath, fakeGhReopens, type GhIssue, type GhPR } from "./gh";
import { tempRepo, tempRepoWith, withOrigin } from "./repo";

// Close Spec and Reopen Spec on the Feature page (#297, ADR-0016), and the
// Inbox item Close Spec #N (#298).

// A test that sets FH_SCREENSHOTS to a folder also saves the changed
// screens there, for the PR's Screenshot review (AGENTS.md, UI changes).
async function shot(page: Page, name: string) {
  const dir = process.env.FH_SCREENSHOTS;
  if (!dir) return;
  mkdirSync(dir, { recursive: true });
  // The dialog's steps slide in; the picture is of the settled screen.
  await page.screenshot({ path: path.join(dir, `${name}.png`), animations: "disabled" });
}

// issues are Spec #10, Login, in state spec, with the closed Ticket #11 and
// Ticket #12 in state errors.
const issues = (spec: "OPEN" | "CLOSED", errors: "OPEN" | "CLOSED"): GhIssue[] => [
  { number: 10, title: "Login", state: spec, labels: ["ready-for-agent"], subIssues: [11, 12] },
  { number: 11, title: "Login form", state: "CLOSED", labels: ["ready-for-agent"], parent: 10 },
  { number: 12, title: "Error messages", state: errors, labels: ["ready-for-agent"], parent: 10 },
];

const merged = (number: number, headRefName: string): GhPR => ({
  number,
  headRefName,
  state: "MERGED",
  url: `https://github.com/someone/shop/pull/${number}`,
});
const prs = [merged(5, "11-login-form"), merged(7, "12-error-messages")];

async function addProject(page: Page, fh: Fh, repo: string) {
  await page.goto(fh.launchURL);
  const projects = page.getByRole("region", { name: "Projects" });
  await projects.getByRole("button", { name: "+ Add Project" }).click();
  await projects.getByLabel("Path to a git repository").fill(repo);
  await projects.getByRole("button", { name: "Add", exact: true }).click();
  await expect(projects).toContainText("main tree");
  return projects;
}

// openLogin opens the Feature page of Login.
async function openLogin(page: Page) {
  await page.getByRole("tab", { name: "Software factory" }).click();
  await page.locator(".column").getByRole("button", { name: /Login/ }).click();
  return page.getByRole("region", { name: "Feature Login" });
}

test("Close Spec closes the Spec with a comment naming the merged PRs; outside Now the page offers Start Retro", async ({
  page,
}) => {
  const PATH = fakeGhPath(issues("OPEN", "CLOSED"), {
    prs,
    afterClose: issues("CLOSED", "CLOSED"),
  });
  const fh = await Fh.start({ env: { PATH }, agentScript: {} });
  try {
    await addProject(page, fh, withOrigin(tempRepo("shop"), "git@github.com:someone/shop.git"));
    const feature = await openLogin(page);
    await expect(feature).toContainText("All Tickets are closed.");
    // The next step of this Feature is the user's, not a skill.
    await expect(feature.getByRole("button", { name: "Implement spec" })).toHaveCount(0);
    await shot(page, "feature-close-spec");

    await feature.getByRole("button", { name: "Close Spec #10" }).click();
    const dialog = page.getByRole("dialog", { name: "Close Spec #10" });
    await expect(dialog.getByRole("list", { name: "Tickets" }).getByRole("listitem")).toHaveText([
      /#11.*Login form.*merged in PR #5/,
      /#12.*Error messages.*merged in PR #7/,
    ]);
    const cmd = 'gh issue close 10 --reason completed --comment "Shipped in PR #5, PR #7."';
    await expect(dialog.getByLabel("What fh runs")).toHaveText(cmd);
    await expect(dialog).toContainText("Login isn't in Now, so Autopilot starts nothing.");
    // Nothing is written before the user confirms.
    expect(fakeGhCloses(PATH)).toBe("");
    await shot(page, "close-spec-dialog");

    await dialog.getByRole("button", { name: "Close Spec #10" }).click();

    await expect(dialog.getByRole("heading", { name: "Closed Spec #10" })).toBeVisible();
    await expect(dialog).toContainText("Start Retro is on the Feature page");
    await expect(dialog.getByRole("button", { name: "Open Feature" })).toBeVisible();
    // The shell drops the quotes around the comment.
    expect(fakeGhCloses(PATH).trim()).toBe(cmd.slice(3).replaceAll('"', ""));
    await shot(page, "close-spec-done");
    await dialog.getByRole("button", { name: "Done" }).click();
    await expect(dialog).toHaveCount(0);

    // The Feature is Shipped, and no Retro started: the page offers it.
    await expect(feature.locator(".crumb .stage")).toHaveText("Shipped");
    await expect(page.getByText("No Sessions yet.")).toBeVisible();
    await shot(page, "feature-start-retro");
    await feature.getByRole("button", { name: "Start Retro" }).click();
    await expect(
      page.getByRole("form", { name: /Retro/ }).getByRole("textbox", { name: /Starting prompt/ }),
    ).toHaveValue("/retro #10");
  } finally {
    await fh.dispose();
  }
});

test("a failed Close Spec shows gh's message, and nothing is closed", async ({ page }) => {
  const msg = "GraphQL: Could not resolve to an issue or pull request with the number of 10.";
  const PATH = fakeGhPath(issues("OPEN", "CLOSED"), { prs, closeFails: msg });
  const fh = await Fh.start({ env: { PATH } });
  try {
    await addProject(page, fh, withOrigin(tempRepo("shop"), "git@github.com:someone/shop.git"));
    const feature = await openLogin(page);
    await feature.getByRole("button", { name: "Close Spec #10" }).click();
    const dialog = page.getByRole("dialog", { name: "Close Spec #10" });

    await dialog.getByRole("button", { name: "Close Spec #10" }).click();

    await expect(dialog.getByRole("alert")).toContainText("gh issue close failed");
    await expect(dialog.getByRole("alert")).toContainText(msg);
    await expect(dialog.getByRole("button", { name: "Try again" })).toBeVisible();
    await dialog.getByRole("button", { name: "Close", exact: true }).click();
    await expect(feature.getByRole("button", { name: "Close Spec #10" })).toBeVisible();
  } finally {
    await fh.dispose();
  }
});

test("Reopen Spec shows next to the Note of a Spec closed with a Ticket open, and reopens it", async ({
  page,
}) => {
  const PATH = fakeGhPath(issues("CLOSED", "OPEN"), {
    prs: [prs[0]],
    afterReopen: issues("OPEN", "OPEN"),
  });
  const fh = await Fh.start({ env: { PATH } });
  try {
    await addProject(page, fh, withOrigin(tempRepo("shop"), "git@github.com:someone/shop.git"));
    const feature = await openLogin(page);
    await expect(feature).toContainText("Spec #10 is closed, but #12 is still open.");
    // A Retro waits until the Spec is closed for good.
    await expect(feature.getByRole("button", { name: "Start Retro" })).toHaveCount(0);
    await shot(page, "feature-reopen-spec");

    await feature.getByRole("button", { name: "Reopen Spec #10" }).click();
    const dialog = page.getByRole("dialog", { name: "Reopen Spec #10" });
    await expect(dialog.getByLabel("What fh runs")).toHaveText("gh issue reopen 10");
    await expect(dialog).toContainText("Reopening moves Login back to Tickets");
    expect(fakeGhReopens(PATH)).toBe("");
    await shot(page, "reopen-spec-dialog");

    await dialog.getByRole("button", { name: "Reopen Spec #10" }).click();

    await expect(dialog.getByRole("heading", { name: "Reopened Spec #10" })).toBeVisible();
    await expect(dialog).toContainText("Login is at Tickets again");
    expect(fakeGhReopens(PATH).trim()).toBe("issue reopen 10");
    await shot(page, "reopen-spec-done");
    // The Feature is under the dialog already: Open Feature closes it.
    await dialog.getByRole("button", { name: "Open Feature" }).click();
    await expect(dialog).toHaveCount(0);

    await expect(feature.locator(".crumb .stage")).toHaveText("Tickets");
    await expect(feature.getByRole("button", { name: "Reopen Spec #10" })).toHaveCount(0);
  } finally {
    await fh.dispose();
  }
});

// loginInNow starts fh with a repo whose local Spec Login is in Now, with
// its one Ticket done, and with Autopilot having worked on it: Autopilot
// runs the retro only of such a Feature. The retro turn holds on the gate
// file, so the page shows it running.
// more adds files to the repo.
async function loginInNow(more: Record<string, string> = {}) {
  const repo = tempRepoWith("shop", {
    ".scratch/login/spec.md": "# Login\n\n**Roadmap:** now\n\n**Status:** ready-for-agent\n",
    ".scratch/login/issues/01-form.md": "# 01: Login form\n\n**Status:** done\n",
    ...more,
  });
  const gate = path.join(mkdtempSync(path.join(tmpdir(), "fh-gate-")), "gate");
  const fh = await Fh.start({
    ghPRs: [],
    agentScript: { default: [{ waitFile: gate }, { say: "Wrote the retro." }] },
    verdict: "done",
    autopilotActions: [
      {
        project: repo,
        feature: "login",
        ticket: "01",
        skill: "implement",
        time: "2026-01-02T03:04:05Z",
        session: "closed-long-ago",
        verdict: "done",
      },
    ],
  });
  return { repo, gate, fh };
}

test("Close Spec starts the retro Session at once for a Feature in Now", async ({ page }) => {
  const { repo, gate, fh } = await loginInNow();
  try {
    const projects = await addProject(page, fh, repo);
    const autopilot = projects.getByRole("checkbox", { name: "Autopilot" });
    await autopilot.click();
    await expect(autopilot).toBeChecked();
    const feature = await openLogin(page);

    await feature.getByRole("button", { name: "Close Spec login" }).click();
    const dialog = page.getByRole("dialog", { name: "Close Spec login" });
    await expect(dialog).toContainText("Login is in Now, so Autopilot takes it up at once");
    await shot(page, "close-spec-dialog-in-now");
    await dialog.getByRole("button", { name: "Close Spec login" }).click();

    await expect(dialog).toContainText("Autopilot looks at Login now: the retro is its next step");
    expect(readFileSync(path.join(repo, ".scratch/login/spec.md"), "utf8")).toContain(
      "**Status:** closed",
    );
    await dialog.getByRole("button", { name: "Done" }).click();
    // The retro Session runs, without a click on Start Retro and without
    // waiting for Autopilot's next look, a minute later. The 30 s only
    // bound the wait on a busy machine (#220); they aren't what is checked.
    await expect(feature.getByRole("button", { name: "Start Retro" })).toHaveCount(0);
    await expect(feature).toContainText("Autopilot runs /retro for Login", { timeout: 30_000 });
    await expect(feature.getByRole("button", { name: "Start Retro" })).toHaveCount(0);
    await shot(page, "feature-retro-running");
    writeFileSync(gate, "");
  } finally {
    await fh.dispose();
  }
});

// Close Spec #N in the Inbox (#298, ADR-0016).

test("the Inbox has Close Spec #10 once every Ticket is closed; its button closes the Spec and the item goes", async ({
  page,
}) => {
  const PATH = fakeGhPath(issues("OPEN", "CLOSED"), {
    prs,
    afterClose: issues("CLOSED", "CLOSED"),
  });
  const fh = await Fh.start({ env: { PATH }, agentScript: {} });
  try {
    await addProject(page, fh, withOrigin(tempRepo("shop"), "git@github.com:someone/shop.git"));
    // The tab counts the item before the Inbox is open.
    await expect(page.getByRole("tab", { name: /^Inbox/ }).locator(".count")).toHaveText("1");
    await page.getByRole("tab", { name: /^Inbox/ }).click();
    const item = page.getByRole("group", { name: "Close Spec #10: Login" });
    await expect(item).toContainText("Every Ticket of Spec #10 is closed.");
    await expect(item).toContainText("After you close it, Start Retro shows on the Feature page.");
    await expect(item.getByRole("list", { name: "Tickets" }).getByRole("listitem")).toHaveText([
      /#11.*Login form.*merged in PR #5/,
      /#12.*Error messages.*merged in PR #7/,
    ]);
    await expect(item.locator("svg.ring")).toHaveText("2/2");
    await shot(page, "inbox-close-spec");

    await item.getByRole("button", { name: "Close Spec #10" }).click();
    const dialog = page.getByRole("dialog", { name: "Close Spec #10" });
    // The Inbox spans Projects: the dialog names the Feature's.
    await expect(dialog).toContainText("Login · shop");
    // Nothing is written before the user confirms.
    expect(fakeGhCloses(PATH)).toBe("");
    await dialog.getByRole("button", { name: "Close Spec #10" }).click();

    await expect(dialog.getByRole("heading", { name: "Closed Spec #10" })).toBeVisible();
    expect(fakeGhCloses(PATH).trim()).toBe(
      "issue close 10 --reason completed --comment Shipped in PR #5, PR #7.",
    );
    // The item stays, marked, while the dialog still says what happened (#426).
    await expect(item.locator(".resolved")).toHaveText("Closed");
    await shot(page, "inbox-close-spec-done");
    await dialog.getByRole("button", { name: "Open Feature" }).click();

    await expect(dialog).toHaveCount(0);
    const feature = page.getByRole("region", { name: "Feature Login" });
    await expect(feature.locator(".crumb .stage")).toHaveText("Shipped");
    await page.getByRole("tab", { name: /^Inbox/ }).click();
    await expect(page.getByRole("region", { name: "Inbox" })).toContainText(
      "Nothing is waiting for your answer.",
    );
  } finally {
    await fh.dispose();
  }
});

test("a Spec with an open Ticket has no Close Spec item", async ({ page }) => {
  // Spec #20's Ticket is closed: its item shows that fh has worked the
  // items out, so the missing one of Spec #10 isn't just not there yet.
  const PATH = fakeGhPath(
    [
      ...issues("OPEN", "OPEN"),
      { number: 20, title: "Audit log", labels: ["ready-for-agent"], subIssues: [21] },
      { number: 21, title: "Write log", state: "CLOSED", labels: ["ready-for-agent"], parent: 20 },
    ],
    { prs: [prs[0]] },
  );
  const fh = await Fh.start({ env: { PATH } });
  try {
    await addProject(page, fh, withOrigin(tempRepo("shop"), "git@github.com:someone/shop.git"));

    await page.getByRole("tab", { name: /^Inbox/ }).click();

    await expect(page.getByRole("group", { name: "Close Spec #20: Audit log" })).toBeVisible();
    await expect(page.getByRole("group", { name: /^Close Spec #10/ })).toHaveCount(0);
  } finally {
    await fh.dispose();
  }
});

test("Open Feature on the Close Spec item shows the Feature", async ({ page }) => {
  const PATH = fakeGhPath(issues("OPEN", "CLOSED"), { prs });
  const fh = await Fh.start({ env: { PATH } });
  try {
    await addProject(page, fh, withOrigin(tempRepo("shop"), "git@github.com:someone/shop.git"));
    await page.getByRole("tab", { name: /^Inbox/ }).click();

    await page
      .getByRole("group", { name: "Close Spec #10: Login" })
      .getByRole("button", { name: "Open Feature" })
      .click();

    await expect(page.getByRole("region", { name: "Feature Login" })).toContainText(
      "All Tickets are closed.",
    );
  } finally {
    await fh.dispose();
  }
});

test("closing the Spec from the Inbox starts the retro Session at once for a Feature in Now", async ({
  page,
}) => {
  const { repo, gate, fh } = await loginInNow();
  try {
    const projects = await addProject(page, fh, repo);
    const autopilot = projects.getByRole("checkbox", { name: "Autopilot" });
    await autopilot.click();
    await expect(autopilot).toBeChecked();
    await page.getByRole("tab", { name: /^Inbox/ }).click();
    const item = page.getByRole("group", { name: "Close Spec login: Login" });
    await expect(item).toContainText(
      "Login is in Now, so closing the Spec starts Autopilot's /retro at once.",
    );
    await shot(page, "inbox-close-spec-in-now");

    await item.getByRole("button", { name: "Close Spec login" }).click();
    const dialog = page.getByRole("dialog", { name: "Close Spec login" });
    await dialog.getByRole("button", { name: "Close Spec login" }).click();

    await expect(dialog).toContainText("Autopilot looks at Login now: the retro is its next step");
    expect(readFileSync(path.join(repo, ".scratch/login/spec.md"), "utf8")).toContain(
      "**Status:** closed",
    );
    await expect(item.locator(".resolved")).toHaveText("Closed");
    await dialog.getByRole("button", { name: "Open Feature" }).click();
    // The retro Session runs without a click on Start Retro and without
    // waiting for Autopilot's next look, a minute later. The 30 s only
    // bound the wait on a busy machine (#220); they aren't what is checked.
    const feature = page.getByRole("region", { name: "Feature Login" });
    await expect(feature).toContainText("Autopilot runs /retro for Login", { timeout: 30_000 });
    await expect(feature.getByRole("button", { name: "Start Retro" })).toHaveCount(0);
    writeFileSync(gate, "");
  } finally {
    await fh.dispose();
  }
});

// Autopilot runs one turn of the Project at a time here: while it works on
// Search, the retro of Login waits. The Feature page must not offer Start
// Retro meanwhile, also when the Spec was closed from the Inbox: a click
// would start a second retro.
test("after a close from the Inbox the Feature page offers no Start Retro while the retro waits for Autopilot", async ({
  page,
}) => {
  const { gate, fh, repo } = await loginInNow({
    ".scratch/search/spec.md": "# Search\n\n**Roadmap:** now\n\n**Status:** ready-for-agent\n",
    ".scratch/search/issues/01-index.md": "# 01: Index\n\n**Status:** ready-for-agent\n",
  });
  try {
    const projects = await addProject(page, fh, repo);
    const autopilot = projects.getByRole("checkbox", { name: "Autopilot" });
    await autopilot.click();
    await expect(autopilot).toBeChecked();
    // Autopilot's turn for Search holds on the gate file.
    await expect(page.getByRole("region", { name: "Sessions" }).getByRole("listitem")).toHaveCount(
      1,
    );
    await page.getByRole("tab", { name: /^Inbox/ }).click();
    const item = page.getByRole("group", { name: "Close Spec login: Login" });

    await item.getByRole("button", { name: "Close Spec login" }).click();
    const dialog = page.getByRole("dialog", { name: "Close Spec login" });
    await dialog.getByRole("button", { name: "Close Spec login" }).click();
    await expect(dialog).toContainText("Autopilot looks at Login now: the retro is its next step");
    await dialog.getByRole("button", { name: "Open Feature" }).click();

    const feature = page.getByRole("region", { name: "Feature Login" });
    await expect(feature).toContainText("Autopilot starts /retro for Login next");
    await expect(feature.getByRole("button", { name: "Start Retro" })).toHaveCount(0);

    // With Autopilot off nobody starts the retro: the page offers it again.
    await autopilot.click();
    await expect(autopilot).not.toBeChecked();
    await expect(feature.getByRole("button", { name: "Start Retro" })).toBeVisible();
    writeFileSync(gate, "");
  } finally {
    await fh.dispose();
  }
});
