import assert from "node:assert/strict";
import { test } from "node:test";
import { chosenOrInherited, foldedChoice, inheritedLabel, inheritedOptimizer } from "./optimizers.ts";

const list = [{ id: "rtk", name: "RTK" }];

test("a new session takes the profile's optimizer, then the one in Settings (HRN-019)", () => {
  assert.equal(inheritedOptimizer("", ""), "");
  assert.equal(inheritedOptimizer("", "rtk"), "rtk");
  assert.equal(inheritedOptimizer("other", "rtk"), "other");
  assert.equal(inheritedOptimizer("off", "rtk"), "");
});

test("the form says where the inherited optimizer comes from", () => {
  assert.equal(inheritedLabel("", "", list), "From Settings (Off)");
  assert.equal(inheritedLabel("", "rtk", list), "From Settings (RTK)");
  assert.equal(inheritedLabel("off", "rtk", list), "From the profile (Off)");
  assert.equal(inheritedLabel("gone", "", list), "From the profile (gone)");
});

test("a choice in the form wins over what it would inherit, and off is none", () => {
  assert.equal(chosenOrInherited("", "", "rtk"), "rtk");
  assert.equal(chosenOrInherited("off", "", "rtk"), "");
  assert.equal(chosenOrInherited("other", "off", "rtk"), "other");
  assert.equal(chosenOrInherited("", "off", "rtk"), "");
});

test("the folded line names what the session gets, in the composer's words (HRN-004)", () => {
  assert.equal(foldedChoice("optimizer", "rtk", list), "Optimizer: RTK");
  assert.equal(foldedChoice("optimizer", "", list), "Optimizer off");
  assert.equal(foldedChoice("workflow", "plan", []), "Workflow: plan");
  assert.equal(foldedChoice("workflow", "", []), "Workflow off");
});
