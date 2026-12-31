import assert from "node:assert/strict";
import { test } from "node:test";
import { afterAdding, ANY_MCP, emptyIsAny, mayAdd, newRule, plainStar, serverTools, toolHints, toolName, type RuleForm } from "./rules.ts";

const rule = (tool: string, pattern: string) => {
  const r = newRule({ effect: "deny", tool, pattern, scope: "session" });
  return [r.tool, r.command, r.path];
};

test("a rule's pattern is a command, a path or a server's tool", () => {
  assert.deepEqual(rule("shell", " git push * "), ["shell", "git push *", ""]);
  assert.deepEqual(rule("edit_file", "src/**"), ["edit_file", "", "src/**"]);
  assert.deepEqual(rule("*", ""), ["*", "", ""]);
  assert.deepEqual(rule(serverTools("github"), "delete_*"), ["mcp__github__delete_*", "", ""]);
  const r = newRule({ effect: "allow", tool: "shell", pattern: "ls", scope: "global" });
  assert.deepEqual([r.effect, r.scope, r.source], ["allow", "global", ""]);
});

test("no name means all of the server's tools", () => {
  assert.deepEqual(rule(serverTools("github"), "  "), ["mcp__github__*", "", ""]);
  assert.deepEqual(rule(ANY_MCP, ""), ["mcp__*", "", ""]);
  assert.deepEqual(rule(ANY_MCP, "*"), ["mcp__*", "", ""]);
});

test("for any server a tool is named with its server or without", () => {
  assert.equal(toolName(ANY_MCP, "playwright__browser_click"), "mcp__playwright__browser_click");
  assert.equal(toolName(ANY_MCP, "delete_*"), "mcp__*__delete_*");
});

test("a name written in full is taken as it stands", () => {
  assert.equal(toolName(serverTools("github"), "mcp__github__get_me"), "mcp__github__get_me");
  assert.equal(toolName(ANY_MCP, "mcp__docs__*"), "mcp__docs__*");
});

test("a tool is named as the app names it, or no call would match", () => {
  assert.equal(toolName(serverTools("docs"), "search.pages/v2"), "mcp__docs__search_pages_v2");
  assert.equal(toolName(serverTools("docs"), "[a-c]?-*"), "mcp__docs__[a-c]?-*");
});

test("a server's tools are suggested without what the menu already says", () => {
  const servers = [{ toolNames: ["mcp__github__get_me", "mcp__github__delete_repository"] }, { toolNames: ["mcp__github-work__get_me"] }, { toolNames: null as never }];
  assert.deepEqual(toolHints(servers, serverTools("github")), ["delete_repository", "get_me"]);
  assert.deepEqual(toolHints(servers, ANY_MCP), ["github-work__get_me", "github__delete_repository", "github__get_me"]);
});

const form = (part: Partial<RuleForm>): RuleForm => ({ effect: "allow", tool: "shell", pattern: "", scope: "global", ...part });

test("Enter pressed twice adds one rule, for every tool", () => {
  for (const [tool, pattern] of [["shell", "git log *"], ["edit_file", "src/**"], ["*", "docs/**"], [serverTools("github"), "get_*"]]) {
    const typed = form({ tool, pattern });
    assert.equal(mayAdd(typed), true, tool);
    // While the first is being saved, and once it was, which empties the box: a second
    // one would be for every call of the tool.
    const sent = { ...typed, sent: true };
    assert.equal(mayAdd(sent), false, tool);
    const next = afterAdding(sent, typed);
    assert.equal(next.pattern, "");
    assert.equal(mayAdd(next), false, tool);
    assert.equal(mayAdd({ ...next, pattern: "x", sent: false }), true, tool);
  }
});

test("what was typed while a rule was being saved stays", () => {
  const saved = form({ pattern: "git log *" });
  const typing = form({ pattern: "git diff", sent: false });
  assert.deepEqual(afterAdding(typing, saved), typing);
  // Another effect chosen meanwhile, and the same text: the box is emptied, and nothing
  // is added before something is chosen again.
  const denied = afterAdding(form({ effect: "deny", pattern: "git log *", sent: false }), saved);
  assert.deepEqual([denied.effect, denied.pattern, mayAdd({ ...denied, tool: "edit_file" })], ["deny", "", false]);
});

test("an empty box is a rule for every call only where the box says so", () => {
  for (const tool of ["shell", "*"]) {
    for (const pattern of ["", "  "]) assert.equal(mayAdd(form({ tool, pattern })), false, `${tool} "${pattern}"`);
  }
  for (const tool of ["write_file", "edit_file", "read_file", "list_dir", "glob", "grep", ANY_MCP, serverTools("github")]) assert.equal(mayAdd(form({ tool })), true, tool);
  // The panel's narrow form says it for an MCP server's tools alone.
  assert.equal(emptyIsAny("edit_file", true), false);
  assert.equal(mayAdd(form({ tool: "edit_file" }), true), false);
  assert.equal(mayAdd(form({ tool: serverTools("github") }), true), true);
});

// The engine's own reading of the same commands is in internal/permission/star_test.go.
test("a star that is not a word of its own at the end stands only for itself", () => {
  const star = (command: string, literal = false) => plainStar({ command, literal });
  for (const command of ["", "git push", "*", " * ", "git push *", "git push\t *", "rm -rf *"]) assert.equal(star(command), null, command);
  assert.deepEqual(star("git push*"), { prefix: "git push" });
  assert.deepEqual(star("git push:*"), { prefix: "git push" });
  assert.deepEqual(star(" git  push --force* "), { prefix: "git push --force" });
  assert.deepEqual(star("rm*"), { prefix: "rm" });
  // Where there is no saying what was meant, or a prefix would leave out what it stops now.
  for (const command of ["rm -rf /*", "rm -rf ~/*", "rm *.log", "git * main", "git * *", "*push*", "git -*"]) assert.deepEqual(star(command), { prefix: "" }, command);
  // "Allow always" saves what was approved as it was written, and says so.
  assert.equal(star("rm -rf build/*", true), null);
});
