import { test } from "node:test";
import assert from "node:assert/strict";
import { EMPTY_FORM, presetOf, saveRequest, withPreset } from "./providerForm.ts";

const preset = (id: string, type: string, baseUrl: string, defaultModel = "") => ({ id, name: id, type, baseUrl, needsKey: true, local: false, defaultModel, note: "" });
const anthropic = preset("anthropic", "anthropic", "https://api.anthropic.com", "claude-sonnet-5-5");
const openrouter = preset("openrouter", "openai_compat", "https://openrouter.ai/api/v1");
const ollama = preset("ollama", "ollama", "http://localhost:11434");

// PRV-001: one provider of each type is added from the form, which a preset fills in.
test("a preset fills in the form, and saving it asks for a provider of its type", () => {
  for (const p of [anthropic, openrouter, ollama]) {
    const form = { ...withPreset(EMPTY_FORM, p), apiKey: "k" };
    assert.deepEqual(form, { id: "", preset: p.id, name: p.id, type: p.type, baseUrl: p.baseUrl, apiKey: "k", defaultModel: p.defaultModel });
    // The address left as the preset gave it follows the preset, and only an
    // OpenAI-compatible endpoint names its preset, which brings its headers.
    assert.deepEqual(saveRequest(form, p), { id: "", name: p.id, type: p.type, preset: p.type === "openai_compat" ? p.id : "", baseUrl: "", apiKey: "k", defaultModel: p.defaultModel });
  }
  const moved = { ...withPreset(EMPTY_FORM, ollama), baseUrl: "http://gpu-box:11434" };
  assert.equal(saveRequest(moved, ollama).baseUrl, "http://gpu-box:11434");
});

test("another preset keeps a saved provider's name, and a saved provider shows its preset", () => {
  const saved = { ...EMPTY_FORM, id: "work", name: "Work", preset: "openrouter", type: "openai_compat", baseUrl: openrouter.baseUrl };
  assert.equal(withPreset(saved, anthropic).name, "Work");
  assert.equal(withPreset(saved, anthropic).baseUrl, anthropic.baseUrl);
  assert.equal(presetOf({ type: "openai_compat", preset: "openrouter" }), "openrouter");
  assert.equal(presetOf({ type: "openai_compat", preset: "" }), "custom");
  assert.equal(presetOf({ type: "ollama", preset: "" }), "ollama");
});
