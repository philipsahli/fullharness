import { mkdtempSync, readFileSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";
import { expect, test, type Page } from "@playwright/test";
import { Fh } from "./fh";
import { tempRepoWith } from "./repo";

// Roadmap candidates in the Inbox (#702): with nothing Startable in Now,
// Autopilot proposes Features to move to Now, each with its reason. Accept
// moves one to Now and Autopilot starts its Ticket; Dismiss removes the
// item until the board changes the list.

const readyTicket = (n: string, title: string) =>
  `# ${n}: ${title}\n\n**What to build:** something\n\n**Blocked by:** None\n\n**Status:** ready-for-agent\n\n- [ ] it works\n`;

// Nothing in Now: Search in Next with a ready Ticket, Billing an approved
// Spec in Later with one.
const candidatesRepo = () =>
  tempRepoWith("shop", {
    ".scratch/search/spec.md": "# Search\n\n**Roadmap:** next\n",
    ".scratch/search/issues/01-box.md": readyTicket("01", "Search box"),
    ".scratch/billing/spec.md": "# Billing\n\n**Roadmap:** later\n\n**Status:** ready-for-agent\n",
    ".scratch/billing/issues/01-invoice.md": readyTicket("01", "Invoice"),
  });

// openCandidates adds repo with Autopilot on and opens its Roadmap
// candidates item in the Inbox.
async function openCandidates(page: Page, fh: Fh, repo: string) {
  await page.goto(fh.launchURL);
  await expect(page.locator("[data-connection]")).toHaveAttribute("data-connection", "open");
  const projects = page.getByRole("region", { name: "Projects" });
  await projects.getByRole("button", { name: "+ Add Project" }).click();
  await projects.getByLabel("Path to a git repository").fill(repo);
  await projects.getByRole("button", { name: "Add", exact: true }).click();
  await expect(projects).toContainText("main tree");
  await projects.getByRole("checkbox", { name: "Autopilot" }).click();

  const inboxTab = page.getByRole("tab", { name: /^Inbox/ });
  // The count alone: toContainText("1") would also match 10.
  await expect(inboxTab.locator(".count")).toHaveText("1");
  await inboxTab.click();
  const item = page
    .getByRole("region", { name: "Inbox" })
    .getByRole("group", { name: "Roadmap candidates: shop" });
  await expect(item.getByRole("listitem")).toHaveText([
    /Search.*in Next, 1 ready Ticket/,
    /Billing.*approved Spec with 1 ready Ticket/,
  ]);
  await expect(item.getByRole("img", { name: /^Autopilot status/ })).toHaveAccessibleName(
    "Autopilot status: Waiting at Roadmap candidates",
  );
  return { item, inboxTab };
}

test("Accept a Roadmap candidate moves it to Now and Autopilot starts its Ticket", async ({
  page,
}) => {
  const repo = candidatesRepo();
  // The /implement turn holds on a gate file until the test has seen it
  // run, so its running status can't end before the check.
  const gate = path.join(mkdtempSync(path.join(tmpdir(), "fh-gate-")), "gate");
  const fh = await Fh.start({
    ghPRs: [],
    agentScript: { default: [{ waitFile: gate }, { say: "Opened a PR." }] },
    verdict: "asking",
  });
  try {
    const { item, inboxTab } = await openCandidates(page, fh, repo);

    await item.getByRole("button", { name: "Accept Search" }).click();

    await expect(item.locator(".resolved")).toHaveText("Accepted Search");
    expect(readFileSync(path.join(repo, ".scratch/search/spec.md"), "utf8")).toContain(
      "**Roadmap:** now",
    );
    await expect(inboxTab.locator(".count")).toHaveText("0");
    // Once the user leaves the Inbox, the answer is a line under Just now,
    // with the accepted Feature's live Autopilot status.
    await page.getByRole("tab", { name: "Sessions" }).click();
    await page.getByRole("tab", { name: /^Inbox/ }).click();
    await expect(item).toHaveCount(0);
    const row = page.getByRole("region", { name: "Inbox" }).locator(".jn");
    await expect(row).toContainText("Accepted Search");
    await expect(row.getByRole("img", { name: /^Autopilot status/ })).toHaveAccessibleName(
      "Autopilot status: Running /implement on #01",
    );
    writeFileSync(gate, "");
  } finally {
    await fh.dispose();
  }
});

test("Dismiss removes the Roadmap candidates item", async ({ page }) => {
  const repo = candidatesRepo();
  const fh = await Fh.start({
    ghPRs: [],
    agentScript: { default: [{ say: "ok" }] },
    verdict: "asking",
  });
  try {
    const { item, inboxTab } = await openCandidates(page, fh, repo);

    await item.getByRole("button", { name: "Dismiss" }).click();

    await expect(item.locator(".resolved")).toHaveText("Dismissed");
    await expect(inboxTab.locator(".count")).toHaveText("0");
    await page.getByRole("tab", { name: "Sessions" }).click();
    await page.getByRole("tab", { name: /^Inbox/ }).click();
    await expect(item).toHaveCount(0);
    expect(readFileSync(path.join(repo, ".scratch/search/spec.md"), "utf8")).toContain(
      "**Roadmap:** next",
    );
  } finally {
    await fh.dispose();
  }
});
