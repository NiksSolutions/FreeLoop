import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import { added, hostShown, MCP_SUGGESTIONS, registryValues, SECRET_NAME, secretsToSave, serverLine } from "./mcpSuggestions.ts";

test("every suggestion is complete, secure and pinned", () => {
  assert.equal(new Set(MCP_SUGGESTIONS.map((s) => s.id)).size, MCP_SUGGESTIONS.length);
  for (const s of MCP_SUGGESTIONS) {
    assert.ok(s.name && s.description && s.reach, s.id);
    assert.match(s.docs, /^https:\/\//, s.id);
    if (s.transport === "http") {
      assert.match(s.url ?? "", /^https:\/\//, `${s.id} is reached over https`);
      assert.equal(s.command, undefined, s.id);
    } else {
      assert.ok(s.command, s.id);
      assert.ok(s.args?.some((a) => /@\d+\.\d+\.\d+$/.test(a)), `${s.id} runs one exact version`);
    }
    if (s.signIn === "token") assert.ok(s.secretHeader, `${s.id} says where its token goes`);
  }
});

test("a suggestion already set up is known by its ID, address or command", () => {
  const [github] = MCP_SUGGESTIONS;
  const playwright = MCP_SUGGESTIONS.find((s) => s.id === "playwright")!;
  assert.equal(added(github, []), false);
  assert.equal(added(github, [{ id: "github" }]), true);
  assert.equal(added(github, [{ id: "gh", url: "https://api.githubcopilot.com/mcp/" }]), true);
  assert.equal(added(playwright, [{ id: "pw", command: "npx", args: ["-y", "@playwright/mcp@0.0.84"] }]), true);
  assert.equal(added(playwright, [{ id: "pw", command: "npx", args: ["-y", "@playwright/mcp@0.0.80"] }]), false);
});

test("a secret named and left empty is refused, not dropped", () => {
  assert.deepEqual(secretsToSave([{ name: " Authorization ", value: "Bearer x" }, { name: "", value: "" }]), { Authorization: "Bearer x" });
  assert.throws(() => secretsToSave([{ name: "Authorization", value: "" }]), /Authorization has no value/);
});

test("a value whose name reads as a secret's goes to the secret store, whatever the listing says", () => {
  const v = (name: string, more: { required?: boolean; secret?: boolean; default?: string } = {}) => ({ name, description: "", required: true, secret: false, default: "", ...more });
  const { plain, secret } = registryValues([
    v("GITHUB_TOKEN"),
    v("Authorization"),
    v("X-Api-Key"),
    v("LOG_LEVEL", { required: false, default: "info" }),
    v("REGION"),
    v("API_KEY", { required: false }),
    v("SIGNING", { secret: true, required: false }),
  ]);
  assert.deepEqual(secret.map((x) => x.name), ["GITHUB_TOKEN", "Authorization", "X-Api-Key", "SIGNING"]);
  // What the listing neither requires nor gives a value for stays out, as before.
  assert.deepEqual(plain.map((x) => x.name), ["LOG_LEVEL", "REGION"]);
});

test("SECRET_NAME is the engine's secretName", () => {
  const go = readFileSync(new URL("../../internal/engine/claudeimport.go", import.meta.url), "utf8");
  const pattern = /var secretName = regexp\.MustCompile\(`([^`]*)`\)/.exec(go)?.[1];
  assert.equal(pattern, `(?i)${SECRET_NAME.source}`);
  assert.equal(SECRET_NAME.flags, "i");
});

test("a server's address and command show their hidden characters", () => {
  assert.equal(serverLine({ transport: "http", url: "https://mcp.example.com/\u202Egnp.exe" }), "https://mcp.example.com/⟦U+202E⟧gnp.exe");
  assert.equal(serverLine({ transport: "http", url: "https://a\u200B.example.com/mcp" }), "https://a⟦U+200B⟧.example.com/mcp");
  assert.equal(serverLine({ transport: "stdio", command: "npx", args: ["-y", "@acme/mcp@1.0.0", "a b"] }), 'npx -y @acme/mcp@1.0.0 "a b"');
  assert.equal(serverLine({ transport: "stdio", command: "npx", args: ["\u202Eabc"] }), "npx ⟦U+202E⟧abc");
});

test("a sign-in's host cannot pass for another", () => {
  assert.equal(hostShown("accounts.google.com"), "accounts.google.com");
  assert.equal(hostShown("2001:db8::1"), "2001:db8::1");
  assert.equal(hostShown("xn--ggle-55da.com"), "xn--ggle-55da.com");
  // Cyrillic letters, an invisible one, a full-width slash, one that turns the order round.
  assert.equal(hostShown("g\u043E\u043Egle.com"), "g⟦U+043E⟧⟦U+043E⟧gle.com");
  assert.equal(hostShown("git\u200Bhub.com"), "git⟦U+200B⟧hub.com");
  assert.equal(hostShown("github.com\uFF0F.evil.example"), "github.com⟦U+FF0F⟧.evil.example");
  assert.equal(hostShown("\u202Emoc.elgoog"), "⟦U+202E⟧moc.elgoog");
  assert.equal(hostShown("\u05D0\u05D1.com"), "⟦U+05D0⟧⟦U+05D1⟧.com");
  // One letter of two UTF-16 units is one code point.
  assert.equal(hostShown("\u{1D41A}pple.com"), "⟦U+1D41A⟧pple.com");
  assert.equal(hostShown(undefined), "");
});
