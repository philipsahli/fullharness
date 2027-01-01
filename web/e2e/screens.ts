import { expect, type Page } from "@playwright/test";
import { existsSync, mkdirSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";
import { deflateSync } from "node:zlib";
import { Fh } from "./fh";
import { fakeGhPath, setFakeGhPRs, type GhIssue } from "./gh";
import { open } from "./reads";
import { tempFolder, tempRepo, tempRepoWith, ticket, withOrigin, withWorktree } from "./repo";

// shot saves the screen as name.png and name-dark.png in the folder
// FH_SCREENSHOTS names, for the PR's Screenshot review (AGENTS.md, UI
// changes); without it, it does nothing.
export async function shot(page: Page, name: string) {
  const dir = process.env.FH_SCREENSHOTS;
  if (!dir) return;
  mkdirSync(dir, { recursive: true });
  for (const colorScheme of ["light", "dark"] as const) {
    await page.emulateMedia({ colorScheme });
    const file = `${name}${colorScheme === "dark" ? "-dark" : ""}.png`;
    await page.screenshot({ path: path.join(dir, file), animations: "disabled" });
  }
  await page.emulateMedia({ colorScheme: null });
}

// Screenshot review (#226): helpers shared by its e2e and visual tests.

// png encodes a w×h RGB picture, colour(x, y) per pixel, as a PNG file: a
// screenshot the fake Agent "saved", the same bytes on every run.
export function png(w: number, h: number, colour: (x: number, y: number) => number[]): Buffer {
  const raw = Buffer.alloc((w * 3 + 1) * h);
  for (let y = 0; y < h; y++) {
    raw[y * (w * 3 + 1)] = 0; // no filter
    for (let x = 0; x < w; x++) raw.set(colour(x, y), y * (w * 3 + 1) + 1 + x * 3);
  }
  const chunk = (type: string, data: Buffer) => {
    const body = Buffer.concat([Buffer.from(type), data]);
    const len = Buffer.alloc(4);
    len.writeUInt32BE(data.length);
    const crc = Buffer.alloc(4);
    crc.writeUInt32BE(crc32(body));
    return Buffer.concat([len, body, crc]);
  };
  const ihdr = Buffer.alloc(13);
  ihdr.writeUInt32BE(w, 0);
  ihdr.writeUInt32BE(h, 4);
  ihdr.set([8, 2, 0, 0, 0], 8); // 8-bit RGB
  return Buffer.concat([
    Buffer.from([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a]),
    chunk("IHDR", ihdr),
    chunk("IDAT", deflateSync(raw)),
    chunk("IEND", Buffer.alloc(0)),
  ]);
}

function crc32(b: Buffer): number {
  let c = ~0;
  for (const byte of b) {
    c ^= byte;
    for (let k = 0; k < 8; k++) c = (c >>> 1) ^ (0xedb88320 & -(c & 1));
  }
  return ~c >>> 0;
}

// boardShot is a small picture of a changed screen: a rail, a header and
// three cards, enough to tell the preview from an empty box.
export const boardShot = () =>
  png(320, 200, (x, y) => {
    if (x < 70) return [232, 236, 234]; // rail
    if (y < 26) return [255, 255, 255]; // header
    const card = [86, 152, 218].find((left) => x >= left && x < left + 56);
    if (card !== undefined && y > 44 && y < 150) return y < 54 ? [106, 47, 214] : [255, 255, 255];
    return [243, 245, 244];
  });

export type ReviewSetup = { fh: Fh; PATH: string; repo: string; gate: string };

// startScreenshotReview starts fh for a GitHub Feature, Login, with one
// Ticket, #11, whose PR #5 will change web/src/Board.tsx. parent fixes where
// the repo goes, for pixel tests. Dispose its fh in a finally.
export async function startScreenshotReview(parent?: string): Promise<ReviewSetup> {
  const PATH = fakeGhPath(
    [
      {
        number: 10,
        title: "Login",
        labels: ["roadmap:now", "ready-for-agent"],
        subIssues: [11],
      },
      { number: 11, title: "Form", labels: ["ready-for-agent"], parent: 10 },
    ],
    { prViews: { 5: { files: ["web/src/Board.tsx", "internal/app/app.go"] } } },
  );
  const repo = withOrigin(tempRepo("shop", parent), "git@github.com:someone/shop.git");
  const gate = path.join(tempGateDir(), "gate");
  // The implement turn holds until the PR and the screenshot exist, as when
  // the skill makes them; the review turn then ends done at once.
  const fh = await Fh.start({
    env: { PATH },
    agentScript: { default: [{ waitFile: gate }, { say: "Opened PR #5." }] },
    verdict: "done",
  });
  return { fh, PATH, repo, gate };
}

// reachScreenshotReview adds the Project, turns Autopilot on, and plays the
// implement turn: the Agent saves board.png and opens PR #5. Autopilot's
// review then ends done, so the PR waits at Screenshot review. It returns
// the Inbox item.
export async function reachScreenshotReview(page: Page, { fh, PATH, repo, gate }: ReviewSetup) {
  await page.goto(fh.launchURL);
  await expect(page.locator("[data-connection]")).toHaveAttribute("data-connection", "open");
  const projects = page.getByRole("region", { name: "Projects" });
  await projects.getByRole("button", { name: "+ Add Project" }).click();
  await projects.getByLabel("Path to a git repository").fill(repo);
  await projects.getByRole("button", { name: "Add", exact: true }).click();
  await expect(projects).toContainText("main tree");
  await projects.getByRole("checkbox", { name: "Autopilot" }).click();

  // Autopilot starts /implement #11 in a new Worktree on 11-form.
  const worktree = path.join(path.dirname(repo), `${path.basename(repo)}.worktrees`, "11-form");
  await expect.poll(() => existsSync(worktree)).toBe(true);
  const shots = path.join(worktree, ".fh", "screenshots");
  mkdirSync(shots, { recursive: true });
  writeFileSync(path.join(shots, "board.png"), boardShot());
  setFakeGhPRs(PATH, [
    {
      number: 5,
      headRefName: "11-form",
      state: "OPEN",
      url: "https://github.com/someone/shop/pull/5",
    },
  ]);
  writeFileSync(gate, "");

  await page.getByRole("tab", { name: /^Inbox/ }).click();
  const item = page.getByRole("group", { name: "Screenshot review: Login" });
  await expect(item.getByRole("button", { name: "Show board.png full size" })).toBeVisible();
  return item;
}

function tempGateDir(): string {
  const dir = path.join(
    tmpdir(),
    `fh-e2e-gate-${process.pid}-${Math.random().toString(36).slice(2)}`,
  );
  mkdirSync(dir, { recursive: true });
  return dir;
}

// Autopilot turns at once (#352): shared by its e2e and visual tests.

// threeInNow is Specs #10 Login, #20 Search and #30 Audit in Now, each with
// one Startable Ticket.
export const threeInNow: GhIssue[] = (
  [
    [10, "Login", "Login form"],
    [20, "Search", "Search box"],
    [30, "Audit", "Audit log"],
  ] as const
).flatMap(([number, title, task]) => [
  { number, title, labels: ["ready-for-agent", "roadmap:now"], subIssues: [number + 1] },
  { number: number + 1, title: task, labels: ["ready-for-agent"], parent: number },
]);

// autopilotOn turns Autopilot on in repo with turns at once, in one
// request: the control shows only once Autopilot is on, which starts 2.
export async function autopilotOn(page: Page, repo: string, turns: number) {
  const status = await page.evaluate(
    (body) =>
      fetch("/api/projects/autopilot", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(body),
      }).then((r) => r.status),
    { path: repo, on: true, autopilotTurns: turns },
  );
  expect(status).toBe(204);
}

// machineBusy starts fh with max_turns = 1 and two Projects in Autopilot
// (#354): shop, whose Spec #10 Login runs /implement #11, and notes, on the
// local tracker, whose Feature Audit waits for the cap though notes has two
// turns free. Each turn holds on the file gate in its own Worktree. parent
// fixes where the repos go, for pixel tests. It opens the Roadmap and
// returns shop's repo. Dispose fh in a finally.
export async function machineBusy(page: Page, fh: Fh, parent?: string): Promise<string> {
  const shop = withOrigin(tempRepo("shop", parent), "git@github.com:someone/shop.git");
  const notes = tempRepoWith(
    "notes",
    {
      ".scratch/audit/spec.md": "# Audit\n\n**Roadmap:** now\n",
      ".scratch/audit/issues/01-log.md": ticket("01", "Audit log", "None"),
    },
    parent && path.join(parent, "more"), // tempRepo empties the folder it gets
  );
  await open(page, fh, shop, notes);
  await autopilotOn(page, shop, 2);
  await page.getByRole("tab", { name: "Roadmap" }).click();
  const now = page.getByRole("region", { name: "Now", exact: true });
  // The first turn runs before notes asks for one.
  await expect(now.locator('.ap[data-ap="running"]')).toHaveCount(1);
  await autopilotOn(page, notes, 2);
  return shop;
}

export function startMachineBusy(gate: string): Promise<Fh> {
  return Fh.start({
    env: { PATH: fakeGhPath(threeInNow.slice(0, 2)) },
    agentScript: { default: [{ waitFile: gate }, { say: "Done." }] },
    verdict: "done",
    maxTurns: 1,
  });
}

// Agent worktrees under their Session (#345): shared by its e2e and visual tests.

// startWithAgentWorktrees adds repo, starts a Session on a new branch, and
// makes two Agent worktrees inside the Session's Worktree, as Claude Code's
// subagents do (.claude/worktrees/agent-*), then refreshes. It returns the
// Session's Worktree.
export async function startWithAgentWorktrees(page: Page, repo: string): Promise<string> {
  const projects = page.getByRole("region", { name: "Projects" });
  await projects.getByRole("button", { name: "+ Add Project" }).click();
  await projects.getByLabel("Path to a git repository").fill(repo);
  await projects.getByRole("button", { name: "Add", exact: true }).click();
  await expect(projects).toContainText("main tree");
  await page.getByRole("button", { name: "+ New Session" }).click();
  const form = page.getByRole("form", { name: "New Session" });
  await form.getByLabel("New branch name").fill("10-permission-card");
  await form.getByRole("button", { name: "Start Session" }).click();
  await expect(projects.locator(".wt").filter({ hasText: "10-permission-card" })).toBeVisible();
  const wt = await page.evaluate(async () => {
    const state = await (await fetch("/api/state")).json();
    return state.sessions[0].worktree as string;
  });
  for (const id of ["a3f19c", "7b20e4"]) {
    withWorktree(wt, `worktree-agent-${id}`, path.join(wt, ".claude", "worktrees", `agent-${id}`));
  }
  await projects.getByRole("button", { name: "Refresh" }).click();
  return wt;
}

// startGroupedRail starts three Sessions in a Project already added from
// repo (#514): two from Tickets #13 and #14 of Spec #12, each in a new
// Worktree and Working for as long as the test runs, and one in the main
// tree with no prompt, which is Loose and Idle. The Agent's script needs
// groupedRailScript.
export async function startGroupedRail(page: Page, repo: string) {
  const started = await page.evaluate(async (project) => {
    const start = (body: object) =>
      fetch("/api/sessions", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ project, agent: "claude", ...body }),
      }).then((r) => r.status);
    const state = await (await fetch("/api/state")).json();
    return [
      await start({ branch: "13-form", prompt: "build", link: { feature: "12", ticket: "13" } }),
      await start({ branch: "14-cookie", prompt: "build", link: { feature: "12", ticket: "14" } }),
      await start({ worktree: state.projects[0].worktrees[0].path }),
    ];
  }, repo);
  expect(started).toEqual([201, 201, 201]);
  const rail = page.getByRole("region", { name: "Sessions" });
  await expect(rail.getByRole("group", { name: /^#12/ }).locator(".srow.working")).toHaveCount(2);
  await expect(rail.getByRole("group", { name: /^Loose/ }).locator(".srow.idle")).toHaveCount(1);
}

// groupedRailScript is the Agent's script for startGroupedRail: "build"
// never ends, because nothing writes that file, and any other prompt asks
// for permission.
export const groupedRailScript = () => ({
  prompts: { build: [{ waitFile: path.join(tempFolder(), "never") }] },
  default: [{ permission: { id: "t1", title: "rm -rf build", kind: "execute" } }],
});
