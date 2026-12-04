import { Browser, Clipboard, Events } from "@wailsio/runtime";
import { inFileManager, isMac, primaryKey, showInFiles } from "./platform.ts";
import { nameStart } from "./paths.ts";
import { ask as askUser } from "./ask.ts";
import { isDemo } from "./demo.ts";
import { memo, useCallback, useEffect, useEffectEvent, useLayoutEffect, useMemo, useRef, useState, useSyncExternalStore, type DragEvent, type KeyboardEvent } from "react";
import { insertMention, mentionAt, rankFiles, sessionFiles, type Mention } from "./mentions.ts";
import { commandHint, matchCommands, modeCommands, modeCommand, slashQuery, type SlashCommand } from "./commands.ts";
import { historyEntries, nextWord, onFirstLine, onLastLine, recallList, rememberPrompt, rightToLeft, searchPrompts, subscribeHistory, suggestion, type PastPrompt } from "./history.ts";
import { stageCall, stageCommands, withoutStageSkills } from "./workflows.ts";
import WorkflowStrip from "./WorkflowStrip.tsx";
import {
  EngineService,
  FILES_DROPPED_EVENT_NAME,
  MODES,
  modeName,
  type EnvironmentInfo,
  type OptimizerInfo,
  type AFKRun,
  type WorkflowInfo,
  type HarnessInfo,
  type ProjectInfo,
  type ProviderInfo,
  type Profile,
  type ResourceRef,
  type Session,
  type SessionMCPContext,
} from "./api.ts";
import {
  viewOf,
  type Item,
  type Transcript,
  phoneName,
} from "./transcript.ts";
import { heardChange, pickLabel } from "./a11y.ts";
import AttachedImages from "./AttachedImages.tsx";
import { useDismiss } from "./useDismiss.ts";
import { placeholder, tabAction } from "./composer.ts";
import ToolView, { noteApprovalTarget, openSessionEvent } from "./ToolView.tsx";
import Tags from "./Tags.tsx";
import { prepareImage, type PreparedImage } from "./imageprep.ts";
import { windowSession } from "./windows.ts";
import { addCopied, addText, droppedHere, fileSize, isPicture, pathsComeNatively, type CopiedFile, type Dropped, type TextFile } from "./attach.ts";
import SessionControls from "./SessionControls.tsx";
import SourceMark from "./SourceMark.tsx";
import GitMark from "./GitMark.tsx";
import { contextHigh, contextLabel, contextShare, contextTitle, shortTokens } from "./contextMeter.ts";
import type { Source } from "./source.ts";
import { draftOf, extrasOf, forgetSent, rememberDraft, rememberExtras, storeDraft, unsentOf, unsentText } from "./drafts.ts";
import { MAX_IMAGES, room } from "./images.ts";
import { CheckIcon, CloseIcon, CompactIcon, CopyIcon, ForkIcon, InfoIcon, MoreIcon, PanelRightIcon, PaperclipIcon, PlugIcon, QueueIcon, RewindIcon, SendIcon, StopIcon } from "./icons.tsx";
import { Markdown } from "./Markdown.tsx";
import SessionPanel, { showTool, type Tab as PanelTab } from "./SessionPanel.tsx";
import type { SettingsPage } from "./SessionSettings.tsx";
import { REVIEW_PLAN_EVENT } from "./PlanReview.tsx";
import { usePaletteActions } from "./Palette.tsx";
import DictateButton from "./Dictation.tsx";
import { insertDictation } from "./voice.ts";
import type { PaletteItem } from "./palette.ts";
import { itemForSeq } from "./search.ts";
import { around, endFor, shownFrom, startFor } from "./shownRuns.ts";
import { drawOnce, HOLD_PLACE, holdsPlace, READER_PAUSE, readerScrolling, scrollsByKey, scrollsUpByKey, settledPlace } from "./scrollPlace.ts";
import { costText, estimate, formatCost, tallyCalls, type CostTally, type PriceEntry } from "./cost.ts";
import { trustLines, trustStep } from "./trust.ts";
import { locale, t, type PlainKey } from "./i18n.ts";
import { rewindCheck } from "./rewind.ts";
import { tNodes } from "./i18nNodes.tsx";

interface Props {
  session: Session;
  transcript: Transcript;
  // A search hit to scroll to (SES-007); n tells repeated jumps apart.
  focus?: { seq: number; n: number };
  // The price table for cost estimates (PRV-008).
  prices: PriceEntry[];
  // Opens the AFK run's dialog for a project's backlog (WFL-005), for /afk.
  onRunAFK?: (root: string, workflowId: string, fromSession: string) => void;
  // Opens the Workflows settings, where the model sets are (WFL-014).
  onOpenModelSets?: () => void;
  // Opens a Settings page the session's Settings tab links to (GUI-055).
  onOpenSettings?: (page: SettingsPage) => void;
  // Shows a project's AFK run in full (WFL-009).
  onShowRun?: (root: string) => void;
  // Text for the composer, as after a fork (SES-009).
  // Profiles to continue the session with (HRN-012).
  profiles: Profile[];
  onForked: (sessionId: string, text: string) => void;
  provider?: ProviderInfo;
  providers: ProviderInfo[];
  environment?: EnvironmentInfo;
  harness?: HarnessInfo;
  project?: ProjectInfo;
  onProjectsChanged: () => void;
  allowBypass: boolean;
  configVersion: number;
  onError: (err: unknown) => void;
  onDeleted: () => void;
  // Opens the session in a window of its own (GUI-015); absent in that window.
  onOpenWindow?: () => void;
  // Tags on any session, offered when adding one (SES-013).
  knownTags?: string[];
  // Opens the comparison a session belongs to (HRN-016).
  onOpenCompare?: (tag: string) => void;
  // In a workspace of several panes (GUI-017): whether this pane is the
  // active one, which alone takes the keyboard, the palette and the right
  // panel and speaks to screen readers; and how to close the pane.
  active?: boolean;
  onClosePane?: () => void;
  // Starts dragging this session's pane by its header, to swap it with another.
  onPaneDrag?: (e: DragEvent) => void;
  // What the session runs on (GUI-034).
  source: Source;
}

const STOP_LABEL: Partial<Record<string, PlainKey>> = {
  end_turn: "session.stop.endTurn",
  cancelled: "session.stop.cancelled",
  max_tokens: "session.stop.maxTokens",
  max_turns: "session.stop.maxTurns",
  refusal: "session.stop.refusal",
  error: "session.stop.error",
};

// stopLabel says why a turn ended, or the reason as the harness gave it.
function stopLabel(reason: string): string {
  const key = STOP_LABEL[reason];
  return key ? t(key) : reason;
}

// firstLine is a prompt's first line, marked when more follows.
function firstLine(text: string, rest = false): string {
  const at = text.indexOf("\n");
  if (at < 0) return text;
  return `${text.slice(0, at)}${rest && at === 0 ? "" : " "}…`;
}

// The right panel's open state is a per-viewer convenience; storage may be
// unavailable, so every access is guarded. Without a stored choice the panel
// starts open only where it fits beside the conversation.
type KeptPicture = PreparedImage & { id: number };
type ComposerExtras = { attached: ResourceRef[]; pictures: KeptPicture[]; textFiles: TextFile[]; copied: CopiedFile[] };

const PANEL_KEY = "freeloop.panelOpen";
function panelOpenInitially(): boolean {
  let stored: string | null = null;
  try {
    stored = localStorage.getItem(PANEL_KEY);
  } catch {
    // no stored choice
  }
  return stored === null ? window.innerWidth > 1000 : stored === "1";
}

export default function SessionView({ session, transcript, focus, prices, onForked, profiles, provider, providers, environment, harness, project, onProjectsChanged, allowBypass, configVersion, onError, onDeleted, onOpenWindow, knownTags = [], onOpenCompare, active = true, onClosePane, onPaneDrag, source, onRunAFK, onOpenModelSets, onOpenSettings, onShowRun }: Props) {
  // Beside other panes the panel starts closed and only the active pane shows
  // it; the remembered choice is for a session alone in the window.
  const split = !!onClosePane;
  const [panelOpen, setPanelOpen] = useState(() => !split && panelOpenInitially());
  const wasSplit = useRef(split);
  useEffect(() => {
    if (wasSplit.current !== split) setPanelOpen(!split && panelOpenInitially());
    wasSplit.current = split;
  }, [split]);
  // Another pane becoming the active one gives the approval keys another card (GUI-017).
  useEffect(() => {
    if (active) noteApprovalTarget();
  }, [active]);
  const togglePanel = () =>
    setPanelOpen((open) => {
      if (split) return !open;
      try {
        localStorage.setItem(PANEL_KEY, open ? "0" : "1");
      } catch {
        // not remembered
      }
      return !open;
    });
  const layoutBox = useRef<HTMLDivElement>(null);
  const [panelTab, setPanelTab] = useState<PanelTab>("approvals");
  // The commands an untrusted project's hooks would run, shown before the
  // user trusts it (EXT-005).
  // Kept as found and worded at each render, so a change of language shows at once.
  const [trustSettings, setTrustSettings] = useState<Parameters<typeof trustLines>[0] | null>(null);
  const trustLookup = trustSettings && trustLines(trustSettings);
  const trustHooks = trustLookup ?? [];
  const untrusted = !!project && !project.trusted && !project.missing;
  const canBypass = allowBypass && !!project?.trusted;
  // Only an agent with such a mode of its own can approve by itself (SEC-001).
  const offersAuto = !!harness?.modes?.includes("auto");
  const canAuto = offersAuto && !!project?.trusted;
  const modeAllowed = useCallback((m: string) => (m === "bypass" ? canBypass : m === "auto" ? canAuto : true), [canBypass, canAuto]);
  const projectRoot = project?.root;
  useEffect(() => {
    setTrustSettings(null);
    if (!untrusted || !projectRoot) return;
    EngineService.ProjectSettings(projectRoot)
      .then((s) => setTrustSettings(s))
      .catch(() => setTrustSettings(null));
  }, [untrusted, projectRoot]);
  const trustProject = async (ask: boolean) => {
    if (!project) return;
    const step = trustStep(trustLookup, ask);
    if (step === "lookup") {
      // Trusting would run hooks nobody has seen; look again, and let the user
      // read the answer before choosing.
      EngineService.ProjectSettings(project.root)
        .then((s) => {
          const hooks = trustLines(s);
          setTrustSettings(s);
          if (hooks.length > 0) return onError(t("trust.checkFirst", { name: project.name }));
          return EngineService.SetProjectTrust(project.root, true).then(onProjectsChanged);
        })
        .catch((err) => onError(t("trust.unreadable", { name: project.name, error: String(err) })));
      return;
    }
    const list = trustHooks.join("\n");
    if (step === "confirm" && !(await askUser(t("trust.confirm", { name: project.name, list })))) return;
    EngineService.SetProjectTrust(project.root, true).then(onProjectsChanged).catch(onError);
  };
  // Trust is taken back as it is given, by the user: the project's instructions,
  // .freeloop/ settings, hooks and skills stop applying, and trusting again approves
  // its hooks as they are then (SEC-006).
  const distrust = async () => {
    if (!project?.trusted) return;
    if (!(await askUser(t("trust.stopConfirm", { name: project.name })))) return;
    EngineService.SetProjectTrust(project.root, false).then(onProjectsChanged).catch(onError);
  };
  const [renaming, setRenaming] = useState<string | null>(null);
  const [tagging, setTagging] = useState(false);
  const setTags = (tags: string[]) => EngineService.SetTags(session.id, tags).catch(onError);
  // The model switch form (PRV-006).
  const [switching, setSwitching] = useState<{ providerId: string; model: string } | null>(null);
  // Escape takes the field away, and losing focus must not then save what was typed.
  const renameCancelled = useRef(false);
  const rename = () => {
    if (renaming === null || renameCancelled.current) return;
    EngineService.RenameSession(session.id, renaming)
      .then(() => setRenaming(null))
      .catch(onError);
  };
  // Export (SES-008): the path saved to, shown for a moment.
  const [exported, setExported] = useState("");
  const exportAs = (format: "markdown" | "json") =>
    EngineService.ExportSession(session.id, format)
      .then((path) => {
        if (!path) return;
        setExported(path);
        setTimeout(() => setExported(""), 4000);
      })
      .catch(onError);
  // Continue with another profile or harness (HRN-012): a new session that
  // gets a handoff summary.
  const [switchingTo, setSwitchingTo] = useState<string | null>(null);
  const continueWith = (p: Profile) => {
    setSwitchingTo(p.name);
    EngineService.SwitchProfile(session.id, p.id)
      .then((ses) => onForked(ses.id, ""))
      .catch(onError)
      .finally(() => setSwitchingTo(null));
  };
  const otherProfiles = profiles.filter((p) => p.id !== (session.profileId || "default"));
  // A stuck session continues on another profile in one step (HRN-020): the old turn
  // stops, what it waited on ends, and the new session's box holds the last request.
  const handOff = (profileId: string) => {
    setSwitchingTo(profiles.find((p) => p.id === profileId)?.name ?? profileId);
    EngineService.HandOff(session.id, profileId, view.stuck?.reason ?? "")
      .then((r) => onForked(r.session.id, r.continue))
      .catch(onError)
      .finally(() => setSwitchingTo(null));
  };
  const archived = session.status === "archived";
  const archive = () => EngineService.ArchiveSession(session.id, !archived).catch(onError);
  const remove = async () => {
    if (!(await askUser(t("session.deleteConfirm", { title: session.title })))) return;
    EngineService.DeleteSession(session.id).then(onDeleted).catch(onError);
  };
  const demo = isDemo(session);
  const removeDemo = async () => {
    if (!(await askUser(t("session.demo.removeConfirm")))) return;
    EngineService.RemoveDemo(session.id)
      .then(() => {
        onProjectsChanged();
        onDeleted();
      })
      .catch(onError);
  };
  // The view's notices and fallback titles, and the costs below, are written in the
  // language in force, so both follow a change of it (GUI-048).
  const loc = locale();
  // eslint-disable-next-line react-hooks/exhaustive-deps -- the language is a cache key: the words come from t(), which reads it
  const view = useMemo(() => viewOf(transcript), [transcript, loc]);
  // A long session opens at its end, and what came before follows a moment later
  // (issue 046); until then the totals would count only part of it.
  const partial = transcript.firstSeq > 1;
  // Estimated cost of the session and of each turn. A turn's cost is kept with its item,
  // which stays the same object until it changes, and the session's goes on from the calls
  // it counted last time (the calls only grow), so a batch costs what it holds.
  const own = useMemo(() => ({ providerId: session.providerId, model: session.model }), [session.providerId, session.model]);
  // eslint-disable-next-line react-hooks/exhaustive-deps -- the language is a cache key: the words come from t(), which reads it
  const turnCosts = useMemo(() => new WeakMap<Item, string | null>(), [prices, own, loc]);
  const turnCost = (it: Item): string | undefined => {
    if (it.kind !== "turn_end" || it.calls.length === 0) return undefined;
    let text = turnCosts.get(it);
    if (text === undefined) {
      const e = estimate(prices, it.calls, own);
      text = e.unpriced >= it.calls.length ? null : e.unpriced ? t("session.turnCost.unpriced", { cost: formatCost(e.cost) }) : `≈ ${formatCost(e.cost)}`;
      turnCosts.set(it, text);
    }
    return text ?? undefined;
  };
  const tally = useRef<CostTally | null>(null);
  const costs = useMemo(() => {
    tally.current = tallyCalls(tally.current, prices, view.calls, own);
    return { session: { cost: tally.current.cost, unpriced: tally.current.unpriced }, calls: tally.current.counted };
  }, [view.calls, prices, own]);

  // Screen readers hear approvals and turn ends, not every streamed word
  // (NFR-A11Y-002).
  const waitingTools = view.waiting;
  const [announcement, setAnnouncement] = useState("");
  const heard = useRef({ waiting: waitingTools.length, running: view.running });
  const announceChange = useEffectEvent(() => {
    const said = heardChange(heard.current, { waiting: waitingTools, running: view.running, status: view.status });
    if (said) setAnnouncement(said);
    heard.current = { waiting: waitingTools.length, running: view.running };
  });
  useEffect(() => {
    announceChange();
  }, [waitingTools.length, view.running]);
  // Cleared after a moment: the same words again are only heard as a change.
  useEffect(() => {
    if (!announcement) return;
    const timer = setTimeout(() => setAnnouncement(""), 4000);
    return () => clearTimeout(timer);
  }, [announcement]);
  // Kept until sent or deleted, wherever the user goes meanwhile (SES-023).
  const [draft, setDraft] = useState(() => draftOf(session.id));
  const typed = useRef(draft);
  typed.current = draft;
  useEffect(() => {
    rememberDraft(session.id, draft);
    const later = setTimeout(() => storeDraft(session.id, draft, EngineService.RedactText), 400);
    return () => clearTimeout(later);
  }, [session.id, draft]);
  // Leaving before the pause is over still writes it.
  useEffect(() => () => void storeDraft(session.id, typed.current, EngineService.RedactText), [session.id]);
  const [queued, setQueued] = useState(0);
  const mode = view.mode ?? session.mode;
  const approvalWaiting = view.waiting.length > 0;

  // @ mentions (GUI-004): the project's files load when the picker opens and
  // reload when the list is older than ten seconds.
  const input = useRef<HTMLTextAreaElement>(null);
  const [mention, setMention] = useState<Mention | null>(null);
  const [dismissed, setDismissed] = useState<number | null>(null);
  const [pick, setPick] = useState(0);
  const [files, setFiles] = useState<string[] | null>(null);
  const filesAt = useRef(0);
  useEffect(() => {
    setFiles(null);
    filesAt.current = 0;
  }, [session.id]);
  const loadFiles = () => {
    if (Date.now() - filesAt.current < 10_000) return;
    filesAt.current = Date.now();
    EngineService.ProjectFiles(session.id)
      .then((list) => setFiles(list ?? []))
      .catch((err) => {
        setFiles([]);
        onError(err);
      });
  };
  const syncMention = (el: HTMLTextAreaElement) => {
    const m = el.selectionStart === el.selectionEnd ? mentionAt(el.value, el.selectionStart) : null;
    if (m && m.start === dismissed) return setMention(null);
    if (m && (m.start !== mention?.start || m.query !== mention?.query)) setPick(0);
    setMention(m);
    if (m) loadFiles();
  };
  // The session's own files come first (GUI-049): those its tools and messages named,
  // and git's changes, read when the box gets focus so the list does not reorder
  // under the entry picked.
  const workRoot = session.worktree || session.projectRoot;
  const [changed, setChanged] = useState<{ path: string; status: string }[]>([]);
  const changedAt = useRef(0);
  const loadChanged = () => {
    if (Date.now() - changedAt.current < 10_000) return;
    changedAt.current = Date.now();
    EngineService.Changes(session.id)
      .then((c) => setChanged(c.blocked ? [] : (c.files ?? [])))
      .catch(() => setChanged([]));
  };
  const matches = useMemo(() => {
    if (!mention || !files) return [];
    const own = sessionFiles(files, view.touched, workRoot, changed);
    return rankFiles(mention.query, own.files, 8, own.boost);
  }, [mention, files, view.touched, workRoot, changed]);

  // Slash commands (GUI-004): the app's mode commands and the ones the
  // session's harness advertises.
  const [slash, setSlash] = useState<string | null>(null);
  const [slashDismissed, setSlashDismissed] = useState(false);
  // The resources and prompts of the session's MCP servers (MCP-007), read
  // when the session opens and again when a picker opens, since servers
  // start in the background.
  const [mcp, setMcp] = useState<SessionMCPContext | null>(null);
  const refreshMcp = () =>
    EngineService.SessionMCP(session.id)
      .then(setMcp)
      .catch(() => setMcp(null));
  const refreshMcpNow = useEffectEvent(refreshMcp);
  useEffect(() => {
    refreshMcpNow();
  }, [session.id, view.running]);
  const slashClosed = slash === null;
  useEffect(() => {
    if (!slashClosed) refreshMcpNow();
  }, [slashClosed]);
  // Workflows (WFL-002): the session's workflow's stages are slash commands.
  const [workflows, setWorkflows] = useState<WorkflowInfo[]>([]);
  const loadWorkflows = () =>
    EngineService.Workflows()
      .then((list) => setWorkflows(list ?? []))
      .catch(onError);
  const loadWorkflowsNow = useEffectEvent(loadWorkflows);
  useEffect(() => {
    loadWorkflowsNow();
  }, [session.id]);
  const workflow = workflows.find((w) => w.id === session.workflow);
  const setWorkflow = (id: string) => EngineService.SetWorkflow(session.id, id).catch(onError);
  // The project's AFK run, for the stage strip's AFK stage (WFL-008).
  const [afkRun, setAfkRun] = useState<AFKRun | null>(null);
  const workflowId = workflow?.id;
  useEffect(() => {
    if (!workflowId) return setAfkRun(null);
    const load = () =>
      EngineService.Backlog(session.projectRoot, workflowId)
        .then((b) => setAfkRun(b.run ?? null))
        .catch(() => setAfkRun(null));
    load();
    const timer = setInterval(load, 10000);
    return () => clearInterval(timer);
  }, [workflowId, session.projectRoot, view.running]);
  const commands = useMemo<SlashCommand[]>(
    () => [
      ...modeCommands().filter((c) => modeAllowed(c.mode ?? "")),
      ...stageCommands(workflow),
      // The agent's own command for a stage's skill would duplicate the stage (WFL-008).
      ...withoutStageSkills(view.commands, workflow).map((c) => ({ name: c.name, description: c.description, hint: c.input?.hint || undefined })),
      ...(mcp?.prompts ?? []).map((p) => ({
        name: p.command,
        description: p.description || p.title || t("session.promptFrom", { server: p.server }),
        prompt: { server: p.server, name: p.name, arguments: p.arguments ?? [] },
      })),
    ],
    // eslint-disable-next-line react-hooks/exhaustive-deps -- the language is a cache key: the words come from t(), which reads it
    [view.commands, modeAllowed, mcp, workflow, loc],
  );
  // Resources attached to the next message, and the open prompt form.
  const keptExtras = extrasOf<ComposerExtras>(session.id);
  const [attached, setAttached] = useState<ResourceRef[]>(keptExtras?.attached ?? []);
  // Pictures for the next message (SES-015), already scaled down.
  const [pictures, setPictures] = useState<KeptPicture[]>(keptExtras?.pictures ?? []);
  const [dragging, setDragging] = useState(false);
  const addPictures = (files: File[]) => {
    const take = files.filter((f) => f.type.startsWith("image/")).slice(0, room(pictures.length, files.length));
    if (files.some((f) => f.type.startsWith("image/")) && take.length === 0) onError(new Error(t("attach.tooManyPictures", { max: MAX_IMAGES })));
    for (const f of take) {
      prepareImage(f)
        .then((p) => setPictures((list) => (list.length >= MAX_IMAGES ? (URL.revokeObjectURL(p.url), list) : [...list, { ...p, id: ++pictureCount }])))
        .catch(onError);
    }
  };
  const dropPicture = (id: number) =>
    setPictures((list) => {
      list.filter((p) => p.id === id).forEach((p) => URL.revokeObjectURL(p.url));
      return list.filter((p) => p.id !== id);
    });
  // Text files for the next message (SES-019), and files the engine copied into the
  // project, which go as their paths.
  const [textFiles, setTextFiles] = useState<TextFile[]>(keptExtras?.textFiles ?? []);
  const [copied, setCopied] = useState<CopiedFile[]>(keptExtras?.copied ?? []);
  useEffect(() => rememberExtras(session.id, { attached, pictures, textFiles, copied } satisfies ComposerExtras), [session.id, attached, pictures, textFiles, copied]);
  const addFiles = (files: File[]) => {
    addPictures(files.filter((f) => isPicture(f.type)));
    for (const f of files.filter((f) => !isPicture(f.type))) {
      f.arrayBuffer()
        .then((b) => {
          const bytes = new Uint8Array(b);
          setTextFiles((list) => {
            const r = addText(list, f.name, bytes, copied.length);
            if (r.error) onError(new Error(r.error));
            return r.list;
          });
        })
        .catch(onError);
    }
  };
  // Files by their paths, dropped on the pane or chosen with Attach: the engine says
  // what each is, and copies one too large or not text into the project.
  const [copying, setCopying] = useState(0);
  const attachPaths = (paths: string[]) => {
    if (paths.length === 0) return;
    setCopying((n) => n + paths.length);
    EngineService.AttachFiles(session.id, paths)
      .then((list) => {
        for (const a of list ?? []) {
          if (a.error) onError(new Error(a.error));
          else if (a.kind === "picture") {
            const bytes = Uint8Array.from(atob(a.data), (c) => c.charCodeAt(0));
            addPictures([new File([bytes], a.name, { type: a.type })]);
          } else if (a.kind === "text") {
            const bytes = new TextEncoder().encode(a.text);
            setTextFiles((list) => {
              const r = addText(list, a.name, bytes, copied.length);
              if (r.error) onError(new Error(r.error));
              return r.list;
            });
          } else if (a.kind === "copied") {
            setCopied((list) => {
              const r = addCopied(list, textFiles, { name: a.name, path: a.path, bytes: a.bytes });
              if (r.error) onError(new Error(r.error));
              return r.list;
            });
          }
        }
      })
      .catch(onError)
      .finally(() => setCopying((n) => Math.max(0, n - paths.length)));
  };
  // Only the main window takes drops by their paths; a session's own window has the
  // page's, and leaves the event, sent to every window, to the main one.
  const takeDrop = useEffectEvent((d: Dropped) => !windowSession(window.location.search) && droppedHere(d, session.id) && attachPaths(d.files ?? []));
  useEffect(() => Events.On(FILES_DROPPED_EVENT_NAME, ({ data }) => takeDrop(data as Dropped)), []);
  const chooseFiles = () =>
    EngineService.ChooseAttachments()
      .then((paths) => attachPaths(paths ?? []))
      .catch(onError);
  const [attaching, setAttaching] = useState<string | null>(null);
  const [promptForm, setPromptForm] = useState<{ command: SlashCommand; values: Record<string, string> } | null>(null);
  // clearSent empties the box of the text a message took, once the engine has it, and
  // keeps what was typed since. Here as well as in the view: the view may be gone by then.
  const clearSent = (text: string) => {
    forgetSent(session.id, { text }, EngineService.RedactText);
    setDraft((now) => unsentText(now, text));
  };
  const runPrompt = (c: SlashCommand, values: Record<string, string>) => {
    if (!c.prompt) return;
    holdBottom.current = false;
    const sent = draft;
    EngineService.RunMCPPrompt(session.id, c.prompt.server, c.prompt.name, values)
      .then((r) => {
        setPromptForm(null);
        clearSent(sent);
        if (r.queued) setQueued((n) => n + 1);
      })
      .catch(onError);
  };
  const slashMatches = useMemo(() => (slash === null ? [] : matchCommands(slash, commands)), [slash, commands]);
  // Earlier prompts (GUI-049): the grey rest of one the text starts, ↑ to recall them,
  // and a search from the palette. Only this project's are suggested and recalled.
  const pastPrompts = useSyncExternalStore(subscribeHistory, historyEntries);
  const [historyOpen, setHistoryOpen] = useState(false);
  const historyMatches = useMemo(() => (historyOpen ? searchPrompts(draft, pastPrompts, session.projectRoot) : []), [historyOpen, draft, pastPrompts, session.projectRoot]);
  // The focus stays in the message box while a picker is open, so the entry
  // that lights up is announced.
  const pickerNames = historyOpen
    ? historyMatches.map((x) => firstLine(x.text))
    : slash !== null && slashMatches.length > 0
      ? slashMatches.map((c) => c.name)
      : mention
        ? matches.map((f) => f.slice(nameStart(f)))
        : [];
  const pickerOptions = pickerNames.length;
  const pickedName = pickerNames[pick] ?? "";
  useEffect(() => {
    if (pickedName) setAnnouncement(pickLabel(pickedName, pick, pickerOptions));
  }, [pickedName, pick, pickerOptions]);
  // The grey text follows one line, with the caret at its end, in the box being
  // typed in, and gives way to any picker and to an input method composing.
  const [typing, setTyping] = useState(false);
  const [composing, setComposing] = useState(false);
  const [caretAtEnd, setCaretAtEnd] = useState(true);
  const [oneLine, setOneLine] = useState(true);
  // Escape hides a suggestion until the text changes.
  const [hiddenFor, setHiddenFor] = useState<string | null>(null);
  // What ↑ steps through, and what was in the box before.
  const recall = useRef<{ list: string[]; index: number; before: string } | null>(null);
  const recalling = !!recall.current && recall.current.list[recall.current.index] === draft;
  const ghostRoom = typing && active && caretAtEnd && oneLine && !composing && !historyOpen && pickerOptions === 0 && !mention && !rightToLeft(draft);
  const hint = ghostRoom ? commandHint(draft, commands) : "";
  const rest = ghostRoom && !hint && !recalling && hiddenFor !== draft ? suggestion(draft, pastPrompts, session.projectRoot) : "";
  // Said once as one appears, not again at every key that keeps it.
  const ghostSaid = useRef(false);
  const sayGhost = useEffectEvent(() => {
    if (rest && !ghostSaid.current) setAnnouncement(t("composer.suggestion", { text: draft + rest }));
    ghostSaid.current = !!rest;
  });
  useEffect(() => {
    sayGhost();
  }, [rest]);
  const syncCaret = (el: HTMLTextAreaElement) => setCaretAtEnd(el.selectionStart === el.selectionEnd && el.selectionEnd === el.value.length);
  // putText replaces the text and puts the caret at its end.
  const putText = (text: string) => {
    setDraft(text);
    setCaretAtEnd(true);
    requestAnimationFrame(() => {
      input.current?.focus();
      input.current?.setSelectionRange(text.length, text.length);
    });
  };
  // dictated puts what voice input heard at the caret, in place of a selection
  // (GUI-050). The box has the caret even when the click on the mic took the focus.
  const dictated = (said: string) => {
    const el = input.current;
    const value = el?.value ?? draft;
    const { text, caret } = insertDictation(value, el?.selectionStart ?? value.length, el?.selectionEnd ?? value.length, said);
    setDraft(text);
    recall.current = null;
    setCaretAtEnd(caret === text.length);
    requestAnimationFrame(() => {
      input.current?.focus();
      input.current?.setSelectionRange(caret, caret);
    });
  };
  const stepRecall = (index: number) => {
    const r = recall.current;
    if (!r) return;
    r.index = index;
    putText(r.list[index]);
    setAnnouncement(t("composer.history.recalled", { n: index + 1, total: r.list.length }));
  };
  const openHistory = () => {
    setHistoryOpen(true);
    setPick(0);
    // Now, and once more on the next frame in case drawing the list moved it; a window
    // behind others gets no frames.
    input.current?.focus();
    requestAnimationFrame(() => input.current?.focus());
  };
  const chooseHistory = (x: PastPrompt) => {
    setHistoryOpen(false);
    recall.current = null;
    putText(x.text);
  };
  const syncSlash = (el: HTMLTextAreaElement) => {
    const q = el.selectionStart === el.selectionEnd ? slashQuery(el.value, el.selectionStart) : null;
    if (q === null) setSlashDismissed(false);
    if (q !== slash) setPick(0);
    setSlash(slashDismissed && q !== null ? null : q);
  };
  const chooseCommand = (c: SlashCommand) => {
    setSlash(null);
    if (c.mode) {
      setDraft("");
      setMode(c.mode);
      return;
    }
    if (c.prompt) {
      if (c.prompt.arguments.length > 0) setPromptForm({ command: c, values: {} });
      else runPrompt(c, {});
      return;
    }
    putText(`/${c.name} `);
  };
  const choose = (path: string) => {
    const el = input.current;
    if (!el || !mention) return;
    const r = insertMention(draft, mention, el.selectionStart, path);
    setDraft(r.text);
    setMention(null);
    requestAnimationFrame(() => {
      el.focus();
      el.setSelectionRange(r.caret, r.caret);
    });
  };

  // Follow the conversation as it grows, unless the reader scrolled up or a search
  // hit is shown.
  const holdBottom = useRef(false);
  const conversation = useRef<HTMLDivElement>(null);
  const lastTop = useRef(0);
  // When the reader last touched the conversation and last moved up, and whether they
  // still are: new content waits while they do.
  const lastInput = useRef(0);
  const lastUp = useRef(-Infinity);
  const pointerDown = useRef(false);
  const settle = useRef<ReturnType<typeof setTimeout> | null>(null);
  const toTheEnd = (el: HTMLElement) => el.scrollHeight - el.scrollTop - el.clientHeight;
  const followEnd = () => {
    const el = conversation.current;
    if (!el || holdBottom.current || pointerDown.current || performance.now() - lastUp.current < READER_PAUSE) return;
    el.scrollTop = el.scrollHeight;
  };
  const readerInput = () => {
    lastInput.current = performance.now();
  };
  // The reader moved up, or may have: their input can scroll something else or nothing,
  // so where the view ends up decides.
  const readerMovedUp = () => {
    readerInput();
    lastUp.current = performance.now();
    if (settle.current) clearTimeout(settle.current);
    settle.current = setTimeout(() => {
      const el = conversation.current;
      if (!el) return;
      holdBottom.current = settledPlace(holdBottom.current, toTheEnd(el));
      followEnd();
    }, READER_PAUSE);
  };
  // Before the frame is drawn, so the view never shows itself away from the end.
  useLayoutEffect(followEnd, [view]);
  // The conversation changes size without any event too: the composer grows, a pane
  // becomes active and shows its controls, a hidden tab comes back. So do its items: one
  // has a placeholder height until first drawn, and a picture or a card can grow later.
  useEffect(() => {
    const el = conversation.current;
    if (!el) return;
    const resized = new ResizeObserver(followEnd);
    resized.observe(el);
    for (const item of el.children) resized.observe(item, { box: "border-box" });
    const items = new MutationObserver((changes) => {
      for (const c of changes) {
        c.addedNodes.forEach((n) => n instanceof Element && resized.observe(n, { box: "border-box" }));
        c.removedNodes.forEach((n) => n instanceof Element && resized.unobserve(n));
      }
    });
    items.observe(el, { childList: true });
    const hold = () => {
      holdBottom.current = true;
    };
    el.addEventListener(HOLD_PLACE, hold);
    const released = () => {
      pointerDown.current = false;
    };
    // WebKit may not report the release of a scroll bar.
    const moved = (e: PointerEvent) => {
      if (e.buttons === 0) pointerDown.current = false;
    };
    window.addEventListener("pointerup", released);
    window.addEventListener("pointercancel", released);
    window.addEventListener("pointermove", moved);
    return () => {
      resized.disconnect();
      items.disconnect();
      el.removeEventListener(HOLD_PLACE, hold);
      if (settle.current) clearTimeout(settle.current);
      window.removeEventListener("pointerup", released);
      window.removeEventListener("pointercancel", released);
      window.removeEventListener("pointermove", moved);
    };
  }, []);
  useEffect(() => (conversation.current ? drawOnce(conversation.current) : undefined), []);

  // The conversation draws its last items, and earlier ones as the reader nears the top
  // (shownRuns.ts, issue 046). from is the key of the first item drawn, kept once there,
  // so what arrives before or after it moves nothing on screen.
  const [from, setFrom] = useState<string | null>(null);
  const start = shownFrom(view.runs, from);
  // After a jump far back, until is the key of the first item not drawn, and later ones
  // are drawn as the reader nears the bottom; null draws to the end and follows it.
  const [until, setUntil] = useState<string | null>(null);
  const end = until === null ? view.runs.length : Math.max(shownFrom(view.runs, until), start + 1);
  const drawnRuns = start > 0 || end < view.runs.length ? view.runs.slice(start, end) : view.runs;
  const firstDrawn = view.runs[start]?.items[0]?.key ?? null;
  useEffect(() => {
    if (firstDrawn !== null && firstDrawn !== from) setFrom(firstDrawn);
  }, [firstDrawn, from]);
  // The app check reads when the conversation was first drawn, through the probe App.tsx
  // describes: a layout effect runs where timers in a window behind others wait a second.
  useLayoutEffect(() => {
    const probe = (window as unknown as { __freeloopCount?: { drawn?: number } }).__freeloopCount;
    if (probe && probe.drawn === undefined && drawnRuns.length > 0) probe.drawn = performance.now();
  });
  // Earlier items are drawn with the place kept: what was drawn first stays where it was
  // on screen, whatever else changes in the same moment (a jump also draws later items).
  const keepPlace = useRef<{ el: Element; top: number } | null>(null);
  const drawEarlier = () => {
    const box = conversation.current;
    if (!box || start === 0 || keepPlace.current !== null) return;
    const first = [...box.children].find((c) => c.matches("[data-item], details.tool-run"));
    keepPlace.current = first ? { el: first, top: first.getBoundingClientRect().top } : null;
    setFrom(view.runs[startFor(view.runs, start)].items[0].key);
  };
  const drawLater = () => {
    if (until === null) return;
    const next = endFor(view.runs, end);
    setUntil(next >= view.runs.length ? null : view.runs[next].items[0].key);
  };
  // Back to the end, which the view follows again.
  const drawTheEnd = () => {
    holdBottom.current = false;
    setUntil(null);
    setFrom(null);
  };
  useLayoutEffect(() => {
    const box = conversation.current;
    const kept = keepPlace.current;
    if (!box || !kept) return;
    keepPlace.current = null;
    if (kept.el.isConnected) box.scrollTop += kept.el.getBoundingClientRect().top - kept.top;
  }, [from]);
  // What is drawn fills two screens at least, so there is something to scroll up into.
  const fillEarlier = useEffectEvent(() => {
    const el = conversation.current;
    if (el && start > 0 && el.scrollHeight < 2 * el.clientHeight) drawEarlier();
  });
  useEffect(() => {
    fillEarlier();
  }, [start, view.runs]);

  // Scroll to a search hit once its item is there and mark it for a moment.
  const [focused, setFocused] = useState<string | null>(null);
  const shown = useRef(0);
  // A search hit from outside, or a link in the panel.
  const aims = useRef(0);
  const [aim, setAim] = useState<{ seq: number; n: number } | null>(null);
  useEffect(() => {
    if (focus) setAim({ seq: focus.seq, n: ++aims.current });
  }, [focus]);
  useEffect(() => {
    if (!aim || shown.current === aim.n) return;
    const key = itemForSeq(view.items, aim.seq);
    if (!key) return;
    // An item not drawn is drawn first, with what is around it; this runs again once it is.
    const at = shownFrom(view.runs, key);
    if (at < start || at >= end) {
      const near = around(view.runs, at);
      setFrom(view.runs[near.start].items[0].key);
      setUntil(near.end >= view.runs.length ? null : view.runs[near.end].items[0].key);
      return;
    }
    const el = layoutBox.current?.querySelector<HTMLElement>(`[data-item="${key}"]`);
    if (!el) return;
    shown.current = aim.n;
    holdBottom.current = true;
    setFocused(key);
    const timer = setTimeout(() => setFocused(null), 2500);
    return () => clearTimeout(timer);
  }, [aim, view.items, view.runs, start, end]);
  // The hit is scrolled to once it is drawn as found: in a run of tool calls, that is what
  // opens the run, and before it the item has no place on the page to scroll to.
  useLayoutEffect(() => {
    if (!focused) return;
    const el = layoutBox.current?.querySelector<HTMLElement>(`[data-item="${focused}"]`);
    if (!el) return;
    el.scrollIntoView({ block: "center" });
    // Items above have estimated heights until drawn; scroll again once they settle.
    const again = setTimeout(() => el.scrollIntoView({ block: "center" }), 80);
    return () => clearTimeout(again);
  }, [focused]);

  useEffect(() => {
    if (!view.running) setQueued(0);
  }, [view.running]);

  const [accepting, setAccepting] = useState(false);
  // runStage has the engine run a stage of the session's workflow; typed, what was
  // typed leaves the box once accepted.
  // A stage the workflow's model set could not start, and why (WFL-014).
  const [blocked, setBlocked] = useState<{ command: string; text: string; typed: string | null; why: string } | null>(null);
  const runStage = (command: string, text: string, typed: string | null, onCurrent = false) => {
    holdBottom.current = false;
    setAccepting(true);
    const run = onCurrent ? EngineService.RunStageOnCurrent : EngineService.RunStage;
    run(session.id, command, text)
      .then((res) => {
        if (res.blocked) {
          setBlocked({ command, text, typed, why: res.blocked });
          return;
        }
        setBlocked(null);
        if (typed !== null) clearSent(typed);
      })
      .catch(onError)
      .finally(() => setAccepting(false));
  };
  // The stage strip's Next button (WFL-008): a stage that needs to know what it is
  // about waits in the composer for it; an AFK run opens its dialog; any other runs.
  const nextStage = (stage: { command: string; kind?: string; needsInput?: boolean }) => {
    if (!workflow) return;
    if (stage.kind === "afk") return onRunAFK?.(session.projectRoot, workflow.id, session.id);
    if (stage.needsInput) {
      setDraft(`/${stage.command} `);
      requestAnimationFrame(() => {
        const el = input.current;
        if (!el) return;
        el.focus();
        el.setSelectionRange(el.value.length, el.value.length);
      });
      return;
    }
    runStage(stage.command, "", null);
  };
  const send = () => {
    const text = draft.trim();
    if ((!text && pictures.length === 0 && textFiles.length === 0 && copied.length === 0) || accepting) return;
    const m = modeCommand(text);
    if (m && modeAllowed(m)) {
      setDraft("");
      setMode(m);
      return;
    }
    // What was typed, before it branches into a stage, a prompt or a message (GUI-049).
    rememberPrompt({ text, sessionId: session.id, projectRoot: session.projectRoot }, EngineService.RedactText);
    recall.current = null;
    // A workflow's stage goes to the engine, with what follows its command.
    const call = stageCall(text, workflow);
    // An AFK run starts from its dialog, which shows what it will do first.
    if (call && workflow && (workflow.stages ?? []).find((s) => s.command === call.command)?.kind === "afk") {
      setDraft("");
      onRunAFK?.(session.projectRoot, workflow.id, session.id);
      return;
    }
    if (call) {
      runStage(call.command, call.input, draft);
      return;
    }
    // A message that is just an MCP prompt's command runs the prompt.
    const prompt = commands.find((c) => c.prompt && text === `/${c.name}`);
    if (prompt) {
      chooseCommand(prompt);
      return;
    }
    holdBottom.current = false;
    const sent = { attached, pictures, textFiles, copied } satisfies ComposerExtras;
    const typedText = draft;
    const images = pictures.map((p) => ({ mediaType: p.mediaType, data: p.data }));
    // Until the engine takes the message, which waits for an agent to
    // start (the first start may download it), the composer says so and
    // takes no second one. What is typed or attached meanwhile stays.
    setAccepting(true);
    const copies = copied.map((c) => ({ name: c.name, path: c.path }));
    (attached.length > 0 || images.length > 0 || textFiles.length > 0 || copies.length > 0
      ? EngineService.PromptWith(session.id, { text, resources: attached, images, files: textFiles, copied: copies })
      : EngineService.Prompt(session.id, text)
    )
      .then((r) => {
        forgetSent(session.id, { text: typedText, extras: sent }, EngineService.RedactText);
        setDraft((now) => unsentText(now, typedText));
        setAttached((list) => unsentOf(list, sent.attached));
        setTextFiles((list) => unsentOf(list, sent.textFiles));
        setCopied((list) => unsentOf(list, sent.copied));
        sent.pictures.forEach((p) => URL.revokeObjectURL(p.url));
        setPictures((list) => unsentOf(list, sent.pictures));
        if (r.queued) setQueued((n) => n + 1);
      })
      .catch(onError)
      .finally(() => setAccepting(false));
  };

  const compactNow = () => {
    holdBottom.current = false;
    setAccepting(true);
    EngineService.Prompt(session.id, "/compact")
      .catch(onError)
      .finally(() => setAccepting(false));
  };

  const onKeyDown = (e: KeyboardEvent<HTMLTextAreaElement>) => {
    if (e.nativeEvent.isComposing) return;
    // Tab takes what the box offers, and moves the focus on only when it offers
    // nothing (tabAction).
    if (e.key === "Tab" && !e.altKey && !e.ctrlKey && !e.metaKey) {
      const action = tabAction({
        shift: e.shiftKey,
        history: historyOpen ? historyMatches.length : null,
        commands: slash !== null ? slashMatches.length : 0,
        mention: mention ? (files === null ? "loading" : matches.length) : null,
        rest,
      });
      if (action !== "move") e.preventDefault();
      if (action === "history") chooseHistory(historyMatches[Math.min(pick, historyMatches.length - 1)]);
      else if (action === "command") chooseCommand(slashMatches[Math.min(pick, slashMatches.length - 1)]);
      else if (action === "mention") choose(matches[Math.min(pick, matches.length - 1)]);
      else if (action === "suggestion") putText(draft + rest);
      return;
    }
    if (historyOpen) {
      const n = historyMatches.length;
      if ((e.key === "ArrowDown" || e.key === "ArrowUp") && n > 0) {
        e.preventDefault();
        setPick((p) => (p + (e.key === "ArrowDown" ? 1 : n - 1)) % n);
        return;
      }
      // Enter puts the prompt in the box, to read or change before it is sent.
      if (e.key === "Enter" && !primaryKey(e) && !e.shiftKey) {
        e.preventDefault();
        if (n > 0) chooseHistory(historyMatches[Math.min(pick, n - 1)]);
        return;
      }
      if (e.key === "Escape") {
        e.preventDefault();
        setHistoryOpen(false);
        return;
      }
    }
    if (slash !== null && slashMatches.length > 0) {
      const n = slashMatches.length;
      if (e.key === "ArrowDown" || e.key === "ArrowUp") {
        e.preventDefault();
        setPick((p) => (p + (e.key === "ArrowDown" ? 1 : n - 1)) % n);
        return;
      }
      if (e.key === "Enter" && !primaryKey(e) && !e.shiftKey) {
        e.preventDefault();
        chooseCommand(slashMatches[Math.min(pick, n - 1)]);
        return;
      }
      if (e.key === "Escape") {
        e.preventDefault();
        setSlashDismissed(true);
        setSlash(null);
        return;
      }
    }
    if (mention && matches.length > 0) {
      const n = matches.length;
      if (e.key === "ArrowDown" || e.key === "ArrowUp") {
        e.preventDefault();
        setPick((p) => (p + (e.key === "ArrowDown" ? 1 : n - 1)) % n);
        return;
      }
      if (e.key === "Enter" && !primaryKey(e)) {
        e.preventDefault();
        choose(matches[Math.min(pick, n - 1)]);
        return;
      }
    }
    if (mention && e.key === "Escape") {
      e.preventDefault();
      setDismissed(mention.start);
      setMention(null);
      return;
    }
    const plain = !e.altKey && !e.ctrlKey && !e.metaKey && !e.shiftKey;
    // The grey rest of an earlier prompt: → or End takes it all, as Tab does above, ⌥→
    // (Ctrl+→ outside a Mac) its next word, Escape hides it.
    if (rest) {
      if (plain && (e.key === "ArrowRight" || e.key === "End")) {
        e.preventDefault();
        putText(draft + rest);
        return;
      }
      if (e.key === "ArrowRight" && !e.shiftKey && !e.metaKey && (isMac ? e.altKey && !e.ctrlKey : e.ctrlKey && !e.altKey)) {
        e.preventDefault();
        putText(draft + nextWord(rest));
        return;
      }
      if (plain && e.key === "Escape") {
        e.preventDefault();
        setHiddenFor(draft);
        return;
      }
    }
    // ↑ in an empty box, or after one line of text, recalls this project's earlier
    // prompts (those starting with the text); ↑ and ↓ move between a recalled prompt's
    // lines before they move between prompts, and ↓ past the newest gives back what
    // was there.
    if (plain && (e.key === "ArrowUp" || e.key === "ArrowDown")) {
      const el = e.currentTarget;
      const r = recall.current;
      if (r && r.list[r.index] === draft) {
        if (e.key === "ArrowUp" && onFirstLine(draft, el.selectionStart)) {
          if (r.index + 1 < r.list.length) {
            e.preventDefault();
            stepRecall(r.index + 1);
          }
          return;
        }
        if (e.key === "ArrowDown" && onLastLine(draft, el.selectionEnd)) {
          e.preventDefault();
          if (r.index > 0) stepRecall(r.index - 1);
          else {
            recall.current = null;
            putText(r.before);
          }
          return;
        }
      } else if (e.key === "ArrowUp" && el.selectionStart === el.selectionEnd && (draft === "" || (!draft.includes("\n") && el.selectionEnd === draft.length))) {
        const list = recallList(pastPrompts, session.projectRoot, draft);
        if (list.length > 0) {
          e.preventDefault();
          recall.current = { list, index: 0, before: draft };
          stepRecall(0);
          return;
        }
      }
    }
    // ⌘↩ (Ctrl+Enter outside a Mac) answers a waiting approval (see shortcuts.ts)
    // instead of sending.
    if (primaryKey(e) && approvalWaiting) return;
    if (e.key === "Enter" && !e.shiftKey) {
      e.preventDefault();
      send();
    }
  };

  const setMode = (m: string) => EngineService.SetMode(session.id, m).catch(onError);
  // Token optimizers (HRN-019). They are looked for again whenever the list is
  // opened, so one installed a moment ago shows up.
  const [optimizers, setOptimizers] = useState<OptimizerInfo[]>([]);
  const loadOptimizers = () =>
    EngineService.Optimizers(session.id)
      .then((list) => setOptimizers(list ?? []))
      .catch(onError);
  const loadOptimizersNow = useEffectEvent(loadOptimizers);
  useEffect(() => {
    loadOptimizersNow();
  }, [session.id]);
  // One that cannot be used yet says why here, with a way to install it.
  const [optimizerHelp, setOptimizerHelp] = useState<OptimizerInfo | null>(null);
  const optimizerWarning = optimizers.find((o) => o.warning)?.warning;
  const [warningDismissed, setWarningDismissed] = useState(false);
  const setOptimizer = (id: string) => {
    const chosen = optimizers.find((o) => o.id === id);
    if (chosen && !chosen.available) return setOptimizerHelp(chosen);
    setOptimizerHelp(null);
    EngineService.SetOptimizer(session.id, id).catch(onError);
  };
  // One click: fetch it, then turn it on for this session.
  const [installing, setInstalling] = useState(false);
  const install = (o: OptimizerInfo) => {
    setInstalling(true);
    EngineService.InstallOptimizer(o.id)
      .then(() => EngineService.SetOptimizer(session.id, o.id))
      .then(() => {
        setOptimizerHelp(null);
        return loadOptimizers();
      })
      .catch(onError)
      .finally(() => setInstalling(false));
  };
  const typeInstall = (o: OptimizerInfo) =>
    EngineService.TypeOptimizerInstall(session.id, o.id)
      .then(() => {
        setOptimizerHelp(null);
        setTerminalNonce((n) => n + 1);
        showPanel("terminal");
      })
      .catch(onError);
  // The rewound message comes back to the composer for editing (SES-014).
  const fork = (seq: number) =>
    EngineService.ForkSession(session.id, seq)
      .then((r) => onForked(r.session.id, r.text))
      .catch(onError);
  // A checkpoint holds the whole folder: what a rewind would take from the other
  // sessions working in it is said first (issue 071). The engine refuses beside a
  // running turn whatever this finds.
  const rewind = async (seq: number, text: string) => {
    const check = rewindCheck(await EngineService.RewindPreview(session.id, seq).catch(() => null));
    if (check.refuse) return onError(check.refuse);
    if (check.ask && !(await askUser(check.ask))) return;
    return EngineService.Rewind(session.id, seq)
      .then(() => {
        setDraft(text);
        input.current?.focus();
      })
      .catch(onError);
  };
  // What an item calls is the same functions from one render to the next, each going to
  // the latest, so ItemView can compare them and still skip an item that did not change.
  // The agent's own command to sign in, in a terminal tab (HRN-022).
  const signIn = () =>
    EngineService.SignInAgent(session.id)
      .then(() => {
        setTerminalNonce((n) => n + 1);
        showPanel("terminal");
      })
      .catch(onError);
  const latestActions = useRef({ onError, rewind, fork, signIn });
  useLayoutEffect(() => {
    latestActions.current = { onError, rewind, fork, signIn };
  });
  const itemActions = useMemo(
    () => ({
      onError: (err: unknown) => latestActions.current.onError(err),
      onRewind: (seq: number, text: string) => void latestActions.current.rewind(seq, text),
      onFork: (seq: number) => void latestActions.current.fork(seq),
      onSignIn: () => void latestActions.current.signIn(),
    }),
    [],
  );
  // The box is one line until there is more to show; a hidden pane has no height to read.
  useLayoutEffect(() => {
    const el = input.current;
    if (!el) return;
    el.style.height = "auto";
    if (el.scrollHeight > 0) el.style.height = `${el.scrollHeight}px`;
    // Whether it is one line high, for the grey suggestion, which follows one line only.
    const cs = getComputedStyle(el);
    const line = parseFloat(cs.lineHeight) + parseFloat(cs.paddingTop) + parseFloat(cs.paddingBottom);
    setOneLine(!draft.includes("\n") && (Number.isNaN(line) || el.scrollHeight <= line + 2));
  }, [draft, active, panelOpen]);

  // The folders a command's leading `cd` adds nothing for (quietCommand).
  const roots = useMemo(() => [session.projectRoot, session.worktree].filter(Boolean) as string[], [session.projectRoot, session.worktree]);
  const costLabel = partial ? t("session.earlier.counting") : costText(costs.session, costs.calls, view.measured);

  // Everything this view shows a control for, for the palette (GUI-014).
  const showPanel = (tab: PanelTab) => {
    setPanelTab(tab);
    if (!panelOpen) togglePanel();
  };
  // A plan's card opens the Plan tab (GUI-043).
  const reviewPlan = useEffectEvent(() => showPanel("plan"));
  useEffect(() => {
    const el = layoutBox.current;
    if (!el) return;
    const review = () => reviewPlan();
    el.addEventListener(REVIEW_PLAN_EVENT, review);
    return () => el.removeEventListener(REVIEW_PLAN_EVENT, review);
  }, []);
  const showRules = () => {
    showPanel("approvals");
    requestAnimationFrame(() => requestAnimationFrame(() => document.querySelector(`[data-rules="${session.id}"]`)?.scrollIntoView({ block: "start" })));
  };
  const openFolder = () => EngineService.OpenProjectFolder(session.id).catch(onError);
  // The project's run command for a worktree session (SES-016).
  const [runCommand, setRunCommand] = useState("");
  const [terminalNonce, setTerminalNonce] = useState(0);
  useEffect(() => {
    setRunCommand("");
    if (!session.worktree || !session.projectId) return;
    EngineService.ProjectScripts(session.projectId)
      .then((s) => setRunCommand(s.effective.run ?? ""))
      .catch(() => {});
  }, [session.id, session.worktree, session.projectId, configVersion]);
  const runApp = () =>
    EngineService.RunWorktreeScript(session.id)
      .then(() => {
        setTerminalNonce((n) => n + 1);
        showPanel("terminal");
      })
      .catch(onError);
  const rewindable = view.rewindable;
  const act = (id: string, title: string, run: () => void, extra: Partial<PaletteItem> = {}): PaletteItem => ({
    id: `session:${session.id}:${id}`,
    title,
    group: "This session",
    run,
    ...extra,
  });
  const decideFirst = (tool: Item, kind: "allow_once" | "reject") => {
    // A form is sent from its card, with its answers.
    if (tool.kind !== "tool" || !tool.permission || (tool.permission.form && kind !== "reject")) return;
    const opt = tool.permission.options.find((o) => (kind === "reject" ? o.kind.startsWith("reject") : o.kind === kind));
    if (opt) EngineService.Decide({ requestId: tool.permission.requestId, optionId: opt.optionId, reason: "", scope: "session" }).catch(onError);
  };
  usePaletteActions(!active ? [] : [
    ...waitingTools.flatMap((tool) =>
      tool.kind !== "tool"
        ? []
        : [
            act(`allow:${tool.toolCallId}`, t("session.palette.allowOnce", { title: tool.title }), () => decideFirst(tool, "allow_once"), { group: "Approval", keywords: "approve yes" }),
            act(`deny:${tool.toolCallId}`, t("session.palette.deny", { title: tool.title }), () => decideFirst(tool, "reject"), { group: "Approval", keywords: "reject no" }),
            act(`show:${tool.toolCallId}`, t("session.palette.showRequest", { title: tool.title }), () => showTool(tool.toolCallId), { group: "Approval" }),
          ],
    ),
    ...(view.running ? [act("stop", t("session.stopTurn"), () => EngineService.Cancel(session.id).catch(onError), { keywords: "cancel interrupt" })] : []),
    act("compose", t("session.palette.compose"), () => input.current?.focus(), { keywords: "composer prompt focus" }),
    ...commands.map((c) =>
      act(`cmd:${c.name}`, `/${c.name}`, () => chooseCommand(c), { group: "Command", detail: c.description, keywords: c.prompt ? "slash mcp prompt" : "slash" }),
    ),
    ...(mcp?.resources ?? [])
      .filter((r) => !attached.some((a) => a.server === r.server && a.uri === r.uri))
      .map((r) =>
        act(`attach:${r.server}:${r.uri}`, t("session.palette.attach", { name: r.title || r.name }), () => setAttached((list) => [...list, { server: r.server, uri: r.uri, name: r.title || r.name }]), {
          group: "Resource",
          detail: `${r.server} · ${r.uri}`,
          keywords: `mcp ${r.description ?? ""}`,
        }),
      ),
    ...MODES.filter((m) => m.id !== mode && modeAllowed(m.id)).map((m) => act(`mode:${m.id}`, t("session.modeLabel", { mode: modeName(m.id) }), () => setMode(m.id), { keywords: "permission" })),
    ...(session.providerId ? [act("model", t("session.palette.switchModel"), () => setSwitching({ providerId: session.providerId, model: session.model }), { keywords: "provider" })] : []),
    ...workflows
      .filter((w) => w.id !== session.workflow)
      .map((w) =>
        act(
          `workflow:${w.id}`,
          t("session.palette.startWorkflow", { name: w.name }),
          () => {
            setWorkflow(w.id);
            const first = (w.stages ?? [])[0];
            if (first) chooseCommand({ name: first.command, description: first.title, stage: true });
          },
          { keywords: "workflow plan prd slice afk issues backlog", detail: w.reason || (w.stages ?? []).map((s) => `/${s.command}`).join(" ") },
        ),
      ),
    ...(session.workflow ? [act("workflow:off", t("session.palette.workflowOff"), () => setWorkflow(""), { keywords: "workflow" })] : []),
    ...[{ id: "", name: "" }, ...optimizers]
      .filter((o) => o.id !== session.optimizer)
      .map((o) =>
        act(`optimizer:${o.id}`, o.id ? t("session.palette.optimizer", { name: o.name }) : t("session.palette.optimizerOff"), () => setOptimizer(o.id), {
          keywords: "tokens rtk compress output",
        }),
      ),
    act(
      "report",
      t("session.palette.report"),
      () =>
        EngineService.ProblemReport(session.id)
          .then((text) => Clipboard.SetText(text))
          .catch(onError),
      { keywords: "bug issue log crash", detail: t("session.palette.reportDetail") },
    ),
    act("panel", t(panelOpen ? "session.palette.hidePanel" : "session.palette.showPanel"), togglePanel, { keywords: "right sidebar" }),
    act("history", t("composer.history.search"), openHistory, { keywords: "earlier previous prompts messages history recall" }),
    ...(onClosePane ? [act("close-pane", t("session.closePane"), onClosePane, { keywords: "workspace split" })] : []),
    act("approvals", t("session.palette.approvals"), () => showPanel("approvals"), { keywords: "panel decided" }),
    act("diff", t("session.palette.changes"), () => showPanel("diff"), { keywords: "diff git commit stage panel" }),
    act("files", t("session.palette.files"), () => showPanel("files"), { keywords: "tree browse viewer open" }),
    act("terminal", t("session.palette.terminal"), () => showPanel("terminal"), { keywords: "shell console pty command line" }),
    act("preview", t("session.palette.preview"), () => showPanel("preview"), { keywords: "browser dev server localhost port" }),
    act("settings", t("session.palette.settings"), () => showPanel("settings"), { keywords: "settings info details panel tokens model" }),
    ...(project && !project.trusted && !project.missing
      ? [act("trust", t("trust.palette"), () => trustProject(true), { detail: trustHooks.length ? t("trust.paletteDetail", { root: project.root, count: trustHooks.length }) : project.root })]
      : []),
    ...rewindable.map((u, n) =>
      act(`rewind:${u.key}`, n === 0 ? t("session.palette.rewindLast") : t("session.palette.rewindTo", { text: u.text.slice(0, 60) }), async () => {
        if ((await askUser(t("session.rewindConfirm")))) rewind(u.checkpointSeq!, u.text);
      }, { keywords: ["undo checkpoint restore", n === 0 ? u.text.slice(0, 60) : ""].join(" ") }),
    ),
    ...(view.items.some((i) => i.kind === "user")
      ? [
          act(
            "fork",
            t("session.palette.forkLast"),
            () => {
              const last = [...view.items].reverse().find((i) => i.kind === "user");
              if (last) fork(Number(last.key));
            },
            { keywords: "branch copy new session" },
          ),
        ]
      : []),
    ...otherProfiles.map((p) =>
      act(`continue:${p.id}`, t("session.palette.continueWith", { name: p.name }), () => continueWith(p), { keywords: "switch profile harness handoff", detail: p.description || undefined }),
    ),
    ...(onOpenWindow ? [act("window", t("session.openWindow"), onOpenWindow, { keywords: "window separate detach" })] : []),
    act("export-md", t("session.exportMarkdown"), () => exportAs("markdown"), { keywords: "save share download" }),
    act("export-json", t("session.exportJson"), () => exportAs("json"), { keywords: "save download events" }),
    act("rename", t("session.palette.rename"), () => setRenaming(session.title), { keywords: "title" }),
    act("tag", t("session.palette.tag"), () => setTagging(true), { keywords: "label tags" }),
    act("archive", t(archived ? "session.palette.unarchive" : "session.palette.archive"), archive, { keywords: "hide" }),
    ...(project?.trusted ? [act("distrust", t("trust.stop"), distrust, { keywords: "untrust distrust trust revoke" })] : []),
    act("delete", t("session.palette.delete"), remove, { keywords: "remove" }),
  ]);

  // The header's More menu closes once an action is picked.
  const moreMenu = useRef<HTMLDetailsElement>(null);
  // It also closes on a click anywhere else, and on Escape.
  useDismiss(moreMenu);
  // What the header leaves to its tooltip and the Info tab.
  const headerDetails = [
    session.worktree ? t("session.header.worktreeOf", { root: session.projectRoot, worktree: session.worktree }) : session.projectRoot,
    t("session.header.environment", { name: environment?.name ?? session.environmentId ?? t("settings.defaults.local") }),
    session.providerId ? `${provider?.name ?? session.providerId} · ${session.model}` : (harness?.name ?? session.harnessId),
  ].join("\n");
  const compareTags = (session.tags ?? []).filter((tag) => tag.startsWith("compare-"));
  const sendLabel = view.running
    ? queued > 0
      ? t("composer.queueQueued", { count: queued })
      : t("composer.queue")
    : queued > 0
      ? t("composer.sendQueued", { count: queued })
      : t("composer.send");
  const sendTitle = view.running
    ? queued > 0
      ? t("composer.queueTipQueued", { count: queued })
      : t("composer.queueTip")
    : queued > 0
      ? t("composer.sendTipQueued", { count: queued })
      : t("composer.send");
  // Continue with… in the session's Settings tab opens More actions, which lists the
  // profiles to continue with (GUI-055).
  const openContinue = () => {
    const menu = moreMenu.current;
    if (!menu) return;
    menu.open = true;
    requestAnimationFrame(() => menu.querySelector<HTMLButtonElement>(".export-options button:not(:disabled)")?.focus());
  };
  const fromMenu = (act: () => void) => () => {
    if (moreMenu.current) moreMenu.current.open = false;
    act();
  };

  return (
    <div ref={layoutBox} className="session-layout">
      {/* Files dropped on the pane come by their paths (SES-019, cmd/freeloop). */}
      <section className="session" data-file-drop-target="session" data-session-id={session.id}>
        <header className="session-header" draggable={!!onPaneDrag && renaming === null && !tagging} onDragStart={onPaneDrag}>
          <div className="session-heading">
            <div className="session-titleline">
              <SourceMark source={source} detail={session.model || undefined} />
              {view.context && contextLabel(view.context) && (
                <span className={contextHigh(view.context) ? "context-meter context-high" : "context-meter"} title={contextTitle(view.context)}>
                  {/* A bar under the figures that fills says what they are at a glance (GUI-036). */}
                  {contextShare(view.context) !== null && (
                    <span className="context-bar" aria-hidden="true">
                      <span style={{ width: `${Math.max(4, 100 * contextShare(view.context)!)}%` }} />
                    </span>
                  )}
                  {contextLabel(view.context)}
                </span>
              )}
              {renaming === null ? (
                <h2 onDoubleClick={() => setRenaming(session.title)} title={t("session.header.titleTip", { details: headerDetails })}>
                  {session.title}
                </h2>
              ) : (
                <form
                  onSubmit={(e) => {
                    e.preventDefault();
                    rename();
                  }}
                >
                  <input
                    autoFocus
                    aria-label={t("session.header.titleLabel")}
                    value={renaming}
                    onFocus={() => (renameCancelled.current = false)}
                    onChange={(e) => setRenaming(e.target.value)}
                    onBlur={rename}
                    onKeyDown={(e) => {
                      if (e.key !== "Escape") return;
                      e.preventDefault();
                      renameCancelled.current = true;
                      setRenaming(null);
                    }}
                  />
                </form>
              )}
              {(view.git?.repo || session.branch) && <GitMark branch={view.git?.repo ? view.git.branch : session.branch} />}
              <span
                className="muted session-sub"
                title={view.git?.repo ? t("session.header.gitTip", { head: view.git.head.slice(0, 10), base: view.git.baseCommit.slice(0, 10) }) : undefined}
              >
                {source.name}
                {view.git?.repo && (
                  <>
                    {" · "}
                    {view.git.branch || t("session.header.detached")}
                    {session.worktree ? ` ${t("session.header.ownWorktree")}` : ""}
                    {view.git.dirty > 0 ? ` · ${t("session.header.changed", { count: view.git.dirty })}` : ""}
                  </>
                )}
                {/* Last, so the narrowest pane loses it first. */}
                {session.model && ` · ${session.model}`}
                {switchingTo && ` · ${t("session.header.handingOver", { name: switchingTo })}`}
              </span>
            </div>
            {session.parentId && (
              <p className="muted">
                {t("session.header.subagent")}{" "}
                <button className="link" onClick={() => openSessionEvent(session.parentId)}>
                  {t("session.header.openParent")}
                </button>
              </p>
            )}
            <Tags tags={session.tags ?? []} known={knownTags} adding={tagging} onAdding={setTagging} onChange={setTags} />
            {onOpenCompare &&
              compareTags.map((tag) => (
                <button key={tag} className="link compare-link" onClick={() => onOpenCompare(tag)}>
                  {t("session.header.compare")}
                </button>
              ))}
          </div>
          <div className="session-actions">
            {contextHigh(view.context) && view.commands.some((c) => c.name === "compact") && (
              <button className="icon-button" aria-label={t("session.compact")} disabled={view.running || accepting} onClick={compactNow} title={t("session.compactTip")}>
                <CompactIcon />
              </button>
            )}
            {exported && (
              <span className="ok" role="status" title={exported}>
                {t("session.exported")}
              </span>
            )}
            <button className="icon-button" aria-label={t("session.panel")} onClick={togglePanel} aria-pressed={panelOpen && (active || !split)} title={t("session.panelTip")}>
              <PanelRightIcon />
            </button>
            <details className="export-menu" ref={moreMenu}>
              <summary className="icon-button" aria-label={t("session.moreLabel")} title={t("session.more")}>
                <MoreIcon />
              </summary>
              <div className="export-options">
                {otherProfiles.length > 0 && (
                  <>
                    <span className="muted export-group" title={t("session.menu.continueWithTip")}>
                      {t("session.menu.continueWith")}
                    </span>
                    {otherProfiles.map((p) => (
                      <button key={p.id} disabled={!!switchingTo || view.running} onClick={fromMenu(() => continueWith(p))}>
                        {p.name}
                      </button>
                    ))}
                    <hr />
                  </>
                )}
                {runCommand && (
                  <button title={t("session.menu.runTip", { command: runCommand })} disabled={archived} onClick={fromMenu(runApp)}>
                    {t("session.menu.run")}
                  </button>
                )}
                <button onClick={fromMenu(openFolder)} title={t("session.menu.showTip", { path: session.worktree || session.projectRoot, where: inFileManager() })}>
                  {showInFiles()}
                </button>
                {onOpenWindow && <button onClick={fromMenu(onOpenWindow)}>{t("session.openWindow")}</button>}
                <hr />
                <button onClick={fromMenu(() => setRenaming(session.title))}>{t("session.menu.rename")}</button>
                <button onClick={fromMenu(() => setTagging(true))}>{t("session.menu.tag")}</button>
                <button onClick={fromMenu(() => exportAs("markdown"))}>{t("session.exportMarkdown")}</button>
                <button onClick={fromMenu(() => exportAs("json"))}>{t("session.exportJson")}</button>
                <button onClick={fromMenu(archive)}>{t(archived ? "session.menu.unarchive" : "session.menu.archive")}</button>
                {project?.trusted && <button onClick={fromMenu(distrust)}>{t("trust.stop")}</button>}
                <hr />
                <button className="danger" onClick={fromMenu(remove)}>
                  {t("session.menu.delete")}
                </button>
              </div>
            </details>
            {onClosePane && (
              <button className="icon-button pane-close" onClick={onClosePane} aria-label={t("session.closePane")} title={t("session.closePane")}>
                <CloseIcon />
              </button>
            )}
          </div>
        </header>
        {optimizerWarning && !warningDismissed && (
          <div className="banner optimizer-help" role="status">
            <p>{optimizerWarning}</p>
            <button className="link" onClick={() => setWarningDismissed(true)}>
              {t("session.dismiss")}
            </button>
          </div>
        )}
        {optimizerHelp && (
          <div className="banner optimizer-help" role="status">
            <p>
              {optimizerHelp.reason}
              {optimizerHelp.canDownload && <span className="muted"> {optimizerHelp.download}</span>}
            </p>
            {optimizerHelp.canDownload && (
              <button className="primary" disabled={installing} onClick={() => install(optimizerHelp)}>
                {installing ? t("session.optimizer.installing") : t("session.optimizer.install", { name: optimizerHelp.name })}
              </button>
            )}
            {optimizerHelp.install && <button onClick={() => typeInstall(optimizerHelp)}>{t("session.optimizer.typeInstall")}</button>}
            <button className="link" onClick={() => setOptimizerHelp(null)}>
              {t("session.dismiss")}
            </button>
          </div>
        )}
        {switching && (
          <form
            className="banner row model-switch"
            onSubmit={(e) => {
              e.preventDefault();
              EngineService.SetModel(session.id, switching.providerId, switching.model)
                .then(() => setSwitching(null))
                .catch(onError);
            }}
          >
            <span>{t("session.switch.label")}</span>
            <select
              value={switching.providerId}
              onChange={(e) => setSwitching({ providerId: e.target.value, model: providers.find((p) => p.id === e.target.value)?.defaultModel ?? "" })}
              aria-label={t("settings.defaults.provider")}
            >
              {providers.map((p) => (
                <option key={p.id} value={p.id}>
                  {p.name}
                </option>
              ))}
            </select>
            <input
              value={switching.model}
              onChange={(e) => setSwitching({ ...switching, model: e.target.value })}
              aria-label={t("settings.defaults.model")}
              placeholder={t("session.switch.modelId")}
            />
            <button type="submit" className="primary" disabled={!switching.model.trim()}>
              {t("session.switch.submit")}
            </button>
            <button type="button" onClick={() => setSwitching(null)}>
              {t("common.cancel")}
            </button>
          </form>
        )}
        {demo && (
          <div className="banner banner-slim demo-banner" role="status">
            <span>{t("session.demo.note")}</span>
            <button onClick={removeDemo}>{t("session.demo.remove")}</button>
          </div>
        )}
        {untrusted && (
          <div className="banner warn row" role="status">
            <span title={t("trust.banner.tip")}>
              {t("trust.banner")}
              {trustHooks.length > 0 && (
                <>
                  {" "}
                  {t("trust.banner.lets")}
                  <ul>
                    {trustHooks.map((line, n) => (
                      <li key={n}>
                        <code>{line}</code>
                      </li>
                    ))}
                  </ul>
                </>
              )}
            </span>
            <button onClick={() => trustProject(false)}>{t("trust.banner.button")}</button>
          </div>
        )}
        {mode === "auto" && (
          <div className="banner warn banner-slim" role="status" title={t("session.auto.tip")}>
            <InfoIcon /> {t("session.auto.banner")}
          </div>
        )}
        {view.stuck && !archived && (
          <div className="banner warn row stuck-banner" role="status">
            <span>
              {view.stuck.auto && view.stuck.profileName
                ? t("session.stuck.handOff", { detail: view.stuck.detail, profile: view.stuck.profileName })
                : t("session.stuck.detail", { detail: view.stuck.detail })}
            </span>
            {view.stuck.profileId && !view.stuck.auto && (
              <button className="primary" disabled={!!switchingTo} onClick={() => handOff(view.stuck!.profileId!)}>
                {t("session.stuck.continueOn", { profile: view.stuck.profileName ?? "" })}
              </button>
            )}
            {otherProfiles.length > 0 && (
              <select aria-label={t("session.stuck.otherLabel")} value="" disabled={!!switchingTo} onChange={(e) => e.target.value && handOff(e.target.value)}>
                <option value="">{t(view.stuck.profileId ? "session.stuck.another" : "session.stuck.choose")}</option>
                {otherProfiles.map((p) => (
                  <option key={p.id} value={p.id}>
                    {p.name}
                  </option>
                ))}
              </select>
            )}
          </div>
        )}
        {mode === "bypass" && (
          <div className="banner error banner-slim" role="status" title={t("session.bypass.tip")}>
            <InfoIcon /> {t("session.bypass.banner")}
          </div>
        )}

        <div className="sr-only" role="status" aria-live="polite">
          {active && announcement}
        </div>
        <div
          ref={conversation}
          className="conversation"
          data-partial={partial || undefined}
          role="region"
          aria-label={t("session.conversation")}
          onScroll={(e) => {
            const el = e.currentTarget;
            const byReader = readerScrolling(performance.now(), lastInput.current, pointerDown.current);
            holdBottom.current = holdsPlace(holdBottom.current, lastTop.current, el.scrollTop, el.scrollHeight - el.scrollTop - el.clientHeight, byReader);
            lastTop.current = el.scrollTop;
            // Only the reader's own scrolling draws more: a jump's scrolling, or the view
            // settling after what is drawn changed, must not.
            if (byReader && el.scrollTop < el.clientHeight) drawEarlier();
            if (byReader && until !== null && el.scrollHeight - el.scrollTop - el.clientHeight < el.clientHeight) drawLater();
          }}
          onWheel={(e) => {
            readerInput();
            if (e.deltaY < 0) readerMovedUp();
          }}
          onTouchMove={readerInput}
          onKeyDown={(e) => {
            if (scrollsUpByKey(e.key)) readerMovedUp();
            else if (scrollsByKey(e.key)) readerInput();
          }}
          onPointerDown={() => {
            pointerDown.current = true;
          }}
          onClick={(e) => {
            // A card opened to read stays where it is; closed again near the end, the
            // following picks up.
            const card = e.target instanceof Element ? e.target.closest("summary")?.parentElement : null;
            if (!(card instanceof HTMLDetailsElement)) return;
            const box = e.currentTarget;
            if (!card.open) holdBottom.current = true;
            else requestAnimationFrame(() => (holdBottom.current = settledPlace(holdBottom.current, toTheEnd(box))));
          }}
        >
          {view.items.length === 0 && !partial && <p className="muted empty">{t("session.empty")}</p>}
          {start > 0 ? (
            <button type="button" className="link earlier" onClick={drawEarlier}>
              {t("session.earlier.show")}
            </button>
          ) : (
            partial && (
              <p className="muted earlier" role="status">
                {t("session.earlier.reading")}
              </p>
            )
          )}
          {drawnRuns.map((run) => {
            const one = (item: Item) => (
              <ItemView key={item.key} sid={session.id} item={item} focused={item.key === focused} cost={turnCost(item)} locale={loc} roots={roots} onError={itemActions.onError} onRewind={itemActions.onRewind} onFork={itemActions.onFork} onSignIn={itemActions.onSignIn} />
            );
            if (run.items.length === 1) return one(run.items[0]);
            return (
              // Opens for a search hit inside it; otherwise it is the user's.
              <details key={`run-${run.items[0].key}`} className="tool-run" open={run.items.some((i) => i.key === focused) || undefined}>
                <summary className="muted">{t("session.toolCalls", { count: run.items.length })}</summary>
                {run.items.map(one)}
              </details>
            );
          })}
          {until !== null && (
            <p className="row earlier">
              <button type="button" className="link" onClick={drawLater}>
                {t("session.later.show")}
              </button>
              <button type="button" className="link" onClick={drawTheEnd}>
                {t("session.later.end")}
              </button>
            </p>
          )}
          {accepting && !view.running && (
            <p className="muted working" role="status">
              {view.setup === "running"
                ? t("session.working.setup")
                : harness && !harness.usesProvider
                  ? t("session.working.starting", { name: harness.name })
                  : t("session.working.sending")}
            </p>
          )}
          {view.running && <p className="muted working">{t(view.status === "queued" ? "session.working.queued" : "session.working")}</p>}
        </div>

        {promptForm && promptForm.command.prompt && (
          <form
            className="banner prompt-form"
            aria-label={t("session.prompt.label", { name: promptForm.command.name })}
            onSubmit={(e) => {
              e.preventDefault();
              runPrompt(promptForm.command, promptForm.values);
            }}
          >
            <strong>/{promptForm.command.name}</strong> <span className="muted">{promptForm.command.description}</span>
            {promptForm.command.prompt.arguments.map((a, i) => (
              <label key={a.name}>
                {a.title || a.name}
                {a.required ? " *" : ""} {a.description && <span className="muted">{a.description}</span>}
                <input
                  autoFocus={i === 0}
                  required={a.required}
                  value={promptForm.values[a.name] ?? ""}
                  onChange={(e) => setPromptForm({ ...promptForm, values: { ...promptForm.values, [a.name]: e.target.value } })}
                />
              </label>
            ))}
            <div className="row">
              <button type="submit" className="primary">
                {t("session.prompt.run")}
              </button>
              <button type="button" onClick={() => setPromptForm(null)}>
                {t("common.cancel")}
              </button>
            </div>
          </form>
        )}
        {blocked && (
          <div className="stage-blocked" role="alert">
            <p>{blocked.why}</p>
            <p className="row">
              <button className="primary" disabled={accepting} onClick={() => runStage(blocked.command, blocked.text, blocked.typed, true)}>
                {t("stage.blocked.runOnCurrent", { model: session.model || t("stage.blocked.currentModel") })}
              </button>
              {onOpenModelSets && <button onClick={onOpenModelSets}>{t("stage.blocked.openSets")}</button>}
              <button className="ghost" onClick={() => setBlocked(null)}>
                {t("common.cancel")}
              </button>
            </p>
          </div>
        )}
        {workflow && (
          <WorkflowStrip
            workflow={workflow}
            items={view.items}
            running={view.running}
            run={afkRun}
            roots={roots}
            onNext={nextStage}
            onShowRun={onShowRun ? () => onShowRun(session.projectRoot) : undefined}
          />
        )}
        <div
          className={dragging ? "composer composer-drop" : "composer"}
          onDragOver={(e) => {
            if (!e.dataTransfer.types.includes("Files")) return;
            e.preventDefault();
            setDragging(true);
          }}
          onDragLeave={(e) => {
            if (!e.currentTarget.contains(e.relatedTarget as Node | null)) setDragging(false);
          }}
          onDrop={(e) => {
            if (!e.dataTransfer.files.length) return;
            e.preventDefault();
            setDragging(false);
            if (!pathsComeNatively()) addFiles([...e.dataTransfer.files]);
          }}
        >
          {view.plan.length > 0 && <TodoList entries={view.plan} running={view.running} thisTurn={view.planThisTurn} />}
          {attaching !== null && (
            <div className="mention-picker attach-picker" role="dialog" aria-label={t("composer.resourcePicker.label")}>
              <input
                autoFocus
                aria-label={t("composer.resourcePicker.find")}
                placeholder={t("composer.resourcePicker.find")}
                value={attaching}
                onChange={(e) => setAttaching(e.target.value)}
                onKeyDown={(e) => e.key === "Escape" && (e.preventDefault(), setAttaching(null))}
              />
              <ul role="listbox" aria-label={t("composer.resourcePicker.list")}>
                {mcp === null && <li className="muted">{t("composer.resourcePicker.asking")}</li>}
                {mcp !== null && (mcp.resources ?? []).length === 0 && (
                  <li className="muted">
                    {(mcp.problems ?? []).length
                      ? t("composer.resourcePicker.noneProblems", { problems: (mcp.problems ?? []).join("; ") })
                      : t("composer.resourcePicker.none")}
                  </li>
                )}
                {(mcp?.resources ?? [])
                  .filter((r) => `${r.server} ${r.name} ${r.title ?? ""} ${r.uri} ${r.description ?? ""}`.toLowerCase().includes(attaching.trim().toLowerCase()))
                  .map((r) => (
                    <li
                      key={`${r.server} ${r.uri}`}
                      role="option"
                      aria-selected={false}
                      onMouseDown={(e) => {
                        e.preventDefault();
                        if (!attached.some((a) => a.server === r.server && a.uri === r.uri)) setAttached([...attached, { server: r.server, uri: r.uri, name: r.title || r.name }]);
                        setAttaching(null);
                        input.current?.focus();
                      }}
                    >
                      <span>{r.title || r.name}</span> <span className="muted">{r.server} · {r.description || r.uri}</span>
                    </li>
                  ))}
              </ul>
            </div>
          )}
          {pictures.length > 0 && (
            <ul className="picture-strip" aria-label={t("composer.pictures")}>
              {pictures.map((p, i) => (
                <li key={p.id}>
                  <img src={p.url} alt={t("composer.picture", { n: i + 1 })} />
                  <button className="picture-remove" aria-label={t("composer.removePicture", { n: i + 1 })} title={t("common.remove")} onClick={() => dropPicture(p.id)}>
                    <CloseIcon />
                  </button>
                </li>
              ))}
            </ul>
          )}
          {textFiles.length > 0 && (
            <ul className="attachments" aria-label={t("composer.files")}>
              {textFiles.map((f) => (
                <li key={f.name} className="chip" title={t("composer.fileSize", { count: f.text.length })}>
                  {f.name}
                  <button className="link" aria-label={t("composer.remove", { name: f.name })} onClick={() => setTextFiles((list) => list.filter((x) => x !== f))} title={t("common.remove")}>
                    <CloseIcon />
                  </button>
                </li>
              ))}
            </ul>
          )}
          {copied.length > 0 && (
            <ul className="attachments" aria-label={t("composer.copied")}>
              {copied.map((f) => (
                <li key={f.path} className="chip" title={t("composer.copiedTip", { size: fileSize(f.bytes), path: f.path })}>
                  {f.name}
                  <button className="link" aria-label={t("composer.remove", { name: f.name })} onClick={() => setCopied((list) => list.filter((x) => x !== f))} title={t("common.remove")}>
                    <CloseIcon />
                  </button>
                </li>
              ))}
            </ul>
          )}
          {copying > 0 && (
            <p className="muted attach-copying" role="status">
              {t("composer.copying", { count: copying })}
            </p>
          )}
          {attached.length > 0 && (
            <ul className="attachments" aria-label={t("composer.attached")}>
              {attached.map((a) => (
                <li key={`${a.server} ${a.uri}`} className="chip" title={a.uri}>
                  {a.server}: {a.name || a.uri}
                  <button className="link" aria-label={t("composer.remove", { name: a.name || a.uri })} onClick={() => setAttached(attached.filter((x) => x !== a))} title={t("common.remove")}>
                    <CloseIcon />
                  </button>
                </li>
              ))}
            </ul>
          )}
          {historyOpen && (
            <ul className="mention-picker" id={`composer-options-${session.id}`} role="listbox" aria-label={t("composer.history.title")}>
              {historyMatches.length === 0 && <li className="muted">{t("composer.history.none")}</li>}
              {historyMatches.map((x, i) => (
                <li
                  key={`${x.projectRoot} ${x.text}`}
                  id={`composer-option-${i}`}
                  role="option"
                  aria-selected={i === pick}
                  className={i === pick ? "picked" : ""}
                  onMouseDown={(e) => {
                    e.preventDefault();
                    chooseHistory(x);
                  }}
                  onMouseEnter={() => setPick(i)}
                >
                  <span>{firstLine(x.text)}</span> <span className="muted">{x.projectRoot.slice(nameStart(x.projectRoot))}</span>
                </li>
              ))}
            </ul>
          )}
          {!historyOpen && slash !== null && slashMatches.length > 0 && (
            <ul className="mention-picker" id={`composer-options-${session.id}`} role="listbox" aria-label={t("composer.commands")}>
              {slashMatches.map((c, i) => (
                <li
                  key={c.name}
                  id={`composer-option-${i}`}
                  role="option"
                  aria-selected={i === pick}
                  className={i === pick ? "picked" : ""}
                  onMouseDown={(e) => {
                    e.preventDefault();
                    chooseCommand(c);
                  }}
                  onMouseEnter={() => setPick(i)}
                >
                  <span>/{c.name}</span>
                  {c.hint && <span className="muted command-hint"> {c.hint}</span>}{" "}
                  <span className="muted">
                    {c.mode ? t("session.modeLabel", { mode: c.description }) : c.prompt ? t("composer.mcpPrompt", { description: c.description }) : c.description}
                  </span>
                </li>
              ))}
            </ul>
          )}
          {!historyOpen && mention && (
            <ul className="mention-picker" id={`composer-options-${session.id}`} role="listbox" aria-label={t("composer.fileList")}>
              {files === null && <li className="muted">{t("composer.listing")}</li>}
              {files !== null && matches.length === 0 && <li className="muted">{t("composer.noFiles")}</li>}
              {matches.map((f, i) => (
                <li
                  key={f}
                  id={`composer-option-${i}`}
                  role="option"
                  aria-selected={i === pick}
                  className={i === pick ? "picked" : ""}
                  onMouseDown={(e) => {
                    e.preventDefault();
                    choose(f);
                  }}
                  onMouseEnter={() => setPick(i)}
                >
                  <span>{f.slice(nameStart(f))}</span> <span className="muted">{f}</span>
                </li>
              ))}
            </ul>
          )}
          <div className="composer-box">
            <div className="composer-input">
            {/* Behind the text: the grey rest of an earlier prompt it starts, or what a
                command expects (GUI-049). The text is drawn again, unseen, to place it. */}
            {(rest || hint) && (
              <div className="composer-ghost" aria-hidden="true">
                <span className="composer-ghost-typed">{draft}</span>
                <span className={hint ? "composer-ghost-hint" : undefined}>{hint || firstLine(rest, true)}</span>
              </div>
            )}
            <textarea
              ref={input}
              aria-label={t("composer.message")}
              aria-autocomplete={rest ? "both" : "list"}
              aria-controls={pickerOptions > 0 ? `composer-options-${session.id}` : undefined}
              aria-activedescendant={pickerOptions > 0 ? `composer-option-${pick}` : undefined}
              onPaste={(e) => {
                const files = [...e.clipboardData.files];
                if (files.length === 0) return;
                e.preventDefault();
                addFiles(files);
              }}
              placeholder={placeholder(view.running, active || !split)}
              value={draft}
              rows={1}
              onChange={(e) => {
                setDraft(e.target.value);
                recall.current = null;
                syncCaret(e.target);
                if (historyOpen) setPick(0);
                if (dismissed !== null && !e.target.value.slice(dismissed).startsWith("@")) setDismissed(null);
                syncMention(e.target);
                syncSlash(e.target);
              }}
              onSelect={(e) => {
                syncMention(e.currentTarget);
                syncSlash(e.currentTarget);
                syncCaret(e.currentTarget);
              }}
              onFocus={(e) => {
                setTyping(true);
                syncCaret(e.currentTarget);
                loadChanged();
              }}
              onBlur={() => {
                setTyping(false);
                setMention(null);
                setSlash(null);
                setHistoryOpen(false);
              }}
              onCompositionStart={() => setComposing(true)}
              onCompositionEnd={() => setComposing(false)}
              onKeyDown={onKeyDown}
            />
            </div>
            <div className="composer-actions">
              {/* Stop sits at the far end from Send, so a second click on Send
                  never stops the turn it started. */}
              {view.running && (
                <button onClick={() => EngineService.Cancel(session.id).catch(onError)} className="danger composer-stop icon-button" aria-label={t("composer.stop")} title={t("session.stopTurn")}>
                  <StopIcon />
                </button>
              )}
              <SessionControls
                workflow={
                  <label className="session-control" title={t("composer.workflow.tip")}>
                    <span className="sr-only">{t("composer.workflow")}</span>
                    <select value={session.workflow ?? ""} onChange={(e) => setWorkflow(e.target.value)} onFocus={loadWorkflows}>
                      <option value="">{t("composer.workflow.off")}</option>
                      {workflows.map((w) => (
                        <option key={w.id} value={w.id}>
                          {w.reason ? t("composer.workflow.notApproved", { name: w.name }) : w.name}
                        </option>
                      ))}
                      {session.workflow && !workflows.some((w) => w.id === session.workflow) && (
                        <option value={session.workflow}>{t("composer.workflow.missing", { name: session.workflow })}</option>
                      )}
                    </select>
                  </label>
                }
                optimizer={
                  <label className="session-control" title={t("composer.optimizer.tip")}>
                    <span className="sr-only">{t("composer.optimizer")}</span>
                    <select value={session.optimizer} onChange={(e) => setOptimizer(e.target.value)} onFocus={loadOptimizers}>
                      <option value="">{t("composer.optimizer.off")}</option>
                      {optimizers.map((o) => (
                        <option key={o.id} value={o.id}>
                          {o.available ? o.name : t("composer.optimizer.unavailable", { name: o.name })}
                        </option>
                      ))}
                      {session.optimizer && !optimizers.some((o) => o.id === session.optimizer) && (
                        <option value={session.optimizer}>{t("composer.optimizer.missing", { name: session.optimizer })}</option>
                      )}
                    </select>
                  </label>
                }
                sessionId={session.id}
                mode={mode}
                canBypass={canBypass}
                offersAuto={offersAuto}
                canAuto={canAuto}
                bypassOn={allowBypass}
                version={view.models + view.settings}
                onMode={setMode}
                onOtherModel={() => setSwitching({ providerId: session.providerId, model: session.model })}
                onRules={showRules}
                onError={onError}
              />
              <span className="composer-spacer" />
              {(mcp?.resources ?? []).length > 0 && (
                <button
                  className="ghost composer-attach"
                  aria-label={t("composer.resource")}
                  aria-expanded={attaching !== null}
                  title={t("composer.resource.tip")}
                  onClick={() => {
                    refreshMcp();
                    setAttaching(attaching === null ? "" : null);
                  }}
                >
                  <PlugIcon />
                </button>
              )}
              <DictateButton active={active} onText={dictated} onAnnounce={setAnnouncement} />
              <button
                className="ghost composer-attach"
                aria-label={t("composer.attach")}
                title={t("composer.attach.tip")}
                onClick={chooseFiles}
              >
                <PaperclipIcon />
              </button>
              {/* The count sits on the button, so a queued message never makes the row wrap,
                  and outside it, so it stays clear while the button is dimmed. */}
              <span className="composer-send-wrap">
                <button
                  className="primary icon-button composer-send"
                  aria-label={sendLabel}
                  title={sendTitle}
                  onClick={send}
                  disabled={(!draft.trim() && pictures.length === 0 && textFiles.length === 0 && copied.length === 0) || accepting}
                >
                  {view.running ? <QueueIcon /> : <SendIcon />}
                </button>
                {queued > 0 && (
                  <span className="composer-queued" aria-hidden="true">
                    {queued}
                  </span>
                )}
              </span>
            </div>
          </div>
        </div>
      </section>
      {panelOpen && (active || !split) && (
        <SessionPanel
          session={session}
          tab={panelTab}
          onTab={setPanelTab}
          view={view}
          provider={provider}
          environment={environment}
          configVersion={configVersion}
          costLabel={costLabel}
          names={{
            harness: harness?.name ?? session.harnessId,
            profile: profiles.find((p) => p.id === (session.profileId || "default"))?.name ?? (session.profileId || t("panel.info.defaultProfile")),
            provider: provider?.name ?? session.providerId,
            optimizer: session.optimizer ? (optimizers.find((o) => o.id === session.optimizer)?.name ?? session.optimizer) : "",
            workflow: session.workflow ? (workflow?.name ?? session.workflow) : "",
          }}
          modes={{ mode, canBypass, offersAuto, canAuto, bypassOn: allowBypass, onMode: setMode, onRules: showRules }}
          onOtherModel={() => setSwitching({ providerId: session.providerId, model: session.model })}
          canContinue={otherProfiles.length > 0 && !switchingTo}
          onContinue={openContinue}
          onOpenSettings={onOpenSettings}
          terminalNonce={terminalNonce}
          onJump={(seq) => setAim({ seq, n: ++aims.current })}
          onReview={(text) => {
            // Added to what is already typed, for the user to edit and send.
            setDraft((d) => (d.trim() ? `${d.trimEnd()}\n\n${text}` : text));
            requestAnimationFrame(() => input.current?.focus());
          }}
          onClose={togglePanel}
          onError={onError}
        />
      )}
    </div>
  );
}

// ItemView re-renders only when its item changed (see Item.rev), or something else it
// draws from did: whether it is the one found, its cost, the locale its times and counts
// are written in (GUI-048), the session and roots its files are read from, and what it
// calls (the same functions unless the window gives it others).
const ItemView = memo(
  function ItemView({
    sid,
    item,
    focused,
    cost,
    roots,
    onError,
    onRewind,
    onFork,
    onSignIn,
  }: {
    sid: string;
    item: Item;
    focused: boolean;
    cost?: string;
    locale: string;
    roots: string[];
    onError: (err: unknown) => void;
    onRewind: (seq: number, text: string) => void;
    onFork: (seq: number) => void;
    onSignIn: () => void;
  }) {
    const cls = [item.rewound && "rewound", focused && "found"].filter(Boolean).join(" ");
    return (
      <div data-item={item.key} className={cls || undefined}>
        {item.rewound && <span className="sr-only">{t("session.item.rewound")}</span>}
        <ItemBody sid={sid} item={item} cost={cost} roots={roots} onError={onError} onRewind={onRewind} onFork={onFork} onSignIn={onSignIn} />
      </div>
    );
  },
  (a, b) =>
    a.item.key === b.item.key &&
    a.item.rev === b.item.rev &&
    a.focused === b.focused &&
    a.cost === b.cost &&
    a.locale === b.locale &&
    a.sid === b.sid &&
    a.roots === b.roots &&
    a.onError === b.onError &&
    a.onRewind === b.onRewind &&
    a.onFork === b.onFork &&
    a.onSignIn === b.onSignIn,
);

function ItemBody({
  sid,
  item,
  cost,
  roots,
  onError,
  onRewind,
  onFork,
  onSignIn,
}: {
  sid: string;
  item: Item;
  cost?: string;
  roots: string[];
  onError: (err: unknown) => void;
  onRewind: (seq: number, text: string) => void;
  onFork: (seq: number) => void;
  onSignIn: () => void;
}) {
  switch (item.kind) {
    case "user":
      return (
        <div className="user-turn">
          <div className="msg msg-user">
            <h3 className="sr-only">{t("session.item.you")}</h3>
            {item.images && item.images.length > 0 && <AttachedImages sid={sid} images={item.images} />}
            {item.text}
            {phoneName(item.via) && <div className="muted msg-via">{t("session.item.fromPhone", { name: phoneName(item.via) })}</div>}
            {item.files.length > 0 && (
              <div className="attached" role="group" aria-label={t("session.item.attachedFiles")}>
                {item.files.map((f) => (
                  <code key={f} title={t("session.item.attachedTip")}>
                    {f}
                  </code>
                ))}
              </div>
            )}
          </div>
          <MessageActions
            text={item.text}
            onFork={item.rewound ? undefined : () => onFork(Number(item.key))}
            rewind={item.checkpointSeq && !item.rewound ? { filesOnly: !!item.filesOnly, run: () => onRewind(item.checkpointSeq!, item.text) } : undefined}
          />
        </div>
      );
    case "agent":
      return (
        <div className="msg msg-agent">
          <h3 className="sr-only">{t("session.item.agent")}</h3>
          <Markdown text={item.text} />
        </div>
      );
    case "thought":
      return (
        <details className="thought">
          <summary>{t("session.item.thinking")}</summary>
          <div className="msg-thought">{item.text}</div>
        </details>
      );
    case "tool":
      return <ToolView item={item} roots={roots} onError={onError} />;
    case "turn_end":
      return (
        <div className={`turn-end turn-stop ${item.stopReason !== "end_turn" ? "turn-end-warn" : ""}`}>
          {/* A turn that ended as usual says only when and what it cost (GUI-042). */}
          {item.stopReason === "end_turn" ? <span className="sr-only">{t("session.stop.endTurn")} · </span> : `${stopLabel(item.stopReason)} · `}
          {new Date(item.ts).toLocaleTimeString(locale(), { hour: "2-digit", minute: "2-digit" })}
          {cost && <span title={t("session.turnCost.tip")}> · {cost}</span>}
        </div>
      );
    case "error":
      return (
        <div className="banner error">
          {item.message}
          {item.signIn && (
            <p className="row">
              <button className="primary" title={t("session.signIn.tip")} onClick={onSignIn}>
                {t("session.signIn")}
              </button>
            </p>
          )}
        </div>
      );
    case "stage":
      return <div className="workflow-stage-marker">{t("session.item.stage", { title: item.title })}</div>;
    case "mode":
      return <div className="turn-end">{t("session.item.mode", { mode: modeName(item.mode) })}</div>;
    case "model":
      return <div className="turn-end">{t("session.item.model", { model: item.model })}</div>;
    case "notice":
      return <div className={item.warn ? "turn-end turn-end-warn" : "turn-end"}>{item.message}</div>;
    case "setup":
      return <SetupCard sid={sid} item={item} onError={onError} />;
    case "pull_request": {
      const title = item.url.startsWith("https://") ? (
        <a
          href={item.url}
          title={item.url}
          onClick={(e) => {
            e.preventDefault();
            Browser.OpenURL(item.url).catch(() => {});
          }}
        >
          {item.title}
        </a>
      ) : (
        <strong>{item.title}</strong>
      );
      return <div className="turn-end pr-opened">{tNodes(item.draft ? "session.item.prDraft" : "session.item.pr", { title, head: item.head, base: item.base })}</div>;
    }
    case "handoff":
      return (
        <details className="handoff">
          <summary>{tNodes(item.generated ? "session.item.handoff" : "session.item.handoffRaw", { title: <strong>{item.fromTitle}</strong> })}</summary>
          {item.generated ? <Markdown text={item.summary} /> : <pre>{item.summary}</pre>}
        </details>
      );
    case "cache_resend":
      return (
        <p className="turn-end" title={t("session.item.resendTip")}>
          {t("session.item.resend", { tokens: shortTokens(item.tokens) })}
        </p>
      );
    case "compaction":
      return (
        <details className="compaction">
          <summary className="turn-end">
            {t(item.reason === "manual" ? "session.item.compacted" : "session.item.compactedAuto", { before: item.before, after: item.after })}
          </summary>
          <div className="md">
            <Markdown text={item.summary} />
          </div>
        </details>
      );
  }
}

// MessageActions are the icon buttons under a message of the user's: copy
// it, rewind the files (and the conversation) to before it, which asks once
// more (SES-014), and fork a new session from it (SES-009). They show when
// the message is pointed at or focused.
function MessageActions({ text, onFork, rewind }: { text: string; onFork?: () => void; rewind?: { filesOnly: boolean; run: () => void } }) {
  const [copied, setCopied] = useState(false);
  const [sure, setSure] = useState(false);
  const copy = () =>
    Clipboard.SetText(text)
      .then(() => {
        setCopied(true);
        setTimeout(() => setCopied(false), 1500);
      })
      .catch(() => {});
  if (sure && rewind) {
    return (
      <div className="msg-actions msg-actions-open" role="group" aria-label={t("session.message.rewindLabel")}>
        <span className="muted">{t(rewind.filesOnly ? "session.message.restoreFiles" : "session.message.restoreAll")}</span>
        <button className="danger" onClick={rewind.run} title={rewind.filesOnly ? t("session.message.filesOnlyTip") : undefined}>
          {t("session.message.rewind")}
        </button>
        <button onClick={() => setSure(false)}>{t("session.message.keep")}</button>
      </div>
    );
  }
  return (
    <div className="msg-actions" role="group" aria-label={t("session.message.actions")}>
      <button
        className="icon-button"
        onClick={copy}
        title={t(copied ? "session.message.copied" : "session.message.copy")}
        aria-label={t(copied ? "session.message.copied" : "session.message.copyLabel")}
      >
        {copied ? <CheckIcon /> : <CopyIcon />}
      </button>
      {rewind && (
        <button className="icon-button" onClick={() => setSure(true)} title={t("session.message.rewindTip")} aria-label={t("session.message.rewindHere")}>
          <RewindIcon />
        </button>
      )}
      {onFork && (
        <button className="icon-button" onClick={onFork} title={t("session.message.forkTip")} aria-label={t("session.message.fork")}>
          <ForkIcon />
        </button>
      )}
    </div>
  );
}

let pictureCount = 0;

// SetupCard shows the setup of the session's own worktree (SES-016): what
// was copied and run, the end of the output, and after a failure the
// choice to retry or start without it.
function SetupCard({ sid, item, onError }: { sid: string; item: Extract<Item, { kind: "setup" }>; onError: (err: unknown) => void }) {
  const [busy, setBusy] = useState(false);
  const act = (p: Promise<unknown>) => {
    setBusy(true);
    p.catch(onError).finally(() => setBusy(false));
  };
  const parts = [
    item.copied.length > 0 && t("session.setup.copied", { files: item.copied.join(", ") }),
    item.missing.length > 0 && t("session.setup.missing", { files: item.missing.join(", ") }),
  ].filter(Boolean);
  const title = t(
    item.status === "running"
      ? "session.setup.running"
      : item.status === "done"
        ? "session.setup.done"
        : item.status === "skipped"
          ? "session.setup.skipped"
          : "session.setup.failed",
  );
  return (
    <div className={`setup-card setup-${item.status}`} role={item.status === "failed" ? "alert" : undefined}>
      <div>
        <strong>{title}</strong>
        {parts.length > 0 && <span className="muted"> · {parts.join(" · ")}</span>}
      </div>
      {item.command && (
        <div className="muted">
          <code>{item.command}</code>
        </div>
      )}
      {item.error && <div className="error-text">{item.error}</div>}
      {item.output && (
        <details open={item.status === "failed"}>
          <summary className="muted">{t("session.setup.output")}</summary>
          <pre className="setup-output">{item.output}</pre>
        </details>
      )}
      {item.status === "failed" && (
        <div className="row">
          <button className="primary" disabled={busy} onClick={() => act(EngineService.RetrySetup(sid))}>
            {t("session.setup.retry")}
          </button>
          <button disabled={busy} onClick={() => act(EngineService.SkipSetup(sid))}>
            {t("session.setup.skip")}
          </button>
        </div>
      )}
    </div>
  );
}

// TodoList is the agent's latest to-do list (HRN-017), from the built-in
// harness or any external agent's plan. It folds to one line once the turn
// is over. A finished list shows only during the turn that finished it.
function TodoList({ entries, running, thisTurn }: { entries: { content: string; status: string }[]; running: boolean; thisTurn: boolean }) {
  const done = entries.filter((e) => e.status === "completed").length;
  const current = entries.find((e) => e.status === "in_progress");
  if (done === entries.length && (!running || !thisTurn)) return null;
  return (
    <details className="todo-list" open={running}>
      <summary>
        {t("session.todo", { done, total: entries.length })}
        {current ? ` · ${current.content}` : ""}
      </summary>
      <ul>
        {entries.map((e, i) => (
          <li key={i} className={`todo-${e.status}`}>
            <span aria-hidden="true">{e.status === "completed" ? "✓" : e.status === "in_progress" ? "•" : "○"}</span> {e.content}
          </li>
        ))}
      </ul>
    </details>
  );
}
