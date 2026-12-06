import { test, expect, type Page } from "@playwright/test";
import { Fh } from "./fh";
import { open } from "./reads";
import { shopRepo, tempRepo } from "./repo";

// The Scope check (#574): with scope_check on, a typed message outside the
// Session's Purpose is held back as a refused message, with Do it here and
// Dismiss. The fake classifier calls a message out when it holds "[out]".

// started bounds the wait for a Session's page after Start Session; it only
// guards against a hang.
const started = 30_000;

// sessionWithPurpose starts a Session on main without a prompt and types
// "Tidy the README" as its Purpose.
async function sessionWithPurpose(page: Page, fh: Fh) {
  await open(page, fh, tempRepo("shop"));
  await page.getByRole("button", { name: "+ New Session" }).click();
  const form = page.getByRole("form", { name: "New Session" });
  await form.getByRole("radio", { name: /main/ }).check();
  await form.getByRole("button", { name: "Start Session" }).click();
  const conversation = page.getByRole("region", { name: "Session main" });
  const purpose = conversation.locator(".mhead .purpose");
  await expect(purpose).toHaveText("PurposeNone yet. Add one…", { timeout: started });
  await purpose.click();
  await conversation.getByRole("textbox", { name: "Purpose" }).fill("Tidy the README");
  await conversation.getByRole("textbox", { name: "Purpose" }).press("Enter");
  await expect(purpose).toHaveText("PurposeTidy the README");
  return conversation;
}

test("a message outside the Purpose is held back; Dismiss gives it back, Do it here sends it as typed", async ({
  page,
  context,
}) => {
  const fh = await Fh.start({ agentScript: { default: [{ say: "ok" }] }, scopeCheck: true });
  try {
    const conversation = await sessionWithPurpose(page, fh);
    const message = conversation.getByRole("textbox", { name: "Message" });
    const refused = conversation.getByRole("status", { name: "Refused message" });

    await message.fill("[out] fix the billing page");
    await conversation.getByRole("button", { name: "Send" }).click();

    await expect(refused).toContainText("outside this Session's Purpose");
    await expect(refused).toContainText("asks about billing, not the README");
    await expect(refused).toContainText("[out] fix the billing page");
    await expect(message).toHaveValue("");
    await expect(conversation.locator(".msg.user")).toHaveCount(0);

    // Every tab shows it, also one opened after the refusal.
    const other = await context.newPage();
    await other.goto(fh.origin);
    await other.getByRole("region", { name: "Sessions" }).locator(".srow").click();
    await expect(other.getByRole("status", { name: "Refused message" })).toContainText(
      "[out] fix the billing page",
    );
    await other.close();

    // Dismiss: the text goes back after what the composer already holds.
    await message.fill("half a thought");
    await refused.getByRole("button", { name: "Dismiss" }).click();
    await expect(refused).toHaveCount(0);
    await expect(message).toHaveValue("half a thought\n\n[out] fix the billing page");

    // Refused again; Do it here sends the message exactly as typed.
    await message.fill("[out] fix the billing page");
    await conversation.getByRole("button", { name: "Send" }).click();
    await refused.getByRole("button", { name: "Do it here" }).click();
    await expect(refused).toHaveCount(0);
    await expect(conversation.locator(".msg.user")).toHaveText(["[out] fix the billing page"]);
    await expect(conversation.locator(".msg.agent")).toHaveText(["ok"]);
    expect(fh.scopeCalls()).toBe(2);
  } finally {
    await fh.dispose();
  }
});

test("Do it here widens the Purpose in the header, and the next message on that topic is sent", async ({
  page,
}) => {
  const fh = await Fh.start({ agentScript: { default: [{ say: "ok" }] }, scopeCheck: true });
  try {
    const conversation = await sessionWithPurpose(page, fh);
    const message = conversation.getByRole("textbox", { name: "Message" });
    const refused = conversation.getByRole("status", { name: "Refused message" });

    await message.fill("[out] fix the billing page");
    await conversation.getByRole("button", { name: "Send" }).click();
    await refused.getByRole("button", { name: "Do it here" }).click();
    await expect(conversation.locator(".mhead .purpose")).toHaveText(
      "PurposeTidy the README and fix the billing page",
    );
    await expect(conversation.locator(".msg.agent")).toHaveText(["ok"]);

    await message.fill("[out] and the footer of the billing page");
    await conversation.getByRole("button", { name: "Send" }).click();
    await expect(conversation.locator(".msg.user")).toHaveText([
      "[out] fix the billing page",
      "[out] and the footer of the billing page",
    ]);
    await expect(refused).toHaveCount(0);
  } finally {
    await fh.dispose();
  }
});

test("in a Ticket's Session Do it here adds to the Purpose; the Ticket stays and the addition can be edited", async ({
  page,
}) => {
  const fh = await Fh.start({ agentScript: { default: [{ say: "ok" }] }, scopeCheck: true });
  try {
    const shop = shopRepo();
    await open(page, fh, shop);
    const status = await page.evaluate(
      (project) =>
        fetch("/api/sessions", {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({
            project,
            agent: "claude",
            branch: "01-form",
            link: { feature: "login", ticket: "01" },
          }),
        }).then((r) => r.status),
      shop,
    );
    expect(status).toBe(201);
    await page.getByRole("region", { name: "Sessions" }).locator(".srow").click();
    const conversation = page.getByRole("region", { name: "Session 01-form" });
    const purpose = conversation.locator(".mhead .purpose");
    await expect(purpose).toHaveText(/^PurposeTicket #01: /, { timeout: started });
    const ticket = await purpose.textContent();

    const message = conversation.getByRole("textbox", { name: "Message" });
    await message.fill("[out] fix the billing page");
    await conversation.getByRole("button", { name: "Send" }).click();
    await conversation
      .getByRole("status", { name: "Refused message" })
      .getByRole("button", { name: "Do it here" })
      .click();

    const addition = conversation.locator(".mhead .purpose-add");
    await expect(addition).toHaveText("+ Fix the billing page");
    await expect(purpose).toHaveText(ticket ?? "");

    await addition.click();
    const field = conversation.getByRole("textbox", { name: "Addition to the Purpose" });
    await field.fill("Fix the billing page and its footer");
    await field.press("Enter");
    await expect(addition).toHaveText("+ Fix the billing page and its footer");
  } finally {
    await fh.dispose();
  }
});

test("Start as new Session starts a Loose Session with the message and shows it; the old Session never gets it", async ({
  page,
}) => {
  const fh = await Fh.start({ agentScript: { default: [{ say: "ok" }] }, scopeCheck: true });
  try {
    const conversation = await sessionWithPurpose(page, fh);
    const message = conversation.getByRole("textbox", { name: "Message" });
    const refused = conversation.getByRole("status", { name: "Refused message" });
    await message.fill("[out] fix the billing page");
    await conversation.getByRole("button", { name: "Send" }).click();
    await expect(refused.getByRole("button", { name: "Do it here" })).toBeVisible();
    await expect(refused.getByRole("button", { name: "Dismiss" })).toBeVisible();

    await refused.getByRole("button", { name: "Start as new Session" }).click();

    // The tab shows the new Session, which got the message as typed.
    const fresh = page.getByRole("region", { name: /^Session loose\// });
    await expect(fresh.locator(".msg.user")).toHaveText(["[out] fix the billing page"], {
      timeout: started,
    });
    await expect(fresh.locator(".msg.agent")).toHaveText(["ok"]);
    // Both Sessions are Loose, so the Loose group holds both.
    const loose = page
      .getByRole("region", { name: "Sessions" })
      .getByRole("group", { name: /^Loose/ });
    await expect(loose.locator(".srow")).toHaveCount(2);

    // The old Session: no refused message, and its Agent got nothing.
    await loose.locator(".srow", { hasText: "Tidy the README" }).click();
    await expect(conversation.getByRole("status", { name: "Refused message" })).toHaveCount(0);
    await expect(conversation.locator(".msg.user")).toHaveCount(0);
    expect(fh.scopeCalls()).toBe(1);
  } finally {
    await fh.dispose();
  }
});

test("with context, the new Session's first prompt begins with the old Session's note", async ({
  page,
}) => {
  // The fake Agent answers every prompt "ok", the note prompt too: "ok" is
  // the note.
  const fh = await Fh.start({ agentScript: { default: [{ say: "ok" }] }, scopeCheck: true });
  try {
    const conversation = await sessionWithPurpose(page, fh);
    const message = conversation.getByRole("textbox", { name: "Message" });
    const refused = conversation.getByRole("status", { name: "Refused message" });
    await message.fill("[out] fix the billing page");
    await conversation.getByRole("button", { name: "Send" }).click();
    const withContext = refused.getByRole("checkbox", { name: "with context" });
    await expect(withContext).not.toBeChecked();

    await withContext.check();
    await refused.getByRole("button", { name: "Start as new Session" }).click();

    const fresh = page.getByRole("region", { name: /^Session loose\// });
    await expect(fresh.locator(".msg.user")).toHaveText(["ok\n\n[out] fix the billing page"], {
      timeout: started,
    });
    // The old Session shows the note prompt as one fh sent.
    const loose = page
      .getByRole("region", { name: "Sessions" })
      .getByRole("group", { name: /^Loose/ });
    await loose.locator(".srow", { hasText: "Tidy the README" }).click();
    await expect(conversation.locator(".msg.user.fromfh .from")).toHaveText(["Sent by fh"]);
    await expect(conversation.locator(".msg.user")).toHaveCount(1);
    expect(fh.scopeCalls()).toBe(1);
  } finally {
    await fh.dispose();
  }
});

// The whole story of Spec #510 in a Ticket's Session: a sibling Ticket is
// in, another Feature is out and goes to a new Loose Session, and Do it
// here keeps a second off-topic message in the Session and adds to its
// Purpose. The fake classifier calls "[out]" messages out until the scope
// names billing.
test("a Ticket's Session sends a sibling Ticket, moves another Feature's work out, and takes one off-topic message with Do it here", async ({
  page,
}) => {
  const fh = await Fh.start({ agentScript: { default: [{ say: "ok" }] }, scopeCheck: true });
  try {
    const shop = shopRepo();
    await open(page, fh, shop);
    const status = await page.evaluate(
      (project) =>
        fetch("/api/sessions", {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({
            project,
            agent: "claude",
            branch: "01-form",
            link: { feature: "login", ticket: "01" },
          }),
        }).then((r) => r.status),
      shop,
    );
    expect(status).toBe(201);
    const rail = page.getByRole("region", { name: "Sessions" });
    const login = rail.getByRole("group", { name: /^Login/ });
    await login.locator(".srow").click();
    const conversation = page.getByRole("region", { name: "Session 01-form" });
    const purpose = conversation.locator(".mhead .purpose");
    await expect(purpose).toHaveText("PurposeTicket #01: Login form", { timeout: started });
    const message = conversation.getByRole("textbox", { name: "Message" });
    const refused = conversation.getByRole("status", { name: "Refused message" });

    // The sibling Ticket 02 is part of the Feature: checked and sent.
    await message.fill("now do Ticket 02, the session cookie");
    await conversation.getByRole("button", { name: "Send" }).click();
    await expect(conversation.locator(".msg.agent")).toHaveText(["ok"]);
    expect(fh.scopeCalls()).toBe(1);

    // Work on another Feature is held back and goes to a new Loose Session.
    const other = "[out] add a search box to the shop page";
    await message.fill(other);
    await conversation.getByRole("button", { name: "Send" }).click();
    await refused.getByRole("button", { name: "Start as new Session" }).click();
    const fresh = page.getByRole("region", { name: /^Session loose\// });
    await expect(fresh.locator(".msg.user")).toHaveText([other], { timeout: started });
    await expect(rail.getByRole("group", { name: /^Loose/ }).locator(".srow")).toHaveCount(1);

    // Back in the Ticket's Session: it never got that message.
    await login.locator(".srow").click();
    await expect(conversation.locator(".msg.user")).toHaveText([
      "now do Ticket 02, the session cookie",
    ]);

    // A second off-topic message, kept here with Do it here.
    const here = "[out] fix the billing page";
    await message.fill(here);
    await conversation.getByRole("button", { name: "Send" }).click();
    await refused.getByRole("button", { name: "Do it here" }).click();
    await expect(conversation.locator(".msg.user")).toHaveText([
      "now do Ticket 02, the session cookie",
      here,
    ]);
    await expect(conversation.locator(".mhead .purpose-add")).toHaveText(
      "+ Fix the billing page",
    );
    await expect(purpose).toHaveText("PurposeTicket #01: Login form");
    expect(fh.scopeCalls()).toBe(3);
  } finally {
    await fh.dispose();
  }
});

test("text typed while the check runs stays in the composer once the message is sent", async ({
  page,
}) => {
  const fh = await Fh.start({ agentScript: { default: [{ say: "ok" }] }, scopeCheck: true });
  try {
    const conversation = await sessionWithPurpose(page, fh);
    const message = conversation.getByRole("textbox", { name: "Message" });

    await message.fill("[slow] tidy the intro");
    await conversation.getByRole("button", { name: "Send" }).click();
    await expect(conversation.getByRole("button", { name: "Sending…" })).toBeVisible();
    // The user goes on typing after what was sent.
    await message.press("End");
    await message.pressSequentially(" then the outro");
    fh.releaseScopeChecks();

    await expect(conversation.locator(".msg.user")).toHaveText(["[slow] tidy the intro"]);
    await expect(message).toHaveValue("then the outro");
  } finally {
    await fh.dispose();
  }
});

test("a message inside the Purpose and a slash command are sent; only the first is checked", async ({
  page,
}) => {
  const fh = await Fh.start({ agentScript: { default: [{ say: "ok" }] }, scopeCheck: true });
  try {
    const conversation = await sessionWithPurpose(page, fh);
    const message = conversation.getByRole("textbox", { name: "Message" });

    await message.fill("tidy the intro");
    await conversation.getByRole("button", { name: "Send" }).click();
    await expect(conversation.locator(".msg.agent")).toHaveText(["ok"]);

    await message.fill("/review [out]");
    await message.press("Escape"); // hides the "/" list, if the Agent offers commands
    await conversation.getByRole("button", { name: "Send" }).click();
    await expect(conversation.locator(".msg.user")).toHaveText(["tidy the intro", "/review [out]"]);
    await expect(conversation.getByRole("status", { name: "Refused message" })).toHaveCount(0);
    expect(fh.scopeCalls()).toBe(1);
  } finally {
    await fh.dispose();
  }
});
