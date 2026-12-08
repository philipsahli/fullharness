// What the Inbox keeps of the user's answers (#426). An item the user
// answered stays where it is, marked with the answer, until the user leaves
// the Inbox; after that it is a line under Just now. The pure functions
// live here, tested in keepInPlace.test.ts; the hook and the Just now
// store that use them are in Answered.tsx.

// Kept is an answered item that fh no longer lists. before holds the keys
// shown above it when it was answered.
export type Kept<T> = { key: string; item: T; before: string[] };

// keepInPlace is current, in its order, with each kept item put back after
// the last of its before keys still there (or first). So a new item takes
// its normal place, and an answered item keeps its neighbours: the next item
// never moves up under the pointer. kept is in answer order, so an item
// answered after its neighbour above finds that neighbour already back.
export function keepInPlace<T>(current: T[], kept: Kept<T>[], keyOf: (t: T) => string): T[] {
  const out = [...current];
  for (const k of kept) {
    if (out.some((t) => keyOf(t) === k.key)) continue;
    const above = new Set(k.before);
    let at = 0;
    out.forEach((t, i) => {
      if (above.has(keyOf(t))) at = i + 1;
    });
    out.splice(at, 0, k.item);
  }
  return out;
}

// JustNowLine is one answer, as the Just now list shows it once the user
// has left the Inbox. project and feature give the line its Feature's live
// Autopilot status.
export type JustNowLine = {
  key: string;
  mark: string; // ✓, ↩, ✕ or ↻
  text: string;
  what?: string;
  project?: string;
  feature?: string;
};

// justNowLimit is how many lines the list keeps; older ones drop off.
export const justNowLimit = 10;

// addLine puts line first, in place of an older line for the same key.
export function addLine<L extends { key: string }>(lines: L[], line: L): L[] {
  return [line, ...lines.filter((l) => l.key !== line.key)].slice(0, justNowLimit);
}
