import { test, expect, type Page } from "@playwright/test";
import { Fh } from "./fh";
import { open } from "./reads";
import { shopRepo, tempRepoWith } from "./repo";

// Attach a Loose Session to a Feature, and detach it (#571).

const railOf = (page: Page) => page.getByRole("region", { name: "Sessions" });

test("attach moves a Loose Session into its Feature's group in the rail; detach moves it back", async ({
  page,
}) => {
  const fh = await Fh.start({ ghPRs: [], agentScript: {} });
  try {
    // Two Projects, each with one Feature: Login in shop, Search in notes.
    const shop = shopRepo();
    const notes = tempRepoWith("notes", { ".scratch/search/spec.md": "# Search\n" });
    await open(page, fh, shop, notes);
    const started = await page.evaluate(async (project) => {
      const start = (body: object) =>
        fetch("/api/sessions", {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({ project, agent: "claude", ...body }),
        }).then((r) => r.status);
      return [
        await start({ branch: "tidy" }),
        await start({ branch: "01-form", link: { feature: "login", ticket: "01" } }),
      ];
    }, shop);
    expect(started).toEqual([201, 201]);

    // A second tab on the same fh.
    const other = await page.context().newPage();
    await other.goto(new URL(page.url()).origin);

    const rail = railOf(page);
    const loose = rail.getByRole("group", { name: /^Loose/ });
    const login = rail.getByRole("group", { name: /^Login/ });
    const inLogin = (p: Page) =>
      railOf(p)
        .getByRole("group", { name: /^Login/ })
        .locator(".srow .t");
    await expect(loose.locator(".srow .t")).toHaveText(["tidy"]);
    await expect(inLogin(page)).toHaveText(["01-form"]);
    await expect(inLogin(other)).toHaveText(["01-form"]);

    // A Session started from a Ticket keeps its Feature: no Attach, no Detach.
    await login.locator(".srow").click();
    const fromTicket = page.getByRole("region", { name: "Session 01-form" });
    await expect(fromTicket).toContainText("started from Ticket 01 of Spec login");
    await expect(fromTicket.getByRole("button", { name: "Attach to a Feature…" })).toHaveCount(0);
    await expect(fromTicket.getByRole("button", { name: "Detach" })).toHaveCount(0);

    // The Loose Session's header offers the Features of its own Project.
    await loose.locator(".srow").click();
    const conversation = page.getByRole("region", { name: "Session tidy" });
    await expect(conversation.getByRole("button", { name: "Detach" })).toHaveCount(0);
    await conversation.getByRole("button", { name: "Attach to a Feature…" }).click();
    const pick = conversation.getByRole("combobox", { name: "Feature to attach to" });
    await expect(pick.locator("option")).toHaveText(["Pick a Feature…", "Login"]);
    await pick.selectOption({ label: "Login" });

    // It moves into the Feature's group, in every open tab; Loose is gone.
    await expect(inLogin(page).filter({ hasText: "tidy" })).toHaveCount(1);
    await expect(inLogin(page)).toHaveCount(2);
    await expect(inLogin(other).filter({ hasText: "tidy" })).toHaveCount(1);
    await expect(loose).toHaveCount(0);
    await expect(railOf(other).getByRole("group", { name: /^Loose/ })).toHaveCount(0);
    await expect(conversation).toContainText("attached to Spec login");
    await expect(conversation.getByRole("button", { name: "Attach to a Feature…" })).toHaveCount(0);

    // The Feature page lists it with the Feature's own Sessions.
    await login.getByRole("button", { name: /^Login/ }).click();
    const feature = page.getByRole("region", { name: "Feature Login" });
    await expect(feature.locator(".fp-sessions")).toContainText("tidy");
    await page.goBack();

    // Detach: Loose again, in every open tab.
    await conversation.getByRole("button", { name: "Detach" }).click();
    await expect(loose.locator(".srow .t")).toHaveText(["tidy"]);
    await expect(inLogin(page)).toHaveText(["01-form"]);
    await expect(inLogin(other)).toHaveText(["01-form"]);
    await expect(
      railOf(other)
        .getByRole("group", { name: /^Loose/ })
        .locator(".srow .t"),
    ).toHaveText(["tidy"]);
    await expect(conversation.getByRole("button", { name: "Attach to a Feature…" })).toBeVisible();
    await expect(conversation).not.toContainText("attached to");
  } finally {
    await fh.dispose();
  }
});
