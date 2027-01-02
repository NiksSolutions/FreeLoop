import { test } from "node:test";
import assert from "node:assert/strict";
import { clampPanel, clampSidebar, clampSplits, columnShares, evenSplits, moveSplit, panelMax, rememberSplits, sidebarMax, splitBounds, storedSplits } from "./sizes.ts";

test("the sidebar stays readable and leaves the window its room", () => {
  assert.equal(clampSidebar(300, 1400), 300);
  assert.equal(clampSidebar(50, 1400), 180);
  assert.equal(clampSidebar(1000, 1400), 700);
  assert.equal(sidebarMax(1400), 700);
  // A very narrow window still gets a readable sidebar.
  assert.equal(clampSidebar(500, 300), 180);
});

test("a panel leaves the conversation room", () => {
  assert.equal(clampPanel(400, 1200), 400);
  assert.equal(clampPanel(100, 1200), 260);
  assert.equal(clampPanel(1100, 1200), 920);
  assert.equal(panelMax(1200), 920);
  assert.equal(clampPanel(500, 400), 260);
});

test("both columns of panes stay usable", () => {
  assert.deepEqual(clampSplits([0.6], 1000), [0.6]);
  assert.deepEqual(clampSplits([0.1], 1000), [0.3]);
  assert.deepEqual(clampSplits([0.9], 1000), [0.7]);
  // Too narrow for any choice, they are even; the panes become tabs before this.
  assert.deepEqual(clampSplits([0.2], 500), [0.5]);
  assert.deepEqual(clampSplits([0.2], 0), [0.5]);
});

// near compares shares to a thousandth, since thirds are not exact.
const near = (got: readonly number[], want: readonly number[]) =>
  assert.deepEqual(
    got.map((n) => Math.round(n * 1000)),
    want.map((n) => Math.round(n * 1000)),
  );

test("three columns of panes have two dividers, and each column keeps its room", () => {
  near(evenSplits(2), [0.5]);
  near(evenSplits(3), [1 / 3, 2 / 3]);
  near(columnShares([0.4]), [0.4, 0.6]);
  near(columnShares([0.3, 0.6]), [0.3, 0.3, 0.4]);
  near(clampSplits([0.3, 0.6], 1500), [0.3, 0.6]);
  // Kept from a wider window, each column still gets its 300 px.
  near(clampSplits([0.05, 0.1], 1500), [0.2, 0.4]);
  near(clampSplits([0.9, 0.95], 1500), [0.6, 0.8]);
  near(clampSplits([0.1, 0.9], 600), [1 / 3, 2 / 3]);
  near(clampSplits([0.1, 0.9], 0), [1 / 3, 2 / 3]);
});

test("a divider moves alone, and stops before a column beside it gets too narrow", () => {
  near(moveSplit([0.3, 0.6], 0, 0.35, 1500), [0.35, 0.6]);
  near(moveSplit([0.3, 0.6], 0, 0.9, 1500), [0.4, 0.6]);
  near(moveSplit([0.3, 0.6], 1, 0.1, 1500), [0.3, 0.5]);
  near(moveSplit([0.3, 0.6], 1, 0.99, 1500), [0.3, 0.8]);
  near(splitBounds([0.3, 0.6], 0, 1500), [0.2, 0.4]);
  near(splitBounds([0.3, 0.6], 1, 1500), [0.5, 0.8]);
  near(splitBounds([0.5], 0, 1000), [0.3, 0.7]);
});

test("the widths of two columns and of three are remembered apart", () => {
  const before = Object.getOwnPropertyDescriptor(globalThis, "localStorage");
  const kept = new Map<string, string>();
  const storage = {
    getItem: (k: string) => kept.get(k) ?? null,
    setItem: (k: string, v: string) => void kept.set(k, v),
    removeItem: (k: string) => void kept.delete(k),
  };
  Object.defineProperty(globalThis, "localStorage", { value: storage, configurable: true });
  try {
    // What earlier versions kept for two columns still counts.
    kept.set("freeloop.paneSplit", "0.4");
    assert.deepEqual(storedSplits(2), [0.4]);
    assert.equal(storedSplits(3), null);
    rememberSplits(3, [0.25, 0.7]);
    assert.deepEqual(storedSplits(3), [0.25, 0.7]);
    assert.deepEqual(storedSplits(2), [0.4]);
    // One of the two not a share: both are as usual.
    kept.set("freeloop.paneSplitRight", "7");
    assert.equal(storedSplits(3), null);
    rememberSplits(3, null);
    assert.deepEqual([...kept.keys()], ["freeloop.paneSplit"]);
  } finally {
    if (before) Object.defineProperty(globalThis, "localStorage", before);
    else delete (globalThis as { localStorage?: unknown }).localStorage;
  }
});
