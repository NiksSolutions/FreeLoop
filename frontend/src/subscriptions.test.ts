import assert from "node:assert/strict";
import { test } from "node:test";
import { setLanguage } from "./i18n.ts";
import { inProgress, monthText, priceLine, projected, subscriptionNotes, subscriptionTitle, timesText, weeklyText } from "./subscriptions.ts";

const october = { month: "2026-10", cost: 640, daysGone: 31, daysIn: 31, unpriced: false, unreported: 0, weeklyPeak: 91 };
const december = { month: "2026-12", cost: 100, daysGone: 10, daysIn: 31, unpriced: false, unreported: 0, weeklyPeak: -1 };

test("a $200 subscription and $640 of work in October is 3.2 times its price (PRV-016)", () => {
  assert.equal(timesText(october.cost, 200), "3.2×");
  assert.equal(monthText(october), "October 2026");
  assert.equal(projected(october), null);
  assert.equal(weeklyText(october.weeklyPeak), "91%");
});

test("the month in progress says so, and is projected at its pace", () => {
  assert.equal(inProgress(december), true);
  assert.equal(monthText(december), "December 2026, so far");
  assert.equal(projected(december), 310);
  assert.equal(timesText(projected(december)!, 200), "1.6×");
  assert.equal(weeklyText(december.weeklyPeak), "none reported");
});

test("a little work reads as under a tenth, none as nothing", () => {
  assert.equal(timesText(1, 200), "under 0.1×");
  assert.equal(timesText(0, 200), "0.0×");
});

test("a subscription is named by its plan and agent, or its agent", () => {
  assert.equal(subscriptionTitle({ name: "Max", agentName: "Claude Code" }), "Max for Claude Code");
  assert.equal(subscriptionTitle({ name: " ", agentName: "Codex" }), "Codex");
  assert.equal(priceLine(200), "$200.00 a month");
});

test("the notes say what the figures leave out", () => {
  assert.deepEqual(subscriptionNotes([october, december]), []);
  assert.deepEqual(subscriptionNotes([{ ...october, unpriced: true }, { ...december, unreported: 2 }]), [
    "Some of its work has no price, so it was worth more than shown.",
    "2 turns the agent reported no tokens for are not counted.",
  ]);
});

test("a subscription is written in the language in force (GUI-048)", () => {
  setLanguage("de");
  try {
    assert.equal(timesText(640, 200), "3,2×");
    assert.equal(monthText(december), "Dezember 2026, bisher");
    assert.equal(subscriptionTitle({ name: "Max", agentName: "Claude Code" }), "Max für Claude Code");
  } finally {
    setLanguage("en");
  }
});
