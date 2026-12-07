import { test } from "node:test";
import assert from "node:assert/strict";
import { fit, halvings, keepAsIs, keptPicture, MAX_BYTES, patches, readPicture, room } from "./images.ts";

test("pictures are scaled as Claude's high-resolution models scale them, keeping their shape", () => {
  assert.deepEqual(fit(800, 600), { w: 800, h: 600 });
  // Anthropic's own examples: a 1920×1080 screenshot is read whole, a 4K one at 2576×1449.
  assert.deepEqual(fit(1920, 1080), { w: 1920, h: 1080 });
  assert.deepEqual(fit(3840, 2160), { w: 2576, h: 1449 });
  // A MacBook Pro's whole screen, limited by the patches rather than the side.
  assert.deepEqual(fit(3024, 1964), { w: 2380, h: 1546 });
  assert.ok(patches(2380, 1546) <= 4784);
  assert.deepEqual(fit(1000, 5000), { w: 515, h: 2576 });
  assert.deepEqual(fit(3024, 404), { w: 2576, h: 344 });
  assert.deepEqual(fit(30000, 1), { w: 2576, h: 1 });
  // The rule is Anthropic's reference: its standard tier fits an A4 scan to 924×1307.
  assert.deepEqual(fit(1075, 1520, 1568, 1568), { w: 924, h: 1307 });
});

test("a large reduction goes in halves", () => {
  assert.deepEqual(halvings(6016, 3384, { w: 2576, h: 1449 }), [
    { w: 3008, h: 1692 },
    { w: 2576, h: 1449 },
  ]);
  assert.deepEqual(halvings(3024, 1964, { w: 2380, h: 1546 }), [{ w: 2380, h: 1546 }]);
  assert.deepEqual(halvings(800, 600, { w: 800, h: 600 }), [{ w: 800, h: 600 }]);
});

test("only pictures of known types within the limits go unchanged", () => {
  assert.ok(keepAsIs("image/png", 100_000, 1200, 800));
  assert.ok(keepAsIs("image/png", 100_000, 2400, 800));
  assert.ok(!keepAsIs("image/png", MAX_BYTES + 1, 1200, 800));
  assert.ok(!keepAsIs("image/png", 100_000, 2600, 800));
  assert.ok(!keepAsIs("image/png", 100_000, 2400, 1600));
  assert.ok(!keepAsIs("image/svg+xml", 100, 10, 10));
});

test("at most ten pictures a message", () => {
  assert.equal(room(0, 3), 3);
  assert.equal(room(8, 5), 2);
  assert.equal(room(10, 1), 0);
});

test("a picture read once is kept, and one that failed is read again next time", async () => {
  let reads = 0;
  const failing = async () => {
    reads++;
    throw new Error("engine busy");
  };
  await assert.rejects(readPicture("ses_1/a.png", failing));
  assert.equal(keptPicture("ses_1/a.png"), undefined);
  const ok = async () => {
    reads++;
    return { mediaType: "image/png", data: "AAAA" };
  };
  assert.equal(await readPicture("ses_1/a.png", ok), "data:image/png;base64,AAAA");
  assert.equal(keptPicture("ses_1/a.png"), "data:image/png;base64,AAAA");
  assert.equal(await readPicture("ses_1/a.png", ok), "data:image/png;base64,AAAA");
  assert.equal(reads, 2);
  // What is not a picture is never shown as one.
  await assert.rejects(readPicture("ses_1/b.svg", async () => ({ mediaType: "text/html", data: "PGI+" })));
  assert.equal(keptPicture("ses_1/b.svg"), undefined);
});
