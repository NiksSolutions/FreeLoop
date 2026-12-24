// The board view's columns (GUI-016). Pure, so board.test.ts covers it.
import { t, type PlainKey } from "./i18n.ts";

import { relations, typeLabel, type BacklogItem } from "./backlog.ts";
import type { RunLike, StepLike } from "./afk.ts";

// The Board is a scrum board of workflow issues (GUI-016): one row per project, and in it
// one card per issue in one of four columns. A card's column only shows where the issue
// stands, from its file and the AFK run's step for it, so the Board can never disagree
// with either; nothing moves a card by hand.
export type Lane = "backlog" | "working" | "review" | "done";

export const LANES: Lane[] = ["backlog", "working", "review", "done"];

const LANE_TITLE: Record<Lane, PlainKey> = {
  backlog: "board.lane.backlog",
  working: "board.lane.working",
  review: "board.lane.review",
  done: "board.lane.done",
};

// laneTitle is a column's name in the language in force.
export function laneTitle(lane: Lane): string {
  return t(LANE_TITLE[lane]);
}

// IssueCard is an issue as the Board shows it.
export interface IssueCard {
  id: string;
  // The number it starts with ("001"), or its whole id when it has none.
  short: string;
  title: string;
  path: string;
  type: string;
  state: string;
  column: Lane;
  waitsOn: string[];
  // The run's step for it, when there is one, and when that began.
  step?: StepLike;
  startedAt?: string;
  // How many requests its session has waiting for the user, while the run works on it
  // or merges it, and that session: the issue's, or its merge session (WFL-007).
  waiting: number;
  asking?: string;
  // In review, whether the agent is still reviewing it, it waits to be merged into the
  // run's branch or is being merged (a run of several issues at once, WFL-007), or it
  // waits for the user's QA.
  review?: "reviewing" | "to_merge" | "merging" | "qa";
  // Set on an issue the user sent back after QA that the run has yet to take up again
  // (WFL-016): what they wrote.
  sentBack?: string;
  // Set on an issue a run stopped at, which is back in Backlog: why, as the step or the run
  // says it ("" when neither does). It goes when a newer run starts, which has no such step.
  stopped?: string;
  // When the run finished with it, which orders Done.
  endedAt?: string;
  // A cycle or a file the app cannot read, in words; empty when neither.
  note: string;
  // The whole title and the file, for hovering: the card cuts a long title short.
  hover: string;
}

// shortId is the number an issue's id starts with, which is how its neighbours name it.
export function shortId(id: string): string {
  const m = /^(\d+)-/.exec(id);
  return m ? m[1] : id;
}

// columnOf is the column an issue is in. A step the run is on decides it, working or
// reviewing, reviewed and waiting to reach the run's branch (WFL-007), or waiting for
// the user's QA; otherwise the file does: done, or still open.
// An issue a run stopped at is open again, so it is back in the backlog, and so is one
// the user sent back until it is taken up again. One they checked is done by the run's
// branch; once that is merged, or gone, the project's own file says so, or says that it
// was opened again since.
function columnOf(it: BacklogItem, step: StepLike | undefined, merged: boolean): Lane {
  switch (step?.state) {
    case "working":
      return "working";
    case "reviewing":
    case "to_merge":
    case "merging":
    case "qa":
      return "review";
    case "qa_done":
      if (!merged) return "done";
      break;
    case "sent_back":
      return "backlog";
  }
  return it.state === "done" ? "done" : "backlog";
}

// reviewOf is where an issue in In review stands, by its step's state.
function reviewOf(state: string | undefined): IssueCard["review"] {
  return state === "qa" || state === "to_merge" || state === "merging" ? state : "reviewing";
}

// placeIssues sorts a project's issues into the Board's columns, in the order the
// engine listed them. The run's latest step for an issue counts; steps for issues no
// longer in the backlog are ignored. merged says the run has ended and none of its work
// waits on a branch of its own.
export function placeIssues(items: BacklogItem[] | null | undefined, run: RunLike | null | undefined, waiting: Record<string, number> = {}, merged = false): Record<Lane, IssueCard[]> {
  const out: Record<Lane, IssueCard[]> = { backlog: [], working: [], review: [], done: [] };
  const latest = new Map<string, StepLike>();
  for (const s of run?.steps ?? []) latest.set(s.issue, s);
  for (const it of items ?? []) {
    const step = latest.get(it.id);
    const column = columnOf(it, step, merged);
    // The session whose requests are the card's: the one working on the issue, or the
    // one merging it; not a review's.
    const asking = column === "working" ? step?.sessionId : step?.state === "merging" ? step.mergeId : undefined;
    out[column].push({
      id: it.id,
      short: shortId(it.id),
      title: it.title,
      path: it.path ?? "",
      type: it.type,
      state: it.state,
      column,
      waitsOn: it.waitsOn ?? [],
      step,
      startedAt: step?.startedAt,
      // Waiting is a mark and not a column: the issue stays where the run has it.
      waiting: asking ? (waiting[asking] ?? 0) : 0,
      asking,
      review: column === "review" ? reviewOf(step?.state) : undefined,
      sentBack: step?.state === "sent_back" ? (step.sentBack ?? "") : undefined,
      stopped: column === "backlog" && step?.state === "failed" ? step.note || run?.reason || "" : undefined,
      endedAt: step?.endedAt,
      note: it.cycle || it.problem ? relationsOf(it) : "",
      hover: it.path ? `${it.title}\n${it.path}` : it.title,
    });
  }
  // Done: what the run finished most recently first, then the rest by id, the highest first:
  // a file carries no date, and the newest issue is the likeliest to be done last.
  out.done.sort((a, b) => {
    if (a.endedAt && b.endedAt) return new Date(b.endedAt).getTime() - new Date(a.endedAt).getTime() || b.id.localeCompare(a.id);
    if (a.endedAt) return -1;
    if (b.endedAt) return 1;
    return b.id.localeCompare(a.id);
  });
  return out;
}

// Backlog's cards stand in three groups: what an agent can take up, what is for the user,
// and what waits on another issue.
export type BacklogGroup = "ready" | "person" | "blocked";

const GROUP_TITLE: Record<BacklogGroup, PlainKey> = {
  ready: "board.group.ready",
  person: "board.group.person",
  blocked: "board.group.blocked",
};

// groupTitle is a group's name in the language in force.
export function groupTitle(g: BacklogGroup): string {
  return t(GROUP_TITLE[g]);
}

// backlogGroups sorts Backlog's cards into their groups, leaving out an empty one. In the
// first, what the user sent back and what a run stopped at come before the rest.
export function backlogGroups(cards: IssueCard[]): { group: BacklogGroup; cards: IssueCard[] }[] {
  const of = (c: IssueCard): BacklogGroup => (c.sentBack !== undefined ? "ready" : c.state === "blocked" ? "blocked" : c.type === "afk" ? "ready" : "person");
  const first = (c: IssueCard) => (c.sentBack !== undefined ? 0 : c.stopped !== undefined ? 1 : 2);
  return (["ready", "person", "blocked"] as const)
    .map((group) => ({ group, cards: cards.filter((c) => of(c) === group).sort((a, b) => first(a) - first(b)) }))
    .filter((g) => g.cards.length > 0);
}

// How many of Done's cards a row shows until asked for all of them.
export const DONE_CAP = 5;

// capDone keeps the first cards of Done, and says how many it left out.
export function capDone<T>(cards: T[], all: boolean, cap: number = DONE_CAP): { shown: T[]; hidden: number } {
  if (all || cards.length <= cap) return { shown: cards, hidden: 0 };
  return { shown: cards.slice(0, cap), hidden: cards.length - cap };
}

// A row is open unless the user collapsed it, and then still open while one of its issues
// waits for them, since what needs them is not to be hidden; `forced` says that is why.
export function rowState(collapsed: boolean, waiting: number): { open: boolean; forced: boolean } {
  return { open: !collapsed || waiting > 0, forced: collapsed && waiting > 0 };
}

// rowsFor is the rows a project filter leaves: one project's, or all; a filter naming a
// project with no row any more leaves all.
export function rowsFor<T extends { projectId: string }>(rows: T[], filter: string): T[] {
  return filter && rows.some((r) => r.projectId === filter) ? rows.filter((r) => r.projectId === filter) : rows;
}

// The rows the user collapsed are kept in the browser's storage, by project; storage that
// is missing, blocked or holds something else is no choice.
const COLLAPSED_KEY = "freeloop:board-collapsed";

export interface Store {
  getItem(key: string): string | null;
  setItem(key: string, value: string): void;
}

export function readCollapsed(store: Store | undefined): string[] {
  try {
    const v = JSON.parse(store?.getItem(COLLAPSED_KEY) ?? "[]");
    return Array.isArray(v) ? v.filter((x): x is string => typeof x === "string") : [];
  } catch {
    return [];
  }
}

export function writeCollapsed(store: Store | undefined, ids: string[]): void {
  try {
    store?.setItem(COLLAPSED_KEY, JSON.stringify(ids));
  } catch {
    // Not kept this time; the choice still holds until the page closes.
  }
}

// waitingIssues counts the cards whose agent waits for the user.
export function waitingIssues(cols: Record<Lane, IssueCard[]>): number {
  return LANES.reduce((n, lane) => n + cols[lane].filter((c) => c.waiting > 0).length, 0);
}

// relationsOf says only what is wrong with an issue's place in the backlog: a cycle, or
// a file the app cannot read. What it waits on is in the card's meta line.
function relationsOf(it: BacklogItem): string {
  return relations({ ...it, waitsOn: [], blocks: [] });
}

// cardMeta is a card's one meta line, in parts: its number, who does it, and what it
// waits on in the backlog or how long ago it started working.
export function cardMeta(c: IssueCard, now: Date = new Date()): string[] {
  const parts = [c.short, typeLabel({ type: c.type } as BacklogItem)];
  if (c.column === "backlog" && c.state === "blocked" && c.waitsOn.length > 0) parts.push(t("backlog.after", { issues: c.waitsOn.map(shortId).join(", ") }));
  if (c.column === "working" && c.startedAt) parts.push(t("board.meta.started", { when: since(c.startedAt, now) }));
  return parts;
}

// since says how long ago a time was, in the largest whole unit.
export function since(at: string | Date, now: Date = new Date()): string {
  const s = Math.max(0, Math.round((now.getTime() - new Date(at).getTime()) / 1000));
  if (s < 60) return t("board.since.now");
  const m = Math.floor(s / 60);
  if (m < 60) return t("board.since.minutes", { minutes: m });
  const h = Math.floor(m / 60);
  if (h < 24) return t("board.since.hours", { hours: h });
  const d = Math.floor(h / 24);
  return d === 1 ? t("board.since.yesterday") : t("board.since.days", { days: d });
}
