import { useEffect, useEffectEvent, useMemo, useRef, useState, type CSSProperties, type DragEvent } from "react";
import { screenName, visibleCommand } from "./a11y.ts";
import { ariaKeys, bindingOf, keyLabel, pressed, setBindings } from "./shortcuts.ts";
import { onSettings, settingsSaver } from "./settingsSaver.ts";
import { isMac, otherKey, primaryKey, primaryOnly } from "./platform.ts";
import { Browser, Events, Window } from "@wailsio/runtime";
import {
  CONFIG_EVENT_NAME,
  EngineService,
  EVENT_NAME,
  OPEN_SESSION_EVENT_NAME,
  OPEN_HELP_EVENT_NAME,
  errorText,
  type AttentionItem,
  type BacklogInfo,
  type NewIssue,
  type Config,
  type BudgetState, type DayCost,
  type EnvironmentInfo,
  type HarnessInfo,
  type Issue,
  type Profile,
  type ProjectInfo,
  type ProviderInfo,
  type Session,
  type UpdateInfo,
  type SessionHits,
  type Style,
} from "./api.ts";
import { bySession, createBatcher, foldSessions, idsOf, mergeList } from "./eventBatch.ts";
import { digitShortcut, placeOfDigit, sidebarView } from "./sidebar.ts";
import { newest } from "./newest.ts";
import { heldSessions, ingestHeld, letGo, LET_GO_MS, Transcripts } from "./heldTranscripts.ts";
import { splitMissed, transcriptFrom, withEarlier, type Transcript, type TranscriptEvent } from "./transcript.ts";
import { foundFor, hitLabel, newestSearch, searchText, snippetParts } from "./search.ts";
import { formatCost, type PriceEntry } from "./cost.ts";
import { windowSession } from "./windows.ts";
import PaneBoundary from "./PaneBoundary.tsx";
import * as ws from "./workspace.ts";
import { agentChoices, agentName, allTags, LAST_USED_CHOICES, lastUsedAge, lastUsedText, sameFilter, SESSION_STATUSES, statusSummary, statusText, type SavedFilter, type SessionFilter } from "./filters.ts";
import { Palette, PaletteContext, useRegistry } from "./Palette.tsx";
import type { PaletteItem } from "./palette.ts";
import SessionView from "./SessionView.tsx";
import { OPEN_SESSION_DOM_EVENT } from "./ToolView.tsx";
import Board from "./Board.tsx";
import { shortId } from "./board.ts";
import Schedules from "./Schedules.tsx";
import Optimizers from "./Optimizers.tsx";
import Voice from "./Voice.tsx";
import Phone from "./Phone.tsx";
import Workflows from "./Workflows.tsx";
import AFKDialog from "./AFKDialog.tsx";
import AFKRunView from "./AFKRunView.tsx";

import Usage from "./Usage.tsx";
import Compare from "./Compare.tsx";
import Providers from "./Providers.tsx";
import NewSession from "./NewSession.tsx";
import Rules from "./Rules.tsx";
import Environments from "./Environments.tsx";
import Settings from "./Settings.tsx";
import Attention, { RequestView } from "./Attention.tsx";
import { addError, errorHeading, type ShownError } from "./errorlist.ts";
import { finishedTurn, markFinished, markRead, onScreen, parseUnread, UNREAD_KEY } from "./unread.ts";
import Profiles from "./Profiles.tsx";
import Onboarding from "./Onboarding.tsx";
import Workspace, { SESSION_DRAG_TYPE } from "./Workspace.tsx";
import SidebarFilters, { STATUS_CHOICES, type GroupBy } from "./SidebarFilters.tsx";
import SidebarFooter from "./SidebarFooter.tsx";
import Skills from "./Skills.tsx";
import MCP from "./MCP.tsx";
import SettingsNav from "./SettingsNav.tsx";
import { ChevronIcon, Logo, NewSessionIcon } from "./icons.tsx";
import Help, { shownTopics } from "./Help.tsx";
import type { HelpPlace } from "./help.ts";
import { clearSelectionOnClick } from "./selection.ts";
import Splitter from "./Splitter.tsx";
import { clampSidebar, rememberSidebar, setPanelWidth, SIDEBAR_MIN, sidebarMax, storedPanel, storedSidebar } from "./sizes.ts";
import { forgetDraft, pruneDrafts, startDraft } from "./drafts.ts";
import { pruneEdits } from "./docEdits.ts";
import { pruneHistory } from "./history.ts";
import SourceMark from "./SourceMark.tsx";
import StatusDot from "./StatusDot.tsx";
import SubagentRows from "./SubagentRows.tsx";
import GitMark from "./GitMark.tsx";
import { HoldMark } from "./Hold.tsx";
import { contextHigh, contextLabel, contextTitle } from "./contextMeter.ts";
import { sourceColor, sourceIndex, type Source, type SourceChoices } from "./source.ts";
import ContextMenu, { type MenuItem } from "./ContextMenu.tsx";
import { ask } from "./ask.ts";
import { trustLines } from "./trust.ts";
import { describeActivity, foldActivity, NO_ACTIVITY, type Activity } from "./sessionActivity.ts";
import { applyColors, type ColorSet } from "./colors.ts";
import { applyFonts, type FontChoice, type FontWeights } from "./fonts.ts";
import { followsUpdate, isChanged, lookHash, lookOf, selectedStyle, styleColors, styleFonts } from "./styles.ts";
import { preferredLanguages, resolveLanguage, setLanguage, t } from "./i18n.ts";
import { inSettings, isGeneral, isSettingsShortcut, MAX_FONT_SIZE, settingsStart, textSizeAfter, type GeneralPage } from "./settings.ts";
import ClaudeImport from "./ClaudeImport.tsx";
import SessionImport from "./SessionImport.tsx";
import { basename } from "./paths.ts";

type Screen =
  | { kind: "session"; id: string; focus?: { seq: number; n: number } }
  | { kind: "new"; root?: string; workflow?: string; title?: string; draft?: string }
  | { kind: "onboarding" }
  | { kind: "providers" }
  | { kind: "rules" }
  | { kind: "environments" }
  | { kind: GeneralPage }
  | { kind: "attention" }
  | { kind: "board" }
  | { kind: "schedules" }
  | { kind: "optimizers" }
  | { kind: "voice" }
  | { kind: "phone" }
  | { kind: "workflows" }
  | { kind: "usage" }
  | { kind: "compare"; tag: string }
  | { kind: "profiles" }
  | { kind: "skills" }
  | { kind: "mcp" }
  | { kind: "import" }
  | { kind: "help"; topic?: string }
  | { kind: "none" };

// useStableBy keeps the value it first saw for a key, so a list that is rebuilt at every event
// does not rebuild what is computed from it unless the key changes.
function useStableBy<T>(value: T, key: string): T {
  const kept = useRef({ key, value });
  if (kept.current.key !== key) kept.current = { key, value };
  return kept.current.value;
}

// How many sessions of a collapsed project have a status, on its heading.
const STATUS_COUNT = {
  running: "status.count.running",
  waiting_permission: "status.count.waitingPermission",
  waiting_input: "status.count.waitingInput",
  queued: "status.count.queued",
  error: "status.count.error",
} as const;

const statusCount = (status: string, count: number) =>
  Object.hasOwn(STATUS_COUNT, status) ? t(STATUS_COUNT[status as keyof typeof STATUS_COUNT], { count }) : `${count} ${status}`;

const PANE_SHORTCUT = { left: "paneLeft", right: "paneRight", up: "paneUp", down: "paneDown" };

// How many events the engine returns at most for one read (engine.MaxEventsPage).
const EVENTS_PAGE = 5000;
// How many events a session opens with, from its end; what came before is read once
// that is drawn (issue 046).
const EVENTS_TAIL = 2000;

// A list read again before the last read answered takes only the newest reply
// (newest.ts), one guard per list. A window has one App.
const reads = {
  backlogs: newest(),
  projects: newest(),
  environments: newest(),
  attention: newest(),
  usage: newest(),
  budgets: newest(),
  harnesses: newest(),
  profiles: newest(),
  providers: newest(),
  config: newest(),
  colors: newest(),
  issues: newest(),
  styles: newest(),
};

const COLLAPSED_KEY ="freeloop.collapsedProjects";
const GROUP_BY_KEY = "freeloop.groupBy";


function readGroupBy(): GroupBy {
  try {
    return localStorage.getItem(GROUP_BY_KEY) === "date" ? "date" : "project";
  } catch {
    return "project";
  }
}

function readCollapsedProjects(): string[] {
  try {
    const list = JSON.parse(localStorage.getItem(COLLAPSED_KEY) ?? "[]");
    return Array.isArray(list) ? list.filter((k) => typeof k === "string") : [];
  } catch {
    return [];
  }
}

// A session's own window (GUI-015) shows that session alone; every window
// receives every engine event.
const STANDALONE = windowSession(window.location.search);

// Without project headings, a row says which project it belongs to, and a
// project that needs something still shows it: an untrusted one by the same
// ring as its heading, named in the tooltip.
function RowProject({ session, project }: { session: Session; project?: ProjectInfo }) {
  if (project?.missing) return <span className="badge badge-error">{t("sidebar.project.missing")}</span>;
  const name = project?.name ?? basename(session.projectRoot);
  const untrusted = project && !project.trusted;
  const root = project?.root ?? session.projectRoot;
  return (
    <span className="muted session-project" title={untrusted ? t("sidebar.project.untrustedRoot", { root }) : root}>
      {untrusted && <span className="untrusted" role="img" aria-label={t("sidebar.project.untrusted")} />}
      <span className="session-project-name">{name}</span>
    </span>
  );
}

// RowSource names what a session runs on, on its row's second line (GUI-034), after the
// picture the user chose for it, if any, which the name says to a screen reader.
function RowSource({ source, detail }: { source: Source; detail?: string }) {
  return (
    <span className="session-source" title={t("marks.provider", { name: source.name }) + (detail ? ` · ${detail}` : "")}>
      {source.icon && (
        <span aria-hidden="true">
          <SourceMark source={source} detail={detail} />
        </span>
      )}
      {source.name}
    </span>
  );
}

// The app check counts renders and events, shortens the time a session off screen keeps
// its events, reads how many sessions hold some and when a session's end was drawn
// (SessionView.tsx), by setting this on the window; nothing sets it otherwise.
interface Probe {
  renders: number;
  events: number;
  letGoMs?: number;
  held?: number;
  drawn?: number;
}
const probe = () => (window as unknown as { __freeloopCount?: Probe }).__freeloopCount;

export default function App() {
  const counting = probe();
  if (counting) counting.renders++;
  const [sessions, setSessions] = useState<Session[]>([]);
  const [sessionsLoaded, setSessionsLoaded] = useState(false);
  // Which sessions exist: the same set until one comes or goes, not with each batch.
  const idsRef = useRef<ReadonlySet<string>>(new Set());
  idsRef.current = idsOf(sessions, idsRef.current);
  const sessionIds = idsRef.current;
  // The main window's panes (GUI-017).
  const [work, setWork] = useState<ws.WorkspaceState>(ws.SINGLE);
  const workLoaded = useRef(false);
  const [providers, setProviders] = useState<ProviderInfo[]>([]);
  const [projects, setProjects] = useState<ProjectInfo[]>([]);
  const [environments, setEnvironments] = useState<EnvironmentInfo[]>([]);
  const [profiles, setProfiles] = useState<Profile[]>([]);
  const [harnesses, setHarnesses] = useState<HarnessInfo[]>([]);
  const [config, setConfig] = useState<Config | null>(null);
  setBindings(config?.ui.shortcuts);
  const fontPending = useRef<number | null>(null);
  // Fonts and the style chosen (GUI-025, GUI-053) not saved yet.
  const fontsPending = useRef<Partial<FontChoice & FontWeights & { style: string; styleApplied: string }> | null>(null);
  const [screen, setScreen] = useState<Screen>({ kind: "none" });
  const mainBox = useRef<HTMLElement>(null);
  const [heardScreen, setHeardScreen] = useState("");
  // What ⌘+ and ⌘- did, shown for a moment: at the smallest or largest size the
  // text cannot change, and nothing else would say so but a screen reader.
  const [textSizeNote, setTextSizeNote] = useState("");
  const textSizeNoteTimer = useRef<ReturnType<typeof setTimeout>>(undefined);
  // Moving to another screen says so (NFR-A11Y-003): the window's title, an
  // announcement, and the focus in the new screen. A session opened from its
  // row keeps the focus there, so the next one is an arrow key or Tab away;
  // anything else would leave a screen reader where it no longer is.
  const screenId = screen.kind === "session" ? screen.id : "";
  const screenTitle = screenName(screen.kind, sessions.find((s) => s.id === screenId)?.title);
  useEffect(() => {
    document.title = screenTitle ? `${screenTitle} · FreeLoop` : "FreeLoop";
  }, [screenTitle]);
  const firstScreen = useRef(true);
  const screenChanged = useEffectEvent(() => {
    setHeardScreen(screenTitle);
    const at = document.activeElement;
    const kept = screen.kind === "session" && at && at !== document.body;
    if (!kept && !mainBox.current?.contains(at)) mainBox.current?.focus({ preventScroll: true });
  });
  useEffect(() => {
    if (screen.kind === "none") return;
    if (firstScreen.current) {
      firstScreen.current = false;
      return;
    }
    screenChanged();
  }, [screen.kind, screenId]);
  const [issues, setIssues] = useState<Issue[]>([]);
  // What waits for approval is not a problem, and may be long: Settings lists it.
  const problems = issues.filter((i) => !i.approval);
  const waitingApproval = issues.length - problems.length;
  // The last session opened, for the rules page's session scope.
  const [lastSessionId, setLastSessionId] = useState<string | null>(null);
  // Which rows of agents' own subagents the sidebar keeps as they are (OwnSubagents).
  const [keyboardRow, setKeyboardRow] = useState("");
  const [heldRows, setHeldRows] = useState<ReadonlySet<string> | null>(null);
  const [allSubagents, setAllSubagents] = useState<ReadonlySet<string>>(new Set());
  const [errors, setErrors] = useState<ShownError[]>([]);
  // Sessions that finished out of sight (SES-022); see the effects below.
  const [unread, setUnread] = useState<readonly string[]>(() => {
    try {
      return parseUnread(localStorage.getItem(UNREAD_KEY));
    } catch {
      return [];
    }
  });
  // For a row to ask, rather than search the list.
  const unreadIds = useMemo(() => new Set(unread), [unread]);
  const [tabbedPanes, setTabbedPanes] = useState(false);
  const [windowFocused, setWindowFocused] = useState(() => document.hasFocus());
  const seenNow = useRef<string[]>([]);
  // Bumped when config files change on disk, so pages refetch (SET-001).
  const [configVersion, setConfigVersion] = useState(0);
  // Sidebar filters (SES-004).
  const [query, setQuery] = useState("");
  const [statusFilter, setStatusFilter] = useState("");
  // Tags every listed session must have (SES-013).
  const [tagFilter, setTagFilter] = useState<string[]>([]);
  // The agent listed sessions run on, by its harness's ID, and how recently they were used.
  const [agentFilter, setAgentFilter] = useState("");
  const [lastUsedFilter, setLastUsedFilter] = useState("");
  const [showArchived, setShowArchived] = useState(false);
  const [collapsedProjects, setCollapsedProjects] = useState<string[]>(readCollapsedProjects);
  const [groupBy, setGroupBy] = useState<GroupBy>(readGroupBy);
  // Full-text results for the sidebar query (SES-007), for that query.
  const [found, setFound] = useState<{ query: string; results: SessionHits[] } | null>(null);
  // Sessions that need the user (GUI-002).
  const [attention, setAttention] = useState<AttentionItem[]>([]);
  // Trusted projects' workflow backlogs, for the Board (WFL-004), read while it shows.
  const [backlogs, setBacklogs] = useState<BacklogInfo[]>([]);
  const refreshBacklogs = () => reads.backlogs(EngineService.Backlogs(), (l) => setBacklogs(l ?? [])).catch(() => setBacklogs([]));
  // A project's AFK run in full (WFL-009), by its root, from the Board or a session.
  const [runFor, setRunFor] = useState<string | null>(null);
  useEffect(() => {
    if (screen.kind !== "board" && runFor === null) return;
    refreshBacklogs();
    const timer = setInterval(refreshBacklogs, 5000);
    return () => clearInterval(timer);
  }, [screen.kind, runFor]);
  // The AFK run's dialog (WFL-005), for a project's backlog.
  // fromSession is the session it is started from, where its work was planned (WFL-015).
  const [afkFor, setAfkFor] = useState<{ root: string; workflowId?: string; fromSession?: string } | null>(null);
  // A row's run controls on the Board; the Board itself says how the run stands.
  const backlogActions = (b: BacklogInfo) => {
    const r = b.run;
    const going = r && (r.state === "running" || r.state === "paused");
    return (
      <>
        {r && (
          <button className="link backlog-run-details" onClick={() => setRunFor(b.projectRoot)}>
            {t("app.afk.showRun")}
          </button>
        )}
        {going && (
          <button onClick={() => EngineService.PauseAFK(r.id, r.state === "running").then(refreshBacklogs).catch(report)}>{r.state === "running" ? t("app.afk.pause") : t("app.afk.resume")}</button>
        )}
        {going && (
          <button onClick={() => EngineService.StopAFK(r.id).then(refreshBacklogs).catch(report)}>
            {t("app.afk.stop")}
          </button>
        )}
        {!going && (
          <button className="primary" onClick={() => setAfkFor({ root: b.projectRoot, workflowId: b.workflowId })}>
            {t("app.afk.run")}
          </button>
        )}
      </>
    );
  };
  // Trusting a project from its row on the Board, as from its session: the hooks its
  // settings would run are shown first, and trusting waits for the user's yes (SEC-006).
  const trustBacklog = async (b: BacklogInfo) => {
    try {
      const settings = await EngineService.ProjectSettings(b.projectRoot);
      const hooks = trustLines(settings);
      if (hooks.length > 0 && !(await ask(t("trust.confirm", { name: b.projectName, list: hooks.join("\n") })))) return;
      await EngineService.SetProjectTrust(b.projectRoot, true, settings.trustDigest);
      refreshProjects();
      refreshBacklogs();
    } catch (err) {
      report(t("trust.unreadable", { name: b.projectName, error: String(err) }));
    }
  };
  const archiveBacklog = async (b: BacklogInfo) => {
    if (!(await ask(t("app.afk.archiveAsk", { count: b.finished, project: b.projectName })))) return;
    EngineService.ArchiveBacklog(b.projectRoot, b.workflowId)
      .then(refreshBacklogs)
      .catch(report);
  };
  // Issues added and deleted on the Board, each in a commit of the project's (GUI-016).
  const addIssue = (b: BacklogInfo, issue: NewIssue) =>
    EngineService.AddIssue(b.projectRoot, b.workflowId, issue)
      .then(refreshBacklogs)
      .catch((err) => {
        report(err);
        throw err;
      });
  const removeIssue = async (b: BacklogInfo, issue: { id: string; title: string }) => {
    if (!(await ask(t("board.removeAsk", { title: issue.title, project: b.projectName })))) return false;
    try {
      await EngineService.RemoveIssue(b.projectRoot, b.workflowId, issue.id);
      return true;
    } catch (err) {
      report(err);
      return false;
    } finally {
      refreshBacklogs();
    }
  };
  // A session of the user's own on an issue: the new-session form for its project, with the
  // issue as the title and as a first message to look over before it is sent.
  const workOnIssue = (b: BacklogInfo, issue: { id: string; title: string; path: string }) =>
    setScreen({ kind: "new", root: b.projectRoot, title: `${shortId(issue.id)} ${issue.title}`, draft: t("board.workOn.draft", { title: issue.title, path: issue.path }) });
  // An issue sent back after QA (WFL-016): the run takes it up again, or it is open again.
  const sendBack = (runId: string, issue: string, note: string) =>
    EngineService.SendBack(runId, issue, note)
      .then(() => {
        refreshAttention();
        refreshBacklogs();
      })
      .catch((err) => {
        report(err);
        throw err;
      });
  // An ended run's branch, merged into the project's checkout from the Board as from the
  // Diff tab of the run's session: what can run commands is shown first (SEC-001).
  const mergeRun = async (b: BacklogInfo) => {
    const run = b.unmerged!;
    try {
      const check = await EngineService.MergeRisks(run.sessionId);
      const risky = check.files ?? [];
      if (!(await ask(risky.length > 0 ? t("diff.merge.risky", { files: risky.map(visibleCommand).join("\n") }) : t("board.merge.ask", { branch: run.branch, project: b.projectName })))) return undefined;
      const r = await EngineService.MergeWorktree(run.sessionId, risky.length > 0 ? check.commit : "");
      return t("board.merge.done", { branch: r.branch, into: r.into });
    } finally {
      refreshBacklogs();
    }
  };
  // Today's model calls and their estimated cost (PRV-008).
  const [today, setToday] = useState<DayCost | null>(null);
  // The budgets, for the sidebar's cost (PRV-017).
  const [budgets, setBudgets] = useState<BudgetState[]>([]);
  // The command palette (GUI-014) and the actions views offer to it.
  const [palette, setPalette] = useState<PaletteItem[] | null>(null);
  const { registry, collect } = useRegistry();
  const searchInput = useRef<HTMLInputElement>(null);
  // The transcripts the window holds; each session's view follows its own.
  const [transcripts] = useState(() => new Transcripts());
  const holdNow = (next: Readonly<Record<string, Transcript>>) => {
    transcripts.set(next);
    const counting = probe();
    if (counting) counting.held = Object.values(next).filter((t) => t.events.length > 0).length;
  };
  // Per session: a catch-up fetch is in flight, and whether another gap was
  // seen meanwhile and needs one more fetch.
  const fetching = useRef<Map<string, boolean>>(new Map());
  // The sessions whose transcripts the window keeps (heldTranscripts.ts), set on render.
  const heldRef = useRef<ReadonlySet<string>>(new Set());
  // The subagents of agents' own the list keeps though at rest (HRN-025): those on the
  // screen and the one whose row has the keyboard, set on render.
  const keptRef = useRef<ReadonlySet<string>>(new Set());

  const report = (err: unknown, sessionTitle?: string) => setErrors((list) => addError(list, { detail: errorText(err), session: sessionTitle }));

  // A list can arrive after events that changed a session since it was
  // read, after a session was started, or after a list asked for later; none
  // of it replaces newer state.
  const refreshCount = useRef(0);
  const refreshSessions = () => {
    const n = ++refreshCount.current;
    const asked = Date.now();
    return EngineService.ListSessions()
      .then((list) => {
        if (n !== refreshCount.current) return;
        const kept = keptRef.current;
        setSessions((old) => mergeList(old, list ?? [], asked, kept));
        setSessionsLoaded(true);
      })
      .catch(report);
  };
  // Subagents at rest that agents started by themselves are not in the engine's list
  // (HRN-025): one to be shown is asked for alone, and so found, or not.
  const findSubagents = async (sids: readonly string[]) => {
    const found = (await Promise.all(sids.map((sid) => EngineService.GetSession(sid).catch(() => null)))).filter((s) => s?.subagent) as Session[];
    if (found.length > 0) setSessions((list) => [...list, ...found.filter((s) => !list.some((x) => x.id === s.id))]);
    return found;
  };
  const refreshProjects = () => reads.projects(EngineService.ListProjects(), (list) => setProjects(list ?? [])).catch(report);
  const refreshEnvironments = () => reads.environments(EngineService.ListEnvironments(), (list) => setEnvironments(list ?? [])).catch(report);
  const refreshAttention = () => reads.attention(EngineService.Attention(), (list) => setAttention(list ?? [])).catch(report);
  const refreshToday = () => {
    reads.usage(EngineService.Usage(1), (days) => setToday(days?.[0] ?? null)).catch(report);
    reads.budgets(EngineService.Budgets(), (list) => setBudgets(list ?? [])).catch(() => setBudgets([]));
  };
  // Events that change what needs attention arrive in bursts; one refresh
  // per burst is enough.
  const attentionTimer = useRef<ReturnType<typeof setTimeout> | null>(null);
  const scheduleAttention = () => {
    if (attentionTimer.current) return;
    attentionTimer.current = setTimeout(() => {
      attentionTimer.current = null;
      refreshAttention();
    }, 100);
  };
  const refreshProfiles = () => {
    reads.harnesses(EngineService.ListHarnesses(), (list) => setHarnesses(list ?? [])).catch(report);
    return reads.profiles(EngineService.ListProfiles(), (list) => setProfiles(list ?? [])).catch(report);
  };
  const refreshProviders = () => reads.providers(EngineService.ListProviders(), (list) => setProviders(list ?? [])).catch(report);

  // What each session is doing (GUI-030).
  const [activities, setActivities] = useState<Record<string, Activity>>({});
  const rootsOf = (s: Session) => [s.projectRoot, s.worktree].filter(Boolean) as string[];
  // ingestMany applies events of several sessions in one update of each piece of
  // state, however many events there are (NFR-PERF-001).
  const ingestMany = (groups: ReadonlyMap<string, readonly TranscriptEvent[]>) => {
    setActivities((all) => {
      let next = all;
      for (const [sid, events] of groups) {
        const before = next[sid] ?? NO_ACTIVITY;
        const after = events.reduce(foldActivity, before);
        if (after !== before) next = { ...next, [sid]: after };
      }
      return next;
    });
    // Only a session a pane or the screen shows keeps events (heldTranscripts.ts).
    const { transcripts: trs, gaps } = ingestHeld(transcripts.all, heldRef.current, groups);
    holdNow(trs);
    gaps.forEach(catchUp);
  };
  const ingest = (sid: string, events: readonly TranscriptEvent[]) => ingestMany(new Map([[sid, events]]));

  const catchUp = (sid: string) => {
    if (!heldRef.current.has(sid)) return;
    if (fetching.current.has(sid)) {
      fetching.current.set(sid, true);
      return;
    }
    fetching.current.set(sid, false);
    // A session not held yet opens at its end; one held goes on from its last event.
    const held = transcripts.all[sid];
    const read = held ? EngineService.Events(sid, held.lastSeq) : EngineService.EventsBefore(sid, 0, EVENTS_TAIL);
    read
      .then((events) => {
        const again = fetching.current.get(sid);
        fetching.current.delete(sid);
        const list = events ?? [];
        // It starts where its end begins, and ingest takes the events from there.
        if (!held && !transcripts.all[sid] && list.length > 0) holdNow({ ...transcripts.all, [sid]: transcriptFrom(list[0].seq) });
        ingest(sid, list);
        // What came before is read a moment later, once the end is drawn: its pages are
        // parsed where the window draws, and would hold up the first drawing. (Not on the
        // next frame: a window behind others gets none.)
        if (!held && list.length > 0 && list[0].seq > 1) setTimeout(() => readEarlier(sid), 50);
        // The engine gives a page at a time (engine.MaxEventsPage): a full one means more follow.
        if (again || (held && list.length >= EVENTS_PAGE)) catchUp(sid);
      })
      .catch((err) => {
        fetching.current.delete(sid);
        report(err);
      });
  };

  // resync follows the engine's word that its bus dropped events for the window (issue
  // 081), which no later event may show: each held session reads what came after its last
  // event, a transcript about to be let go is dropped, since it may lack its end, and the
  // list, the attention view and the day's usage are read again.
  const resync = () => {
    holdNow(Object.fromEntries(Object.entries(transcripts.all).filter(([sid]) => heldRef.current.has(sid))));
    heldRef.current.forEach(catchUp);
    refreshSessions();
    scheduleAttention();
    refreshToday();
  };

  // readEarlier reads what came before a session's held start, a page at a time back to
  // its first event, and puts it in front once all of it is in, so the view is folded and
  // drawn again once and not for each page (issue 046). It stops if the session is let
  // go, or opened again from another end, meanwhile.
  const readingEarlier = useRef(new Set<string>());
  const readEarlier = async (sid: string) => {
    if (readingEarlier.current.has(sid)) return;
    readingEarlier.current.add(sid);
    try {
      const from = transcripts.all[sid]?.firstSeq ?? 1;
      const pages: TranscriptEvent[][] = [];
      for (let before = from; before > 1; ) {
        const page = (await EngineService.EventsBefore(sid, before, EVENTS_PAGE)) ?? [];
        if (transcripts.all[sid]?.firstSeq !== from) return;
        if (page.length === 0) break;
        pages.unshift(page);
        before = page[0].seq;
      }
      const tr = transcripts.all[sid];
      if (!tr || tr.firstSeq !== from) return;
      holdNow({ ...transcripts.all, [sid]: withEarlier(tr, pages.flat()) });
    } catch (err) {
      report(err);
    } finally {
      readingEarlier.current.delete(sid);
    }
  };

  // The interface's language (GUI-048), from config.yaml or the system's. It is set
  // while this renders, before anything below it writes a word or a number, so a change
  // shows at once; the system's list can change while the app runs, and gives the
  // region numbers and dates are written for.
  const [systemLanguages, setSystemLanguages] = useState(preferredLanguages);
  useEffect(() => {
    const changed = () => setSystemLanguages(preferredLanguages());
    window.addEventListener("languagechange", changed);
    return () => window.removeEventListener("languagechange", changed);
  }, []);
  const language = resolveLanguage(config?.ui.language, systemLanguages);
  setLanguage(language, systemLanguages);
  useEffect(() => {
    document.documentElement.lang = language;
    // The menu bar and the notifications follow it (GUI-048); a session's own window
    // leaves that to the main one.
    if (!STANDALONE) EngineService.SetInterfaceLanguage(language).catch(() => {});
  }, [language]);

  // Appearance (GUI-011, GUI-025): theme, font size, fonts and their weights from config.yaml.
  const applyAppearance = useEffectEvent(() => {
    if (!config) return;
    const root = document.documentElement;
    if (config.ui.theme === "system") delete root.dataset.theme;
    else root.dataset.theme = config.ui.theme;
    root.style.setProperty("--font-size", `${config.ui.fontSize || 14}px`);
    applyFonts(root.style, config.ui);
    // Glass (GUI-056): the page's surfaces, and on a Mac its content under the window's
    // buttons. Every window tells the desktop layer, so one opened later takes its
    // opacity too.
    if (config.ui.glass) root.dataset.glass = "";
    else delete root.dataset.glass;
    if (isMac) root.dataset.mac = "";
    EngineService.SetWindowLook(!!config.ui.glass, config.ui.windowOpacity || 100).catch(() => {});
  });
  useEffect(() => {
    applyAppearance();
  }, [config?.ui.theme, config?.ui.fontSize, config?.ui.textFont, config?.ui.codeFont, config?.ui.textWeight, config?.ui.codeWeight, config?.ui.glass, config?.ui.windowOpacity]);

  // The user's colors (GUI-022). A change shows at once and is saved a moment
  // later; until then it is newer than the file, so a reload leaves it alone.
  const [colors, setColors] = useState<ColorSet>({});
  const colorsPending = useRef(false);
  const colorsNow = useRef(colors);
  colorsNow.current = colors;
  const colorSave = useRef<ReturnType<typeof setTimeout>>(undefined);
  useEffect(() => applyColors(colors), [colors]);
  const changeColors = (next: ColorSet) => {
    colorsPending.current = true;
    setColors(next);
    clearTimeout(colorSave.current);
    colorSave.current = setTimeout(() => {
      EngineService.SaveColors({ version: 1, light: next.light ?? {}, dark: next.dark ?? {} })
        .catch(report)
        .finally(() => {
          colorsPending.current = false;
        });
    }, 300);
  };

  // takeConfig takes up a config from the engine, with what this window changed and has
  // not saved yet on top: the changes waiting to be saved (issue 091), and a size
  // chosen with ⌘+ or ⌘- or fonts and a style chosen, which are sent a moment later.
  // A config object only replaces the current one when it differs, so an unrelated
  // reload does not reset a half-edited settings form.
  const unsaved = (c: Config) => {
    let out = settingsSaver.withPending(c);
    if (fontPending.current !== null) out = { ...out, ui: { ...out.ui, fontSize: fontPending.current } };
    if (fontsPending.current) out = { ...out, ui: { ...out.ui, ...fontsPending.current } };
    return out;
  };
  const takeConfig = (disk: Config) => {
    const c = unsaved(disk);
    // One older than the config shown, which a newer answer already replaced (the
    // engine counts them), is not taken up.
    setConfig((old) => (old && (c.revision < old.revision || JSON.stringify(old) === JSON.stringify(c)) ? old : c));
  };
  const savedByWindow = useEffectEvent((c: Config) => takeConfig(c));
  // A change waiting to be saved shows on the config as it is by now, not as last drawn:
  // an answer taken up but not drawn yet is newer, and a change put on the one drawn lost
  // to it until the change's own answer came (a shortcut's Reset, on CI, 2026-11-30).
  // A merge patch put on twice is put on once.
  const queuedByWindow = useEffectEvent(() =>
    setConfig((old) => {
      const c = old && unsaved(old);
      return c && JSON.stringify(c) !== JSON.stringify(old) ? c : old;
    }),
  );
  const failedInWindow = useEffectEvent(() => refreshConfig());
  useEffect(() => onSettings({ saved: (c) => savedByWindow(c), queued: () => queuedByWindow(), failed: () => failedInWindow() }), []);
  const refreshConfig = () => {
    reads.config(EngineService.Config(), takeConfig).catch(report);
    reads
      .colors(EngineService.Colors(), (disk) => {
        setColorsLoaded(true);
        if (colorsPending.current) return;
        setColors((old) => (JSON.stringify([old.light, old.dark]) === JSON.stringify([disk.light, disk.dark]) ? old : (disk as ColorSet)));
      })
      .catch(report);
    reads.issues(EngineService.ConfigIssues(), (list) => setIssues(list ?? [])).catch(report);
    refreshStyles();
  };

  // Styles (GUI-053): saved sets of fonts and colors, switched to from Settings →
  // Appearance or the palette by copying one over the fonts and colors in force.
  const [styles, setStyles] = useState<Style[]>([]);
  const refreshStyles = () => reads.styles(EngineService.Styles(), (list) => setStyles(list ?? [])).catch(report);
  const applyStyle = async (style: Style | null, confirm = true) => {
    const now = configNow.current;
    if (!now) return;
    // A look that no style holds is lost by switching, so that asks first.
    if (confirm && isChanged(lookOf(colorsNow.current, now.ui), selectedStyle(styles, now.ui.style)) && !(await ask(t("styles.discardAsk")))) return;
    changeColors(styleColors(style));
    // What it applied, so a newer version of a built-in style can follow (followsUpdate).
    changeLook({ ...styleFonts(style), style: style?.id ?? "", styleApplied: style ? lookHash(lookOf(styleColors(style), styleFonts(style))) : "" });
  };

  // A built-in style follows an update of the app (GUI-053): while the look on screen is
  // still the style as last applied, its newer version takes its place, without asking,
  // once a version, and in the main window only, which writes for all of them.
  const [colorsLoaded, setColorsLoaded] = useState(false);
  const followed = useRef("");
  const followUpdate = useEffectEvent(() => {
    if (STANDALONE || !config || !colorsLoaded || styles.length === 0 || colorsPending.current || fontsPending.current) return;
    const style = selectedStyle(styles, config.ui.style);
    if (!style || !followsUpdate(lookOf(colors, config.ui), style, config.ui.styleApplied || undefined)) return;
    const target = lookHash(lookOf(styleColors(style), styleFonts(style)));
    if (followed.current === target) return;
    followed.current = target;
    applyStyle(style, false).catch(report);
  });
  useEffect(() => followUpdate(), [config, colors, colorsLoaded, styles]);

  // Files edited by hand are reloaded by the engine (SET-001).
  const configReloaded = useEffectEvent(() => {
    refreshConfig();
    refreshProviders();
    refreshEnvironments();
    refreshSessions(); // what holds each, which its environment says (GUI-058)
    refreshProfiles();
    setConfigVersion((v) => v + 1);
  });
  useEffect(() => Events.On(CONFIG_EVENT_NAME, () => configReloaded()), []);

  const boot = useEffectEvent(() => {
    refreshSessions();
    refreshProviders();
    refreshProjects();
    refreshEnvironments();
    refreshConfig();
    refreshAttention();
    refreshProfiles();
    if (STANDALONE) openSession(STANDALONE);
  });
  // One batch per frame (NFR-PERF-001): the engine's events are gathered and applied
  // with one update per piece of state.
  const engineBatch = useEffectEvent((all: TranscriptEvent[]) => {
    const { events: batch, missed } = splitMissed(all);
    if (missed) resync();
    const counting = probe();
    if (counting) counting.events += batch.length;
    ingestMany(bySession(batch));
    let turnEnded = false;
    let turnStarted = false;
    let attention = false;
    const finished: string[] = [];
    for (const ev of batch) {
      if (ev.type === "turn_ended") turnEnded = true;
      if (ev.type === "turn_started") turnStarted = true;
      // A subagent of an agent's own answers its agent, whose turn ends after it.
      if (finishedTurn(ev) && !sessions.find((s) => s.id === ev.sid)?.subagent) finished.push(ev.sid);
      if (ev.type === "permission_requested" || ev.type === "permission_decided" || ev.type === "session_status" || ev.type === "stuck" || ev.type === "stuck_dismissed") attention = true;
    }
    if (turnEnded) refreshToday();
    if (finished.length) setUnread((list) => finished.reduce((l, sid) => markFinished(l, sid, seenNow.current), list));
    if (attention) scheduleAttention();
    // The updater is pure and works on the list as it stands when it runs, so a session
    // added by another update just before is kept; the ref only tells what to refresh.
    setSessions((list) => foldSessions(list, batch));
    const unknown = batch.some((ev) => !idsRef.current.has(ev.sid));
    // An agent that starts takes up its environment as it is now (GUI-058).
    if (unknown || turnStarted) refreshSessions();
    if (unknown) refreshProjects();
  });
  useEffect(() => {
    boot();
    const batcher = createBatcher<TranscriptEvent>((batch) => engineBatch(batch));
    const off = Events.On(EVENT_NAME, ({ data: ev }) => batcher.push(ev));
    return () => {
      off();
      batcher.cancel();
    };
  }, []);

  // A session opens in the active pane, or with where "new" in another one, or made from
  // another, a fork or a hand-off, in that one's pane (GUI-017); the screen follows the
  // active pane.
  const openSession = (sid: string, seq?: number, where: "active" | "new" | { from: string } = "active") => {
    setWork((w) => (typeof where === "object" ? ws.openFrom(w, sid, where.from) : ws.openIn(w, sid, where)));
    setScreen({ kind: "session", id: sid, focus: seq ? { seq, n: Date.now() } : undefined });
    setLastSessionId(sid);
    if (!idsRef.current.has(sid)) void findSubagents([sid]);
  };
  // showWork shows the workspace as next, its active pane's session first.
  const showWork = (next: ws.WorkspaceState) => {
    setWork(next);
    const pane = next.panes[next.active];
    const sid = ws.isSession(pane) ? pane : null;
    setScreen({ kind: "session", id: sid ?? "" });
    if (sid) {
      setLastSessionId(sid);
    }
  };
  // Panes whose view failed to draw: not saved, so a reload does not open on them.
  const [failedPanes, setFailedPanes] = useState<ReadonlySet<string>>(new Set());
  const workRef = useRef(work);
  workRef.current = work;
  // A session in a pane or on the screen holds its transcript; the others let it go after
  // a while, and fetch it again when shown (NFR-PERF-004).
  heldRef.current = heldSessions({ panes: work.panes, screenSession: screen.kind === "session" ? screen.id : "", standalone: STANDALONE ?? undefined });
  const heldKey = [...heldRef.current].sort().join(" ");
  keptRef.current = keyboardRow ? new Set([...heldRef.current, keyboardRow]) : heldRef.current;
  const unheldSince = useRef(new Map<string, number>());
  const unheldTimer = useRef<ReturnType<typeof setTimeout> | null>(null);
  const holdTranscripts = useEffectEvent(() => {
    for (const sid of heldRef.current) if (!transcripts.all[sid]) catchUp(sid);
    if (unheldTimer.current) clearTimeout(unheldTimer.current);
    unheldTimer.current = null;
    const out = letGo(transcripts.all, heldRef.current, unheldSince.current, Date.now(), probe()?.letGoMs ?? LET_GO_MS);
    unheldSince.current = out.since;
    holdNow(out.transcripts);
    if (out.wait !== null) unheldTimer.current = setTimeout(holdTranscripts, out.wait);
  });
  useEffect(() => {
    holdTranscripts();
    return () => {
      if (unheldTimer.current) clearTimeout(unheldTimer.current);
    };
  }, [heldKey]);
  const activatePane = (i: number) => {
    if (i !== workRef.current.active) showWork(ws.focusPane(workRef.current, i));
  };
  const activatePaneRef = useRef(activatePane);
  activatePaneRef.current = activatePane;
  const showWorkRef = useRef(showWork);
  showWorkRef.current = showWork;

  // The workspace comes back as it was left, without sessions deleted since,
  // and is saved whenever a pane changes (GUI-017).
  const restoreWorkspace = useEffectEvent(() => {
    EngineService.Workspace()
      .then(async (saved) => {
        const listed = (sid: string) => sessions.some((x) => x.id === sid);
        const left = ws.restore({ ...saved, panes: (saved.panes ?? []).map((x) => x || null) });
        const found = await findSubagents(left.panes.filter(ws.isSession).filter((sid) => !listed(sid)));
        const w = ws.forget(left, (sid) => listed(sid) || found.some((s) => s.id === sid));
        setWork((now) => ws.comeBack(w, now));
        const active = w.panes[w.active];
        const sid = ws.isSession(active) ? active : null;
        if (active || (w.layout > 1 && sessions.length > 0)) setScreen((sc) => (sc.kind === "none" ? { kind: "session", id: sid ?? "" } : sc));
      })
      .catch(() => {});
  });
  useEffect(() => {
    if (STANDALONE || !sessionsLoaded || workLoaded.current) return;
    workLoaded.current = true;
    restoreWorkspace();
  }, [sessionsLoaded]);
  useEffect(() => {
    if (!workLoaded.current) return;
    const saved = ws.withoutFailed(work, failedPanes);
    const timer = setTimeout(() => {
      EngineService.SaveWorkspace({ layout: saved.layout, panes: saved.panes.map((x) => x ?? ""), active: saved.active, threeColumns: !!saved.threeColumns }).catch(() => {});
    }, 400);
    return () => clearTimeout(timer);
  }, [work, failedPanes]);
  // A pane whose session was deleted is emptied: the sessions gone are read from this
  // render's panes and list, which agree, and only those are taken out (ws.gone). One the
  // list has never held is new, not deleted: a fork opens before the list holds it.
  const listedIds = useRef(new Set<string>());
  useEffect(() => {
    if (!sessionsLoaded) return;
    for (const sid of sessionIds) listedIds.current.add(sid);
    const missing = ws.gone(work, (sid) => sessionIds.has(sid), (sid) => listedIds.current.has(sid));
    if (missing.length > 0) setWork((w) => ws.forget(w, (sid) => !missing.includes(sid)));
  }, [sessionIds, sessionsLoaded, work]);
  // Only when a session comes or goes, not with every batch of events (issue 117).
  useEffect(() => {
    if (!sessionsLoaded) return;
    pruneDrafts((sid) => sessionIds.has(sid));
    pruneEdits((sid) => sessionIds.has(sid));
    // What was typed in a deleted session goes with it (GUI-049).
    pruneHistory((sid) => sessionIds.has(sid));
  }, [sessionIds, sessionsLoaded]);

  // A pane chosen with the keyboard takes the keyboard: its composer.
  const focusActivePane = () => requestAnimationFrame(() => document.querySelector<HTMLElement>(".pane-active textarea")?.focus());

  // ⌥⌘1 to ⌥⌘4 make a pane active, ⌥⌘← and ⌥⌘→ move between panes. Outside a Mac
  // it is Alt and the digit or arrow: Ctrl+Alt is AltGr, which types characters on
  // many keyboards.
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (STANDALONE || !e.altKey || e.shiftKey || otherKey(e) || (isMac ? !e.metaKey : e.ctrlKey)) return;
      const w = workRef.current;
      const digit = /^Digit([1-4])$/.exec(e.code);
      if (digit && Number(digit[1]) <= w.layout) {
        e.preventDefault();
        activatePaneRef.current(Number(digit[1]) - 1);
        focusActivePane();
      } else if ((e.code === "ArrowRight" || e.code === "ArrowLeft") && w.layout > 1) {
        e.preventDefault();
        showWorkRef.current(ws.cycle(w, e.code === "ArrowRight" ? 1 : -1));
        focusActivePane();
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, []);

  useEffect(clearSelectionOnClick, []);
  useEffect(() => {
    const panel = storedPanel();
    if (panel !== null) setPanelWidth(panel);
  }, []);

  // ⌃⇧ and the arrows (Alt+Shift outside a Mac) move between panes, as in tmux
  // (SET-006). Caught on the way down, since a terminal in focus keeps its keys, and
  // not while Settings records a key.
  const tabbedRef = useRef(false);
  tabbedRef.current = tabbedPanes;
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (STANDALONE || workRef.current.layout === 1) return;
      if (e.target instanceof Element && e.target.closest(".shortcut-listening")) return;
      const direction = (["left", "right", "up", "down"] as const).find((d) => pressed(e, PANE_SHORTCUT[d]));
      if (!direction) return;
      e.preventDefault();
      e.stopPropagation();
      showWorkRef.current(ws.movePane(workRef.current, direction, tabbedRef.current));
      focusActivePane();
    };
    window.addEventListener("keydown", onKey, true);
    return () => window.removeEventListener("keydown", onKey, true);
  }, []);

  // ⌘1 to ⌘9 (Ctrl outside a Mac) open the sessions shown first, ⌘0 the attention
  // view (NFR-A11Y-001).
  const listedRef = useRef<Session[]>([]);
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (STANDALONE) return;
      if (pressed(e, "attention")) {
        e.preventDefault();
        setScreen({ kind: "attention" });
        return;
      }
      const place = placeOfDigit(e.key);
      if (!primaryOnly(e) || place < 0) return;
      e.preventDefault();
      const s = listedRef.current[place];
      if (s) openRef.current(s.id);
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, []);

  // ⌘, opens the settings area; its Back returns to the last screen
  // outside it.
  const outside = useRef<Screen>({ kind: "none" });
  if (!inSettings(screen.kind)) outside.current = screen;
  // The settings open where they were left (the page, not what was typed on it).
  const lastSettings = useRef<string | null>(null);
  if (inSettings(screen.kind) && screen.kind !== "import") lastSettings.current = screen.kind;
  const settingsScreen = () => ({ kind: settingsStart(lastSettings.current) }) as Screen;
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (STANDALONE || !isSettingsShortcut(e)) return;
      e.preventDefault();
      setScreen((s) => (inSettings(s.kind) ? s : settingsScreen()));
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, []);
  const leaveSettings = () => {
    const s = outside.current;
    // A session deleted meanwhile leaves the panes as they are now.
    setScreen(s.kind === "session" && !sessions.some((x) => x.id === s.id) ? ws.paneScreen(workRef.current) : s);
  };

  // ⌘K opens the command palette over everything, and closes it again.
  const paletteRef = useRef<() => PaletteItem[]>(() => []);
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (!pressed(e, "palette")) return;
      e.preventDefault();
      setPalette((open) => (open ? null : paletteRef.current()));
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, []);

  // ⌘+ and ⌘- change the Font size setting from anywhere (NFR-A11Y-002). The
  // text changes at once; a burst of presses is saved as one change.
  const configNow = useRef(config);
  configNow.current = config;
  const fontSave = useRef<ReturnType<typeof setTimeout>>(undefined);
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      const now = configNow.current;
      if (!now) return;
      const current = now.ui.fontSize || 14;
      const next = textSizeAfter(e, current);
      if (next === null) return;
      // Ahead of the View menu's page zoom, which would scale the layout too.
      e.preventDefault();
      const said = next !== current ? t("app.textSize.now", { size: next }) : next === MAX_FONT_SIZE ? t("app.textSize.largest") : t("app.textSize.smallest");
      setHeardScreen(said);
      setTextSizeNote(said);
      clearTimeout(textSizeNoteTimer.current);
      textSizeNoteTimer.current = setTimeout(() => setTextSizeNote(""), 1500);
      if (next === current) return;
      fontPending.current = next;
      setConfig((old) => old && { ...old, ui: { ...old.ui, fontSize: next } });
      clearTimeout(fontSave.current);
      fontSave.current = setTimeout(() => {
        // Sent as the one change it is; waiting, takeConfig keeps it on top (issue 091).
        settingsSaver.change({ ui: { fontSize: next } })?.catch(report);
        if (fontPending.current === next) fontPending.current = null;
      }, 400);
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, []);

  // The fonts of Settings → Appearance (GUI-025) and the style chosen (GUI-053)
  // show at once and are saved a moment later, as one change for a name being
  // typed.
  const fontsSave = useRef<ReturnType<typeof setTimeout>>(undefined);
  const changeLook = (change: Partial<FontChoice & FontWeights & { style: string; styleApplied: string }>) => {
    const now = configNow.current;
    if (!now) return;
    const next = { ...fontsPending.current, ...change };
    fontsPending.current = next;
    setConfig((old) => old && { ...old, ui: { ...old.ui, ...next } });
    clearTimeout(fontsSave.current);
    fontsSave.current = setTimeout(() => {
      settingsSaver.change({ ui: { ...next } })?.catch(report);
      if (fontsPending.current === next) fontsPending.current = null;
    }, 300);
  };

  // The first-run guide (GUI-010) opens once, before the first session.
  const maybeOnboard = useEffectEvent(() => {
    if (!STANDALONE && config && sessionsLoaded && !config.ui.onboarded && sessions.length === 0 && screen.kind === "none") setScreen({ kind: "onboarding" });
  });
  useEffect(() => {
    maybeOnboard();
  }, [config, sessionsLoaded]);

  // A clicked notification opens its session (GUI-008).
  const openRef = useRef(openSession);
  openRef.current = openSession;
  useEffect(() => (STANDALONE ? undefined : Events.On(OPEN_SESSION_EVENT_NAME, ({ data }) => openRef.current(String(data)))), []);
  // The Help menu.
  useEffect(() => (STANDALONE ? undefined : Events.On(OPEN_HELP_EVENT_NAME, () => setScreen({ kind: "help" }))), []);
  // A link inside a session (a subagent's transcript, HRN-014).
  const openLinked = useEffectEvent((sid: string) => {
    // A session's window shows its own session and what was made from it there; any other
    // opens in a window of its own.
    if (STANDALONE) {
      if (sid === STANDALONE) openRef.current(sid);
      else if (sid !== screenId) openWindow(sid);
      return;
    }
    refreshSessions();
    openRef.current(sid);
  });
  useEffect(() => {
    const open = (e: Event) => openLinked(String((e as CustomEvent).detail));
    window.addEventListener(OPEN_SESSION_DOM_EVENT, open);
    return () => window.removeEventListener(OPEN_SESSION_DOM_EVENT, open);
  }, []);

  const selected = screen.kind === "session" ? (sessions.find((s) => s.id === screen.id) ?? null) : null;
  // The session last opened, or for a subagent of its agent's own the one it works for,
  // whose rules hold.
  const lastOpened = sessions.find((s) => s.id === lastSessionId);
  const lastSession = (lastOpened?.subagent ? sessions.find((s) => s.id === lastOpened.parentId) : lastOpened) ?? null;

  const openWindow = (sid: string) => EngineService.OpenSessionWindow(sid).catch(report);
  // A newer release, when the user turned the update check on (OQ-015).
  const [update, setUpdate] = useState<UpdateInfo | null>(null);
  useEffect(() => {
    if (STANDALONE) return;
    let timer: ReturnType<typeof setTimeout> | undefined;
    const ask = (again: boolean) =>
      EngineService.UpdateStatus()
        .then((u) => {
          setUpdate(u);
          // A check due now runs in the background; look once more after it.
          const due = u.enabled && Date.now() - new Date(u.checked).getTime() > 24 * 3600 * 1000;
          if (due && again) timer = setTimeout(() => ask(false), 5000);
        })
        .catch(() => {});
    ask(true);
    return () => clearTimeout(timer);
  }, [config]);
  // Whether the phone server answers, and keeps the computer awake (GUI-052): a word
  // in the sidebar says so, since the app then stays running with its window closed.
  const [phoneOn, setPhoneOn] = useState(false);
  const [phoneAwake, setPhoneAwake] = useState(false);
  useEffect(() => {
    if (STANDALONE) return;
    const ask = () =>
      EngineService.PhoneStatus()
        .then((p) => {
          setPhoneOn(p.listening);
          setPhoneAwake(p.keepingAwake);
        })
        .catch(() => {});
    ask();
    // The server starts within two seconds of a change.
    const soon = setTimeout(ask, 2500);
    const timer = setInterval(ask, 10000);
    return () => {
      clearTimeout(soon);
      clearInterval(timer);
    };
  }, [config]);
  // The window's title follows its session's (a fork made here opens here).
  const standaloneTitle = STANDALONE ? selected?.title : undefined;
  useEffect(() => {
    if (standaloneTitle) {
      document.title = standaloneTitle;
      Window.SetTitle(standaloneTitle).catch(() => {});
    }
  }, [standaloneTitle]);

  const relink = (p: ProjectInfo) =>
    EngineService.ChooseFolder()
      .then((root) => (root ? EngineService.RelinkProject(p.id, root) : null))
      .then(() => {
        refreshProjects();
        refreshSessions();
      })
      .catch(report);

  // The list prices come after the user's own (PRV-008).
  const [listPrices, setListPrices] = useState<PriceEntry[]>([]);
  useEffect(() => {
    EngineService.ListPrices()
      .then((l) => setListPrices(l.prices ?? []))
      .catch(report);
  }, [configVersion]);
  const prices = useMemo(() => [...(config?.prices ?? []), ...listPrices], [config?.prices, listPrices]);

  // Saved prices change today's estimate, and so do fetched ones (PRV-018).
  const refreshTodayNow = useEffectEvent(refreshToday);
  useEffect(() => {
    if (config) refreshTodayNow();
  }, [config, configVersion]);

  // The query's words also search every transcript, once typing pauses; what the newest
  // search found is shown (issue 118).
  const [search] = useState(() => newestSearch((text: string) => EngineService.Search(text).then((r) => r ?? []), setFound, report));
  const searchFor = searchText(query);
  useEffect(() => {
    if (!searchFor) {
      search("");
      return;
    }
    const timer = setTimeout(() => search(searchFor), 200);
    return () => clearTimeout(timer);
  }, [search, searchFor]);
  const hits = foundFor(found, query);

  const filter: SessionFilter = { query, status: statusFilter, tags: tagFilter, harness: agentFilter, lastUsed: lastUsedFilter };
  const applyFilter = (f: SessionFilter) => {
    setQuery(f.query);
    setStatusFilter(f.status);
    setTagFilter(f.tags);
    setAgentFilter(f.harness);
    setLastUsedFilter(f.lastUsed);
  };
  const savedFilters: SavedFilter[] = (config?.filters ?? []).map((f) => ({ ...f, tags: f.tags ?? [] }));
  const saveFilters = (filters: SavedFilter[]) => {
    settingsSaver.change({ filters })?.catch(report);
  };
  const tagsInUse = allTags(sessions.filter((s) => s.status !== "archived"));
  const now = new Date();
  // The rows say how long ago each session was last used, so the window draws again each
  // minute when nothing else has it do so.
  const [, setMinute] = useState(0);
  useEffect(() => {
    const timer = setInterval(() => setMinute((n) => n + 1), 60000);
    return () => clearInterval(timer);
  }, []);
  // Sessions grouped under their projects (GUI-001) or by day, in the list's order, with
  // what each row looks up, built once here so no row scans the list (sidebar.ts).
  const own = { kept: keptRef.current, held: heldRows, all: allSubagents };
  const view = sidebarView(sessions, { projects, filter, showArchived, groupBy, collapsed: collapsedProjects, now, own });
  const { groups, visible, isCollapsed } = view;
  // Subagents are listed under the session that started them (HRN-014).
  const subagents = view.subagents;
  // Those of agents' own come and go while they work: not while the pointer moves over the
  // list, and a moment after (issue 117).
  const releaseRows = useRef<ReturnType<typeof setTimeout>>(undefined);
  const holdRows = () => {
    clearTimeout(releaseRows.current);
    releaseRows.current = setTimeout(() => setHeldRows(null), 1500);
    if (!heldRows) setHeldRows(view.own);
  };
  // The agents the list offers to filter by.
  const agents = agentChoices(view.listable, harnesses, agentFilter);
  const nameAgent = (id: string) => agentName(id, harnesses);
  const chooseGroupBy = (next: GroupBy) => {
    setGroupBy(next);
    try {
      localStorage.setItem(GROUP_BY_KEY, next);
    } catch {
      // Only a convenience: it is back to projects next time.
    }
  };
  const toggleProject = (key: string) => {
    const next = collapsedProjects.includes(key) ? collapsedProjects.filter((k) => k !== key) : [...collapsedProjects, key];
    setCollapsedProjects(next);
    try {
      localStorage.setItem(COLLAPSED_KEY, JSON.stringify(next));
    } catch {
      // Only a convenience: it is back to open next time.
    }
  };
  const isIdleOrDone = (s: Session) => s.status === "idle" || s.status === "archived";
  const shownInPanes = new Set(!STANDALONE && screen.kind === "session" ? work.panes.filter(ws.isSession) : []);
  // A row's tooltip: what its session is doing, and more.
  const rowTip = (s: Session, more: string[]) => [describeActivity(s.status, activities[s.id], rootsOf(s), new Date()), ...more].filter(Boolean).join(" · ");
  // ⌘1 to ⌘9 go down the sessions that can be seen.
  listedRef.current = view.shown;
  const filterChips = [
    ...(statusFilter ? [{ label: statusText(statusFilter), clear: () => setStatusFilter("") }] : []),
    ...tagFilter.map((tag) => ({ label: `#${tag}`, clear: () => setTagFilter(tagFilter.filter((x) => x !== tag)) })),
    ...(agentFilter ? [{ label: nameAgent(agentFilter), clear: () => setAgentFilter("") }] : []),
    ...(lastUsedFilter ? [{ label: lastUsedText(lastUsedFilter), clear: () => setLastUsedFilter("") }] : []),
    ...(showArchived ? [{ label: t("sidebar.filter.archived"), clear: () => setShowArchived(false) }] : []),
  ];
  const openAttention = () => {
    refreshAttention();
    setScreen({ kind: "attention" });
  };

  // Each waiting request counts, and each session in error or waiting for a
  // reply without a request.
  const attentionCount = attention.reduce((n, it) => n + Math.max(it.requests?.length ?? 0, 1), 0);

  // The palette lists, in this order: the views' own actions (the open
  // session's first), the app's pages and actions, then every session.
  paletteRef.current = () => {
    const page = (id: string, title: string, go: () => void, extra: Partial<PaletteItem> = {}): PaletteItem => ({ id: `page:${id}`, title, group: "Page", run: go, ...extra });
    const items: PaletteItem[] = [
      ...collect(),
      { id: "app:new", title: t("app.newSession"), group: "Action", keywords: "create start", run: () => setScreen({ kind: "new" }) },
      {
        id: "app:workflow",
        title: t("app.palette.workflow"),
        group: "Action",
        keywords: "workflow plan prd slice afk issues backlog grill",
        detail: t("app.palette.workflowDetail"),
        run: () => setScreen({ kind: "new", workflow: config?.defaults.workflow || "plan-slice-afk" }),
      },
      ...projects
        .filter((p) => p.trusted && !p.missing)
        .map((p) => ({
          id: `app:afk:${p.id}`,
          title: t("app.palette.afk", { project: p.name }),
          group: "Action",
          keywords: "afk workflow backlog issues run unattended",
          detail: t("app.palette.afkDetail"),
          run: () => setAfkFor({ root: p.root }),
        })),
      { id: "app:demo", title: t("app.palette.demo"), group: "Action", keywords: "tour example scripted no key policy", run: () => startDemo() },
      page("attention", t("app.needsAttention"), () => (refreshAttention(), setScreen({ kind: "attention" })), { shortcut: keyLabel(bindingOf("attention")), detail: attentionCount ? t("app.palette.waiting", { count: attentionCount }) : undefined }),
      ...(STANDALONE
        ? []
        : ws.ARRANGEMENTS.map((a) => {
            const title =
              a === 1
                ? t("app.layout.onePane")
                : a === 3
                  ? t("app.layout.threeStacked")
                  : a === "columns"
                    ? t("app.layout.threeColumns")
                    : t("app.layout.panesSideBySide", { count: a });
            return page(`panes-${a}`, title, () => showWork(ws.chooseLayout(workRef.current, a)), { keywords: "workspace layout split columns grid" });
          })),
      page("board", t("app.board"), () => setScreen({ kind: "board" }), { keywords: "cards overview columns kanban" }),
      page("providers", t("settings.page.providers"), () => setScreen({ kind: "providers" }), { keywords: "api keys models" }),
      page("profiles", t("settings.page.profiles"), () => setScreen({ kind: "profiles" }), { keywords: "harness agents" }),
      page("skills", t("settings.page.skills"), () => setScreen({ kind: "skills" })),
      page("mcp", t("settings.page.mcp"), () => setScreen({ kind: "mcp" }), { keywords: "tools" }),
      page("optimizers", t("settings.page.optimizers"), () => setScreen({ kind: "optimizers" }), { keywords: "rtk tokens compress output default" }),
      page("voice", t("settings.page.voice"), () => setScreen({ kind: "voice" }), { keywords: "dictate dictation speech microphone whisper talk" }),
      page("phone", t("settings.page.phone"), () => setScreen({ kind: "phone" }), { keywords: "mobile remote tailscale pair away gym" }),
      page("workflows", t("settings.page.workflows"), () => setScreen({ kind: "workflows" }), { keywords: "workflow prd slice afk backlog skills" }),
      page("schedules", t("settings.page.schedules"), () => setScreen({ kind: "schedules" }), { keywords: "scheduled recurring cron timer nightly" }),
      page("environments", t("settings.page.environments"), () => setScreen({ kind: "environments" }), { keywords: "docker secrets variables" }),
      page("rules", t("settings.page.rules"), () => setScreen({ kind: "rules" }), { keywords: "permission rules allow deny would this be allowed check" }),
      page("settings", t("settings.title"), () => setScreen(settingsScreen()), { keywords: "preferences" }),
      page("appearance", t("settings.page.appearance"), () => setScreen({ kind: "appearance" }), { keywords: "theme dark light font size colors style styles template provider marks" }),
      // Each style, saved or built in, and the app's own look (GUI-053).
      ...(styles.length === 0
        ? []
        : [null, ...styles].map((s) => ({
            id: `app:style:${s?.id ?? ""}`,
            title: t("app.palette.style", { name: s ? s.name : t("styles.own") }),
            group: "Action" as const,
            keywords: "style theme template look colors fonts appearance switch",
            run: () => void applyStyle(s),
          }))),
      page("keyboard", t("app.palette.keyboard"), () => setScreen({ kind: "keyboard" }), { keywords: "keys bindings" }),
      page("sessions", t("app.palette.sessions"), () => setScreen({ kind: "sessions" }), { keywords: "default provider model environment profile notify mute" }),
      page("costs", t("app.palette.costs"), () => setScreen({ kind: "costs" }), { keywords: "costs price budget spending limit" }),
      page("permissions", t("settings.page.permissions"), () => setScreen({ kind: "permissions" }), { keywords: "bypass hooks approve approvals waiting" }),
      page("network", t("settings.page.network"), () => setScreen({ kind: "network" }), { keywords: "local only offline web search updates" }),
      page("usage-pane", t("app.palette.usagePane"), () => showWork(ws.openIn(workRef.current, ws.USAGE_PANE, "new")), { keywords: "live tokens cost graph 12 24 hours side by side" }),
      page("usage", t("app.usage"), () => setScreen({ kind: "usage" }), { keywords: "cost tokens analytics dashboard spend", detail: today && (today.models ?? []).some((m) => m.priced) ? t("app.palette.usageToday", { cost: formatCost(today.cost) }) : undefined }),
      page("import", t("settings.import.title"), () => setScreen({ kind: "import" })),
      page("import-sessions", t("app.palette.importSessions"), () => setScreen({ kind: "import" }), { keywords: "claude code agent transcript history resume" }),
      page("backup", t("app.palette.backup"), () => setScreen({ kind: "data" }), { keywords: "export import settings providers profiles logs data" }),
      page("guide", t("app.palette.guide"), () => setScreen({ kind: "onboarding" }), { keywords: "onboarding first run" }),
      page("help", t("app.help"), () => setScreen({ kind: "help" }), { keywords: "docs documentation guide manual how" }),
      ...shownTopics().map((topic) => ({ id: `help:${topic.slug}`, title: topic.title, group: "Help", keywords: "help docs guide how", run: () => setScreen({ kind: "help", topic: topic.slug }) })),
      page("report", t("settings.report.title"), () => setScreen({ kind: "data" }), { keywords: "bug issue copy report logs crash help" }),
      {
        id: "app:find",
        title: t("sidebar.find"),
        group: "Action",
        keywords: "search filter transcripts",
        run: () => searchInput.current?.focus(),
      },
      {
        id: "app:group-by",
        title: groupBy === "date" ? t("app.palette.groupByProject") : t("app.palette.groupByDate"),
        group: "Filter",
        run: () => chooseGroupBy(groupBy === "date" ? "project" : "date"),
      },
      {
        id: "app:archived",
        title: showArchived ? t("app.palette.showActive") : t("app.palette.showArchived"),
        group: "Filter",
        run: () => setShowArchived(!showArchived),
      },
      ...STATUS_CHOICES.map(([v, name]) => ({
        id: `filter:${v}`,
        title: t("app.palette.showStatus", { status: t(name) }),
        group: "Filter",
        detail: statusFilter === v ? t("app.palette.current") : undefined,
        run: () => setStatusFilter(v),
      })),
      ...tagsInUse.map((tag) => ({
        id: `tag:${tag}`,
        title: t("app.palette.showTag", { tag }),
        group: "Filter",
        detail: tagFilter.includes(tag) ? t("app.palette.current") : undefined,
        run: () => setTagFilter([tag]),
      })),
      // The agents as the sidebar offers them, only when there is more than one.
      ...(agents.length > 1 ? [{ id: "", name: t("sidebar.filter.anyAgent") }, ...agents] : []).map((a) => ({
        id: `agent:${a.id}`,
        title: t("app.palette.showAgent", { agent: a.name }),
        group: "Filter",
        keywords: "agent harness",
        detail: agentFilter === a.id ? t("app.palette.current") : undefined,
        run: () => setAgentFilter(a.id),
      })),
      ...LAST_USED_CHOICES.map(([v, label]) => ({
        id: `used:${v}`,
        title: t("app.palette.showLastUsed", { when: t(label) }),
        group: "Filter",
        keywords: "date last used recent",
        detail: lastUsedFilter === v ? t("app.palette.current") : undefined,
        run: () => setLastUsedFilter(v),
      })),
      ...[...new Set(sessions.flatMap((s) => (s.tags ?? []).filter((tag) => tag.startsWith("compare-"))))].map((tag) => ({
        id: `compare:${tag}`,
        title: t("app.palette.compare", { name: sessions.find((s) => (s.tags ?? []).includes(tag))?.title.replace(/ · [^·]*$/, "") ?? tag }),
        group: "Page",
        keywords: "compare profiles runs",
        run: () => setScreen({ kind: "compare", tag }),
      })),
      ...savedFilters.map((f) => ({
        id: `saved:${f.name}`,
        title: t("app.palette.savedFilter", { name: f.name }),
        group: "Filter",
        detail: sameFilter(f, filter) ? t("app.palette.current") : undefined,
        run: () => applyFilter(f),
      })),
      ...projects.map((p) => ({
        id: `new:${p.id}`,
        title: p.name,
        group: "New session",
        keywords: "new session start create",
        detail: p.root,
        run: () => setScreen({ kind: "new", root: p.root }),
      })),
      ...projects
        .filter((p) => p.missing)
        .map((p) => ({ id: `relink:${p.id}`, title: t("app.palette.relink", { project: p.name }), group: "Action", detail: p.root, keywords: "missing moved", run: () => relink(p) })),
      ...sessions.filter((s) => !s.subagent || s.status !== "idle").map((s) => {
        const key = digitShortcut(view.places.get(s.id));
        return {
          id: `session:${s.id}`,
          title: s.title,
          group: "Session",
          detail: `${view.project(s.projectId)?.name ?? basename(s.projectRoot)} · ${statusText(s.status)}`,
          keywords: `${s.branch ?? ""} ${s.status === "archived" ? "archived" : ""}`,
          shortcut: key ? keyLabel(key) : undefined,
          run: () => openSession(s.id),
        };
      }),
    ];
    return items;
  };

  // What the user can see decides what is news, and seeing it ends the news.
  seenNow.current = STANDALONE
    ? selected && windowFocused ? [selected.id] : []
    : onScreen({ panes: work.panes, active: work.active, tabbed: tabbedPanes, showingPanes: screen.kind === "session", focused: windowFocused });
  const seenKey = seenNow.current.join(" ");
  useEffect(() => {
    setUnread((list) => markRead(list, seenNow.current));
  }, [seenKey]);
  useEffect(() => {
    try {
      localStorage.setItem(UNREAD_KEY, JSON.stringify(unread));
    } catch {
      // A convenience: without storage the marks last until the app quits.
    }
  }, [unread]);
  useEffect(() => {
    const focus = () => setWindowFocused(true);
    const blur = () => setWindowFocused(false);
    window.addEventListener("focus", focus);
    window.addEventListener("blur", blur);
    return () => {
      window.removeEventListener("focus", focus);
      window.removeEventListener("blur", blur);
    };
  }, []);

  // The demo (GUI-045) opens its session, which is new on the first call.
  const startDemo = () =>
    EngineService.StartDemo()
      .then((s) => {
        setSessions((list) => (list.some((x) => x.id === s.id) ? list : [s, ...list]));
        refreshProjects();
        openSession(s.id);
      })
      .catch(report);

  // Where a help page's buttons lead.
  const openPlace = (place: HelpPlace) => (place === "demo" ? startDemo() : setScreen({ kind: place }));

  const sessionDeleted = (sid: string) => {
    forgetDraft(sid);
    if (STANDALONE) {
      // A fork made here gives way to the window's own session.
      if (sid !== STANDALONE) openSession(STANDALONE);
      else Window.Close().catch(() => {});
      return;
    }
    // Only a session in a pane changes what is shown, and only when the panes are.
    if (workRef.current.panes.includes(sid)) {
      const left = ws.forget(workRef.current, (x) => x !== sid);
      setWork(left);
      setScreen((s) => ws.afterDelete(s, left));
    }
    refreshSessions();
    refreshAttention();
  };
  // A session row's right-click menu, and renaming in the row.
  const [sidebarWidth, setSidebarWidth] = useState<number | null>(storedSidebar);
  const dragSidebar = (px: number) => {
    const next = clampSidebar(px, window.innerWidth);
    setSidebarWidth(next);
    rememberSidebar(next);
  };
  const [rowMenu, setRowMenu] = useState<{ session: Session; x: number; y: number } | null>(null);
  const [renamingRow, setRenamingRow] = useState<{ id: string; title: string } | null>(null);
  // Escape takes the field away, and losing focus must not then save what was typed.
  const renameCancelled = useRef(false);
  const finishRowRename = () => {
    if (!renamingRow || renameCancelled.current) return;
    const { id, title } = renamingRow;
    setRenamingRow(null);
    const was = sessions.find((x) => x.id === id)?.title;
    if (title.trim() && title.trim() !== was) EngineService.RenameSession(id, title.trim()).catch(report);
  };
  const rowMenuItems = (s: Session): MenuItem[] => {
    const archived = s.status === "archived";
    return [
      { label: t("sidebar.menu.rename"), run: () => setRenamingRow({ id: s.id, title: s.title }) },
      { label: t("sidebar.menu.openBeside"), run: () => openSession(s.id, undefined, "new") },
      { label: t("sidebar.menu.openWindow"), run: () => openWindow(s.id) },
      { label: archived ? t("sidebar.menu.unarchive") : t("sidebar.menu.archive"), run: () => EngineService.ArchiveSession(s.id, !archived).catch(report), apart: true },
      {
        label: t("sidebar.menu.delete"),
        danger: true,
        apart: true,
        run: async () => {
          if (!(await ask(t("sidebar.menu.deleteAsk", { title: s.title })))) return;
          EngineService.DeleteSession(s.id)
            .then(() => sessionDeleted(s.id))
            .catch(report);
        },
      },
    ];
  };

  // The statuses in words, for the views that show them (the panes, the Board).
  const statusLabels: Record<string, string> = Object.fromEntries(SESSION_STATUSES.map((status) => [status, statusText(status)]));

  // What each session runs on, shown as a mark wherever it is (GUI-034).
  // Only a change of what the sessions run on builds the index again, not each event.
  const runs = useStableBy(sessions, sessions.map((s) => `${s.harnessId ?? ""}/${s.providerId}`).join());
  const sourceOf = useMemo(() => sourceIndex(providers, harnesses, runs, config?.ui.sourceMarks as SourceChoices), [providers, harnesses, config?.ui.sourceMarks, runs]);
  const sessionView = (s: Session, active = true, onClosePane?: () => void, onPaneDrag?: (e: DragEvent) => void) => (
    <SessionView
      key={s.id}
      session={s}
      focus={screen.kind === "session" && screen.id === s.id ? screen.focus : undefined}
      profiles={profiles}
      onForked={(sid, text) => {
        startDraft(sid, text);
        refreshSessions();
        // In this one's pane, which may no longer be the active one by now (issue 118).
        openSession(sid, undefined, { from: s.id });
      }}
      prices={prices}
      onRunAFK={(root, workflowId, fromSession) => setAfkFor({ root, workflowId, fromSession })}
      onOpenModelSets={() => setScreen({ kind: "workflows" })}
      onOpenSettings={(page) => setScreen({ kind: page })}
      onShowRun={(root) => setRunFor(root)}
      knownTags={tagsInUse}
      onOpenCompare={(tag) => setScreen({ kind: "compare", tag })}
      transcripts={transcripts}
      provider={providers.find((p) => p.id === s.providerId)}
      providers={providers}
      environment={environments.find((x) => x.id === (s.environmentId || "local"))}
      harness={harnesses.find((h) => h.id === s.harnessId)}
      project={projects.find((p) => p.id === s.projectId)}
      onProjectsChanged={refreshProjects}
      configVersion={configVersion}
      allowBypass={config?.permissions.allowBypass ?? false}
      onError={(err) => report(err, s.title)}
      onOpenWindow={STANDALONE ? undefined : () => openWindow(s.id)}
      active={active}
      onClosePane={onClosePane}
      onPaneDrag={onPaneDrag}
      source={sourceOf(s)}
      onDeleted={() => sessionDeleted(s.id)}
    />
  );

  return (
    <PaletteContext.Provider value={registry}>
    <div className={STANDALONE ? "app standalone" : "app"} style={sidebarWidth ? ({ "--sidebar-width": `${sidebarWidth}px` } as CSSProperties) : undefined}>
      <div className="sr-only" role="status" aria-live="polite">
        {heardScreen}
      </div>
      {textSizeNote && (
        <div className="text-size-note" aria-hidden="true">
          {textSizeNote}
        </div>
      )}
      {!STANDALONE && (
        <button className="skip-link" onClick={() => mainBox.current?.focus()}>
          {t("app.skip")}
        </button>
      )}
      {!STANDALONE && (
        <aside className="sidebar">
          <header>
            <h1>
              <Logo />
              FreeLoop
            </h1>
            <button className="icon-button new-session" aria-label={t("app.newSession")} title={t("app.newSession")} onClick={() => setScreen({ kind: "new" })}>
              <NewSessionIcon />
            </button>
          </header>
          {attentionCount > 0 && (
            <button
              className="attention-link attention-link-on"
              aria-current={screen.kind === "attention" ? "page" : undefined}
              aria-keyshortcuts={ariaKeys(bindingOf("attention"))}
              title={keyLabel(bindingOf("attention"))}
              onClick={openAttention}
            >
              {t("app.needsAttention")}
              <span className="badge badge-waiting_permission">{attentionCount}</span>
            </button>
          )}
          <SidebarFilters
            searchInput={searchInput}
            query={query}
            setQuery={setQuery}
            filterChips={filterChips}
            groupBy={groupBy}
            chooseGroupBy={chooseGroupBy}
            statusFilter={statusFilter}
            setStatusFilter={setStatusFilter}
            tagsInUse={tagsInUse}
            tagFilter={tagFilter}
            setTagFilter={setTagFilter}
            showArchived={showArchived}
            setShowArchived={setShowArchived}
            agents={agents}
            agentName={nameAgent}
            agentFilter={agentFilter}
            setAgentFilter={setAgentFilter}
            lastUsedFilter={lastUsedFilter}
            setLastUsedFilter={setLastUsedFilter}
            savedFilters={savedFilters}
            filter={filter}
            applyFilter={applyFilter}
            saveFilters={saveFilters}
          />
          <nav aria-label={t("sidebar.nav")} onPointerMove={holdRows}>
            {groups.map((g) => (
              <section key={g.key} className="project-group">
                <h2 className="project-name" title={g.project?.root ?? (groupBy === "date" ? undefined : g.key)}>
                  <button className="project-toggle" aria-expanded={!isCollapsed(g.key)} onClick={() => toggleProject(g.key)}>
                    <ChevronIcon />
                    <span>{g.name}</span>
                  </button>
                  {isCollapsed(g.key) &&
                    // A session at work says so for its agent's own subagents.
                    statusSummary(g.sessions.flatMap((s) => [s, ...subagents(s.id).filter((c) => !c.subagent)]).filter((s) => !isIdleOrDone(s))).map((c) => (
                      <span key={c.status} className={`badge badge-${c.status}`}>
                        {statusCount(c.status, c.count)}
                      </span>
                    ))}
                  {g.project && !g.project.trusted && !g.project.missing && (
                    <span className="untrusted" role="img" aria-label={t("sidebar.project.untrustedLong")} title={t("sidebar.project.untrustedLong")} />
                  )}
                  {g.project?.missing && (
                    <>
                      <span className="badge badge-error">{t("sidebar.project.missing")}</span>
                      <button className="link" onClick={() => relink(g.project!)}>
                        {t("sidebar.project.relink")}
                      </button>
                    </>
                  )}
                </h2>
                <ul hidden={isCollapsed(g.key)}>
                  {g.sessions.map((s, i) => (
                    <li key={s.id}>
                      {renamingRow?.id === s.id ? (
                        <form
                          className="session-rename"
                          onSubmit={(e) => {
                            e.preventDefault();
                            finishRowRename();
                          }}
                        >
                          <input
                            autoFocus
                            aria-label={t("sidebar.row.rename", { title: s.title })}
                            value={renamingRow.title}
                            onFocus={(e) => {
                              renameCancelled.current = false;
                              e.currentTarget.select();
                            }}
                            onChange={(e) => setRenamingRow({ id: s.id, title: e.target.value })}
                            onBlur={finishRowRename}
                            onKeyDown={(e) => {
                              if (e.key !== "Escape") return;
                              renameCancelled.current = true;
                              setRenamingRow(null);
                            }}
                          />
                        </form>
                      ) : (
                      <button
                        // Not to a row that is a field while it is renamed.
                        className={`session-row session-bar${view.barJoins(g.sessions[i - 1], s) && renamingRow?.id !== g.sessions[i - 1].id ? " session-bar-joins" : ""}`}
                        style={{ "--project": sourceColor(view.projectSlot(s)) } as CSSProperties}
                        aria-haspopup="menu"
                        onContextMenu={(e) => {
                          e.preventDefault();
                          // From the keyboard there is no pointer to open at.
                          const at = e.currentTarget.getBoundingClientRect();
                          const keyboard = e.clientX === 0 && e.clientY === 0;
                          setRowMenu({ session: s, x: keyboard ? at.left + 12 : e.clientX, y: keyboard ? at.bottom : e.clientY });
                        }}
                        aria-current={screen.kind === "session" && screen.id === s.id ? "true" : undefined}
                        aria-keyshortcuts={digitShortcut(view.places.get(s.id))}
                        data-shown={shownInPanes.has(s.id) ? "" : undefined}
                        title={rowTip(s, [s.branch ?? "", (s.tags ?? []).map((tag) => `#${tag}`).join(" "), t("sidebar.row.openBeside", { click: isMac ? t("sidebar.row.click.mac") : t("sidebar.row.click.other") })])}
                        draggable
                        onDragStart={(e) => {
                          e.dataTransfer.setData(SESSION_DRAG_TYPE, s.id);
                          e.dataTransfer.effectAllowed = "move";
                        }}
                        onClick={(e) => openSession(s.id, undefined, primaryKey(e) ? "new" : "active")}
                      >
                        <span className="session-line">
                          <StatusDot status={s.status} />
                          {unreadIds.has(s.id) && <span className="unread-dot" role="img" aria-label={t("status.unread")} title={t("sidebar.row.unreadTitle")} />}
                          {view.helperWaiting(s.id) && <span className="helper-waiting-dot" role="img" aria-label={t("sidebar.row.helperWaiting")} title={t("sidebar.row.helperWaiting")} />}
                          <span className="session-title">{s.title}</span>
                          <HoldMark by={s.heldBy} />
                          {s.branch && <GitMark branch={s.branch} />}
                        </span>
                        <span className="session-line session-below">
                          <span className="session-where">
                            {groupBy === "date" && <RowProject session={s} project={view.project(s.projectId)} />}
                            <RowSource source={sourceOf(s)} detail={s.model || undefined} />
                          </span>
                          {contextHigh(activities[s.id]?.context) && (
                            <span className="context-meter context-high" title={contextTitle(activities[s.id].context!)}>
                              {contextLabel(activities[s.id].context)}
                            </span>
                          )}
                          {s.status === "idle" || s.status === "archived" ? (
                            <span className="session-age">{lastUsedAge(s.updatedAt, now)}</span>
                          ) : (
                            // The dot before the title says it to a screen reader.
                            <span className="session-age" aria-hidden="true">{statusText(s.status)}</span>
                          )}
                        </span>
                        {/* Tags are in the tooltip, the filter menu and the palette, not on a line of their own. */}
                        {(s.tags ?? []).length > 0 && <span className="sr-only">{(s.tags ?? []).map((tag) => `#${tag}`).join(" ")}</span>}
                      </button>
                      )}
                      <SubagentRows
                        title={s.title}
                        rows={subagents(s.id)}
                        more={view.moreOwn(s.id)}
                        all={allSubagents.has(s.id)}
                        onAll={(all) => setAllSubagents((set) => new Set(all ? [...set, s.id] : [...set].filter((id) => id !== s.id)))}
                        current={screen.kind === "session" ? screen.id : ""}
                        shown={shownInPanes}
                        sourceOf={sourceOf}
                        tipOf={(c) => rowTip(c, [])}
                        onOpen={(sid, where) => openSession(sid, undefined, where)}
                        onKeyboard={setKeyboardRow}
                      />
                    </li>
                  ))}
                </ul>
              </section>
            ))}
            {sessions.length === 0 && <p className="muted">{t("sidebar.empty.none")}</p>}
            {sessions.length > 0 && visible.length === 0 && hits.length === 0 && <p className="muted">{t("sidebar.empty.noMatch")}</p>}
            {hits.length > 0 && (
              <section className="project-group search-results" aria-label={t("search.found")}>
                <h2 className="project-name">{t("search.heading")}</h2>
                <ul>
                  {hits.map((r) => {
                    const s = sessions.find((x) => x.id === r.sessionId);
                    if (!s) return null;
                    return (
                      <li key={r.sessionId}>
                        <span className="session-title search-session" title={s.projectRoot}>
                          {s.title}
                          {s.status === "archived" && <span className="muted"> · {t("status.archived")}</span>}
                        </span>
                        <ul>
                          {(r.hits ?? []).map((h, i) => (
                            <li key={i}>
                              <button className="search-hit" data-seq={h.seq} onClick={() => openSession(s.id, h.seq)}>
                                <span className="muted search-kind">{hitLabel(h.kind)}</span>
                                <span className="search-snippet">
                                  {snippetParts(h.snippet).map((p, j) => (p.mark ? <mark key={j}>{p.text}</mark> : <span key={j}>{p.text}</span>))}
                                </span>
                              </button>
                            </li>
                          ))}
                        </ul>
                      </li>
                    );
                  })}
                </ul>
              </section>
            )}
          </nav>
          {update?.newer && update.url && (
          <button
            className="link today"
            title={update.canInstall ? t("sidebar.updateHere", { version: update.latest ?? "" }) : update.url}
            // A copy that can replace itself does so from Settings (SET-008); another is shown the release.
            onClick={() => (update.canInstall ? setScreen({ kind: "network" }) : Browser.OpenURL(update.url!).catch(report))}
          >
            {t("sidebar.update", { version: update.latest ?? "" })}
          </button>
        )}
        {config?.network?.localOnly && (
            <button className="link today" title={t("sidebar.localOnly.title")} onClick={() => setScreen({ kind: "network" })}>
              {t("settings.localOnly.title")}
            </button>
          )}
        {phoneOn && (
            <button className="link today" title={t(phoneAwake ? "sidebar.phone.awakeTitle" : "sidebar.phone.title")} onClick={() => setScreen({ kind: "phone" })}>
              {t(phoneAwake ? "sidebar.phone.awake" : "sidebar.phone")}
            </button>
          )}
          <SidebarFooter
            screenKind={screen.kind}
            onOpen={(kind) => setScreen({ kind })}
            onSettings={() => (inSettings(screen.kind) ? leaveSettings() : setScreen(settingsScreen()))}
            attentionCount={attentionCount}
            onAttention={openAttention}
            today={today}
            budgets={budgets}
            layout={ws.arrangementOf(work)}
            onLayout={(a) => showWork(ws.chooseLayout(work, a))}
          />
          <Splitter
            className="splitter-sidebar"
            label={t("sidebar.width")}
            value={sidebarWidth ?? 264}
            min={SIDEBAR_MIN}
            max={sidebarMax(window.innerWidth)}
            step={16}
            fromPointer={(x) => x}
            onChange={dragSidebar}
            onReset={() => {
              setSidebarWidth(null);
              rememberSidebar(null);
            }}
          />
        </aside>
      )}
      {rowMenu && <ContextMenu x={rowMenu.x} y={rowMenu.y} label={t("sidebar.menu.label", { title: rowMenu.session.title })} items={rowMenuItems(rowMenu.session)} onClose={() => setRowMenu(null)} />}

      <main className="main" ref={mainBox} tabIndex={-1}>
        {waitingApproval > 0 && (
          <div role="status" className="banner warn row">
            <span>{t("app.approvals.waiting", { count: waitingApproval })}</span>
            <button
              type="button"
              onClick={() => {
                setScreen({ kind: "permissions" });
                requestAnimationFrame(() => document.getElementById("pending-approvals")?.scrollIntoView({ block: "start" }));
              }}
            >
              {t("app.approvals.review")}
            </button>
          </div>
        )}
        {problems.length > 0 && (
          <div role="alert" className="banner warn">
            <strong>{t("app.problems")}</strong>
            <ul>
              {problems.map((i, n) => (
                <li key={n}>
                  {i.file}
                  {i.line ? `:${i.line}` : ""}
                  {i.field ? ` (${i.field})` : ""}: {i.message}
                </li>
              ))}
            </ul>
          </div>
        )}
        {errors.map((e) => (
          <div key={`${e.session ?? ""}\n${e.detail}`} role="alert" className="banner error">
            <strong>{errorHeading(e)}</strong> {e.detail} <button onClick={() => setErrors((list) => list.filter((l) => l !== e))}>{t("app.dismiss")}</button>
          </div>
        ))}

        {STANDALONE && selected && screen.kind === "session" && sessionView(selected)}
        {!STANDALONE && screen.kind === "session" && (
          <Workspace
            work={work}
            sessions={sessions}
            renderSession={sessionView}
            sourceOf={sourceOf}
            activityOf={(s) => describeActivity(s.status, activities[s.id], rootsOf(s), new Date())}
            unread={unread}
            statusLabel={statusLabels}
            onTabbed={setTabbedPanes}
            projects={projects}
            providers={providers}
            harnesses={harnesses}
            onActivate={activatePane}
            onPlace={(sid, i) => showWork(ws.placeIn(workRef.current, sid, i))}
            onSwap={(from, to) => showWork(ws.swapPanes(workRef.current, from, to))}
            onClose={(i) => showWork(ws.closePane(workRef.current, i))}
            onNew={() => setScreen({ kind: "new" })}
            onUsagePage={() => setScreen({ kind: "usage" })}
            onError={report}
            onFailed={(sid, failed) => setFailedPanes((set) => (set.has(sid) === failed ? set : new Set(failed ? [...set, sid] : [...set].filter((x) => x !== sid))))}
          />
        )}
        <PaneBoundary key={screen.kind} kind="page" onClose={screen.kind === "session" || screen.kind === "none" ? undefined : () => showWork(workRef.current)}>
        {screen.kind === "new" && (
          <NewSession
            key={`${screen.root ?? ""}|${screen.workflow ?? ""}|${screen.draft ?? ""}`}
            providers={providers}
            projects={projects}
            environments={environments}
            profiles={profiles}
            harnesses={harnesses}
            sessions={sessions}
            defaults={config?.defaults}
            initialRoot={screen.root}
            initialWorkflow={screen.workflow}
            initialTitle={screen.title}
            initialDraft={screen.draft}
            onManageProviders={() => setScreen({ kind: "providers" })}
            onProvidersChanged={refreshProviders}
            onAgentsChanged={refreshProfiles}
            onProjectsChanged={refreshProjects}
            onImport={() => setScreen({ kind: "import" })}
            onCompare={(tag) => {
              refreshSessions();
              setScreen({ kind: "compare", tag });
            }}
            onCreated={(s, draft) => {
              setSessions((list) => (list.some((x) => x.id === s.id) ? list : [s, ...list]));
              if (draft) startDraft(s.id, draft);
              openSession(s.id);
            }}
            onError={report}
          />
        )}
        {screen.kind === "onboarding" && config && (
          <Onboarding
            config={config}
            providers={providers}
            harnesses={harnesses}
            onProvidersChanged={refreshProviders}
            onProjectsChanged={refreshProjects}
            onAgentsChanged={refreshProfiles}
            onDemo={(sid) => {
              refreshSessions();
              openSession(sid);
            }}
            onDone={(root) => setScreen({ kind: "new", root })}
            onError={report}
          />
        )}
        {screen.kind === "help" && <Help topic={screen.topic ?? ""} onTopic={(topic) => setScreen({ kind: "help", topic })} onOpen={openPlace} />}
        {inSettings(screen.kind) && (
          <div className="settings-area">
            <SettingsNav current={screen.kind} onOpen={(kind) => setScreen({ kind } as Screen)} onBack={leaveSettings} counts={{ permissions: waitingApproval }} />
            <div className="settings-content">
              {screen.kind === "providers" && (
                <Providers
                  providers={providers}
                  onChanged={() => (refreshProviders(), refreshConfig())}
                  onError={report}
                  agents={harnesses.filter((h) => h.kind === "acp")}
                  markOf={(harnessId) => sourceOf({ harnessId })}
                  onAgentsChanged={refreshProfiles}
                  defaultProfileId={config?.defaults?.profileId}
                  onStartWith={(profileId) => {
                    // The agent becomes the default, so the form comes up with it.
                    if (!config) return setScreen({ kind: "new" });
                    settingsSaver
                      .change({ defaults: { profileId } })
                      ?.then(() => setScreen({ kind: "new" }))
                      .catch(report);
                  }}
                />
              )}
              {isGeneral(screen.kind) && config && (
                <Settings
                  page={screen.kind}
                  config={config}
                  providers={providers}
                  harnesses={harnesses}
                  environments={environments}
                  profiles={profiles}
                  projects={projects}
                  onProjectsChanged={refreshProjects}
                  onImport={() => setScreen({ kind: "import" })}
                  onProviders={() => setScreen({ kind: "providers" })}
                  colors={colors}
                  onColors={changeColors}
                  onFonts={changeLook}
                  styles={styles}
                  onApplyStyle={(s, confirm) => void applyStyle(s, confirm)}
                  onChooseStyle={(style) => changeLook({ style, styleApplied: configNow.current ? lookHash(lookOf(colorsNow.current, configNow.current.ui)) : "" })}
                  onStylesChanged={refreshStyles}
                  reportSession={lastSession}
                onSaved={takeConfig} onError={report} />
              )}
              {screen.kind === "environments" && <Environments environments={environments} defaultId={config?.defaults?.environmentId || "local"} onChanged={() => { refreshEnvironments(); refreshSessions(); }} onError={report} />}
              {screen.kind === "optimizers" && config && <Optimizers config={config} version={configVersion} onSaved={takeConfig} onError={report} />}
              {screen.kind === "voice" && config && <Voice config={config} onError={report} />}
              {screen.kind === "phone" && config && <Phone config={config} onError={report} />}
              {screen.kind === "workflows" && config && <Workflows config={config} version={configVersion} onSaved={takeConfig} onError={report} />}
              {screen.kind === "schedules" && (
                <Schedules projects={projects} profiles={profiles} providers={providers} harnesses={harnesses} defaults={config?.defaults} onOpenSession={(id) => openSession(id)} onError={report} />
              )}
              {screen.kind === "rules" && <Rules session={lastSession} projects={projects} version={configVersion} onError={report} />}
              {screen.kind === "mcp" && <MCP configVersion={configVersion} onImport={() => setScreen({ kind: "import" })} onError={report} />}
              {screen.kind === "import" && (
                <section className="page">
                  <h2>{t("app.import.title")}</h2>
                  <section>
                    <h3>{t("app.import.sessions")}</h3>
                    <SessionImport profiles={profiles} projects={projects} onOpen={(sid) => openSession(sid)} onImported={() => { refreshSessions(); refreshProjects(); }} onError={report} />
                  </section>
                  <h3>{t("app.import.settings")}</h3>
                  <ClaudeImport onError={report} />
                </section>
              )}
              {screen.kind === "skills" && (
                <Skills projects={projects} providers={providers} configVersion={configVersion} onConfigChanged={refreshConfig} onProjectsChanged={refreshProjects} onError={report} />
              )}
              {screen.kind === "profiles" && (
                <Profiles
                  fallbacks={config?.fallbacks ?? null}
                  profiles={profiles}
                  harnesses={harnesses}
                  providers={providers}
                  onChanged={() => {
                    refreshProfiles();
                    refreshConfig();
                  }}
                  onError={report}
                />
              )}
            </div>
          </div>
        )}
        {screen.kind === "compare" && <Compare key={screen.tag} tag={screen.tag} onOpen={(id) => openSession(id)} onError={report} />}
        {screen.kind === "usage" && (
          <Usage onShowInPane={STANDALONE ? undefined : () => showWork(ws.openIn(workRef.current, ws.USAGE_PANE, "new"))} projects={projects} providers={providers} harnesses={harnesses} onOpenSession={(id) => openSession(id)} onOpenPrices={() => {
            setScreen({ kind: "costs" });
            requestAnimationFrame(() => document.getElementById("prices")?.scrollIntoView({ block: "start" }));
          }} onOpenSubscriptions={() => {
            setScreen({ kind: "costs" });
            requestAnimationFrame(() => document.getElementById("subscriptions")?.scrollIntoView({ block: "start" }));
          }} onError={report} settingsRevision={config?.revision} />
        )}
        {screen.kind === "board" && (
          <Board
            backlogs={backlogs}
            waiting={Object.fromEntries(attention.map((it) => [it.session.id, it.requests?.length ?? 0]))}
            renderRequest={(sid) => {
              const req = attention.find((it) => it.session.id === sid)?.requests?.[0];
              return req ? <RequestView key={req.requestId} req={req} onError={report} /> : null;
            }}
            qa={Object.fromEntries(attention.filter((it) => it.qa).map((it) => [`${it.qa!.runId}:${it.qa!.issue}`, { reply: it.qa!.reply }]))}
            onQADone={(runId, issue) =>
              EngineService.QADone(runId, issue)
                .then(() => {
                  refreshAttention();
                  refreshBacklogs();
                })
                .catch(report)
            }
            onSendBack={sendBack}
            onMergeRun={mergeRun}
            onWorkOn={workOnIssue}
            onChanged={refreshBacklogs}
            onError={report}
            onTrust={trustBacklog}
            onStartWorkflow={() => setScreen({ kind: "new", workflow: config?.defaults.workflow || "plan-slice-afk" })}
            onHelp={() => setScreen({ kind: "help", topic: "workflows" })}
            onArchive={archiveBacklog}
            onAddIssue={addIssue}
            onRemoveIssue={removeIssue}
            backlogActions={backlogActions}
            onOpen={(id) => openSession(id)}
          />
        )}
        {screen.kind === "attention" && (
          <Attention
            items={attention}
            onOpen={openSession}
            onContinued={(sid, text) => {
              startDraft(sid, text);
              refreshSessions();
              openSession(sid);
            }}
            onChanged={refreshAttention}
            onError={report}
          />
        )}
        </PaneBoundary>
        {STANDALONE && screen.kind === "session" && !selected && sessionsLoaded && <div className="empty">{t("app.empty.gone")}</div>}
        {!STANDALONE && screen.kind === "none" && (
          <div className="empty">
            <p>{t("app.empty.select")}</p>
            <button className="link" onClick={() => setScreen({ kind: "onboarding" })}>
              {t("app.empty.guide")}
            </button>
          </div>
        )}
      </main>
      {palette && <Palette items={palette} onClose={() => setPalette(null)} />}
      {runFor !== null &&
        (() => {
          const b = backlogs.find((x) => x.projectRoot === runFor && x.run);
          return b ? (
            <AFKRunView
              backlog={b}
              attention={attention}
              onOpen={(sid) => {
                setRunFor(null);
                openSession(sid);
              }}
              onClose={() => setRunFor(null)}
              onChanged={() => {
                refreshBacklogs();
                refreshAttention();
              }}
              onError={report}
            />
          ) : null;
        })()}
      {afkFor && (
        <AFKDialog
          root={afkFor.root}
          workflowId={afkFor.workflowId}
          profiles={profiles}
          fromSession={afkFor.fromSession}
          onClose={() => setAfkFor(null)}
          onStarted={() => {
            setAfkFor(null);
            refreshBacklogs();
            refreshSessions();
            // The run is followed on the Board, so show it there, whatever started it.
            setScreen({ kind: "board" });
          }}
          onError={report}
        />
      )}
    </div>
    </PaletteContext.Provider>
  );
}
