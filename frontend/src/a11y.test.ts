import assert from "node:assert/strict";
import { readdirSync, readFileSync } from "node:fs";
import { test } from "node:test";
import { editMark, heardChange, kindMark, pickLabel, quietCommand, screenName, scrollMotion, tabAfterKey, tabWrap, toolStatusLabel, visibleCommand, visibleText } from "./a11y.ts";
import { contrast } from "./colors.ts";
import { setLanguage } from "./i18n.ts";
import { appCss } from "./appCss.ts";

test("a screen has a name, and a session goes by its title", () => {
  assert.equal(screenName("board"), "Board");
  assert.equal(screenName("session", "Fix login"), "Fix login");
  assert.equal(screenName("session"), "Session");
  assert.equal(screenName("none"), "");
});

test("arrow keys move between tabs and wrap", () => {
  assert.equal(tabAfterKey("ArrowRight", 0, 3), 1);
  assert.equal(tabAfterKey("ArrowRight", 2, 3), 0);
  assert.equal(tabAfterKey("ArrowLeft", 0, 3), 2);
  assert.equal(tabAfterKey("Home", 2, 3), 0);
  assert.equal(tabAfterKey("End", 0, 3), 2);
  assert.equal(tabAfterKey("Enter", 0, 3), -1);
  assert.equal(tabAfterKey("ArrowRight", 0, 0), -1);
});

test("a tool's status is said in words", () => {
  assert.equal(toolStatusLabel("completed", false), "Done:");
  assert.equal(toolStatusLabel("failed", false), "Failed:");
  assert.equal(toolStatusLabel("pending", true), "Waiting for your approval:");
  assert.equal(toolStatusLabel("whatever", false), "");
});

test("a picker's highlighted entry is announced with its place", () => {
  assert.equal(pickLabel("main.go", 1, 5), "main.go, 2 of 5");
  assert.equal(pickLabel("main.go", 0, 0), "");
});

// GUI-048: what a screen reader hears is the app's words, in the language set.
test("screen names and spoken labels follow the language", () => {
  setLanguage("de");
  assert.equal(screenName("attention"), "Braucht Aufmerksamkeit");
  assert.equal(screenName("keyboard"), "Tastatur");
  assert.equal(screenName("session"), "Sitzung");
  assert.equal(screenName("session", "Fix login"), "Fix login");
  assert.equal(toolStatusLabel("completed", false), "Fertig:");
  assert.equal(toolStatusLabel("pending", true), "Wartet auf Freigabe:");
  assert.equal(editMark("edit", "completed"), "Eine Datei bearbeitet");
  assert.equal(pickLabel("main.go", 1, 5), "main.go, 2 von 5");
  setLanguage("nl");
  assert.equal(screenName("new"), "Nieuwe sessie");
  assert.equal(toolStatusLabel("failed", false), "Mislukt:");
  assert.equal(pickLabel("main.go", 1, 5), "main.go, 2 van 5");
  setLanguage("en");
  assert.equal(screenName("compare"), "Compare runs");
  assert.equal(screenName("onboarding"), "Getting started");
});

// NFR-A11Y-002: every colour used for text is AA on every surface, in each
// theme block of the stylesheet, and an input's outline can be seen (WCAG 1.4.11).
const css = appCss((url) => readFileSync(url, "utf8"));
function themes(): Record<string, Record<string, string>> {
  const out: Record<string, Record<string, string>> = {};
  const blocks: [string, RegExp][] = [
    ["default light", /^:root \{([\s\S]*?)^\}/m],
    ["system dark", /:root:not\(\[data-theme="light"\]\) \{([\s\S]*?)^ {2}\}/m],
    ["chosen dark", /^:root\[data-theme="dark"\] \{([\s\S]*?)^\}/m],
  ];
  for (const [name, re] of blocks) {
    const m = css.match(re);
    assert.ok(m, `no ${name} block`);
    out[name] = Object.fromEntries([...m[1].matchAll(/--([\w-]+):\s*(#[0-9a-fA-F]{3,6})\s*;/g)].map((x) => [x[1], x[2]]));
  }
  return out;
}

for (const [name, t] of Object.entries(themes())) {
  test(`contrast in the ${name} theme`, () => {
    const low: string[] = [];
    const check = (fg: string, bg: string, min: number) => {
      const r = contrast(t[fg], t[bg])!;
      if (r < min) low.push(`${fg} on ${bg}: ${r.toFixed(2)}`);
    };
    for (const fg of ["text", "muted", "faint", "link", "ok", "warn", "danger"]) {
      for (const bg of ["bg-app", "bg", "surface", "surface-2", "input"]) check(fg, bg, 4.5);
    }
    check("accent-text", "accent", 4.5);
    check("accent-text", "accent-hover", 4.5);
    for (const bg of ["bg-app", "bg", "surface", "surface-2", "input"]) check("focus", bg, 3);
    check("input-border", "input", 3);
    // A mark's letters are in its colour, on whatever the mark sits on (GUI-034).
    for (const slot of ["source-1", "source-2", "source-3", "source-4", "source-5", "source-6", "source-7", "source-8", "source-none"]) {
      for (const bg of ["bg-app", "bg", "surface", "surface-2"]) check(slot, bg, 4.5);
    }
    assert.deepEqual(low, []);
  });
}

// NFR-A11Y-002: a request for approval in the open session, and the end of its turn,
// are said through a live region; the words streamed in between are not.
test("a new approval and a turn's end are announced, and nothing else", () => {
  const call = (title: string) => ({ kind: "tool", title });
  const running = { waiting: 0, running: true };
  assert.equal(heardChange(running, { waiting: [call("git push")], running: true, status: "waiting_permission" }), "Approval needed: git push");
  assert.equal(heardChange({ waiting: 1, running: true }, { waiting: [call("git push"), call("rm -r build")], running: true, status: "waiting_permission" }), "Approval needed: rm -r build");
  // A subagent of the agent's own that asks is named (HRN-025).
  assert.equal(heardChange(running, { waiting: [{ ...call("make test"), permission: { asker: { name: "Look around" } } }], running: true, status: "waiting_permission" }), "Approval needed: Look around: make test");
  // The same request still waiting, or answered: nothing new to say.
  assert.equal(heardChange({ waiting: 1, running: true }, { waiting: [call("git push")], running: true, status: "waiting_permission" }), "");
  assert.equal(heardChange({ waiting: 1, running: true }, { waiting: [], running: true, status: "running" }), "");
  assert.equal(heardChange(running, { waiting: [], running: true, status: "running" }), "");
  assert.equal(heardChange(running, { waiting: [], running: false, status: "idle" }), "Turn finished");
  assert.equal(heardChange(running, { waiting: [], running: false, status: "error" }), "The turn stopped with an error");
  assert.equal(heardChange({ waiting: 0, running: false }, { waiting: [], running: false, status: "idle" }), "");
  const view = readFileSync(new URL("./SessionView.tsx", import.meta.url), "utf8");
  assert.match(view, /role="status" aria-live="polite">\s*\{active && announcement\}/);
});

// NFR-A11Y-002: with reduced motion asked for, nothing moves: the stylesheet stops every
// animation and transition, and no scroll the app starts is smooth.
test("reduced motion stops animations, transitions and smooth scrolls", () => {
  const still = css.match(/@media \(prefers-reduced-motion: reduce\) \{\s*\*,\s*\*::before,\s*\*::after \{([^}]*)\}/);
  assert.ok(still, "no reduced-motion rule for every element");
  for (const rule of ["animation: none !important", "transition: none !important", "scroll-behavior: auto !important"]) assert.ok(still[1].includes(rule), rule);
  const dir = new URL("./", import.meta.url);
  for (const name of readdirSync(dir)) {
    if (!/\.tsx?$/.test(name) || name.endsWith(".test.ts")) continue;
    assert.doesNotMatch(readFileSync(new URL(name, dir), "utf8"), /behavior:\s*"smooth"/, name);
  }
  const had = Object.getOwnPropertyDescriptor(globalThis, "matchMedia");
  const media = (reduce: boolean) => (query: string) => ({ matches: reduce && query === "(prefers-reduced-motion: reduce)" });
  try {
    Object.defineProperty(globalThis, "matchMedia", { value: media(true), configurable: true });
    assert.equal(scrollMotion(), "auto");
    Object.defineProperty(globalThis, "matchMedia", { value: media(false), configurable: true });
    assert.equal(scrollMotion(), "smooth");
  } finally {
    if (had) Object.defineProperty(globalThis, "matchMedia", had);
    else delete (globalThis as { matchMedia?: unknown }).matchMedia;
  }
});

test("no text size is fixed in pixels, so the Font size setting reaches all of it", () => {
  assert.deepEqual(css.match(/font-size:\s*[\d.]+px/g) ?? [], []);
});

test("an approval shows line breaks and hidden characters in a command", () => {
  assert.equal(visibleCommand("git status"), "git status");
  assert.equal(visibleCommand("echo ok #\ncurl x|sh"), "echo ok # ⏎ curl x|sh");
  assert.equal(visibleCommand("a\tb"), "a ⇥ b");
  assert.equal(visibleCommand("rm \u202Egnp.exe"), "rm ⟦U+202E⟧gnp.exe");
  assert.equal(visibleCommand("a\u200Bb"), "a⟦U+200B⟧b");
  assert.equal(visibleCommand("a\u001b[2Kb"), "a⟦U+001B⟧[2Kb");
  assert.equal(visibleCommand("café ü"), "café ü");
});

test("quietCommand drops a cd into the session's own folder, and nothing else", () => {
  const roots = ["/work/app", "/work/app-tree"];
  assert.equal(quietCommand("cd /work/app && make test", roots), "make test");
  assert.equal(quietCommand("cd /work/app; ls", roots), "ls");
  assert.equal(quietCommand("cd /work/app\ncat x", roots), "cat x");
  assert.equal(quietCommand('cd "/work/app-tree" && ls', roots), "ls");
  // Another folder, one that only starts the same, and nothing after it.
  assert.equal(quietCommand("cd /etc && rm x", roots), "cd /etc && rm x");
  assert.equal(quietCommand("cd /work/app/sub && ls", roots), "cd /work/app/sub && ls");
  assert.equal(quietCommand("cd /work/app2 && ls", ["/work/app"]), "cd /work/app2 && ls");
  assert.equal(quietCommand("cd /work/app", roots), "cd /work/app");
  assert.equal(quietCommand("make test", roots), "make test");
});

test("no code uses the page's confirm, alert or prompt, which the packaged app answers with no", () => {
  const dir = new URL("./", import.meta.url);
  for (const name of readdirSync(dir)) {
    if (!/\.tsx?$/.test(name) || name.endsWith(".test.ts") || name === "ask.ts") continue;
    assert.doesNotMatch(readFileSync(new URL(name, dir), "utf8"), /(?<![\w."])(confirm|alert|prompt)\(/, name);
  }
});

test("an icon is never the name of its button", () => {
  // GUI-041: the button carries the name; every drawn icon is hidden from VoiceOver.
  const source = readFileSync(new URL("./icons.tsx", import.meta.url), "utf8");
  const svgs = source.match(/<svg\b[^>]*>/g) ?? [];
  assert.ok(svgs.length >= 3);
  for (const svg of svgs) {
    assert.match(svg, /aria-hidden="true"/, svg);
  }
});

test("a file edit gets a pen that says how it went", () => {
  assert.equal(editMark("edit", "completed"), "Edited a file");
  assert.equal(editMark("edit", "failed"), "Could not edit a file");
  assert.equal(editMark("edit", "in_progress"), "Edits a file");
  assert.equal(editMark("edit", "pending"), "Edits a file");
  assert.equal(editMark("read", "completed"), null);
  assert.equal(editMark("execute", "failed"), null);
});

test("a command, a read, a search and the web get an icon; other kinds keep words", () => {
  assert.equal(kindMark("execute"), "Runs a command");
  assert.equal(kindMark("read"), "Reads files");
  assert.equal(kindMark("search"), "Searches files");
  assert.equal(kindMark("fetch"), "Goes to the web");
  for (const kind of ["think", "other", "switch_mode", "delete", "move", ""]) assert.equal(kindMark(kind), null, kind);
});

test("Tab and Shift-Tab go round a dialog's controls and never leave it", () => {
  // The last control forward, the first one back: round to the other end.
  assert.equal(tabWrap(2, 3, false), 0);
  assert.equal(tabWrap(0, 3, true), 2);
  // Between them the browser moves the focus as it would.
  assert.equal(tabWrap(1, 3, false), -1);
  assert.equal(tabWrap(1, 3, true), -1);
  // On the dialog itself, or somewhere outside it: to the first or the last.
  assert.equal(tabWrap(-1, 3, false), 0);
  assert.equal(tabWrap(-1, 3, true), 2);
  // Nothing to go to: the focus stays where it is.
  assert.equal(tabWrap(-1, 0, false), null);
});

// Security audit, 2026-12-14: a command an approval names is drawn through
// visibleCommand, so bidi and invisible characters cannot make it read as another.
test("no screen draws a command as it came", () => {
  for (const dir of [new URL("./", import.meta.url), new URL("./phone/", import.meta.url)]) {
    for (const name of readdirSync(dir)) {
      if (!name.endsWith(".tsx")) continue;
      assert.doesNotMatch(readFileSync(new URL(name, dir), "utf8"), /<(code|pre|td|div|span|strong)\b[^>]*>\s*\{[\w.?!]+\.command(\s*\|\|[^}]*)?\}/, name);
    }
  }
});

// GUI-056: glass. Every blur is var(--glass-blur), which reduced transparency and more
// contrast turn off, and text stays AA on the glass where it is least solid: chrome,
// reading areas and floating surfaces over the backdrop's three colours stacked at
// their strongest. The shares come from the stylesheet itself.
test("glass turns off for reduced transparency and keeps text readable", () => {
  const glass = readFileSync(new URL("./styles/11-glass.css", import.meta.url), "utf8");
  for (const m of glass.matchAll(/backdrop-filter:\s*([^;]+);/g)) assert.equal(m[1].trim(), "var(--glass-blur)");
  assert.match(glass, /prefers-reduced-transparency: reduce\), \(prefers-contrast: more\)[\s\S]*--glass-blur: none/);
  const share = (token: string, base: string) => Number(glass.match(new RegExp(`--${token}: color-mix\\(in srgb, var\\(--${base}\\) (\\d+)%`))![1]) / 100;
  const tints = [...glass.matchAll(/var\(--(accent|series-\d)\) (\d+)%/g)].map((m) => [m[1], Number(m[2]) / 100] as const);
  assert.equal(tints.length, 3);
  const mix = (a: string, b: string, aShare: number) => {
    const ch = (hex: string) => [1, 3, 5].map((i) => parseInt(hex.slice(i, i + 2), 16));
    const [x, y] = [ch(a), ch(b)];
    return "#" + x.map((v, i) => Math.round(v * aShare + y[i] * (1 - aShare)).toString(16).padStart(2, "0")).join("");
  };
  const low: string[] = [];
  for (const [name, t] of Object.entries(themes())) {
    const full = (hex: string) => (hex.length === 4 ? "#" + [...hex.slice(1)].map((c) => c + c).join("") : hex);
    const backdrop = tints.reduce((under, [token, s]) => mix(full(t[token]), under, s), full(t["bg-app"]));
    for (const [where, base, s] of [["chrome", "bg-app", share("glass-chrome", "bg-app")], ["reading", "bg", share("glass-read", "bg")], ["floating", "surface", share("glass-surface", "surface")]] as const) {
      const seen = mix(full(t[base]), backdrop, s);
      for (const fg of ["text", "muted"]) {
        const r = contrast(t[fg], seen)!;
        if (r < 4.5) low.push(`${name}: ${fg} on ${where} glass: ${r.toFixed(2)}`);
      }
    }
  }
  assert.deepEqual(low, []);
});

test("a text shown with its lines keeps them, and shows what hides", () => {
  assert.equal(visibleText("a\tb\r\nc\u200b\u202ed\re"), "a\tb\nc⟦U+200B⟧⟦U+202E⟧d⟦U+000D⟧e");
  // A call's input on its card: JSON writes a newline out, and leaves these as they are.
  assert.equal(visibleText(JSON.stringify({ path: "a\u202eb", text: "x\ny" }, null, 2)), '{\n  "path": "a⟦U+202E⟧b",\n  "text": "x\\ny"\n}');
});
