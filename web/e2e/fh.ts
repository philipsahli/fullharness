import { spawn, type ChildProcess } from "node:child_process";
import {
  accessSync,
  chmodSync,
  constants,
  mkdirSync,
  mkdtempSync,
  readFileSync,
  rmSync,
  writeFileSync,
} from "node:fs";
import net from "node:net";
import { tmpdir } from "node:os";
import path from "node:path";

// The binaries `make e2e` builds: fh with the UI embedded, and the fake ACP
// agent (internal/acp/fakeagent) that stands in for Claude Code.
const binary = path.resolve(import.meta.dirname, "../../bin/fh");
const fakeAgent = path.resolve(import.meta.dirname, "../../bin/fakeagent");
// The same fh stamped as a beta release (make e2e-bins), because the binary
// make build stamps from git is a beta only on a beta tag.
export const betaVersion = "0.3.0-beta.2";
const betaBinary = path.resolve(import.meta.dirname, "../../bin/fh-beta");

// Fh runs the real fh binary on a free port with its own temp state folder,
// the way a user runs it, minus opening the browser.
export class Fh {
  private proc?: ChildProcess;
  private binary = binary;
  private releasesURL?: string;
  launchURL = "";

  private constructor(
    readonly port: number,
    readonly dir: string,
    readonly dev: boolean,
    public env: Record<string, string>,
  ) {}

  // start launches fh; dev adds --dev (the token survives restarts),
  // agentScript makes the "claude" Agent the fake agent running that script,
  // env is added to fh's environment, e.g. a PATH with a fake gh first, and
  // ghPRs puts a logged-in fake gh on fh's PATH whose `gh pr list`
  // answers with those PRs (as `gh pr list --json` gives them); any other gh
  // command fails. verdict sets a fake turn-end classifier that answers
  // it for every turn (asking, done, stuck), so Autopilot never calls the
  // real Claude Code; every other classifier call fails. autopilotHistory seeds Autopilot's history in
  // state.json (internal/autopilot Event, oldest first), for screens that
  // draw a history no fake turn can reach quickly, such as a failed start.
  // autopilotActions seeds the steps Autopilot took (internal/autopilot
  // Action), such as work on a Feature, whose retro it then runs.
  // createdWorktrees seeds the Worktree paths fh counts as its own.
  // beta runs the fh stamped as the beta release betaVersion. releasesURL
  // is where fh asks for newer releases (releases.ts); without it fh starts
  // with update_check = false, so no test asks GitHub (#390). brew makes
  // the fake brew on fh's PATH one that has installed fh's cask (see
  // installFakeBrew); without it, that brew knows no fh. scopeCheck sets
  // scope_check = true and a [classifier] table, which the check needs, with
  // a fake classifier that answers the Scope check
  // per message (see fakeClassifier); turn ends then get verdict, or done.
  // maxTurns sets max_turns under [autopilot], the cap on Autopilot turns
  // across all Projects (#354); without it fh uses its default.
  static async start({
    dev = false,
    beta = false,
    agentScript = undefined as object | undefined,
    ghPRs = undefined as object[] | undefined,
    env = {} as Record<string, string>,
    verdict = undefined as string | undefined,
    autopilotHistory = undefined as object[] | undefined,
    autopilotActions = undefined as object[] | undefined,
    createdWorktrees = [] as string[],
    releasesURL = undefined as string | undefined,
    brew = false,
    scopeCheck = false,
    maxTurns = undefined as number | undefined,
  } = {}): Promise<Fh> {
    const fh = new Fh(await freePort(), mkdtempSync(path.join(tmpdir(), "fh-e2e-")), dev, env);
    if (beta) fh.binary = betaBinary;
    fh.releasesURL = releasesURL;
    if (autopilotHistory || autopilotActions || createdWorktrees.length) {
      writeFileSync(
        path.join(fh.dir, "state.json"),
        JSON.stringify({
          createdWorktrees,
          autopilot: { actions: autopilotActions ?? [], history: autopilotHistory ?? [] },
        }),
      );
    }
    // fh's PATH starts with this folder: the agent guard, and the fake gh
    // when a test asks for one.
    const bin = path.join(fh.dir, "bin");
    mkdirSync(bin);
    installAgentGuard(bin, env.PATH ?? process.env.PATH ?? "");
    installFakeBrew(bin);
    if (brew) {
      mkdirSync(path.join(fh.dir, "fake-brew"));
      writeFileSync(path.join(fh.dir, "fake-brew", "installed"), "");
      // A good upgrade installs 0.3.0, the release the update tests list.
      writeFileSync(path.join(fh.dir, "fake-brew", "installs"), "0.3.0");
    }
    if (ghPRs) {
      writeFileSync(path.join(fh.dir, "prs.json"), JSON.stringify(ghPRs));
      writeFileSync(
        path.join(bin, "gh"),
        `#!/bin/sh\ncase "$*" in\n  *"auth status"*) exit 0 ;;\n  *"pr list"*) cat ${JSON.stringify(path.join(fh.dir, "prs.json"))} ;;\n  *) exit 1 ;;\nesac\n`,
      );
      chmodSync(path.join(bin, "gh"), 0o755);
    }
    fh.env = { ...fh.env, PATH: `${bin}${path.delimiter}${env.PATH ?? process.env.PATH ?? ""}` };
    // A top-level key, so it comes before the first table.
    let config = releasesURL ? "" : "update_check = false\n";
    if (agentScript) {
      config += `[agents.claude]\ncommand = [${JSON.stringify(fakeAgent)}]\nenv = { FH_FAKE_SCRIPT = ${JSON.stringify(JSON.stringify(agentScript))} }\n`;
    }
    if (scopeCheck) config = "scope_check = true\n" + config;
    if (verdict || scopeCheck) {
      const classifier = path.join(fh.dir, "classifier");
      writeFileSync(
        classifier,
        fakeClassifier(verdict ?? "done", scopeCheck ? fh.scopeCallsFile : undefined),
      );
      chmodSync(classifier, 0o755);
      config += `\n[classifier]\nname = "fake"\ncommand = [${JSON.stringify(classifier)}]\n`;
    }
    if (maxTurns !== undefined) config += `\n[autopilot]\nmax_turns = ${maxTurns}\n`;
    if (config) writeFileSync(path.join(fh.dir, "config.toml"), config);
    await fh.launch();
    return fh;
  }

  private get scopeCallsFile(): string {
    return path.join(this.dir, "scope-calls");
  }

  // releaseScopeChecks lets the fake classifier answer the Scope checks of
  // "[slow]" messages, which wait until then.
  releaseScopeChecks(): void {
    writeFileSync(`${this.scopeCallsFile}-gate`, "");
  }

  // scopeCalls is how many Scope checks the fake classifier answered.
  scopeCalls(): number {
    try {
      return readFileSync(this.scopeCallsFile, "utf8").split("\n").filter(Boolean).length;
    } catch {
      return 0;
    }
  }

  // guardCalls are the real Agent CLIs fh tried to run, each refused by the
  // agent guard (see installAgentGuard).
  guardCalls(): string[] {
    try {
      return readFileSync(path.join(this.dir, "bin", "calls.log"), "utf8")
        .split("\n")
        .filter(Boolean);
    } catch {
      return [];
    }
  }

  // brewFails makes the fake brew's next upgrades print output and exit
  // with code; brewSucceeds makes them exit 0.
  brewFails(code: number, output: string): void {
    writeFileSync(path.join(this.dir, "fake-brew", "out"), output);
    writeFileSync(path.join(this.dir, "fake-brew", "exit"), String(code));
  }

  brewSucceeds(): void {
    this.brewFails(0, "");
  }

  // brewHold makes the fake brew's upgrades wait until the returned
  // function is called.
  brewHold(): () => void {
    writeFileSync(path.join(this.dir, "fake-brew", "hold"), "");
    return () => writeFileSync(path.join(this.dir, "fake-brew", "go"), "");
  }

  // brewInstalls sets the version a good upgrade of the fake brew leaves
  // installed; "" makes it install nothing, as when Homebrew's tap does not
  // have the release yet.
  brewInstalls(version: string): void {
    const file = path.join(this.dir, "fake-brew", "installs");
    if (version) writeFileSync(file, version);
    else rmSync(file, { force: true });
  }

  // brewCalls are the arguments of each run of the fake brew.
  brewCalls(): string[] {
    try {
      return readFileSync(path.join(this.dir, "fake-brew", "calls"), "utf8")
        .split("\n")
        .filter(Boolean);
    } catch {
      return [];
    }
  }

  get origin(): string {
    return `http://127.0.0.1:${this.port}`;
  }

  // restart stops fh and starts it again on the same port and folder: a new
  // launch with a new token, as when the user quits and reruns `fh`.
  async restart(): Promise<void> {
    await this.stop();
    await this.launch();
  }

  async stop(): Promise<void> {
    const proc = this.proc;
    this.proc = undefined;
    if (!proc || proc.exitCode !== null) return;
    const exited = new Promise((resolve) => proc.once("exit", resolve));
    proc.kill("SIGTERM");
    await exited;
  }

  async dispose(): Promise<void> {
    await this.stop();
    rmSync(this.dir, { recursive: true, force: true });
  }

  // launch starts fh with --no-open, which prints the launch URL instead of
  // opening it.
  private launch(): Promise<void> {
    const args = ["--no-open", "--port", String(this.port), "--dir", this.dir];
    if (this.dev) args.push("--dev");
    if (this.releasesURL) args.push("--releases-url", this.releasesURL);
    const proc = spawn(this.binary, args, {
      stdio: ["ignore", "pipe", "inherit"],
      env: { ...process.env, ...this.env },
    });
    this.proc = proc;
    return new Promise((resolve, reject) => {
      let out = "";
      const timer = setTimeout(() => reject(new Error("fh printed no URL within 10 s")), 10_000);
      proc.stdout!.on("data", (chunk: Buffer) => {
        out += chunk.toString();
        const line = out.split("\n")[0];
        if (out.includes("\n")) {
          clearTimeout(timer);
          this.launchURL = line.trim();
          resolve();
        }
      });
      proc.once("exit", (code) => {
        clearTimeout(timer);
        reject(new Error(`fh exited with code ${code} before printing a URL`));
      });
    });
  }
}

// The CLIs a real Agent or the default turn-end classifier runs
// (internal/agent Defaults, and `claude -p`). A test without agentScript or
// verdict would otherwise start the developer's own Claude Code, Copilot CLI
// or OpenCode and spend their tokens (#236).
const realAgentCLIs = ["npx", "claude", "copilot", "opencode"];

// installAgentGuard writes into bin, for each real Agent CLI found on
// searchPath, a script that refuses to run and logs its name to
// bin/calls.log. A CLI that isn't installed gets none, so fh still shows it
// as missing. The fake agent and a fake classifier are absolute paths, which
// the guard doesn't touch.
function installAgentGuard(bin: string, searchPath: string): void {
  for (const name of realAgentCLIs) {
    const installed = searchPath.split(path.delimiter).some((d) => {
      try {
        accessSync(path.join(d, name), constants.X_OK);
        return true;
      } catch {
        return false;
      }
    });
    if (!installed) continue;
    const guard = path.join(bin, name);
    const log = JSON.stringify(path.join(bin, "calls.log"));
    writeFileSync(
      guard,
      `#!/bin/sh\necho ${name} >>${log}\necho "fh e2e: refused to run the real ${name}: give the test agentScript or verdict" >&2\nexit 1\n`,
    );
    chmodSync(guard, 0o755);
  }
}

// fakeClassifier is a classifier command that answers every turn-end call
// verdict and, with scope, each Scope check by the user's new message: a
// message that holds "[out]" is out, with the reason "asks about billing,
// not the README"; any other is in. It reads only the part of its input
// after "The user's new message:", so a marker in the Agent's last message
// decides nothing. An "[out]" message is in once the scope names billing,
// as a Purpose that Do it here widened does (#575). With scope, the call
// that widens a Purpose answers the old Purpose with " and fix the billing
// page" added, or "Fix the billing page" when there was none. Every other
// call, such as the one that derives a Purpose (#573), fails, so no
// Purpose or rail title becomes an answer. Each Scope check appends a line
// to the file scopeCalls. The check of a message that holds "[slow]"
// answers only once the file scopeCalls-gate exists (releaseScopeChecks).
function fakeClassifier(verdict: string, scopeCalls?: string): string {
  const scopeArm = scopeCalls
    ? `  *"belongs to the work"*)
    echo x >>${JSON.stringify(scopeCalls)}
    msg=$(printf '%s\\n' "$input" | sed -n '/^The user.s new message:$/,$p')
    case "$msg" in *"[slow]"*) while [ ! -e ${JSON.stringify(scopeCalls + "-gate")} ]; do sleep 0.05; done ;; esac
    scope=$(printf '%s\\n' "$input" | sed -n '/^Scope:$/,/^The agent.s last message:$/p')
    case "$msg" in
      *"[out]"*) case "$scope" in
          *billing*) answer 'the scope covers billing - in' ;;
          *) answer 'asks about billing, not the README - out' ;;
        esac ;;
      *) answer 'about the Purpose - in' ;;
    esac ;;
  *"covers both"*)
    old=$(printf '%s\\n' "$input" | sed -n '2p')
    if [ "$old" = "(none)" ]; then answer 'Fix the billing page'; else answer "$old and fix the billing page"; fi ;;
`
    : "";
  return `#!/bin/sh
input=$(cat)
answer() { printf '{"is_error":false,"result":"%s","total_cost_usd":0,"usage":{}}\\n' "$1"; }
case "$*" in
  *"end of its turn"*) answer ${verdict} ;;
${scopeArm}  *) exit 1 ;;
esac
`;
}

// installFakeBrew writes a brew into bin, first on fh's PATH, so no test
// runs the real Homebrew (#391). fh runs brew in its own folder; the fake
// keeps its files there, in fake-brew. Without that folder it fails, which
// is what brew answers when Homebrew did not install fh. With it, `brew
// list` succeeds when the file installed is there, and with --versions it
// prints the version in the file version (0.3.0-beta.2 without one). `brew
// upgrade` waits for the file go when the file hold is there, prints the
// file out and exits with the code in the file exit (0 without one); a good
// upgrade copies the file installs to version. Each run adds its arguments
// to the file calls.
function installFakeBrew(bin: string): void {
  writeFileSync(
    path.join(bin, "brew"),
    `#!/bin/sh
if ! cd fake-brew 2>/dev/null; then
	echo "fake brew: Cask 'fh' is not installed." >&2
	exit 1
fi
echo "$*" >>calls
case "$1" in
list)
	[ -e installed ] || exit 1
	if [ "$3" = "--versions" ]; then
		echo "$4 $(cat version 2>/dev/null || echo 0.3.0-beta.2)"
	fi
	exit 0
	;;
upgrade)
	if [ -e hold ]; then
		while [ ! -e go ]; do sleep 0.02; done
	fi
	cat out 2>/dev/null
	code="$(cat exit 2>/dev/null || echo 0)"
	[ "$code" = 0 ] && [ -e installs ] && cp installs version
	exit "$code"
	;;
esac
exit 1
`,
  );
  chmodSync(path.join(bin, "brew"), 0o755);
}

function freePort(): Promise<number> {
  return new Promise((resolve, reject) => {
    const srv = net.createServer();
    srv.once("error", reject);
    srv.listen(0, "127.0.0.1", () => {
      const { port } = srv.address() as net.AddressInfo;
      srv.close(() => resolve(port));
    });
  });
}

// runFh runs the fh binary with args to completion and returns its exit
// code, stdout and stderr, for checking flag errors and what a second launch
// prints.
export function runFh(
  args: string[],
): Promise<{ code: number | null; stdout: string; stderr: string }> {
  return new Promise((resolve) => {
    const proc = spawn(binary, args, { stdio: ["ignore", "pipe", "pipe"] });
    let stdout = "";
    let stderr = "";
    proc.stdout!.on("data", (chunk: Buffer) => (stdout += chunk.toString()));
    proc.stderr!.on("data", (chunk: Buffer) => (stderr += chunk.toString()));
    proc.once("close", (code) => resolve({ code, stdout, stderr }));
  });
}
