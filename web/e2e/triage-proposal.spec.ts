import { mkdirSync } from "node:fs";
import path from "node:path";
import { expect, test, type Page } from "@playwright/test";
import { Fh } from "./fh";
import { fakeGhPath, fakeGhTriageWrites } from "./gh";
import { open } from "./reads";
import { tempRepo, withOrigin } from "./repo";

// The Triage proposal in the Inbox (#703): with nothing to build, Autopilot
// runs /triage on the oldest Untriaged issue, and the turn end is an Inbox
// item with the labels, parent and comment the turn proposes. Accept writes
// them to the issue; Reject takes a reason and writes nothing (#704).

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
// editFails makes gh's label write fail with that message.
async function openProposal(page: Page, said: string, editFails?: string) {
  const PATH = fakeGhPath([{ number: 1, title: "A plain bug" }], {
    prs: [],
    editFails,
    numbered: {
      1: { title: "A plain bug", state: "open", url: "https://github.com/someone/shop/issues/1" },
    },
  });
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
  return { fh, item, PATH };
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
    await expect(item.getByRole("button", { name: "Accept" })).toBeVisible();
    await expect(item.getByRole("button", { name: "Reject" })).toBeVisible();
    await expect(item.getByRole("button", { name: "Open Session" })).toBeVisible();
    await shot(page, "inbox-triage-proposal");
  } finally {
    await fh.dispose();
  }
});

test("Accept writes the Triage proposal to the issue", async ({ page }) => {
  const { fh, item, PATH } = await openProposal(page, proposal);
  try {
    await item.getByRole("button", { name: "Accept" }).click();
    await expect(item.locator(".resolved")).toHaveText("Accepted");
    expect(fakeGhTriageWrites(PATH)).toContain("issue comment 1 --body");
    expect(fakeGhTriageWrites(PATH)).toContain("issues/701/sub_issues");
  } finally {
    await fh.dispose();
  }
});

test("a failed write shows gh's error on the Triage proposal", async ({ page }) => {
  const { fh, item } = await openProposal(page, proposal, "could not add label: 'bug' not found");
  try {
    await item.getByRole("button", { name: "Accept" }).click();
    await expect(item.getByRole("alert")).toContainText("could not add label: 'bug' not found");
    await expect(item.getByRole("button", { name: "Accept" })).toBeEnabled();
  } finally {
    await fh.dispose();
  }
});

test("Reject asks for a reason and closes the Triage proposal", async ({ page }) => {
  const { fh, item, PATH } = await openProposal(page, proposal);
  try {
    await item.getByRole("button", { name: "Reject" }).click();
    const reason = item.getByRole("textbox", { name: /^Why reject\?/ });
    await expect(reason).toBeFocused();
    const send = item.getByRole("button", { name: "Reject #1" });
    await expect(send).toBeDisabled();
    await reason.fill("Duplicate of #12.");
    await shot(page, "inbox-triage-proposal-reject");
    await send.click();
    await expect(item.locator(".resolved")).toHaveText("Rejected");
    expect(fakeGhTriageWrites(PATH)).toBe("");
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
