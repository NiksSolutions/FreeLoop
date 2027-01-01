// The sidebar's rows (GUI-001), worked out once a render: the window draws again with
// every frame a session streams, so nothing here or in a row scans the session list
// per row. Each row asks a map for its subagents, its project and its place for ⌘1 to
// ⌘9 (issue 117); with 3,000 sessions a scan per row was millions of steps a frame.
// Pure, so sidebar.test.ts covers it.
import type { ProjectInfo, Session } from "./api.ts";
import { dateGroups, isEmpty, matches, type SessionFilter } from "./filters.ts";
import { basename } from "./paths.ts";
import { assignSlots } from "./source.ts";

export interface SidebarGroup {
  key: string;
  name: string;
  project?: ProjectInfo;
  sessions: Session[];
}

export interface SidebarChoices {
  projects: readonly ProjectInfo[];
  filter: SessionFilter;
  showArchived: boolean;
  groupBy: "project" | "date";
  // The keys of the groups the user collapsed.
  collapsed: readonly string[];
  now: Date;
  own?: OwnSubagents;
}

// OwnSubagents is which subagents that agents started by themselves (HRN-025) the list
// shows, beside those that work or wait for the user.
export interface OwnSubagents {
  // Those on the screen, and the one whose row has the keyboard.
  kept: ReadonlySet<string>;
  // While the pointer moves over the list: those shown as it came, instead of those at
  // work, since one that comes or goes moves every row below it (issue 117).
  held: ReadonlySet<string> | null;
  // The sessions whose subagents the user chose to see all of.
  all: ReadonlySet<string>;
}

// OWN_SHOWN is how many of its agent's own subagents a session lists before the user asks
// for the rest.
export const OWN_SHOWN = 5;

export interface SidebarView {
  // What the list holds before the filters: sessions not started by another, archived
  // or not as the archived are shown; and what passes the filters.
  listable: Session[];
  visible: Session[];
  groups: SidebarGroup[];
  isCollapsed: (key: string) => boolean;
  // What is listed under a session: its helpers (HRN-014, HRN-023), in the list's order,
  // and then its agent's own subagents, in the order started.
  subagents: (id: string) => readonly Session[];
  // How many of its agent's own there are beyond the first few.
  moreOwn: (id: string) => number;
  // The subagents of agents' own that the list shows now, for OwnSubagents.held.
  own: ReadonlySet<string>;
  // Whether a helper of the session waits for the user (HRN-023).
  helperWaiting: (id: string) => boolean;
  project: (id: string) => ProjectInfo | undefined;
  // The colour slot (source.ts) of the bar before a session's row, its project's.
  projectSlot: (s: Session) => number;
  // Whether the bar goes on from the row above: the same project, nothing between them.
  barJoins: (above: Session | undefined, s: Session) => boolean;
  // What the sidebar shows, top to bottom: the sessions of the groups not collapsed,
  // and each one's place in it, from 0.
  shown: Session[];
  places: ReadonlyMap<string, number>;
}

const NONE: readonly Session[] = [];
const NO_OWN: OwnSubagents = { kept: new Set(), held: null, all: new Set() };

const waits = (s: Session) => s.status === "waiting_permission" || s.status === "waiting_input";

// firstOwn are the first of a session's own subagents to list: one that waits for the user
// or is kept is never left out.
function firstOwn(own: readonly Session[], kept: ReadonlySet<string>): readonly Session[] {
  // A line that says there is one more would take the place of that one.
  if (own.length <= OWN_SHOWN + 1) return own;
  const stays = (s: Session) => waits(s) || kept.has(s.id);
  let room = OWN_SHOWN - own.filter(stays).length;
  return own.filter((s) => stays(s) || room-- > 0);
}

// sidebarView groups the sessions as the sidebar lists them, in the list's order: under
// their projects, or by the day they were last used (SES-021). The list moves a session
// only at a turn's boundaries (foldSessions), so the groups and the rows in them do too.
// Sessions from before projects existed are grouped by folder.
export function sidebarView(sessions: readonly Session[], c: SidebarChoices): SidebarView {
  const projects = new Map(c.projects.map((p) => [p.id, p]));
  const { kept, held, all } = c.own ?? NO_OWN;
  const children = new Map<string, Session[]>();
  const agentsOwn = new Map<string, Session[]>();
  const listable: Session[] = [];
  for (const s of sessions) {
    if (s.parentId) {
      if (!c.showArchived && s.status === "archived") continue;
      if (s.subagent && !kept.has(s.id) && !(held ? held.has(s.id) : s.status !== "idle")) continue;
      const of = s.subagent ? agentsOwn : children;
      const siblings = of.get(s.parentId);
      if (siblings) siblings.push(s);
      else of.set(s.parentId, [s]);
    } else if (c.showArchived ? s.status === "archived" : s.status !== "archived") listable.push(s);
  }
  // The parent waits itself for what a subagent of its agent's own asks, so a helper alone
  // is said to wait.
  const waiting = new Set([...children].filter(([, list]) => list.some(waits)).map(([id]) => id));
  const more = new Map<string, number>();
  const own = new Set<string>();
  for (const [id, list] of agentsOwn) {
    list.sort((a, b) => Date.parse(a.createdAt) - Date.parse(b.createdAt));
    const first = firstOwn(list, kept);
    if (first.length < list.length) more.set(id, list.length - first.length);
    children.set(id, [...(children.get(id) ?? NONE), ...(all.has(id) ? list : first)]);
    for (const s of list) own.add(s.id);
  }
  const projectKey = (s: Session) => projects.get(s.projectId)?.id ?? s.projectRoot;
  // Every project counts, listed or not, so a filter changes no colour.
  const slots = assignSlots([...projects.keys(), ...sessions.filter((s) => !s.parentId && !projects.has(s.projectId)).map((s) => s.projectRoot)], null);
  const visible = listable.filter((s) => matches(s, c.filter, c.now));
  const groups: SidebarGroup[] = [];
  if (c.groupBy === "date") {
    for (const d of dateGroups(visible, c.now)) groups.push({ key: `date:${d.id}`, name: d.label, sessions: d.sessions });
  } else {
    const byKey = new Map<string, SidebarGroup>();
    for (const s of visible) {
      const project = projects.get(s.projectId);
      const key = projectKey(s);
      let g = byKey.get(key);
      if (!g) {
        g = { key, name: project?.name ?? basename(s.projectRoot), project, sessions: [] };
        byKey.set(key, g);
        groups.push(g);
      }
      g.sessions.push(s);
    }
  }
  // A search or filter shows what it found, in collapsed projects too.
  const isCollapsed = (key: string) => isEmpty(c.filter) && !c.showArchived && c.collapsed.includes(key);
  const shown = groups.filter((g) => !isCollapsed(g.key)).flatMap((g) => g.sessions);
  return {
    listable,
    visible,
    groups,
    isCollapsed,
    subagents: (id) => children.get(id) ?? NONE,
    moreOwn: (id) => more.get(id) ?? 0,
    own,
    helperWaiting: (id) => waiting.has(id),
    project: (id) => projects.get(id),
    projectSlot: (s) => slots.get(projectKey(s)) ?? 0,
    barJoins: (above, s) => !!above && projectKey(above) === projectKey(s) && !children.has(above.id),
    shown,
    places: new Map(shown.map((s, i) => [s.id, i])),
  };
}

// placeOfDigit is the place in what the sidebar shows that ⌘ and a digit key opens
// (Ctrl outside a Mac; NFR-A11Y-001): 0 for ⌘1 to 8 for ⌘9, and -1 for any other key.
export function placeOfDigit(key: string): number {
  return /^[1-9]$/.test(key) ? Number(key) - 1 : -1;
}

// digitShortcut is the shortcut that opens the session at a place, as aria-keyshortcuts
// writes it: Meta+1 to Meta+9 for the first nine, none for the others or for a session
// not shown, as in a collapsed project.
export function digitShortcut(place: number | undefined): string | undefined {
  return place !== undefined && place >= 0 && place < 9 ? `Meta+${place + 1}` : undefined;
}
