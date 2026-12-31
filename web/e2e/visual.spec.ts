import { test, expect, type Page } from "@playwright/test";
import { Fh } from "./fh";
import { execFileSync } from "node:child_process";
import { mkdtempSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";
import {
  fetchedRepos,
  gitEnv,
  shopRepo,
  tempRepo,
  tempRepoWith,
  ticket,
  withFhWorktree,
  withLeftoverBranch,
  withOrigin,
} from "./repo";
import { fakeGhPath } from "./gh";
import { FakeReleases } from "./releases";
import { Reads, boardReads, open, roadmapReads, threePolls } from "./reads";
import {
  autopilotOn,
  groupedRailScript,
  machineBusy,
  reachScreenshotReview,
  startGroupedRail,
  startMachineBusy,
  startScreenshotReview,
  startWithAgentWorktrees,
  threeInNow,
} from "./screens";

// Local pixel tests (ADR 0012): forty-two screenshots each in light and dark, compared with
// the contributor's own last baseline. They run only in the "visual" project
// (make e2e-visual), never in make check or CI, because font rendering differs
// between OSes. Baselines live in e2e/__visual__/, which is gitignored.

// fixed is a folder at a fixed path per test. A repo made in it shows the
// same path on every run: the Session header shows the path, and a random
// temp name changes its width, which can wrap the header.
function fixed(): { parent: string } {
  const slug = test.info().titlePath.slice(1).join("-").replace(/\W+/g, "-");
  return { parent: path.join(tmpdir(), "fh-visual", slug) };
}

// Text that changes between machines or runs: times, temp paths and the
// version of a source build, which names the commit (v0.2.2-115-g294be70)
// and so differed from every baseline after each commit. The beta build's
// version is fixed (0.3.0-beta.2) and stays in the picture with its tag.
const dynamic = (page: Page) => [
  page.locator("time"),
  page.getByText(/fh-visual/),
  page.getByLabel("fh version").filter({ hasNot: page.locator(".tag") }),
];

// greenPRPath is a PATH whose fake gh has Spec #10 with Ticket #11 and its
// PR #5: Open, opened by hand, with both checks passed (#290, #292). With
// "BEHIND", the PR's branch is behind main, and after `pr update-branch` it
// has a merge commit whose macos check runs again (#293). With "DIRTY", it
// conflicts with main (#295).
function greenPRPath(merge?: "BEHIND" | "DIRTY"): string {
  const check = (name: string) => ({
    name,
    status: "COMPLETED" as const,
    conclusion: "SUCCESS",
  });
  const pr = {
    number: 5,
    title: "Login form",
    headRefName: "11-login-form",
    state: "OPEN" as const,
    url: "https://github.com/someone/shop/pull/5",
    headRefOid: "c0ffee5",
    statusCheckRollup: [check("ubuntu"), check("macos")],
  };
  const updated = {
    ...pr,
    headRefOid: "e81d4b3",
    statusCheckRollup: [
      check("ubuntu"),
      { name: "macos", status: "IN_PROGRESS" as const, conclusion: "" },
    ],
  };
  return fakeGhPath(
    [
      { number: 10, title: "Login", labels: ["ready-for-agent"], subIssues: [11] },
      { number: 11, title: "Login form", labels: ["ready-for-agent"], parent: 10 },
    ],
    merge ? { prs: [{ ...pr, mergeStateStatus: merge }], afterUpdate: [updated] } : { prs: [pr] },
  );
}

for (const scheme of ["light", "dark"] as const) {
  test.describe(scheme, () => {
    test.use({ colorScheme: scheme });

    test("Software factory board", async ({ page }) => {
      const fh = await Fh.start({ ghPRs: [] });
      try {
        await open(page, fh, shopRepo(fixed()));
        await page.getByRole("tab", { name: "Software factory" }).click();
        await expect(page.locator('.column[aria-label="Tickets"]')).toContainText("2 tickets");
        await expect(page).toHaveScreenshot(`board-${scheme}.png`, { mask: dynamic(page) });
      } finally {
        await fh.dispose();
      }
    });

    // The last read (ADR 0015, #272): the first visit's loading state on both
    // tabs, the Refresh button while a read runs, and the note after a failed
    // read. Animations are off in a pixel test, so the Refresh button shows
    // its colour here, not its pulse.
    test("Software factory loading, then Refresh while a read runs", async ({ page }) => {
      const fh = await Fh.start({ ghPRs: [] });
      try {
        await open(page, fh, shopRepo(fixed()));
        const reads = await Reads.of(page, boardReads);
        reads.hold();
        await page.getByRole("tab", { name: "Software factory" }).click();
        const board = page.getByRole("region", { name: "Software factory" });
        await expect(board.getByRole("status")).toBeVisible();
        await expect(page).toHaveScreenshot(`board-loading-${scheme}.png`, {
          mask: dynamic(page),
        });

        reads.release();
        await expect(page.locator('.column[aria-label="Tickets"]')).toContainText("2 tickets");
        const refresh = board.getByRole("button", { name: "Refresh" });
        await expect(refresh).toHaveAttribute("aria-busy", "false");
        reads.hold();
        await refresh.click();
        await expect(refresh).toHaveAttribute("aria-busy", "true");
        await page.mouse.move(0, 0); // off the button: no hover or focus look
        await refresh.blur();
        await expect(page).toHaveScreenshot(`board-reading-${scheme}.png`, {
          mask: dynamic(page),
        });
        reads.release();
      } finally {
        await fh.dispose();
      }
    });

    test("Software factory after a failed read", async ({ page }) => {
      const fh = await Fh.start({ ghPRs: [] });
      try {
        await page.clock.install();
        await open(page, fh, shopRepo(fixed()));
        const reads = await Reads.of(page, boardReads);
        await page.getByRole("tab", { name: "Software factory" }).click();
        await expect(page.locator('.column[aria-label="Tickets"]')).toContainText("2 tickets");
        reads.failing = true;
        await threePolls(page);
        await expect(page.getByRole("region", { name: "Software factory" })).toContainText(
          "Last read 3 min ago",
        );
        await expect(page).toHaveScreenshot(`board-stale-${scheme}.png`, { mask: dynamic(page) });
      } finally {
        await fh.dispose();
      }
    });

    test("Roadmap loading, then after a failed read", async ({ page }) => {
      const fh = await Fh.start({ ghPRs: [] });
      try {
        await page.clock.install();
        await open(page, fh, shopRepo(fixed()));
        const reads = await Reads.of(page, roadmapReads);
        reads.hold();
        await page.getByRole("tab", { name: "Roadmap" }).click();
        const roadmap = page.getByRole("region", { name: "Roadmap" });
        await expect(roadmap.getByRole("status")).toBeVisible();
        await expect(page).toHaveScreenshot(`roadmap-loading-${scheme}.png`, {
          mask: dynamic(page),
        });

        reads.release();
        await expect(roadmap.getByRole("listitem").filter({ hasText: "Login" })).toBeVisible();
        reads.failing = true;
        await threePolls(page);
        await expect(roadmap).toContainText("Last read 3 min ago");
        await expect(page).toHaveScreenshot(`roadmap-stale-${scheme}.png`, {
          mask: dynamic(page),
        });
      } finally {
        await fh.dispose();
      }
    });

    test("Switcher with results by number", async ({ page }) => {
      const fh = await Fh.start({ ghPRs: [] });
      try {
        await open(page, fh, shopRepo(fixed()));
        await page.getByRole("tab", { name: "Software factory" }).click();
        await expect(page.locator('.column[aria-label="Tickets"]')).toContainText("2 tickets");
        await page.keyboard.press("ControlOrMeta+k");
        const dialog = page.getByRole("dialog", { name: "Switcher" });
        await dialog.getByLabel("Find a Session, Ticket or number").fill("#1");
        await expect(dialog.getByRole("option")).toHaveCount(1);
        await expect(dialog.locator(".pal-foot")).toContainText("cached for 5 min");
        await expect(dialog).toHaveScreenshot(`switcher-${scheme}.png`, { mask: dynamic(page) });
      } finally {
        await fh.dispose();
      }
    });

    // A closed Ticket after the open one with the same number, dimmed (#255).
    test("Switcher with a closed item", async ({ page }) => {
      const fh = await Fh.start({ ghPRs: [] });
      try {
        const slug = test.info().titlePath.slice(1).join("-").replace(/\W+/g, "-");
        const repo = tempRepoWith(
          "shop",
          {
            ".scratch/login/spec.md": "# Login\n",
            ".scratch/login/issues/01-form.md": ticket("01", "Login form", "None"),
            ".scratch/search/spec.md": "# Search\n",
            ".scratch/search/issues/01-box.md":
              "# 01: Search box\n\n**Blocked by:** None\n\n**Status:** done\n",
          },
          path.join(tmpdir(), "fh-visual", slug),
        );
        await open(page, fh, repo);
        await page.getByRole("tab", { name: "Software factory" }).click();
        await page.keyboard.press("ControlOrMeta+k");
        const dialog = page.getByRole("dialog", { name: "Switcher" });
        await dialog.getByLabel("Find a Session, Ticket or number").fill("#1");
        await expect(dialog.getByRole("option")).toHaveCount(2);
        await expect(dialog.locator(".pal-foot")).toContainText("1 closed");
        // The closed row fades in; wait for it to settle.
        await expect(dialog.locator("li.closed")).toHaveCSS("opacity", "1");
        await expect(dialog).toHaveScreenshot(`switcher-closed-${scheme}.png`, {
          mask: dynamic(page),
        });
      } finally {
        await fh.dispose();
      }
    });

    // Autopilot status badges (#203): first with Autopilot off, then one
    // Feature running with its live pulse (#205), one waiting at Spec
    // approval, one outside Now without a badge.
    test("Software factory board with Autopilot badges", async ({ page }) => {
      const fh = await Fh.start({
        ghPRs: [],
        agentScript: {
          default: [
            {
              tool: {
                id: "t1",
                title: "Edit web/src/Board.tsx",
                kind: "edit",
                status: "in_progress",
              },
            },
            { sleepMs: 60_000 },
          ],
        },
        verdict: "done",
      });
      try {
        const slug = test.info().titlePath.slice(1).join("-").replace(/\W+/g, "-");
        const repo = tempRepoWith(
          "shop",
          {
            ".scratch/login/spec.md":
              "# Login\n\n**Roadmap:** now\n\n**Status:** ready-for-agent\n",
            ".scratch/login/issues/01-form.md": ticket("01", "Login form", "None"),
            ".scratch/search/spec.md": "# Search\n\n**Roadmap:** now\n\n**Status:** needs-triage\n",
            ".scratch/billing/spec.md": "# Billing\n\n**Roadmap:** next\n",
          },
          path.join(tmpdir(), "fh-visual", slug),
        );
        await open(page, fh, repo);
        await page.getByRole("tab", { name: "Software factory" }).click();
        // Autopilot off: the Features in Now link to the switch.
        await expect(page.getByRole("button", { name: /Turn on/ })).toHaveCount(2);
        await expect(page).toHaveScreenshot(`board-autopilot-off-${scheme}.png`, {
          mask: dynamic(page),
        });
        await page
          .getByRole("region", { name: "Projects" })
          .getByRole("checkbox", { name: "Autopilot" })
          .click();
        const badges = page.getByRole("img", { name: /^Autopilot status/ });
        await expect(badges).toHaveCount(2);
        await expect(badges.first()).toHaveAccessibleName(
          "Autopilot status: Waiting at Approve spec",
        );
        await expect(badges.last()).toHaveAccessibleName(
          "Autopilot status: Running /implement on #01",
        );
        await expect(page.locator(".ap-live")).toHaveText("Edit web/src/Board.tsx");
        await expect(page).toHaveScreenshot(`board-autopilot-${scheme}.png`, {
          mask: dynamic(page),
        });
      } finally {
        await fh.dispose();
      }
    });

    // The Roadmap (#214): two Projects' Features in Now, Next and Later, with
    // their Autopilot status (#216): shop has Autopilot off, so Login links to
    // the switch; notes has it on, so its unapproved Themes waits at Approve
    // spec. (Not shop: Login has a Ticket, and Autopilot would start an Agent.)
    test("Roadmap", async ({ page }) => {
      const fh = await Fh.start({ ghPRs: [] });
      try {
        const slug = test.info().titlePath.slice(1).join("-").replace(/\W+/g, "-");
        const parent = path.join(tmpdir(), "fh-visual", slug);
        const shop = tempRepoWith(
          "shop",
          {
            ".scratch/login/spec.md": "# Login\n\n**Roadmap:** now\n",
            ".scratch/login/issues/01-form.md": ticket("01", "Login form", "None"),
            ".scratch/search/spec.md": "# Search\n\n**Roadmap:** next\n",
          },
          path.join(parent, "a"),
        );
        const notes = tempRepoWith(
          "notes",
          {
            ".scratch/tags/spec.md": "# Tags\n",
            ".scratch/themes/spec.md": "# Themes\n\n**Roadmap:** now\n",
          },
          path.join(parent, "b"),
        );
        await open(page, fh, shop);
        const projects = page.getByRole("region", { name: "Projects" });
        await projects.getByRole("button", { name: "+ Add Project" }).click();
        await projects.getByLabel("Path to a git repository").fill(notes);
        await projects.getByRole("button", { name: "Add", exact: true }).click();
        await expect(projects).toContainText("notes");
        await projects.getByRole("checkbox", { name: "Autopilot" }).last().click();
        await page.getByRole("tab", { name: "Roadmap" }).click();
        const now = page.getByRole("region", { name: "Now", exact: true });
        await expect(now.getByRole("listitem")).toHaveCount(2);
        await expect(now.getByRole("img", { name: /^Autopilot status/ })).toHaveText([
          /Autopilot off/,
          /Approve spec/,
        ]);
        await expect(page).toHaveScreenshot(`roadmap-${scheme}.png`, { mask: dynamic(page) });
      } finally {
        await fh.dispose();
      }
    });

    // A Roadmap card whose Autopilot turn waits on a permission request
    // (#561): the badge names the tool and links to the Inbox item. The
    // turn holds on a gate the test never opens.
    test("Roadmap card waiting on a permission", async ({ page }) => {
      const gate = path.join(mkdtempSync(path.join(tmpdir(), "fh-gate-")), "gate");
      const fh = await Fh.start({
        ghPRs: [],
        agentScript: {
          default: [
            { permission: { id: "t1", title: "Edit web/src/Board.tsx", kind: "edit" } },
            { waitFile: gate },
          ],
        },
        verdict: "asking",
      });
      try {
        const shop = tempRepoWith(
          "shop",
          {
            ".scratch/login/spec.md":
              "# Login\n\n**Roadmap:** now\n\n**Status:** ready-for-agent\n",
            ".scratch/login/issues/01-form.md": ticket("01", "Login form", "None"),
          },
          fixed().parent,
        );
        await open(page, fh, shop);
        await page
          .getByRole("region", { name: "Projects" })
          .getByRole("checkbox", { name: "Autopilot" })
          .click();
        await page.getByRole("tab", { name: "Roadmap" }).click();
        const card = page.getByRole("region", { name: "Now", exact: true }).getByRole("listitem");
        await expect(card.getByRole("img", { name: /^Autopilot status/ })).toHaveAccessibleName(
          "Autopilot status: Waiting at Permission: allow Edit web/src/Board.tsx",
        );
        await expect(card).toHaveScreenshot(`roadmap-card-permission-${scheme}.png`, {
          mask: dynamic(page),
        });
      } finally {
        await fh.dispose();
      }
    });

    // Approve spec in the Inbox (#229): Search, in Now and unapproved, waits
    // at Approve spec once Autopilot is on. Nothing is Startable, so
    // Autopilot starts no Agent.
    test("Inbox with Approve spec", async ({ page }) => {
      const fh = await Fh.start({ ghPRs: [] });
      try {
        const slug = test.info().titlePath.slice(1).join("-").replace(/\W+/g, "-");
        const repo = tempRepoWith(
          "shop",
          {
            ".scratch/search/spec.md": "# Search\n\n**Roadmap:** now\n\n**Status:** needs-triage\n",
          },
          path.join(tmpdir(), "fh-visual", slug),
        );
        await open(page, fh, repo);
        await page
          .getByRole("region", { name: "Projects" })
          .getByRole("checkbox", { name: "Autopilot" })
          .click();
        await page.getByRole("tab", { name: /^Inbox/ }).click();
        await expect(
          page
            .getByRole("group", { name: "Approve spec: Search" })
            .getByText(".scratch/search/spec.md"),
        ).toBeVisible();
        await expect(page).toHaveScreenshot(`inbox-approve-spec-${scheme}.png`, {
          mask: dynamic(page),
        });
      } finally {
        await fh.dispose();
      }
    });

    // Screenshot review in the Inbox (#226): PR #5 changes web/src, so after
    // Autopilot's review it waits here with the Agent's screenshot.
    test("Inbox with Screenshot review", async ({ page }) => {
      const slug = test.info().titlePath.slice(1).join("-").replace(/\W+/g, "-");
      const setup = await startScreenshotReview(path.join(tmpdir(), "fh-visual", slug));
      try {
        const item = await reachScreenshotReview(page, setup);
        await expect(item.locator(".shot img")).toHaveJSProperty("complete", true);
        await expect(page).toHaveScreenshot(`inbox-screenshot-review-${scheme}.png`, {
          mask: dynamic(page),
        });
      } finally {
        await setup.fh.dispose();
      }
    });

    test("Feature page", async ({ page }) => {
      const fh = await Fh.start({ ghPRs: [] });
      try {
        await open(page, fh, shopRepo(fixed()));
        await page.getByRole("tab", { name: "Software factory" }).click();
        await page
          .locator('.column[aria-label="Tickets"]')
          .getByRole("button", { name: /Login/ })
          .click();
        await expect(page.getByRole("region", { name: "Feature Login" })).toContainText(
          "Start Session",
        );
        await expect(page).toHaveScreenshot(`feature-${scheme}.png`, { mask: dynamic(page) });
      } finally {
        await fh.dispose();
      }
    });

    // The flow graph (#206): 01 merged back, 02 failed to start once and
    // now runs (Autopilot is here), 03 blocked by 02.
    test("Feature page with the flow graph", async ({ page }) => {
      const slug = test.info().titlePath.slice(1).join("-").replace(/\W+/g, "-");
      const repo = tempRepoWith(
        "shop",
        {
          ".scratch/login/spec.md": "# Login\n\n**Roadmap:** now\n\n**Status:** ready-for-agent\n",
          ".scratch/login/issues/01-form.md":
            "# 01: Login form\n\n**Blocked by:** None\n\n**Status:** done\n",
          ".scratch/login/issues/02-cookie.md": ticket("02", "Session cookie", "None"),
          ".scratch/login/issues/03-logout.md": ticket("03", "Logout", "02"),
        },
        path.join(tmpdir(), "fh-visual", slug),
      );
      const at = (n: string, skill: string) => ({
        project: repo,
        feature: "login",
        ticket: n,
        skill,
        time: "2026-11-27T10:00:00Z",
      });
      const fh = await Fh.start({
        ghPRs: [],
        agentScript: { default: [{ sleepMs: 60_000 }] },
        verdict: "done",
        autopilotHistory: [
          { ...at("", "to-tickets"), kind: "skill", session: "gone-0" },
          { ...at("", "to-tickets"), kind: "classified", session: "gone-0", verdict: "done" },
          { ...at("01", "implement"), kind: "skill", session: "gone-1" },
          { ...at("01", "implement"), kind: "classified", session: "gone-1", verdict: "done" },
          { ...at("01", "code-review"), kind: "stop", reason: "merge" },
          { ...at("02", "implement"), kind: "failed", error: "the Agent didn't start" },
        ],
      });
      try {
        await open(page, fh, repo);
        await page.getByRole("tab", { name: "Software factory" }).click();
        await page
          .locator(".column")
          .getByRole("button", { name: /^Login/ })
          .click();
        await page
          .getByRole("region", { name: "Projects" })
          .getByRole("checkbox", { name: "Autopilot" })
          .click();
        const graph = page.getByRole("group", { name: /^Flow graph of Login/ });
        await expect(
          graph.locator('.fl-node[data-ticket="02"][data-state="running"][data-current]'),
        ).toBeVisible();
        await expect(page.getByRole("region", { name: "Feature Login" })).toHaveScreenshot(
          `feature-flow-${scheme}.png`,
          { mask: dynamic(page) },
        );
      } finally {
        await fh.dispose();
      }
    });

    // The Loop view (#114): Login as on the Feature page above, 02 running;
    // Search waits at Approve spec; the classifier has no calls yet.
    test("Loop view", async ({ page }) => {
      const slug = test.info().titlePath.slice(1).join("-").replace(/\W+/g, "-");
      const repo = tempRepoWith(
        "shop",
        {
          ".scratch/login/spec.md": "# Login\n\n**Roadmap:** now\n\n**Status:** ready-for-agent\n",
          ".scratch/login/issues/01-form.md":
            "# 01: Login form\n\n**Blocked by:** None\n\n**Status:** done\n",
          ".scratch/login/issues/02-cookie.md": ticket("02", "Session cookie", "None"),
          ".scratch/login/issues/03-logout.md": ticket("03", "Logout", "02"),
          ".scratch/search/spec.md": "# Search\n\n**Roadmap:** now\n\n**Status:** needs-triage\n",
        },
        path.join(tmpdir(), "fh-visual", slug),
      );
      const at = (n: string, skill: string) => ({
        project: repo,
        feature: "login",
        ticket: n,
        skill,
        time: "2026-11-27T10:00:00Z",
      });
      const fh = await Fh.start({
        ghPRs: [],
        agentScript: { default: [{ sleepMs: 60_000 }] },
        verdict: "done",
        autopilotHistory: [
          { ...at("", "to-tickets"), kind: "skill", session: "gone-0" },
          { ...at("", "to-tickets"), kind: "classified", session: "gone-0", verdict: "done" },
          { ...at("01", "implement"), kind: "skill", session: "gone-1" },
          { ...at("01", "implement"), kind: "classified", session: "gone-1", verdict: "done" },
          { ...at("01", "code-review"), kind: "stop", reason: "merge" },
          { ...at("02", "implement"), kind: "failed", error: "the Agent didn't start" },
        ],
      });
      try {
        await open(page, fh, repo);
        await page.getByRole("tab", { name: "Loop" }).click();
        const loop = page.getByRole("region", { name: "Loop", exact: true });
        await loop.getByRole("checkbox", { name: "Autopilot for shop" }).click();
        await expect(
          loop.locator('.fl-node[data-ticket="02"][data-state="running"][data-current]'),
        ).toBeVisible();
        await expect(
          loop.locator('.fl-node[data-name="spec-approval"][data-state="waiting"][data-current]'),
        ).toBeVisible();
        await expect(loop.getByRole("group", { name: "Turn-end classifier" })).toBeVisible();
        await expect(page).toHaveScreenshot(`loop-${scheme}.png`, { mask: dynamic(page) });
      } finally {
        await fh.dispose();
      }
    });

    test("Session with a permission card", async ({ page }) => {
      const fh = await Fh.start({
        ghPRs: [],
        agentScript: {
          default: [
            { say: "I'll clean up the build folder." },
            {
              permission: {
                id: "t1",
                title: "rm -rf build",
                kind: "execute",
                command: "rm -rf build",
              },
            },
          ],
        },
      });
      try {
        await open(page, fh, shopRepo(fixed()));
        await page.getByRole("button", { name: "+ New Session" }).click();
        const form = page.getByRole("form", { name: "New Session" });
        await form.getByRole("radio", { name: /main/ }).check();
        await form.getByLabel("Starting prompt (optional)").fill("clean up");
        await form.getByRole("button", { name: "Start Session" }).click();
        const conversation = page.getByRole("region", { name: /^Session / });
        await expect(
          conversation.getByRole("group", { name: "Permission: rm -rf build" }),
        ).toBeVisible();
        await expect(conversation.locator(".mhead .state")).toHaveText("Waiting");
        await expect(page).toHaveScreenshot(`session-${scheme}.png`, { mask: dynamic(page) });
      } finally {
        await fh.dispose();
      }
    });

    // The mockup's "Rail: Agent worktrees under #10, expanded" (#345).
    test("Rail with Agent worktrees under a Session", async ({ page }) => {
      const fh = await Fh.start({ ghPRs: [], agentScript: {} });
      try {
        await page.goto(fh.launchURL);
        await expect(page.locator("[data-connection]")).toHaveAttribute("data-connection", "open");
        await startWithAgentWorktrees(page, shopRepo(fixed()));
        const sessions = page.getByRole("region", { name: "Sessions" });
        await expect(sessions.locator(".srow .state")).toHaveText("Idle");
        await sessions.getByRole("button", { name: /2 Agent worktrees/ }).click();
        await expect(sessions.getByRole("list", { name: /^Agent worktrees of / })).toBeVisible();
        await page.mouse.move(900, 700); // no hover on the toggle
        await expect(
          page.getByRole("navigation", { name: "Sessions and Projects" }),
        ).toHaveScreenshot(`rail-agent-worktrees-${scheme}.png`, { mask: dynamic(page) });
      } finally {
        await fh.dispose();
      }
    });

    // The rail's groups (#514): Loose first, because its Session waits on a
    // permission request, then Spec #12 with two Working Sessions.
    test("Rail grouped by Feature and Loose", async ({ page }) => {
      const fh = await Fh.start({ ghPRs: [], agentScript: groupedRailScript() });
      try {
        const repo = tempRepo("shop", fixed().parent);
        await open(page, fh, repo);
        await startGroupedRail(page, repo);
        const sessions = page.getByRole("region", { name: "Sessions" });
        const loose = sessions.getByRole("group", { name: /^Loose/ });
        await loose.locator(".srow").click();
        const conversation = page.getByRole("region", { name: /^Session / });
        await conversation.getByLabel("Message").fill("tidy up");
        await conversation.getByRole("button", { name: "Send" }).click();
        await expect(loose.locator(".rhead")).toContainText("1 waiting");
        await expect(sessions.getByRole("group").nth(0)).toContainText("Loose");
        await page.mouse.move(900, 700); // no hover on a row
        await expect(
          page.getByRole("navigation", { name: "Sessions and Projects" }),
        ).toHaveScreenshot(`rail-groups-${scheme}.png`, { mask: dynamic(page) });
      } finally {
        await fh.dispose();
      }
    });

    test("Projects rail with the Add Project form", async ({ page }) => {
      const fh = await Fh.start({ ghPRs: [] });
      try {
        await open(page, fh, shopRepo(fixed()));
        const projects = page.getByRole("region", { name: "Projects" });
        await projects.getByRole("button", { name: "+ Add Project" }).click();
        await expect(projects.getByRole("form", { name: "Add Project" })).toBeVisible();
        await expect(page).toHaveScreenshot(`projects-${scheme}.png`, { mask: dynamic(page) });
      } finally {
        await fh.dispose();
      }
    });

    // The last fetch of each Project (#559): shop fetched at start, tools'
    // fetch failed with git's message.
    test("Projects rail with a failed fetch", async ({ page }) => {
      const fh = await Fh.start({ ghPRs: [] });
      try {
        const { good, broken } = fetchedRepos(fixed().parent);
        await open(page, fh, good, broken);
        await fh.restart(); // fh fetches the Projects it has at start
        await page.goto(fh.launchURL);
        const projects = page.getByRole("region", { name: "Projects" });
        await expect(projects.getByRole("status", { name: "Fetch of tools failed" })).toBeVisible();
        await expect(projects.locator(".lastfetch time")).toBeVisible();
        await expect(projects).toHaveScreenshot(`projects-fetch-failed-${scheme}.png`, {
          mask: dynamic(page),
        });
      } finally {
        await fh.dispose();
      }
    });
    // The banner under the header (#390): fh 0.3.0-beta.2 and a Releases
    // server on 127.0.0.1 that lists v0.3.0.
    test("Update notice", async ({ page }) => {
      const releases = await FakeReleases.start(["v0.3.0"]);
      const fh = await Fh.start({
        ghPRs: [],
        beta: true,
        releasesURL: releases.url,
        brew: true, // the banner with its Update button (#391)
      });
      try {
        await open(page, fh, shopRepo(fixed()));
        await expect(page.getByRole("status", { name: "Update notice" })).toBeVisible();
        await expect(page).toHaveScreenshot(`update-notice-${scheme}.png`, { mask: dynamic(page) });
      } finally {
        await fh.dispose();
        await releases.stop();
      }
    });

    // Merge PR #N in the Inbox (#292): Ticket #11's PR #5, opened by hand,
    // with both checks passed.
    test("Inbox with Merge PR", async ({ page }) => {
      const PATH = greenPRPath();
      const fh = await Fh.start({ env: { PATH } });
      try {
        const slug = test.info().titlePath.slice(1).join("-").replace(/\W+/g, "-");
        const repo = withOrigin(
          tempRepo("shop", path.join(tmpdir(), "fh-visual", slug)),
          "git@github.com:someone/shop.git",
        );
        await open(page, fh, repo);
        await page.getByRole("tab", { name: /^Inbox/ }).click();
        await expect(
          page.getByRole("group", { name: "Merge PR #5: Login form" }).locator(".chk"),
        ).toHaveCount(2);
        await expect(page).toHaveScreenshot(`inbox-merge-pr-${scheme}.png`, {
          mask: dynamic(page),
          animations: "disabled",
        });
      } finally {
        await fh.dispose();
      }
    });

    // Close Spec #N in the Inbox (#298): Spec #10, whose Tickets #11 and
    // #12 are closed, each with a merged PR.
    test("Inbox with Close Spec", async ({ page }) => {
      const PATH = fakeGhPath(
        [
          { number: 10, title: "Login", labels: ["ready-for-agent"], subIssues: [11, 12] },
          {
            number: 11,
            title: "Login form",
            state: "CLOSED",
            labels: ["ready-for-agent"],
            parent: 10,
          },
          {
            number: 12,
            title: "Error messages",
            state: "CLOSED",
            labels: ["ready-for-agent"],
            parent: 10,
          },
        ],
        {
          prs: [
            { number: 5, headRefName: "11-login-form", state: "MERGED" },
            { number: 7, headRefName: "12-error-messages", state: "MERGED" },
          ],
        },
      );
      const fh = await Fh.start({ env: { PATH } });
      try {
        const slug = test.info().titlePath.slice(1).join("-").replace(/\W+/g, "-");
        const repo = withOrigin(
          tempRepo("shop", path.join(tmpdir(), "fh-visual", slug)),
          "git@github.com:someone/shop.git",
        );
        await open(page, fh, repo);
        await page.getByRole("tab", { name: /^Inbox/ }).click();
        await expect(
          page.getByRole("group", { name: "Close Spec #10: Login" }).getByRole("listitem"),
        ).toHaveCount(2);
        await expect(page).toHaveScreenshot(`inbox-close-spec-${scheme}.png`, {
          mask: dynamic(page),
          animations: "disabled",
        });
      } finally {
        await fh.dispose();
      }
    });

    // Idle says why (#560): Spec #10 in Now, with Autopilot on. Ticket
    // #11's PR #5, opened by hand, waits for the merge, and Ticket #12 is
    // blocked by #11. Nothing is Startable, so Autopilot starts no Agent.
    test("Idle reason on the badge, the Roadmap card and the Feature page", async ({ page }) => {
      const PATH = fakeGhPath(
        [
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
        ],
        {
          prs: [
            {
              number: 5,
              title: "Login form",
              headRefName: "11-login-form",
              state: "OPEN",
              url: "https://github.com/someone/shop/pull/5",
              headRefOid: "c0ffee5",
              statusCheckRollup: [{ name: "ubuntu", status: "COMPLETED", conclusion: "SUCCESS" }],
            },
          ],
        },
      );
      const fh = await Fh.start({ env: { PATH }, agentScript: {} });
      try {
        const slug = test.info().titlePath.slice(1).join("-").replace(/\W+/g, "-");
        const repo = withOrigin(
          tempRepo("shop", path.join(tmpdir(), "fh-visual", slug)),
          "git@github.com:someone/shop.git",
        );
        await open(page, fh, repo);
        await page
          .getByRole("region", { name: "Projects" })
          .getByRole("checkbox", { name: "Autopilot" })
          .click();
        await page.getByRole("tab", { name: "Roadmap" }).click();
        const now = page.getByRole("region", { name: "Now", exact: true });
        const card = now.getByRole("listitem").filter({ hasText: "Login" });
        await expect(
          card.getByRole("button", { name: "PR #5 waits for your merge" }),
        ).toBeVisible();
        await expect(card).toHaveScreenshot(`roadmap-card-idle-reason-${scheme}.png`, {
          mask: dynamic(page),
        });
        await card.getByRole("img", { name: /^Autopilot status/ }).hover();
        await expect(card.getByRole("tooltip")).toBeVisible();
        await expect(now).toHaveScreenshot(`idle-reason-tooltip-${scheme}.png`, {
          mask: dynamic(page),
        });
        await card.getByRole("button", { name: "Open" }).click();
        const reasons = page.getByRole("list", { name: "Why Autopilot is idle" });
        await expect(reasons.getByRole("listitem")).toHaveCount(2);
        await expect(page.getByRole("region", { name: "Feature Login" })).toHaveScreenshot(
          `feature-idle-reasons-${scheme}.png`,
          { mask: dynamic(page) },
        );
      } finally {
        await fh.dispose();
      }
    });

    // Project busy with #N (#562): Specs #10 Login and #20 Search are in
    // Now, each with a Startable Ticket. Login's /implement #11 holds on a
    // gate file nobody opens, so Search stays idle, busy with #10.
    test("Roadmap card with Project busy with #N", async ({ page }) => {
      const PATH = fakeGhPath([
        { number: 10, title: "Login", labels: ["ready-for-agent", "roadmap:now"], subIssues: [11] },
        { number: 11, title: "Login form", labels: ["ready-for-agent"], parent: 10 },
        {
          number: 20,
          title: "Search",
          labels: ["ready-for-agent", "roadmap:now"],
          subIssues: [21],
        },
        { number: 21, title: "Search box", labels: ["ready-for-agent"], parent: 20 },
      ]);
      const gate = path.join(mkdtempSync(path.join(tmpdir(), "fh-gate-")), "gate");
      const fh = await Fh.start({
        env: { PATH },
        agentScript: { default: [{ waitFile: gate }, { say: "Done." }] },
        verdict: "done",
      });
      try {
        const repo = withOrigin(
          tempRepo("shop", fixed().parent),
          "git@github.com:someone/shop.git",
        );
        await open(page, fh, repo);
        await autopilotOn(page, repo, 1);
        await page.getByRole("tab", { name: "Roadmap" }).click();
        const card = page
          .getByRole("region", { name: "Now", exact: true })
          .getByRole("listitem")
          .filter({ hasText: "Search" });
        await expect(card.locator(".ap-why")).toHaveText("Project busy with #10");
        await expect(card).toHaveScreenshot(`roadmap-card-project-busy-${scheme}.png`, {
          mask: dynamic(page),
        });
      } finally {
        await fh.dispose();
      }
    });

    // Machine busy (#354): Login's turn in shop reaches max_turns = 1, so
    // Audit in notes waits. The turn holds on a gate file nobody opens.
    test("Machine busy tooltip", async ({ page }) => {
      const fh = await startMachineBusy("never");
      try {
        await machineBusy(page, fh, fixed().parent);
        const now = page.getByRole("region", { name: "Now", exact: true });
        const card = now.getByRole("listitem").filter({ hasText: "Audit" });
        await expect(card.locator(".ap-why")).toHaveText("Machine busy");
        await card.getByRole("img", { name: /^Autopilot status/ }).hover();
        await expect(card.getByRole("tooltip")).toHaveText("Machine busy");
        await expect(card.getByRole("tooltip")).toBeVisible();
        await expect(now).toHaveScreenshot(`machine-busy-tooltip-${scheme}.png`, {
          mask: dynamic(page),
          animations: "disabled",
        });
      } finally {
        await fh.dispose();
      }
    });

    // Autopilot turns at once (#352): Login and Search run, Audit waits, and
    // the rail shows the control beside shop's switch. The turns hold on a
    // gate file nobody opens.
    test("Two Features running at once and the turns at once", async ({ page }) => {
      const gate = path.join(mkdtempSync(path.join(tmpdir(), "fh-gate-")), "gate");
      const tool = {
        id: "t1",
        title: "Edit web/src/Board.tsx",
        kind: "edit",
        status: "in_progress",
      };
      const fh = await Fh.start({
        env: { PATH: fakeGhPath(threeInNow) },
        agentScript: { default: [{ tool }, { waitFile: gate }] },
        verdict: "done",
      });
      try {
        const at = fixed().parent;
        const shop = withOrigin(tempRepo("shop", at), "git@github.com:someone/shop.git");
        // tempRepo empties the folder it gets, so notes has its own.
        await open(page, fh, shop, tempRepo("notes", path.join(at, "more")));
        await autopilotOn(page, shop, 2);
        await page.getByRole("tab", { name: "Roadmap" }).click();
        const now = page.getByRole("region", { name: "Now", exact: true });
        await expect(now.locator(".ap-live")).toHaveText([tool.title, tool.title]);
        // Audit names both, lowest issue number first (#353).
        await expect(now.locator(".ap-why")).toHaveText("Project busy with #10, #20");
        await expect(now).toHaveScreenshot(`roadmap-two-running-${scheme}.png`, {
          mask: dynamic(page),
        });
        const projects = page.getByRole("region", { name: "Projects" });
        await expect(projects.locator(".wt")).toHaveCount(4);
        await expect(projects).toHaveScreenshot(`projects-turns-at-once-${scheme}.png`, {
          mask: dynamic(page),
        });
        await now
          .getByRole("listitem")
          .filter({ hasText: "Audit" })
          .getByRole("button", { name: "Open" })
          .click();
        const line = page.getByRole("group", { name: "Autopilot for shop" });
        await expect(line).toHaveScreenshot(`feature-switch-line-${scheme}.png`);
      } finally {
        await fh.dispose();
      }
    });

    // Conflicts with main in the Inbox (#295): Ticket #11's PR #5, opened
    // by hand, conflicts with main, and no Session runs on its branch.
    test("Inbox with Conflicts with main", async ({ page }) => {
      const PATH = greenPRPath("DIRTY");
      const fh = await Fh.start({ env: { PATH }, agentScript: {} });
      try {
        const slug = test.info().titlePath.slice(1).join("-").replace(/\W+/g, "-");
        const repo = withOrigin(
          tempRepo("shop", path.join(tmpdir(), "fh-visual", slug)),
          "git@github.com:someone/shop.git",
        );
        await open(page, fh, repo);
        await page.getByRole("tab", { name: /^Inbox/ }).click();
        await expect(
          page
            .getByRole("group", { name: "Conflicts with main: PR #5, Login form" })
            .getByRole("button", { name: "Ask the Agent to fix" }),
        ).toBeVisible();
        await expect(page).toHaveScreenshot(`inbox-conflicts-with-main-${scheme}.png`, {
          mask: dynamic(page),
          animations: "disabled",
        });
      } finally {
        await fh.dispose();
      }
    });

    // "#N has a branch but no Session" in the Inbox (#564): Spec #10 is
    // outside Now, and Ticket #11's branch has a commit and no Worktree.
    test("Inbox with a branch but no Session", async ({ page }) => {
      const PATH = fakeGhPath(
        [
          { number: 10, title: "Login", labels: ["ready-for-agent"], subIssues: [11] },
          { number: 11, title: "Login form", labels: ["ready-for-agent"], parent: 10 },
        ],
        { prs: [] },
      );
      const fh = await Fh.start({ env: { PATH }, agentScript: {} });
      try {
        const repo = withOrigin(
          tempRepo("shop", fixed().parent),
          "git@github.com:someone/shop.git",
        );
        withLeftoverBranch(repo, "11-login-form");
        await open(page, fh, repo);
        await page.getByRole("tab", { name: /^Inbox/ }).click();
        await expect(
          page
            .getByRole("group", { name: "#11 has a branch but no Session: Login form" })
            .getByRole("button", { name: "Resume" }),
        ).toBeVisible();
        await expect(page).toHaveScreenshot(`inbox-branch-no-session-${scheme}.png`, {
          mask: dynamic(page),
          animations: "disabled",
        });
      } finally {
        await fh.dispose();
      }
    });

    // The Discard branch dialog on that item (#565): the commits that
    // would be lost, and that the branch on GitHub stays.
    test("Discard branch dialog", async ({ page }) => {
      const PATH = fakeGhPath(
        [
          { number: 10, title: "Login", labels: ["ready-for-agent"], subIssues: [11] },
          { number: 11, title: "Login form", labels: ["ready-for-agent"], parent: 10 },
        ],
        { prs: [] },
      );
      const fh = await Fh.start({ env: { PATH }, agentScript: {} });
      try {
        const repo = withOrigin(
          tempRepo("shop", fixed().parent),
          "git@github.com:someone/shop.git",
        );
        withLeftoverBranch(repo, "11-login-form");
        await open(page, fh, repo);
        await page.getByRole("tab", { name: /^Inbox/ }).click();
        await page
          .getByRole("group", { name: "#11 has a branch but no Session: Login form" })
          .getByRole("button", { name: "Discard branch" })
          .click();
        const dialog = page.getByRole("dialog", { name: "Discard 11-login-form?" });
        await expect(dialog).toContainText("Start the login form");
        await expect(page).toHaveScreenshot(`discard-branch-dialog-${scheme}.png`, {
          // The commit's SHA changes with the time it was made.
          mask: [...dynamic(page), dialog.getByRole("list").locator(".mono")],
          animations: "disabled",
        });
      } finally {
        await fh.dispose();
      }
    });

    // The same dialog when an Exited Session is in the branch's Worktree:
    // it names the Session, and Discard closes it as Remove Worktree does.
    test("Discard branch dialog with an Exited Session", async ({ page }) => {
      const PATH = fakeGhPath(
        [
          { number: 10, title: "Login", labels: ["ready-for-agent"], subIssues: [11] },
          { number: 11, title: "Login form", labels: ["ready-for-agent"], parent: 10 },
        ],
        { prs: [] },
      );
      const repo = withOrigin(tempRepo("shop", fixed().parent), "git@github.com:someone/shop.git");
      withLeftoverBranch(repo, "11-login-form");
      const wt = withFhWorktree(repo, "11-login-form");
      const fh = await Fh.start({
        env: { PATH },
        agentScript: { onStart: [{ exit: 1 }] }, // the Session exits as it starts
        createdWorktrees: [wt],
      });
      try {
        await open(page, fh, repo);
        const id = await page.evaluate(
          async ({ project, worktree }) => {
            const r = await fetch("/api/sessions", {
              method: "POST",
              headers: { "Content-Type": "application/json" },
              body: JSON.stringify({ project, worktree, agent: "claude" }),
            });
            return ((await r.json()) as { id: string }).id;
          },
          { project: repo, worktree: wt },
        );
        await expect
          .poll(() =>
            page.evaluate(
              async (id) =>
                ((await (await fetch(`/api/sessions/${id}`)).json()) as { state: string }).state,
              id,
            ),
          )
          .toBe("exited");
        await page.getByRole("tab", { name: /^Inbox/ }).click();
        await page
          .getByRole("group", { name: "#11 has a branch but no Session: Login form" })
          .getByRole("button", { name: "Discard branch" })
          .click();
        const dialog = page.getByRole("dialog", { name: "Discard 11-login-form?" });
        await expect(dialog).toContainText("Closes the Session 11-login-form (Exited)");
        await expect(page).toHaveScreenshot(`discard-branch-dialog-session-${scheme}.png`, {
          // The commit's SHA changes with the time it was made.
          mask: [...dynamic(page), dialog.getByRole("list").first().locator(".mono")],
          animations: "disabled",
        });
      } finally {
        await fh.dispose();
      }
    });

    // Remove Worktree on a merged Worktree with an Idle Session (#566): the
    // one confirm names the Session it closes.
    test("Remove Worktree dialog", async ({ page }) => {
      const fh = await Fh.start({ ghPRs: [], agentScript: {} });
      try {
        const repo = tempRepo("shop", fixed().parent);
        await open(page, fh, repo);
        const status = await page.evaluate(async (project) => {
          const r = await fetch("/api/sessions", {
            method: "POST",
            headers: { "Content-Type": "application/json" },
            body: JSON.stringify({ project, branch: "7-login", agent: "claude" }),
          });
          return r.status;
        }, repo);
        expect(status).toBe(201);
        const wt = path.join(path.dirname(repo), "shop.worktrees", "7-login");
        const git = (cwd: string, ...args: string[]) =>
          execFileSync("git", args, { cwd, env: gitEnv });
        writeFileSync(path.join(wt, "login.txt"), "login\n");
        git(wt, "add", "login.txt");
        git(wt, "commit", "-q", "-m", "Login form");
        git(repo, "merge", "-q", "--ff-only", "7-login");
        const row = page
          .getByRole("region", { name: "Projects" })
          .locator(".wt")
          .filter({ hasText: "7-login" });
        await expect(row.locator(".dot")).toHaveAccessibleName("Idle");
        await row.getByRole("button", { name: /^Remove Worktree / }).click();
        const dialog = page.getByRole("dialog", { name: "Remove Worktree?" });
        await expect(dialog).toContainText("Closes the Session 7-login (Idle)");
        await expect(page).toHaveScreenshot(`remove-worktree-dialog-${scheme}.png`, {
          mask: dynamic(page),
          animations: "disabled",
        });
      } finally {
        await fh.dispose();
      }
    });

    // The same PR on its Ticket row: the conflicts with main chip and Ask
    // the Agent to fix in place of Merge.
    test("Ticket row with Ask the Agent to fix", async ({ page }) => {
      const PATH = greenPRPath("DIRTY");
      const fh = await Fh.start({ env: { PATH }, agentScript: {} });
      try {
        const slug = test.info().titlePath.slice(1).join("-").replace(/\W+/g, "-");
        const repo = withOrigin(
          tempRepo("shop", path.join(tmpdir(), "fh-visual", slug)),
          "git@github.com:someone/shop.git",
        );
        await open(page, fh, repo);
        await page.getByRole("tab", { name: "Software factory" }).click();
        await page.locator(".column").getByRole("button", { name: /Login/ }).click();
        await expect(page.getByRole("button", { name: "Ask the Agent to fix" })).toBeVisible();
        await expect(page).toHaveScreenshot(`ticket-row-ask-the-agent-to-fix-${scheme}.png`, {
          mask: dynamic(page),
          animations: "disabled",
        });
      } finally {
        await fh.dispose();
      }
    });

    // Update branch for a PR that is behind main (#293): the Ticket row
    // with Update branch in place of Merge.
    test("Ticket row with Update branch", async ({ page }) => {
      const PATH = greenPRPath("BEHIND");
      const fh = await Fh.start({ env: { PATH } });
      try {
        const slug = test.info().titlePath.slice(1).join("-").replace(/\W+/g, "-");
        const repo = withOrigin(
          tempRepo("shop", path.join(tmpdir(), "fh-visual", slug)),
          "git@github.com:someone/shop.git",
        );
        await open(page, fh, repo);
        await page.getByRole("tab", { name: "Software factory" }).click();
        await page.locator(".column").getByRole("button", { name: /Login/ }).click();
        await expect(page.getByRole("button", { name: "Update branch" })).toBeVisible();
        await expect(page).toHaveScreenshot(`ticket-row-update-branch-${scheme}.png`, {
          mask: dynamic(page),
          animations: "disabled",
        });
      } finally {
        await fh.dispose();
      }
    });

    // The same PR in the Inbox: the Merge PR #N item offers Update branch.
    test("Inbox with Update branch", async ({ page }) => {
      const PATH = greenPRPath("BEHIND");
      const fh = await Fh.start({ env: { PATH } });
      try {
        const slug = test.info().titlePath.slice(1).join("-").replace(/\W+/g, "-");
        const repo = withOrigin(
          tempRepo("shop", path.join(tmpdir(), "fh-visual", slug)),
          "git@github.com:someone/shop.git",
        );
        await open(page, fh, repo);
        await page.getByRole("tab", { name: /^Inbox/ }).click();
        await expect(
          page
            .getByRole("group", { name: "Merge PR #5: Login form" })
            .getByRole("button", { name: "Update branch" }),
        ).toBeVisible();
        await expect(page).toHaveScreenshot(`inbox-update-branch-${scheme}.png`, {
          mask: dynamic(page),
          animations: "disabled",
        });
      } finally {
        await fh.dispose();
      }
    });

    // After Update branch: the item stays, in the running colours, while
    // the checks run again on the merge commit.
    test("Inbox after Update branch", async ({ page }) => {
      const PATH = greenPRPath("BEHIND");
      const fh = await Fh.start({ env: { PATH } });
      try {
        const slug = test.info().titlePath.slice(1).join("-").replace(/\W+/g, "-");
        const repo = withOrigin(
          tempRepo("shop", path.join(tmpdir(), "fh-visual", slug)),
          "git@github.com:someone/shop.git",
        );
        await open(page, fh, repo);
        await page.getByRole("tab", { name: /^Inbox/ }).click();
        const item = page.getByRole("group", { name: "Merge PR #5: Login form" });
        await item.getByRole("button", { name: "Update branch" }).click();
        await expect(item.locator(".chk.run")).toHaveText("macos");
        await expect(page).toHaveScreenshot(`inbox-after-update-branch-${scheme}.png`, {
          mask: dynamic(page),
          animations: "disabled",
        });
      } finally {
        await fh.dispose();
      }
    });

    test("Merge dialog", async ({ page }) => {
      const PATH = greenPRPath();
      const fh = await Fh.start({ env: { PATH } });
      try {
        const slug = test.info().titlePath.slice(1).join("-").replace(/\W+/g, "-");
        const repo = withOrigin(
          tempRepo("shop", path.join(tmpdir(), "fh-visual", slug)),
          "git@github.com:someone/shop.git",
        );
        await open(page, fh, repo);
        await page.getByRole("tab", { name: "Software factory" }).click();
        await page.locator(".column").getByRole("button", { name: /Login/ }).click();
        await page.getByRole("button", { name: "Merge", exact: true }).click();
        const dialog = page.getByRole("dialog", { name: "Merge PR #5" });
        await expect(dialog.locator(".chk")).toHaveCount(2);
        await expect(page).toHaveScreenshot(`merge-dialog-${scheme}.png`, {
          mask: dynamic(page),
          animations: "disabled",
        });
      } finally {
        await fh.dispose();
      }
    });
  });
}
