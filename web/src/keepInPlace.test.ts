import { describe, expect, it } from "vitest";
import { addLine, justNowLimit, keepInPlace } from "./keepInPlace";

const id = (s: string) => s;

describe("keepInPlace", () => {
  it("puts an answered item back between its neighbours", () => {
    expect(keepInPlace(["a", "c"], [{ key: "b", item: "b", before: ["a"] }], id)).toEqual([
      "a",
      "b",
      "c",
    ]);
  });

  it("puts the first item back first", () => {
    expect(keepInPlace(["b", "c"], [{ key: "a", item: "a", before: [] }], id)).toEqual([
      "a",
      "b",
      "c",
    ]);
  });

  it("keeps several answered in a row in their order", () => {
    const kept = [
      { key: "a", item: "a", before: [] },
      { key: "b", item: "b", before: ["a"] },
    ];
    expect(keepInPlace(["c"], kept, id)).toEqual(["a", "b", "c"]);
  });

  it("uses the next neighbour above when the one right above left too", () => {
    expect(keepInPlace(["a", "d"], [{ key: "c", item: "c", before: ["a", "b"] }], id)).toEqual([
      "a",
      "c",
      "d",
    ]);
  });

  it("gives a new item its own place; the answered one keeps its neighbour", () => {
    // n arrived after a in fh's order, while b was shown answered.
    expect(keepInPlace(["a", "n", "c"], [{ key: "b", item: "b", before: ["a"] }], id)).toEqual([
      "a",
      "b",
      "n",
      "c",
    ]);
  });

  it("does not add an item fh still lists", () => {
    expect(keepInPlace(["a", "b"], [{ key: "b", item: "old b", before: ["a"] }], id)).toEqual([
      "a",
      "b",
    ]);
  });
});

describe("addLine", () => {
  it("puts the newest line first and replaces an older one of the same item", () => {
    const lines = addLine([{ key: "a" }, { key: "b" }], { key: "b" });
    expect(lines.map((l) => l.key)).toEqual(["b", "a"]);
  });

  it(`keeps the newest ${justNowLimit}`, () => {
    let lines: { key: string }[] = [];
    for (let i = 0; i < justNowLimit + 3; i++) lines = addLine(lines, { key: String(i) });
    expect(lines).toHaveLength(justNowLimit);
    expect(lines[0].key).toBe(String(justNowLimit + 2));
  });
});
