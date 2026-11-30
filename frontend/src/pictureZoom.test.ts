import { test } from "node:test";
import assert from "node:assert/strict";
import { clampView, fitScale, fitView, isFitted, MARGIN, MAX_SCALE, panBy, toggleView, wheelFactor, zoomAt } from "./pictureZoom.ts";

const shot = { w: 2000, h: 1250 };
const window = { w: 1400, h: 900 };
const near = (a: number, b: number) => Math.abs(a - b) < 1e-9;

test("a large picture opens fitted to the window with a margin, and centred", () => {
  const v = fitView(shot, window);
  assert.ok(near(v.scale, (1400 - 2 * MARGIN) / 2000));
  assert.ok(near(v.x, MARGIN));
  assert.ok(near(v.y, (900 - 1250 * v.scale) / 2));
});

test("a small picture opens at its own size, never enlarged, in the middle", () => {
  assert.deepEqual(fitView({ w: 300, h: 200 }, window), { scale: 1, x: 550, y: 350 });
  assert.equal(fitScale({ w: 0, h: 0 }, window), 1);
});

test("zooming keeps the point under the pointer where it is", () => {
  const v = fitView(shot, window);
  // The bottom right corner of the screenshot, where the pointer is.
  const at = { x: v.x + 1900 * v.scale, y: v.y + 1200 * v.scale };
  const z = zoomAt(v, v.scale * 3, at, shot, window);
  assert.ok(near(z.scale, v.scale * 3));
  assert.ok(near((at.x - z.x) / z.scale, 1900));
  assert.ok(near((at.y - z.y) / z.scale, 1200));
});

test("zooming in steps at a corner stays on it while the picture is narrower than the window", () => {
  // What failed in check-app at first: kept centred, the zoom slid away from the corner.
  const pic = { w: 1800, h: 1100 };
  const small = { w: 1400, h: 720 };
  let v = fitView(pic, small);
  const at = { x: v.x + 1620 * v.scale, y: v.y + 990 * v.scale };
  for (let i = 0; i < 5; i++) v = zoomAt(v, v.scale * wheelFactor(-100, 0, false), at, pic, small);
  assert.ok(Math.abs((at.x - v.x) / v.scale - 1620) < 1e-6);
  assert.ok(Math.abs((at.y - v.y) / v.scale - 990) < 1e-6);
});

test("zoom stops at the most, and zoomed all the way out the picture is fitted and centred", () => {
  const v = fitView(shot, window);
  assert.deepEqual(zoomAt(v, 0.01, { x: 700, y: 450 }, shot, window), v);
  assert.equal(zoomAt(v, 100, { x: 700, y: 450 }, shot, window).scale, MAX_SCALE);
  const zoomed = zoomAt(v, 2, { x: 1300, y: 800 }, shot, window);
  assert.deepEqual(zoomAt(zoomed, 0.1, { x: 1300, y: 800 }, shot, window), v);
});

test("a picture moves until an edge reaches the middle of the window, no further", () => {
  const big = { scale: 1, x: 0, y: 0 };
  assert.deepEqual(panBy(big, 500, 500, shot, window), { scale: 1, x: 500, y: 450 });
  assert.deepEqual(panBy(big, -5000, -5000, shot, window), { scale: 1, x: 700 - 2000, y: 450 - 1250 });
  assert.deepEqual(panBy(big, -100, -50, shot, window), { scale: 1, x: -100, y: -50 });
  // Smaller than the window on an axis, the same holds on that one.
  assert.deepEqual(clampView({ scale: 1, x: -300, y: 500 }, { w: 2000, h: 300 }, window), { scale: 1, x: -300, y: 450 });
  assert.deepEqual(clampView({ scale: 1, x: -300, y: 40 }, { w: 2000, h: 300 }, window), { scale: 1, x: -300, y: 150 });
});

test("a double-click goes to the picture's own size around the pointer and back to fitted", () => {
  const v = fitView(shot, window);
  const at = { x: 1000, y: 600 };
  const own = toggleView(v, at, shot, window);
  assert.equal(own.scale, 1);
  assert.ok(near((at.x - own.x) / own.scale, (at.x - v.x) / v.scale));
  assert.deepEqual(toggleView(own, at, shot, window), v);
  assert.ok(isFitted(toggleView(own, at, shot, window), shot, window));
  // A picture already at its own size doubles.
  assert.equal(toggleView(fitView({ w: 300, h: 200 }, window), { x: 700, y: 450 }, { w: 300, h: 200 }, window).scale, 2);
});

test("scrolling up zooms in, down zooms out, and a pinch or a line counts for more", () => {
  assert.ok(wheelFactor(-100, 0, false) > 1);
  assert.ok(wheelFactor(100, 0, false) < 1);
  assert.ok(near(wheelFactor(-100, 0, false) * wheelFactor(100, 0, false), 1));
  assert.ok(wheelFactor(-10, 0, true) > wheelFactor(-10, 0, false));
  assert.ok(near(wheelFactor(-3, 1, false), wheelFactor(-48, 0, false)));
  // One huge step zooms no more than a large one.
  assert.equal(wheelFactor(-5000, 0, false), wheelFactor(-200, 0, false));
});
