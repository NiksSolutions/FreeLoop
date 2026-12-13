// The sidebar's rows (GUI-001), worked out once a render: the window draws again with
// every frame a session streams, so nothing here or in a row scans the session list
// per row. Each row asks a map for its subagents, its project and its place for ⌘1 to
// ⌘9 (issue 117); with 3,000 sessions a scan per row was millions of steps a frame.
// Pure, so sidebar.test.ts covers it.
import type { ProjectInfo, Session } from "./api.ts";
import { dateGroups, isEmpty, matches, type SessionFilter } from "./filters.ts";
import { basename } from "./paths.ts";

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
}

export interface SidebarView {
  // What the list holds before the filters: sessions not started by another, archived
  // or not as the archived are shown; and what passes the filters.
  listable: Session[];
  visible: Session[];
  groups: SidebarGroup[];
  isCollapsed: (key: string) => boolean;
  // A session's subagents (HRN-014), in the list's order.
  subagents: (id: string) => readonly Session[];
  // Whether a helper of the session waits for the user (HRN-023).
  helperWaiting: (id: string) => boolean;
  project: (id: string) => ProjectInfo | undefined;
  // What the sidebar shows, top to bottom: the sessions of the groups not collapsed,
  // and each one's place in it, from 0.
  shown: Session[];
  places: ReadonlyMap<string, number>;
}

const NONE: readonly Session[] = [];

// sidebarView groups the sessions as the sidebar lists them, in the list's order: under
// their projects, or by the day they were last used (SES-021). The list moves a session
// only at a turn's boundaries (foldSessions), so the groups and the rows in them do too.
// Sessions from before projects existed are grouped by folder.
export function sidebarView(sessions: readonly Session[], c: SidebarChoices): SidebarView {
  const projects = new Map(c.projects.map((p) => [p.id, p]));
  const children = new Map<string, Session[]>();
  const listable: Session[] = [];
  for (const s of sessions) {
    if (s.parentId) {
      if (!c.showArchived && s.status === "archived") continue;
      const siblings = children.get(s.parentId);
      if (siblings) siblings.push(s);
      else children.set(s.parentId, [s]);
    } else if (c.showArchived ? s.status === "archived" : s.status !== "archived") listable.push(s);
  }
  const visible = listable.filter((s) => matches(s, c.filter, c.now));
  const groups: SidebarGroup[] = [];
  if (c.groupBy === "date") {
    for (const d of dateGroups(visible, c.now)) groups.push({ key: `date:${d.id}`, name: d.label, sessions: d.sessions });
  } else {
    const byKey = new Map<string, SidebarGroup>();
    for (const s of visible) {
      const project = projects.get(s.projectId);
      const key = project?.id ?? s.projectRoot;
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
    helperWaiting: (id) => (children.get(id) ?? NONE).some((c) => c.status === "waiting_permission" || c.status === "waiting_input"),
    project: (id) => projects.get(id),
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
