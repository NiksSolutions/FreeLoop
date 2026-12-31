import { test } from "node:test";
import assert from "node:assert/strict";
import { CLICK_GRACE_MS, clickCounts, Standing } from "./steady.ts";

const click = (timeStamp: number) => ({ detail: 1, timeStamp });
const at = (left: number, top: number, scrolled = 0) => ({ left, top, scrolled });

test("the second click of a double click answers no other card", () => {
  // Two cards, one above the other. The first was answered at 10 s and left the list
  // 60 ms later, which put the second in its place, under the pointer.
  const second = new Standing();
  assert.equal(second.note("r2", at(300, 400), 2_000), 2_000);
  assert.equal(second.note("r2", at(300, 180), 10_060), 10_060);
  assert.equal(clickCounts(click(10_180), second.note("r2", at(300, 180), 10_180)), false);
  // As slow as macOS and Windows let a double click be.
  assert.equal(clickCounts(click(10_500), second.note("r2", at(300, 180), 10_500)), false);
  assert.equal(clickCounts(click(10_060 + CLICK_GRACE_MS), second.note("r2", at(300, 180), 10_060 + CLICK_GRACE_MS)), true);
});

test("a move nobody saw counts from the click that finds it", () => {
  // In the conversation a card above can close without this one being drawn again.
  const card = new Standing();
  card.note("r1", at(20, 600), 1_000);
  assert.equal(clickCounts(click(9_000), card.note("r1", at(20, 300), 9_000)), false);
  assert.equal(clickCounts(click(9_600), card.note("r1", at(20, 300), 9_600)), true);
});

test("a card that was just drawn, or asks for something else, takes no click yet", () => {
  const card = new Standing();
  assert.equal(clickCounts(click(5_100), card.note("r1", at(20, 300), 5_000)), false);
  assert.equal(clickCounts(click(5_600), card.note("r1", at(20, 300), 5_600)), true);
  // Another request on the same call: the card and its place are the same.
  assert.equal(clickCounts(click(6_100), card.note("r2", at(20, 300), 6_000)), false);
});

test("a card that could not be clicked starts again", () => {
  // Under a dialog, or in a tool card that is closed: the click that closed the dialog
  // may be the first of two.
  const card = new Standing();
  card.note("r1", at(20, 300), 1_000);
  card.note("r1", null, 4_000);
  assert.equal(clickCounts(click(8_150), card.note("r1", at(20, 300), 8_150)), false);
  assert.equal(clickCounts(click(8_700), card.note("r1", at(20, 300), 8_700)), true);
});

test("a card that drifts by less than a button stands where it did", () => {
  const card = new Standing();
  card.note("r1", at(20, 300), 1_000);
  assert.equal(card.note("r1", at(21, 308), 3_000), 1_000);
  // By a little each time, it has moved all the same.
  assert.equal(card.note("r1", at(21, 316), 5_000), 5_000);
});

test("a card the user scrolls stands where they brought it", () => {
  const card = new Standing();
  let scrolled = 0;
  const place = () => at(20, 900 - scrolled, scrolled);
  card.note("r1", place(), 1_000);
  // The wheel turns for a while, and the page then rolls on by itself.
  for (let now = 5_000; now <= 6_000; now += 50) {
    scrolled += 30;
    card.scrolls(now, now > 5_400);
    card.note("r1", place(), now);
  }
  assert.equal(clickCounts(click(6_050), card.note("r1", place(), 6_050)), true);
  // What scrolls it later is not the user: the view follows an agent.
  scrolled += 60;
  card.scrolls(6_400, true);
  assert.equal(card.note("r1", place(), 6_400), 6_400);
});

test("a finger that wobbles as it taps twice scrolls nothing", () => {
  // The first card goes while the second tap is under way, and the next one moves up.
  const second = new Standing();
  second.note("r2", at(16, 540), 1_000);
  second.scrolls(10_290, false);
  assert.equal(clickCounts(click(10_340), second.note("r2", at(16, 190), 10_310)), false);
  // The same at the list's end, which scrolls back as the list grows shorter.
  const last = new Standing();
  last.note("r9", at(16, 600, 900), 1_000);
  last.scrolls(10_290, false);
  assert.equal(clickCounts(click(10_340), last.note("r9", at(16, 450, 700), 10_310)), false);
});

test("a card that comes while the user scrolls takes no click yet", () => {
  const card = new Standing();
  card.scrolls(5_000, false);
  assert.equal(clickCounts(click(5_100), card.note("r1", at(20, 300), 5_010)), false);
});

test("a click is judged by when it was made, and one without a pointer counts at once", () => {
  // Made while the window was busy, and handled once the next card was there.
  assert.equal(clickCounts(click(10_180), 11_000), false);
  // The keyboard's and a screen reader's go to the button they name (detail 0).
  assert.equal(clickCounts({ detail: 0, timeStamp: 10_180 }, 10_170), true);
});
