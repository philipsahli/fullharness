import { expect, test } from "@playwright/test";
import { execFileSync } from "node:child_process";
import { writeFileSync } from "node:fs";
import path from "node:path";
import { Fh } from "./fh";
import { fakeGhPath } from "./gh";
import { gitEnv, tempRepo, withOrigin } from "./repo";

// A branch whose PR is Merged reads merged (#558, ADR-0017): its Ticket is
// not at Implementing, even with the local branch still there. One more
// local commit after the PR's head commit makes it Implementing again.

const issues = [
  { number: 10, title: "Login", labels: ["ready-for-agent"], subIssues: [11] },
  { number: 11, title: "Login form", labels: ["ready-for-agent"], parent: 10 },
];

const git = (cwd: string, ...args: string[]) =>
  execFileSync("git", args, { cwd, env: gitEnv }).toString().trim();

// commitOn commits a new file on branch and goes back to main.
function commitOn(repo: string, branch: string, file: string) {
  git(repo, "checkout", "-q", branch);
  writeFileSync(path.join(repo, file), `${file}\n`);
  git(repo, "add", file);
  git(repo, "commit", "-q", "-m", `add ${file}`);
  git(repo, "checkout", "-q", "main");
}

test("a Ticket whose PR is Merged is not at Implementing although its branch is left", async ({
  page,
}) => {
  const repo = withOrigin(tempRepo("shop"), "git@github.com:someone/shop.git");
  git(repo, "branch", "11-login-form");
  commitOn(repo, "11-login-form", "form.txt");
  const head = git(repo, "rev-parse", "11-login-form");
  const PATH = fakeGhPath(issues, {
    prs: [
      {
        number: 5,
        title: "Login form",
        headRefName: "11-login-form",
        state: "MERGED",
        url: "https://github.com/someone/shop/pull/5",
        headRefOid: head,
      },
    ],
  });
  const fh = await Fh.start({ env: { PATH } });
  try {
    await page.goto(fh.launchURL);
    const projects = page.getByRole("region", { name: "Projects" });
    await projects.getByRole("button", { name: "+ Add Project" }).click();
    await projects.getByLabel("Path to a git repository").fill(repo);
    await projects.getByRole("button", { name: "Add", exact: true }).click();
    await expect(projects).toContainText("main tree");
    await page.getByRole("tab", { name: "Software factory" }).click();
    const board = page.getByRole("region", { name: "Software factory" });

    await expect(board.locator('.column[aria-label="Tickets"]')).toContainText("Login");
    await expect(board.locator('.column[aria-label="Implementing"]')).not.toContainText("Login");

    // A commit the PR doesn't have: the branch is no longer merged.
    commitOn(repo, "11-login-form", "later.txt");
    await board.getByRole("button", { name: "Refresh" }).click();
    await expect(board.locator('.column[aria-label="Implementing"]')).toContainText("Login");
  } finally {
    await fh.dispose();
  }
});
