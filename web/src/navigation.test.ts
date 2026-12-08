import { describe, expect, it } from "vitest";
import { fromAddress, toAddress } from "./navigation";

// The Inbox Address with a marked item (#561): an Autopilot badge waiting
// on a permission request links there.
describe("the Inbox Address", () => {
  it("names the marked item in its query and reads it back", () => {
    const address = toAddress({ view: "inbox", item: "r 1&x" });
    expect(address).toBe("/inbox?item=r+1%26x");
    const i = address.indexOf("?");
    expect(fromAddress(address.slice(0, i), address.slice(i))).toEqual({
      view: "inbox",
      item: "r 1&x",
    });
  });

  it("is the plain tab without an item", () => {
    expect(toAddress({ view: "inbox" })).toBe("/inbox");
    expect(fromAddress("/inbox", "")).toEqual({ view: "inbox" });
  });
});
