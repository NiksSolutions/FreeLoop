// Sidebar filters, session tags and statuses (SES-004, SES-013, GUI-001). Pure, so
// filters.test.ts covers them.
import { locale, t, type PlainKey } from "./i18n.ts";

// harness is the agent the sessions run on, by its harness's ID, and lastUsed how
// far back they were last used (one of LAST_USED_CHOICES); empty for any.
export type SessionFilter = { query: string; status: string; tags: string[]; harness: string; lastUsed: string };

export type SavedFilter = SessionFilter & { name: string };

// The filter that shows every session.
export const NO_FILTER: SessionFilter = { query: "", status: "", tags: [], harness: "", lastUsed: "" };

type Filterable = { title: string; projectRoot: string; branch?: string; status: string; tags?: string[] | null; harnessId?: string | null; updatedAt?: unknown };

export const MAX_TAGS = 16;
const MAX_TAG_LEN = 32;

// normalizeTags cleans tags the way the engine does: lower case, no leading
// #, words joined with dashes, at most 32 characters, sorted, no repeats.
export function normalizeTags(tags: string[]): string[] {
  const out: string[] = [];
  for (const raw of tags) {
    let tag = raw.trim().replace(/^#+/, "").toLowerCase().split(/\s+/).filter(Boolean).join("-");
    tag = Array.from(tag).slice(0, MAX_TAG_LEN).join("");
    if (tag && !out.includes(tag)) out.push(tag);
  }
  return out.sort();
}

// parseQuery splits the search box into its text and the #tags in it, so
// typing "#bug login" shows sessions tagged bug whose title has login.
export function parseQuery(query: string): { text: string; tags: string[] } {
  const words = query.trim().split(/\s+/).filter(Boolean);
  const tags = normalizeTags(words.filter((w) => w.startsWith("#") && w.length > 1));
  const text = words.filter((w) => !(w.startsWith("#") && w.length > 1)).join(" ");
  return { text, tags };
}

// matches reports whether a session passes a filter: its status, its agent, when
// it was last used as of now, every tag asked for, and the query's text in its
// title, folder or branch.
export function matches(s: Filterable, f: SessionFilter, now: Date): boolean {
  if (f.status && s.status !== f.status) return false;
  if (f.harness && harnessOf(s) !== f.harness) return false;
  const back = LAST_USED_CHOICES.find(([value]) => value && value === f.lastUsed)?.[2];
  if (back !== undefined && usedAt(s) < dayStart(now, back)) return false;
  const { text, tags } = parseQuery(f.query);
  const have = s.tags ?? [];
  if (![...f.tags, ...tags].every((tag) => have.includes(tag))) return false;
  const q = text.toLowerCase();
  return !q || s.title.toLowerCase().includes(q) || s.projectRoot.toLowerCase().includes(q) || (s.branch ?? "").toLowerCase().includes(q);
}

// allTags lists the tags in use, the most used first.
export function allTags(sessions: { tags?: string[] | null }[]): string[] {
  const count = new Map<string, number>();
  for (const s of sessions) for (const tag of s.tags ?? []) count.set(tag, (count.get(tag) ?? 0) + 1);
  return [...count.keys()].sort((a, b) => count.get(b)! - count.get(a)! || a.localeCompare(b));
}

// harnessOf is the agent a session runs on, by its harness's ID: a session that
// names none ran on the built-in one, as its mark says (source.ts).
export function harnessOf(s: { harnessId?: string | null }): string {
  return s.harnessId || "builtin";
}

// agentName names an agent as the harness list does, the built-in one in the
// language in force; one no longer listed shows its ID, as its sessions' marks do.
export function agentName(id: string, harnesses: readonly { id: string; name: string }[]): string {
  if (id === "builtin") return t("sidebar.filter.builtinAgent");
  return harnesses.find((h) => h.id === id)?.name ?? id;
}

// agentChoices lists the agents the sessions run on, for the agent filter: in the
// harness list's order, the built-in one first, then any no longer listed. The one
// chosen stays in the list when no session uses it any more, so the menu can show it.
export function agentChoices(sessions: { harnessId?: string | null }[], harnesses: readonly { id: string; name: string }[], current: string): { id: string; name: string }[] {
  const ids = new Set(sessions.map(harnessOf));
  if (current) ids.add(current);
  const rank = (id: string) => {
    const i = harnesses.findIndex((h) => h.id === id);
    return id === "builtin" ? -1 : i < 0 ? harnesses.length : i;
  };
  return [...ids].sort((a, b) => rank(a) - rank(b) || a.localeCompare(b)).map((id) => ({ id, name: agentName(id, harnesses) }));
}

// How far back the date filter looks, in calendar days before today, by when a
// session was last used: the days the sidebar's date groups count (dateGroups), so
// "the last 7 days" lists what Today, Yesterday and Previous 7 days hold.
export const LAST_USED_CHOICES: [value: string, label: PlainKey, back: number][] = [
  ["", "sidebar.filter.anyTime", Infinity],
  ["today", "sidebar.filter.usedToday", 0],
  ["7d", "sidebar.filter.used7Days", 7],
  ["30d", "sidebar.filter.used30Days", 30],
];

// lastUsedText names a date filter; one the app does not know shows as given.
export function lastUsedText(value: string): string {
  const choice = LAST_USED_CHOICES.find(([v]) => v === value);
  return choice ? t(choice[1]) : value;
}

// dayStart is local midnight, back days before now's day.
const dayStart = (now: Date, back: number) => new Date(now.getFullYear(), now.getMonth(), now.getDate() - back).getTime();

// usedAt is when a session was last used; a time that does not read counts as never.
function usedAt(s: { updatedAt?: unknown }): number {
  const at = new Date(s.updatedAt as string).getTime();
  return Number.isNaN(at) ? -Infinity : at;
}

// lastUsedAge says how long ago a session was last used, as short as a sidebar row
// needs: minutes, hours and days, then the date. A time that does not read says nothing.
export function lastUsedAge(updatedAt: unknown, now: Date): string {
  const at = new Date(updatedAt as string);
  if (Number.isNaN(at.getTime())) return "";
  const minutes = Math.floor((now.getTime() - at.getTime()) / 60000);
  if (minutes < 1) return t("sidebar.age.now");
  if (minutes < 60) return t("sidebar.age.minutes", { minutes });
  if (minutes < 24 * 60) return t("sidebar.age.hours", { hours: Math.floor(minutes / 60) });
  const days = Math.floor(minutes / (24 * 60));
  if (days <= 30) return t("sidebar.age.days", { days });
  const year = at.getFullYear() === now.getFullYear() ? undefined : "numeric";
  return at.toLocaleDateString(locale(), { day: "numeric", month: "short", year });
}

// isEmpty reports whether a filter shows everything.
export function isEmpty(f: SessionFilter): boolean {
  return !f.query.trim() && !f.status && f.tags.length === 0 && !f.harness && !f.lastUsed;
}

// sameFilter reports whether a saved filter is the one in use.
export function sameFilter(a: SessionFilter, b: SessionFilter): boolean {
  return (
    a.query.trim() === b.query.trim() &&
    a.status === b.status &&
    normalizeTags(a.tags).join(" ") === normalizeTags(b.tags).join(" ") &&
    a.harness === b.harness &&
    a.lastUsed === b.lastUsed
  );
}

// describeFilter says what a filter holds, for a saved filter's tooltip.
export function describeFilter(f: SessionFilter, agent: (id: string) => string): string {
  return [f.query.trim(), f.status && statusText(f.status), f.harness && agent(f.harness), f.lastUsed && lastUsedText(f.lastUsed), ...f.tags.map((tag) => `#${tag}`)].filter(Boolean).join(" · ");
}

// saveFilter adds a named filter, replacing one of the same name.
export function saveFilter(list: SavedFilter[], name: string, f: SessionFilter): SavedFilter[] {
  const n = name.trim();
  const entry: SavedFilter = { name: n, query: f.query.trim(), status: f.status, tags: normalizeTags(f.tags), harness: f.harness, lastUsed: f.lastUsed };
  const i = list.findIndex((x) => x.name.toLowerCase() === n.toLowerCase());
  return i < 0 ? [...list, entry] : list.map((x, j) => (j === i ? entry : x));
}

// How a session's status reads, translated where it shows (GUI-048).
const STATUS_LABEL: Record<string, PlainKey> = {
  running: "status.running",
  waiting_permission: "status.waitingPermission",
  waiting_input: "status.waitingInput",
  queued: "status.queued",
  idle: "status.idle",
  error: "status.error",
  archived: "status.archived",
};

// The statuses a session can have, as the engine names them.
export const SESSION_STATUSES = Object.keys(STATUS_LABEL);

// statusText names a session's status; one the app does not know shows as given.
export function statusText(status: string): string {
  return Object.hasOwn(STATUS_LABEL, status) ? t(STATUS_LABEL[status]) : status;
}

// statusDot is the mark before a session's title in the sidebar (GUI-001): a dot in
// its status's own look, named in its tooltip and for screen readers. An idle session
// has no dot (an empty className), only its name for screen readers.
export function statusDot(status: string): { className: string; label: string } {
  return { className: status === "idle" ? "" : "status-dot status-" + status, label: statusText(status) };
}

// statusSummary counts sessions by status, most urgent first: what a collapsed
// project still shows, so nothing waiting on the user is hidden (GUI-001).
export function statusSummary(sessions: { status: string }[]): { status: string; count: number }[] {
  const order = ["waiting_permission", "waiting_input", "error", "running", "queued"];
  const rank = (status: string) => (order.includes(status) ? order.indexOf(status) : order.length);
  const counts = new Map<string, number>();
  for (const s of sessions) counts.set(s.status, (counts.get(s.status) ?? 0) + 1);
  return [...counts].map(([status, count]) => ({ status, count })).sort((a, b) => rank(a.status) - rank(b.status));
}

// dateGroups sorts sessions into calendar days counted back from now, by when
// each was last used (SES-021), most recent first and empty groups left out.
// Within a group the sessions keep the order they come in, the sidebar's, which
// moves a session only at a turn's boundaries (issue 117), so sessions streaming
// at the same time keep their places under the pointer. Each group has an id that
// stays the same in every language, and a label in the language in force.
export function dateGroups<T extends { updatedAt: unknown }>(sessions: readonly T[], now: Date): { id: string; label: string; sessions: T[] }[] {
  const edges: [id: string, label: PlainKey, from: number][] = [
    ["today", "sidebar.date.today", dayStart(now, 0)],
    ["yesterday", "sidebar.date.yesterday", dayStart(now, 1)],
    ["week", "sidebar.date.week", dayStart(now, 7)],
    ["month", "sidebar.date.month", dayStart(now, 30)],
    ["older", "sidebar.date.older", -Infinity],
  ];
  const days = edges.map((): T[] => []);
  for (const s of sessions) {
    const at = usedAt(s);
    days[edges.findIndex(([, , from]) => at >= from)].push(s);
  }
  return edges.map(([id, label], i) => ({ id, label: t(label), sessions: days[i] })).filter((g) => g.sessions.length > 0);
}
