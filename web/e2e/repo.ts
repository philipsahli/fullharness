import { execFileSync } from "node:child_process";
import { mkdirSync, mkdtempSync, realpathSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";

// Git without the developer's own config (signing, hooks, default branch),
// and with an identity of its own: a CI runner has none, and git refuses to
// commit without one.
export const gitEnv = {
  ...process.env,
  GIT_CONFIG_GLOBAL: "/dev/null",
  GIT_CONFIG_NOSYSTEM: "1",
  GIT_AUTHOR_NAME: "fh e2e",
  GIT_AUTHOR_EMAIL: "fh-e2e@example.com",
  GIT_COMMITTER_NAME: "fh e2e",
  GIT_COMMITTER_EMAIL: "fh-e2e@example.com",
};

// tempRepo creates a git repo on branch main with one commit, in a new temp
// folder, or in parent when given (emptied first). The path is resolved
// because macOS temp folders sit behind a symlink and git reports the real
// path.
export function tempRepo(name: string, parent?: string): string {
  if (parent) {
    rmSync(parent, { recursive: true, force: true });
    mkdirSync(parent, { recursive: true });
  }
  const base = parent ?? mkdtempSync(path.join(tmpdir(), "fh-e2e-repo-"));
  const dir = path.join(realpathSync(base), name);
  execFileSync("git", ["init", "-q", "-b", "main", dir], { env: gitEnv });
  writeFileSync(path.join(dir, "README.md"), "hello\n");
  execFileSync("git", ["add", "README.md"], { cwd: dir, env: gitEnv });
  execFileSync("git", ["commit", "-q", "-m", "init"], { cwd: dir, env: gitEnv });
  return dir;
}

// tempFolder creates an empty folder that is not a git repo.
export function tempFolder(): string {
  return realpathSync(mkdtempSync(path.join(tmpdir(), "fh-e2e-plain-")));
}

// tempRepoWith creates a repo like tempRepo, with extra files committed,
// e.g. a .scratch tracker.
export function tempRepoWith(name: string, files: Record<string, string>, parent?: string): string {
  const dir = tempRepo(name, parent);
  for (const [rel, content] of Object.entries(files)) {
    mkdirSync(path.dirname(path.join(dir, rel)), { recursive: true });
    writeFileSync(path.join(dir, rel), content);
  }
  execFileSync("git", ["add", "."], { cwd: dir, env: gitEnv });
  execFileSync("git", ["commit", "-q", "-m", "tracker"], { cwd: dir, env: gitEnv });
  return dir;
}

// ticket is a local markdown Ticket that is ready for an Agent.
export const ticket = (n: string, title: string, blockedBy: string) =>
  `# ${n}: ${title}\n\n**Blocked by:** ${blockedBy}\n\n**Status:** ready-for-agent\n`;

// shopRepo is a Project named shop with a local markdown Feature, Login:
// one Startable Ticket, one blocked. roadmap puts the Feature in that
// Roadmap group; parent is the folder the repo is made in.
export function shopRepo(at: { roadmap?: "now" | "next" | "later"; parent?: string } = {}): string {
  return tempRepoWith(
    "shop",
    {
      ".scratch/login/spec.md": at.roadmap
        ? `# Login\n\n**Roadmap:** ${at.roadmap}\n`
        : "# Login\n",
      ".scratch/login/issues/01-form.md": ticket("01", "Login form", "None"),
      ".scratch/login/issues/02-cookie.md": ticket("02", "Session cookie", "01"),
    },
    at.parent,
  );
}

// withOrigin adds an origin remote to a repo; nothing is fetched or pushed.
export function withOrigin(dir: string, url: string): string {
  execFileSync("git", ["remote", "add", "origin", url], { cwd: dir, env: gitEnv });
  return dir;
}

// withRemoteBranch makes origin/<branch> exist locally, as if the branch had
// been pushed and fetched, without a network.
export function withRemoteBranch(dir: string, branch: string): string {
  execFileSync("git", ["update-ref", `refs/remotes/origin/${branch}`, "HEAD"], {
    cwd: dir,
    env: gitEnv,
  });
  return dir;
}

// withLeftoverBranch puts one commit on a new branch from main, in no
// Worktree: work someone left behind (a Branch with no Session, #564).
// origin/main is set to main, so the branch is ahead of it.
export function withLeftoverBranch(dir: string, branch: string): string {
  const git = (...args: string[]) => execFileSync("git", args, { cwd: dir, env: gitEnv });
  git("update-ref", "refs/remotes/origin/main", "main");
  git("checkout", "-q", "-b", branch, "main");
  writeFileSync(path.join(dir, "form.txt"), "half a form\n");
  git("add", "form.txt");
  git("commit", "-q", "-m", "Start the login form");
  git("checkout", "-q", "main");
  return dir;
}

// withWorktree adds a git worktree on a new branch at dir, the way an Agent
// makes its own (an Agent worktree to fh, which didn't create it).
export function withWorktree(repo: string, branch: string, dir: string): string {
  execFileSync("git", ["worktree", "add", "-q", "-b", branch, dir], { cwd: repo, env: gitEnv });
  return dir;
}

// withFhWorktree checks the existing branch out in a Worktree where fh puts
// its own (<repo>.worktrees/<branch>) and returns its path. Pass it to
// Fh.start's createdWorktrees so fh counts it as one it made.
export function withFhWorktree(repo: string, branch: string): string {
  const dir = path.join(path.dirname(repo), `${path.basename(repo)}.worktrees`, branch);
  execFileSync("git", ["worktree", "add", "-q", dir, branch], { cwd: repo, env: gitEnv });
  return dir;
}

// fetchedRepos makes two Projects whose origin names GitHub, while git
// fetches them elsewhere through url.<path>.insteadOf, so no test reaches
// GitHub (#559): good fetches from a local bare copy of itself; broken from
// /no-such-origin, so its fetch fails with the same message of git on every
// run (a visual baseline shows it). broken
// has origin/main all the same, as if an earlier fetch had worked. parent is
// the folder they are made in.
export function fetchedRepos(parent?: string): { good: string; broken: string } {
  const good = tempRepo("shop", parent);
  const root = path.dirname(good);
  const broken = tempRepo("tools", path.join(root, "tools-parent"));
  const git = (cwd: string, ...args: string[]) => execFileSync("git", args, { cwd, env: gitEnv });
  const bare = path.join(root, "shop-origin.git");
  git(root, "clone", "-q", "--bare", good, bare);
  for (const [dir, url, target] of [
    [good, "git@github.com:someone/shop.git", bare],
    [broken, "git@github.com:someone/tools.git", "/no-such-origin/tools.git"],
  ]) {
    git(dir, "remote", "add", "origin", url);
    git(dir, "config", `url.${target}.insteadOf`, url);
  }
  git(broken, "update-ref", "refs/remotes/origin/main", "main");
  return { good, broken };
}
