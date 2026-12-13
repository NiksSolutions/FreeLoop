import assert from "node:assert/strict";
import { test } from "node:test";
import { continueList, placeholder, resourceNote, tabAction } from "./composer.ts";
import { setLanguage } from "./i18n.ts";

// MCP-007: the plug is always there, so its picker says why it lists no resource.
test("the resource picker says why it lists nothing", () => {
  const server = (name: string, state: string) => ({ id: name.toLowerCase(), name, state });
  assert.equal(resourceNote({ servers: [], problems: [] }), "This session uses no MCP server.");
  assert.equal(resourceNote({ servers: null, problems: null }), "This session uses no MCP server.");
  assert.equal(
    resourceNote({ servers: [server("GitHub", "stopped"), server("Linear", "error")], problems: [] }),
    "None of this session's MCP servers is running (GitHub and Linear). The next message starts them; one you stopped starts on the MCP servers page.",
  );
  assert.match(resourceNote({ servers: [{ id: "fs", name: "", state: "stopped" }], problems: [] }), /\(fs\)/);
  assert.equal(resourceNote({ servers: [server("GitHub", "starting"), server("Linear", "stopped")], problems: [] }), "This session's MCP servers are starting…");
  assert.equal(resourceNote({ servers: [server("GitHub", "running")], problems: ["github: timed out"] }), "None of this session's MCP servers offers resources (github: timed out).");
  assert.equal(resourceNote({ servers: [server("GitHub", "running")], problems: [] }), "None of this session's MCP servers offers resources.");
  setLanguage("de");
  assert.equal(resourceNote({ servers: [], problems: [] }), "Diese Sitzung nutzt keinen MCP-Server.");
  setLanguage("en");
});

test("a pane the user is not in gets the short placeholder", () => {
  assert.equal(placeholder(false, false), "Ask for a change…");
  assert.equal(placeholder(true, false), "Queue a message");
  assert.ok(placeholder(false, true).includes("Type @"));
});

// GUI-048: the placeholder follows the language, and still names @ and /.
test("the placeholder is in the language set", () => {
  setLanguage("de");
  assert.equal(placeholder(false, true), "Um eine Änderung, eine Korrektur, eine Erklärung bitten… @ hängt eine Datei an, / zeigt die Befehle.");
  assert.equal(placeholder(false, false), "Um eine Änderung bitten…");
  assert.equal(placeholder(true, false), "Nachricht einreihen");
  setLanguage("nl");
  assert.equal(placeholder(true, true), "Bericht in de wachtrij zetten voor het einde van deze beurt");
  setLanguage("en");
  assert.equal(placeholder(false, true), "Ask for a change, a fix, an explanation… Type @ to attach a file, / for commands.");
  assert.equal(placeholder(true, true), "Queue a message for when this turn ends");
});

// The user's report: Tab, pressed to take a suggestion, moved the focus to the model
// and effort picker. It takes whatever is offered, and moves on only when nothing is.
test("Tab takes what the box offers, and moves on only when it offers nothing", () => {
  const none = { shift: false, history: null, commands: 0, mention: null, rest: "" };
  assert.equal(tabAction({ ...none, rest: " read the notes" }), "suggestion");
  assert.equal(tabAction({ ...none, history: 2 }), "history");
  assert.equal(tabAction({ ...none, commands: 3 }), "command");
  assert.equal(tabAction({ ...none, mention: 4 }), "mention");
  // The file list is still on its way: Tab waits for it rather than leaving the box.
  assert.equal(tabAction({ ...none, mention: "loading" }), "wait");
  // An open list wins over the grey text, as it does on screen.
  assert.equal(tabAction({ ...none, commands: 1, rest: "x" }), "command");
  // Nothing offered: the focus moves on, so the box never holds the keyboard.
  assert.equal(tabAction(none), "move");
  assert.equal(tabAction({ ...none, history: 0 }), "move");
  assert.equal(tabAction({ ...none, mention: 0 }), "move");
  // Shift+Tab always goes back.
  assert.equal(tabAction({ ...none, shift: true, rest: "x", mention: 2 }), "move");
});

test("a new line in a list starts the next item", () => {
  assert.deepEqual(continueList("- one", 5, 5), { from: 5, to: 5, insert: "\n- " });
  assert.deepEqual(continueList("intro\n  * one", 13, 13), { from: 13, to: 13, insert: "\n  * " });
  assert.deepEqual(continueList("1. one", 6, 6), { from: 6, to: 6, insert: "\n2. " });
  assert.deepEqual(continueList("9) one\nafter", 6, 6), { from: 6, to: 6, insert: "\n10) " });
  assert.deepEqual(continueList("- [x] done", 10, 10), { from: 10, to: 10, insert: "\n- [ ] " });
  // In the middle of an item, the rest moves to the new one.
  assert.deepEqual(continueList("- one two", 5, 5), { from: 5, to: 5, insert: "\n- " });
});

test("a new line on an empty list item ends the list", () => {
  assert.deepEqual(continueList("- one\n- ", 8, 8), { from: 6, to: 8, insert: "" });
  assert.deepEqual(continueList("1. one\n2. \nafter", 10, 10), { from: 7, to: 10, insert: "" });
});

test("a new line outside a list is the box's own", () => {
  assert.equal(continueList("plain text", 10, 10), null);
  assert.equal(continueList("-not a list", 11, 11), null);
  assert.equal(continueList("2026. was a year", 3, 3), null);
  assert.equal(continueList("- one", 1, 1), null);
  assert.equal(continueList("- one", 2, 5), null);
  assert.equal(continueList("- one\nplain", 11, 11), null);
});
