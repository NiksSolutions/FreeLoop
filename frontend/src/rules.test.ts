import assert from "node:assert/strict";
import { test } from "node:test";
import { ANY_MCP, newRule, plainStar, serverTools, toolHints, toolName } from "./rules.ts";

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
