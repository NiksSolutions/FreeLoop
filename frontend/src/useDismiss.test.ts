import assert from "node:assert/strict";
import { test } from "node:test";
import { outsideAll } from "./useDismiss.ts";

// An element that holds the nodes named.
const holding = (...nodes: string[]) => ({ contains: (n: unknown) => nodes.includes(n as string) });

test("a click outside the menu and its button closes it; one on either does not", () => {
  const menu = holding("menu", "search", "option");
  const button = holding("button", "icon");
  assert.equal(outsideAll("conversation", [menu, button]), true);
  assert.equal(outsideAll("option", [menu, button]), false);
  // The button toggles the menu itself, so a click on it is not one outside.
  assert.equal(outsideAll("icon", [menu, button]), false);
  // A part not drawn yet holds nothing.
  assert.equal(outsideAll("conversation", [null, undefined]), true);
});
