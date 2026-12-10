import { describe, expect, test } from "vitest";
import { railGroups, railTitle, type SessionState, type SessionSummary } from "./events";

// at is a time n minutes after a fixed start: a larger n is more recent.
const at = (n: number) => new Date(Date.UTC(2026, 0, 1, 12, n)).toISOString();

function session(
  id: string,
  state: SessionState,
  since: number,
  rest: Partial<SessionSummary> = {},
): SessionSummary {
  return {
    id,
    project: "/repos/shop",
    worktree: `/repos/shop.worktrees/${id}`,
    agent: "claude",
    agentName: "Claude Code",
    state,
    title: id,
    autoApprove: false,
    since: at(since),
    canReopen: false,
    ...rest,
  };
}

const onTicket = (feature: string, ticket: string) => ({ link: { feature, ticket } });

// ids is each group's name and the ids of its Sessions, in order.
const ids = (sessions: SessionSummary[]) =>
  railGroups(sessions).map((g) => [g.feature ?? "Loose", ...g.sessions.map((s) => s.id)]);

describe("railTitle", () => {
  test("a Loose Session with a Purpose shows the Purpose", () => {
    const s = session("a", "idle", 1, { title: "try", purpose: "Try the new parser" });
    expect(railTitle(s)).toBe("Try the new parser");
  });

  test("a Loose Session without a Purpose shows its title", () => {
    expect(railTitle(session("a", "idle", 1, { title: "try" }))).toBe("try");
  });

  test("a Feature's Session shows its title: its group's header names the Feature", () => {
    expect(
      railTitle(
        session("a", "idle", 1, {
          title: "13-login-form",
          purpose: "Ticket #13: Login form",
          ...onTicket("12", "13"),
        }),
      ),
    ).toBe("13-login-form");
  });
});

describe("railGroups", () => {
  test("a Feature appears once, with the Sessions of its Tickets", () => {
    const groups = railGroups([
      session("a", "idle", 1, onTicket("12", "13")),
      session("b", "idle", 2, onTicket("7", "8")),
      session("c", "idle", 3, onTicket("12", "14")),
    ]);
    expect(groups.map((g) => g.feature)).toEqual(["12", "7"]);
    expect(groups[0].sessions.map((s) => s.id)).toEqual(["c", "a"]);
    expect(groups[0].project).toBe("/repos/shop");
  });

  test("Loose holds the Sessions without a Feature, an Idea's included", () => {
    const groups = railGroups([
      session("a", "idle", 1),
      session("b", "idle", 2, onTicket("12", "13")),
      session("c", "idle", 3, { idea: "Dark mode" }),
    ]);
    expect(groups.map((g) => g.feature)).toEqual([undefined, "12"]);
    expect(groups[0].project).toBeUndefined();
    expect(groups[0].sessions.map((s) => s.id)).toEqual(["c", "a"]);
  });

  test("an Idea's Session that has a Spec is in that Feature's group", () => {
    expect(ids([session("a", "idle", 1, { idea: "Dark mode", link: { feature: "12" } })])).toEqual([
      ["12", "a"],
    ]);
  });

  test("no Sessions, no groups", () => {
    expect(railGroups([])).toEqual([]);
  });

  test("a group ranks by its most urgent Session: Waiting, Working or Starting, Idle", () => {
    expect(
      ids([
        session("idle", "idle", 9, onTicket("1", "2")),
        session("working", "working", 8, onTicket("3", "4")),
        // Its other Session waits, so this Feature is first.
        session("idle-too", "idle", 7, onTicket("5", "6")),
        session("waiting", "waiting", 1, onTicket("5", "7")),
        session("starting", "starting", 2),
      ]),
    ).toEqual([
      ["5", "waiting", "idle-too"],
      ["3", "working"],
      ["Loose", "starting"],
      ["1", "idle"],
    ]);
  });

  test("Loose ranks among the Feature groups by the same rule", () => {
    expect(
      ids([session("a", "working", 1, onTicket("12", "13")), session("b", "waiting", 2)]),
    ).toEqual([
      ["Loose", "b"],
      ["12", "a"],
    ]);
  });

  test("groups of equal rank: the longest-waiting first, else the most recent change first", () => {
    expect(
      ids([
        session("w-new", "waiting", 5, onTicket("1", "2")),
        session("w-old", "waiting", 1, onTicket("3", "4")),
        session("i-old", "idle", 1, onTicket("5", "6")),
        session("i-new", "idle", 5, onTicket("7", "8")),
      ]),
    ).toEqual([
      ["3", "w-old"],
      ["1", "w-new"],
      ["7", "i-new"],
      ["5", "i-old"],
    ]);
  });

  test("inside a group the Waiting Sessions are first, the longest-waiting on top", () => {
    expect(
      ids([
        session("working", "working", 9, onTicket("12", "1")),
        session("w-new", "waiting", 5, onTicket("12", "2")),
        session("idle", "idle", 8, onTicket("12", "3")),
        session("w-old", "waiting", 1, onTicket("12", "4")),
      ]),
    ).toEqual([["12", "w-old", "w-new", "working", "idle"]]);
  });

  test("an Exited Session stays in its group, and a group of only Exited ones is last", () => {
    expect(
      ids([
        session("gone", "exited", 9, onTicket("1", "2")),
        session("gone-too", "exited", 8, onTicket("12", "13")),
        session("idle", "idle", 1, onTicket("12", "14")),
      ]),
    ).toEqual([
      ["12", "idle", "gone-too"],
      ["1", "gone"],
    ]);
  });

  test("Features with the same number in two Projects are two groups", () => {
    const groups = railGroups([
      session("a", "idle", 1, { project: "/repos/shop", ...onTicket("12", "13") }),
      session("b", "idle", 2, { project: "/repos/billing", ...onTicket("12", "14") }),
    ]);
    expect(groups.map((g) => [g.project, g.feature])).toEqual([
      ["/repos/billing", "12"],
      ["/repos/shop", "12"],
    ]);
    expect(new Set(groups.map((g) => g.key)).size).toBe(2);
  });

  test("a group counts its Waiting Sessions", () => {
    const [group] = railGroups([
      session("a", "waiting", 1, onTicket("12", "13")),
      session("b", "waiting", 2, onTicket("12", "14")),
      session("c", "working", 3, onTicket("12", "15")),
    ]);
    expect(group.waiting).toBe(2);
  });
});
