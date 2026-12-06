import { test, expect } from "@playwright/test";
import { Fh } from "./fh";
import { open } from "./reads";
import { tempRepo } from "./repo";
import { groupedRailScript, startGroupedRail } from "./screens";

// The rail groups Sessions by Feature and Loose (#509, #514).
test("the rail groups Sessions by Feature and Loose, the most urgent group first", async ({
  page,
}) => {
  const fh = await Fh.start({ ghPRs: [], agentScript: groupedRailScript() });
  try {
    const repo = tempRepo("shop");
    await open(page, fh, repo);
    await startGroupedRail(page, repo);

    const rail = page.getByRole("region", { name: "Sessions" });
    const groups = rail.getByRole("group");
    const feature = rail.getByRole("group", { name: /^#12/ });
    const loose = rail.getByRole("group", { name: /^Loose/ });

    // Working ranks above Idle: the Feature first.
    await expect(groups).toHaveCount(2);
    await expect(groups.nth(0)).toContainText("#12");
    await expect(feature.locator(".rhead")).toHaveText("#122 Sessions · 0 waiting");
    await expect(feature.locator(".srow .t")).toHaveText(["14-cookie", "13-form"]);
    await expect(loose.locator(".rhead")).toHaveText("Loose1 Session · 0 waiting");

    // The Loose Session asks for permission, so it waits: its group moves up.
    await loose.locator(".srow").click();
    const conversation = page.getByRole("region", { name: /^Session / });
    await conversation.getByLabel("Message").fill("tidy up");
    await conversation.getByRole("button", { name: "Send" }).click();
    await expect(loose.locator(".rhead")).toHaveText("Loose1 Session · 1 waiting");
    await expect(groups.nth(0)).toContainText("Loose");
    await expect(groups.nth(1)).toContainText("#12");
    await expect(feature.locator(".rhead")).toHaveText("#122 Sessions · 0 waiting");
  } finally {
    await fh.dispose();
  }
});
