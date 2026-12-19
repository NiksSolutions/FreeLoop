import { test } from "node:test";
import assert from "node:assert/strict";
import { action, matches, runs } from "./agentRegistry.ts";

const row = { name: "Qwen Code", version: "0.2.0", builtIn: false };

// HRN-015: a row offers what can be done with it here.
test("a registry row offers to add, update or nothing", () => {
  assert.equal(action({ ...row, how: "npx" }), "add");
  assert.equal(action({ ...row, builtIn: true }), "builtIn");
  assert.equal(action({ ...row, unavailable: "no SHA-256" }), "unavailable");
  assert.equal(action({ ...row, added: "0.1.0" }), "update");
  assert.equal(action({ ...row, added: "0.2.0" }), "added");
  // One added whose new version cannot run here keeps what it has.
  assert.equal(action({ ...row, added: "0.1.0", unavailable: "no SHA-256" }), "added");
});

test("the confirmation names exactly what runs", () => {
  assert.deepEqual(runs({ ...row, how: "npx", package: "@qwen-code/qwen-code@0.2.0", args: ["--acp"] }), { line: "npx -y @qwen-code/qwen-code@0.2.0 --acp" });
  assert.deepEqual(runs({ ...row, how: "uvx", package: "fast-agent-acp==0.10.66", args: null }), { line: "uvx fast-agent-acp==0.10.66" });
  assert.deepEqual(runs({ ...row, how: "binary", command: "amp-acp", archive: "https://x/a.tar.gz", sha256: "ab", args: [] }), {
    line: "amp-acp",
    download: { archive: "https://x/a.tar.gz", sha: "ab" },
  });
});

test("the filter finds an agent by name or package, every word", () => {
  const a = { ...row, id: "qwen-code", package: "@qwen-code/qwen-code@0.2.0", description: "Alibaba's agent" };
  assert.ok(matches(a, "qwen"));
  assert.ok(matches(a, "ALIBABA agent"));
  assert.ok(!matches(a, "qwen gemini"));
  assert.ok(matches(a, "  "));
});
