import { mkdirSync } from "node:fs";
import path from "node:path";
import { expect, test, type Page } from "@playwright/test";
import { Fh } from "./fh";
import { fakeGhPath } from "./gh";
import { open } from "./reads";
import { tempRepo, withOrigin } from "./repo";

// The Triage proposal in the Inbox (#703): with nothing to build, Autopilot
// runs /triage on the oldest Untriaged issue, and the turn end is an Inbox
// item with the labels, parent and comment the turn proposes. Accept and
// Reject come with #704; until then the item opens the Session.

// A test that sets FH_SCREENSHOTS to a folder also saves the changed
// screens there, for the PR's Screenshot review (AGENTS.md, UI changes).
async function shot(page: Page, name: string) {
  const dir = process.env.FH_SCREENSHOTS;
  if (!dir) return;
  mkdirSync(dir, { recursive: true });
  await page.screenshot({ path: path.join(dir, `${name}.png`), animations: "disabled" });
}

const proposal =
  "A bug with a clear fix.\n\n```fh-triage\nlabels: bug, ready-for-agent\nparent: #701\ncomment:\nA plain bug: ready to build.\n```";

// openProposal adds shop, on GitHub with Untriaged issue #1, turns
// Autopilot on and opens the Triage proposal item the agent's said ends.
async function openProposal(page: Page, said: string) {
  const PATH = fakeGhPath([{ number: 1, title: "A plain bug" }], { prs: [] });
  const fh = await Fh.start({
    env: { PATH },
    agentScript: { default: [{ say: said }] },
    verdict: "done",
  });
  await open(page, fh, withOrigin(tempRepo("shop"), "git@github.com:someone/shop.git"));
  await page
    .getByRole("region", { name: "Projects" })
    .getByRole("checkbox", { name: "Autopilot" })
    .click();

  const inboxTab = page.getByRole("tab", { name: /^Inbox/ });
  await expect(inboxTab).toContainText("1");
  await inboxTab.click();
  const item = page
    .getByRole("region", { name: "Inbox" })
    .getByRole("group", { name: "Triage proposal: shop #1" });
  await expect(item.getByRole("img", { name: /^Autopilot status/ })).toHaveAccessibleName(
    "Autopilot status: Waiting at Triage proposal",
  );
  return { fh, item };
}

test("a triage turn's end is a Triage proposal in the Inbox", async ({ page }) => {
  const { fh, item } = await openProposal(page, proposal);
  try {
    await expect(item.getByRole("list", { name: "Labels" }).getByRole("listitem")).toHaveText([
      "bug",
      "ready-for-agent",
    ]);
    await expect(item).toContainText("Parent #701");
    await expect(item.locator(".comment")).toHaveText("A plain bug: ready to build.");
    await expect(item.getByRole("button", { name: "Open Session" })).toBeVisible();
    await shot(page, "inbox-triage-proposal");
  } finally {
    await fh.dispose();
  }
});

test("a Triage proposal with no block shows the Agent's message and why", async ({ page }) => {
  const { fh, item } = await openProposal(page, "I couldn't decide.");
  try {
    await expect(item.getByRole("alert")).toHaveText(
      "fh couldn't read the proposal: no fh-triage block",
    );
    await expect(item.locator(".comment")).toHaveText("I couldn't decide.");
  } finally {
    await fh.dispose();
  }
});
