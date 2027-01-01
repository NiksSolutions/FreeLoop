import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import {
  agentChoices,
  agentName,
  allTags,
  dateGroups,
  describeFilter,
  harnessOf,
  isEmpty,
  LAST_USED_CHOICES,
  lastUsedAge,
  lastUsedText,
  matches,
  NO_FILTER,
  normalizeTags,
  parseQuery,
  sameFilter,
  saveFilter,
  SESSION_STATUSES,
  statusDot,
  statusSummary,
} from "./filters.ts";
import { setLanguage, type Language } from "./i18n.ts";
import { appCss } from "./appCss.ts";

const s = (title: string, tags: string[], status = "idle") => ({ title, projectRoot: "/code/app", branch: "main", status, tags });

test("tags are cleaned like the engine cleans them", () => {
  assert.deepEqual(normalizeTags([" #Bug ", "needs review", "bug", ""]), ["bug", "needs-review"]);
  assert.equal(normalizeTags(["x".repeat(40)])[0].length, 32);
});

test("the query's #words are tags", () => {
  assert.deepEqual(parseQuery("#Bug login  #ui"), { text: "login", tags: ["bug", "ui"] });
  assert.deepEqual(parseQuery("# alone"), { text: "# alone", tags: [] });
});

test("a session matches every part of a filter", () => {
  const now = new Date();
  const f = { ...NO_FILTER, tags: ["bug"] };
  assert.ok(matches(s("Fix login", ["bug", "ui"]), f, now));
  assert.ok(!matches(s("Fix login", ["ui"]), f, now));
  assert.ok(matches(s("Fix login", ["bug"]), { ...NO_FILTER, query: "#bug login" }, now));
  assert.ok(!matches(s("Fix login", ["bug"]), { ...NO_FILTER, query: "#bug signup" }, now));
  assert.ok(!matches(s("Fix login", ["bug"], "running"), { ...f, status: "idle" }, now));
  assert.ok(matches({ ...s("Old", []), tags: null }, NO_FILTER, now));
  // The agent and the date hold with the rest: each part can turn a session away.
  const claude = { ...s("Fix login", ["bug"], "running"), harnessId: "claude-code", updatedAt: now.toISOString() };
  const every = { query: "login", status: "running", tags: ["bug"], harness: "claude-code", lastUsed: "today" };
  assert.ok(matches(claude, every, now));
  assert.ok(!matches({ ...claude, harnessId: "builtin" }, every, now));
  assert.ok(!matches({ ...claude, updatedAt: new Date(now.getFullYear() - 1, 0, 1).toISOString() }, every, now));
  assert.ok(!matches({ ...claude, status: "idle" }, every, now));
  assert.ok(!matches({ ...claude, title: "Fix signup" }, every, now));
});

test("the agent filter keeps one agent's sessions, the built-in one's with no harness named", () => {
  const now = new Date();
  const on = (harnessId: string | null) => ({ ...s("Fix login", []), harnessId });
  assert.equal(harnessOf(on("")), "builtin");
  assert.equal(harnessOf(on(null)), "builtin");
  assert.ok(matches(on(""), { ...NO_FILTER, harness: "builtin" }, now));
  assert.ok(matches(on("builtin"), { ...NO_FILTER, harness: "builtin" }, now));
  assert.ok(!matches(on("claude-code"), { ...NO_FILTER, harness: "builtin" }, now));
  assert.ok(matches(on("claude-code"), { ...NO_FILTER, harness: "claude-code" }, now));
  assert.ok(matches(on("claude-code"), NO_FILTER, now));
});

test("the agent filter offers the agents in use, named and ordered as the harness list has them", () => {
  const harnesses = [
    { id: "builtin", name: "Built-in" },
    { id: "codex", name: "Codex" },
    { id: "claude-code", name: "Claude Code" },
  ];
  const on = (harnessId: string) => ({ harnessId });
  assert.deepEqual(agentChoices([on("claude-code"), on(""), on("codex"), on("claude-code")], harnesses, ""), [
    { id: "builtin", name: "Built-in agent" },
    { id: "codex", name: "Codex" },
    { id: "claude-code", name: "Claude Code" },
  ]);
  // An agent whose preset was removed shows its ID, after the listed ones; the one
  // chosen stays offered when no session uses it any more.
  assert.deepEqual(agentChoices([on("gone"), on("codex")], harnesses, "claude-code"), [
    { id: "codex", name: "Codex" },
    { id: "claude-code", name: "Claude Code" },
    { id: "gone", name: "gone" },
  ]);
  assert.deepEqual(agentChoices([], harnesses, ""), []);
  setLanguage("de");
  assert.equal(agentName("builtin", harnesses), "Eingebauter Agent");
  setLanguage("nl");
  assert.equal(agentName("builtin", harnesses), "Ingebouwde agent");
  setLanguage("en");
});

// The date filter reaches back as far as the sidebar's date groups count, on the
// local calendar: "the last 7 days" lists what Today, Yesterday and Previous 7 days hold.
test("the date filter counts the days the date groups count", () => {
  const now = new Date(2026, 10, 3, 9, 30);
  const at = (id: string, d: Date | string) => ({ ...s(id, []), id, updatedAt: typeof d === "string" ? d : d.toISOString() });
  const list = [
    at("older", new Date(2026, 8, 1)),
    at("day31", new Date(2026, 9, 3, 23, 59)),
    at("day30", new Date(2026, 9, 4, 0, 0)),
    at("day8", new Date(2026, 9, 26, 23, 59)),
    at("day7", new Date(2026, 9, 27, 0, 0)),
    at("yesterday", new Date(2026, 10, 2, 23, 59)),
    at("today-early", new Date(2026, 10, 3, 0, 0)),
    at("future", new Date(2026, 10, 4, 12, 0)),
    at("broken", "not a date"),
  ];
  const groups = Object.fromEntries(dateGroups(list, now).map((g) => [g.id, g.sessions.map((x) => x.id)]));
  const kept = (lastUsed: string) => list.filter((x) => matches(x, { ...NO_FILTER, lastUsed }, now)).map((x) => x.id);
  const sorted = (ids: string[]) => [...ids].sort();
  assert.deepEqual(sorted(kept("today")), sorted(groups.today));
  assert.deepEqual(sorted(kept("7d")), sorted([...groups.today, ...groups.yesterday, ...groups.week]));
  assert.deepEqual(sorted(kept("30d")), sorted([...groups.today, ...groups.yesterday, ...groups.week, ...groups.month]));
  assert.deepEqual(sorted(kept("7d")), ["day7", "future", "today-early", "yesterday"]);
  assert.deepEqual(kept(""), list.map((x) => x.id));
  // One the app does not know, from a hand-edited config.yaml, turns nothing away, and
  // its chip says it as written.
  assert.deepEqual(kept("fortnight"), list.map((x) => x.id));
  assert.equal(lastUsedText("fortnight"), "fortnight");
});

test("the date filter's choices are named in the language in force (GUI-048)", () => {
  const names = () => LAST_USED_CHOICES.map(([v]) => lastUsedText(v));
  assert.deepEqual(names(), ["Any time", "Used today", "Used in the last 7 days", "Used in the last 30 days"]);
  setLanguage("de");
  assert.deepEqual(names(), ["Beliebige Zeit", "Heute verwendet", "In den letzten 7 Tagen verwendet", "In den letzten 30 Tagen verwendet"]);
  setLanguage("nl");
  assert.deepEqual(names(), ["Elk moment", "Vandaag gebruikt", "In de afgelopen 7 dagen gebruikt", "In de afgelopen 30 dagen gebruikt"]);
  setLanguage("en");
});

test("tags in use, the most used first", () => {
  assert.deepEqual(allTags([s("a", ["ui", "bug"]), s("b", ["bug"]), { tags: null }]), ["bug", "ui"]);
});

test("saved filters replace one of the same name", () => {
  const f = { ...NO_FILTER, query: " login ", tags: ["Bug"] };
  let list = saveFilter([], "Bugs", f);
  assert.deepEqual(list, [{ name: "Bugs", query: "login", status: "", tags: ["bug"], harness: "", lastUsed: "" }]);
  list = saveFilter(list, "bugs", { ...NO_FILTER, status: "error" });
  assert.equal(list.length, 1);
  assert.equal(list[0].status, "error");
  assert.ok(sameFilter(list[0], { ...NO_FILTER, status: "error" }));
  assert.ok(isEmpty({ ...NO_FILTER, query: " " }));
});

test("a saved filter keeps the agent and the date", () => {
  const f = { ...NO_FILTER, harness: "claude-code", lastUsed: "7d" };
  assert.ok(!isEmpty({ ...NO_FILTER, harness: "claude-code" }));
  assert.ok(!isEmpty({ ...NO_FILTER, lastUsed: "today" }));
  const [saved] = saveFilter([], "Claude this week", f);
  assert.deepEqual(saved, { name: "Claude this week", query: "", status: "", tags: [], harness: "claude-code", lastUsed: "7d" });
  assert.ok(sameFilter(saved, f));
  assert.ok(!sameFilter(saved, { ...f, harness: "builtin" }));
  assert.ok(!sameFilter(saved, { ...f, lastUsed: "30d" }));
  assert.ok(!sameFilter(saved, NO_FILTER));
  const named = (id: string) => (id === "claude-code" ? "Claude Code" : id);
  assert.equal(describeFilter({ ...saved, query: "login", status: "error", tags: ["bug"] }, named), "login · Error · Claude Code · Used in the last 7 days · #bug");
});

test("statusSummary counts statuses with what needs the user first", () => {
  const list = [{ status: "running" }, { status: "error" }, { status: "waiting_permission" }, { status: "running" }];
  assert.deepEqual(statusSummary(list), [
    { status: "waiting_permission", count: 1 },
    { status: "error", count: 1 },
    { status: "running", count: 2 },
  ]);
  assert.deepEqual(statusSummary([]), []);
});

// GUI-001: each status a session can have, as the engine names them, looks different
// in the sidebar without opening the session: a dot of its own look, or none for an
// idle session, and a name of its own in the dot's tooltip, in every language.
test("every session status is told apart in the sidebar", () => {
  const engine = readFileSync(new URL("../../internal/session/session.go", import.meta.url), "utf8");
  const statuses = [...engine.matchAll(/^\s+Status\w+\s+Status = "(\w+)"/gm)].map((m) => m[1]);
  assert.deepEqual([...statuses].sort(), [...SESSION_STATUSES].sort());
  const css = appCss((url) => readFileSync(url, "utf8"));
  const rule = (cls: string) => {
    const found = css.match(new RegExp(`^\\.${cls} \\{([^}]*)\\}`, "m"));
    return found ? found[1].trim() : "";
  };
  const looks = statuses.map((status) => {
    const { className } = statusDot(status);
    return className ? className.split(" ").map(rule).join(" + ") : "no dot";
  });
  assert.ok(rule("status-dot"), "no dot");
  assert.equal(new Set(looks).size, statuses.length, looks.join("\n"));
  for (const lang of ["en", "de", "nl"] as Language[]) {
    setLanguage(lang);
    const names = statuses.map((status) => statusDot(status).label);
    assert.equal(new Set(names).size, statuses.length, `${lang}: ${names.join(", ")}`);
  }
  setLanguage("en");
});

test("dateGroups sorts sessions into calendar days by when they were last used, each day in the list's order", () => {
  const now = new Date(2026, 10, 3, 9, 30);
  const at = (id: string, d: Date | string) => ({ id, updatedAt: typeof d === "string" ? d : d.toISOString() });
  const list = [
    at("older", new Date(2026, 8, 1)),
    at("day31", new Date(2026, 9, 3, 23, 59)),
    at("day30", new Date(2026, 9, 4, 0, 0)),
    at("day2", new Date(2026, 10, 1, 23, 59)),
    at("yesterday-late", new Date(2026, 10, 2, 23, 59)),
    at("yesterday-early", new Date(2026, 10, 2, 0, 0)),
    at("today-early", new Date(2026, 10, 3, 0, 0)),
    at("today-late", new Date(2026, 10, 3, 9, 0)),
    at("future", new Date(2026, 10, 4, 12, 0)),
    at("broken", "not a date"),
  ];
  const shape = dateGroups(list, now).map((g) => [g.label, g.sessions.map((s) => s.id)]);
  assert.deepEqual(shape, [
    ["Today", ["today-early", "today-late", "future"]],
    ["Yesterday", ["yesterday-late", "yesterday-early"]],
    ["Previous 7 days", ["day2"]],
    ["Previous 30 days", ["day30"]],
    ["Older", ["older", "day31", "broken"]],
  ]);
  assert.deepEqual(dateGroups([], now), []);
});

// Issue 117: the list moves a session only at a turn's boundaries; a day keeps that order,
// so two sessions streaming at once do not swap places, by the minute or otherwise.
test("dateGroups keeps the sidebar's order within a day while sessions stream", () => {
  const now = new Date(2026, 10, 3, 9, 30);
  const a = { id: "a", updatedAt: new Date(2026, 10, 3, 9, 0, 1).toISOString() };
  const b = { id: "b", updatedAt: new Date(2026, 10, 3, 9, 20).toISOString() };
  assert.deepEqual(dateGroups([a, b], now)[0].sessions.map((s) => s.id), ["a", "b"]);
  assert.deepEqual(dateGroups([a, { ...b, updatedAt: new Date(2026, 10, 3, 9, 29, 59).toISOString() }], now)[0].sessions.map((s) => s.id), ["a", "b"]);
});

test("dateGroups names its days in the language in force, and keeps an id that does not change with it (GUI-048)", () => {
  const now = new Date(2026, 10, 3, 9, 30);
  const list = [
    { id: "today", updatedAt: new Date(2026, 10, 3, 9, 0).toISOString() },
    { id: "yesterday", updatedAt: new Date(2026, 10, 2, 9, 0).toISOString() },
    { id: "week", updatedAt: new Date(2026, 9, 30, 9, 0).toISOString() },
    { id: "month", updatedAt: new Date(2026, 9, 10, 9, 0).toISOString() },
    { id: "older", updatedAt: new Date(2026, 5, 1).toISOString() },
  ];
  const english = dateGroups(list, now).map((g) => g.id);
  setLanguage("de");
  const german = dateGroups(list, now);
  assert.deepEqual(
    german.map((g) => g.label),
    ["Heute", "Gestern", "Letzte 7 Tage", "Letzte 30 Tage", "Älter"],
  );
  assert.deepEqual(german.map((g) => g.id), english);
  setLanguage("nl");
  assert.deepEqual(
    dateGroups(list, now).map((g) => g.label),
    ["Vandaag", "Gisteren", "Afgelopen 7 dagen", "Afgelopen 30 dagen", "Ouder"],
  );
  setLanguage("en");
});

test("lastUsedAge is short, in the language in force, and a date after a month", () => {
  const now = new Date(2026, 11, 31, 12, 0);
  const age = (ms: number) => lastUsedAge(new Date(now.getTime() - ms).toISOString(), now);
  const [minute, hour, day] = [60_000, 3_600_000, 86_400_000];
  assert.deepEqual([age(0), age(-minute), age(59 * minute), age(hour), age(23 * hour), age(day), age(30 * day)], ["now", "now", "59 min", "1 h", "23 h", "1 d", "30 d"]);
  assert.match(lastUsedAge(new Date(2026, 5, 1).toISOString(), now), /Jun/);
  assert.doesNotMatch(lastUsedAge(new Date(2026, 5, 1).toISOString(), now), /2026/);
  assert.match(lastUsedAge(new Date(2025, 5, 1).toISOString(), now), /2025/);
  assert.equal(lastUsedAge("not a time", now), "");
  setLanguage("nl");
  assert.equal(age(2 * hour), "2 uur");
  setLanguage("en");
});
