import { Clipboard } from "@wailsio/runtime";
import { inFileManager, isMac, primaryKey, showInFiles } from "./platform.ts";
import { nameStart } from "./paths.ts";
import { ask as askUser } from "./ask.ts";
import { isDemo } from "./demo.ts";
import { useCallback, useEffect, useEffectEvent, useLayoutEffect, useMemo, useRef, useState, useSyncExternalStore, type DragEvent, type KeyboardEvent } from "react";
import { insertMention, mentionAt, rankFiles, sessionFiles, type Mention } from "./mentions.ts";
import { commandHint, matchCommands, modeCommand, slashQuery, type SlashCommand } from "./commands.ts";
import { historyEntries, nextWord, onFirstLine, onLastLine, recallList, rememberPrompt, rightToLeft, searchPrompts, subscribeHistory, suggestion, type PastPrompt } from "./history.ts";
import { stageCall } from "./workflows.ts";
import WorkflowStrip from "./WorkflowStrip.tsx";
import {
  EngineService,
  MODES,
  modeName,
  type EnvironmentInfo,
  type OptimizerInfo,
  type HarnessInfo,
  type ProjectInfo,
  type ProjectSettings,
  type ProviderInfo,
  type Profile,
  type Session,
} from "./api.ts";
import type { Transcripts } from "./heldTranscripts.ts";
import { emptyTranscript, viewOf, type Item, type PermissionOption, type ToolItem } from "./transcript.ts";
import { rowAnswers } from "./attentionview.ts";
import { heardChange, pickLabel, visibleCommand } from "./a11y.ts";
import { useDismiss, useDismissOpen } from "./useDismiss.ts";
import { continueList, placeholder, resourceNote, tabAction } from "./composer.ts";
import { openSessionEvent } from "./ToolView.tsx";
import { firstApproval, noteApprovalTarget, revealApproval, useApprovalPlace } from "./approvalSight.ts";
import { isTextField } from "./shortcuts.ts";
import { ItemView, TodoList } from "./TranscriptItem.tsx";
import { AttachmentChips, useAttachments, type ComposerExtras } from "./ComposerAttachments.tsx";
import { useSessionCommands } from "./useSessionCommands.ts";
import { useConversationScroll } from "./useConversationScroll.ts";
import Tags from "./Tags.tsx";
import { pathsComeNatively } from "./attach.ts";
import SessionControls from "./SessionControls.tsx";
import SubagentBar from "./SubagentBar.tsx";
import SourceMark from "./SourceMark.tsx";
import GitMark from "./GitMark.tsx";
import { HoldBadge } from "./Hold.tsx";
import { contextHigh, contextLabel, contextShare, contextTitle } from "./contextMeter.ts";
import type { Source } from "./source.ts";
import { boxChange, commandWord, draftOf, forgetSent, rememberDraft, storeDraft } from "./drafts.ts";
import { subscribeKept, type Change } from "./kept.ts";
import { useKept } from "./useKept.ts";
import { CloseIcon, CompactIcon, InfoIcon, MoreIcon, PanelRightIcon, PaperclipIcon, PlugIcon, QueueIcon, SendIcon, StopIcon } from "./icons.tsx";
import SessionPanel, { showTool, type Tab as PanelTab } from "./SessionPanel.tsx";
import type { SettingsPage } from "./SessionSettings.tsx";
import { REVIEW_PLAN_EVENT } from "./PlanReview.tsx";
import { usePaletteActions } from "./Palette.tsx";
import DictateButton from "./Dictation.tsx";
import { insertDictation } from "./voice.ts";
import { COMMAND_ROOM, type PaletteItem } from "./palette.ts";
import { holdsPlace, readerScrolling, scrollsByKey, scrollsUpByKey, settledPlace } from "./scrollPlace.ts";
import { costText, estimate, formatCost, tallyCalls, withHelpers, type CostTally, type HelpersCostInfo, type PriceEntry } from "./cost.ts";
import { trustLines, trustStep } from "./trust.ts";
import { locale, t } from "./i18n.ts";
import { rewindCheck } from "./rewind.ts";
import { fromApp } from "./turnCheck.ts";
import { Options } from "./Options.tsx";

interface Props {
  session: Session;
  // The transcripts the window holds, of which this view follows its session's.
  transcripts: Transcripts;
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

// firstLine is a prompt's first line, marked when more follows.
function firstLine(text: string, rest = false): string {
  const at = text.indexOf("\n");
  if (at < 0) return text;
  return `${text.slice(0, at)}${rest && at === 0 ? "" : " "}…`;
}

// The right panel's open state is a per-viewer convenience; storage may be
// unavailable, so every access is guarded. Without a stored choice the panel
// starts open only where it fits beside the conversation.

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

// WATCHING matches the palette's actions for the session of a subagent its agent steers.
const WATCHING = /^(?:(?:allow|deny|show):.*|stop|report|close-pane|window|export-md|export-json|rename)$/;

// ApprovalJump announces a request waiting out of view, at the conversation's upper or
// lower edge (issue 107). It scrolls to the request's card and decides nothing.
function ApprovalJump({ side, onShow }: { side: "above" | "below"; onShow: () => void }) {
  return (
    <div className={`approval-jump approval-jump-${side}`}>
      <button type="button" title={t("session.approvalJump.tip")} onClick={onShow}>
        {t("session.approvalJump")} <span aria-hidden="true">{side === "above" ? "↑" : "↓"}</span>
      </button>
    </div>
  );
}

export default function SessionView({ session, transcripts, focus, prices, onForked, profiles, provider, providers, environment, harness, project, onProjectsChanged, allowBypass, configVersion, onError, onDeleted, onOpenWindow, knownTags = [], onOpenCompare, active = true, onClosePane, onPaneDrag, source, onRunAFK, onOpenModelSets, onOpenSettings, onShowRun }: Props) {
  const transcript = useSyncExternalStore(transcripts.subscribe, () => transcripts.all[session.id] ?? emptyTranscript);
  // The session of a subagent an agent started by itself (HRN-025) is there to watch: it
  // takes no message, mode or model, and has no panel, since its files, rules and cost are
  // those of the session it works for.
  const watched = session.subagent;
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
  const togglePanel = () => {
    if (!panelOpen && panelTab === "terminal" && !isTextField(document.activeElement)) toTerminal();
    setPanelOpen((open) => {
      if (split) return !open;
      try {
        localStorage.setItem(PANEL_KEY, open ? "0" : "1");
      } catch {
        // not remembered
      }
      return !open;
    });
  };
  const layoutBox = useRef<HTMLDivElement>(null);
  const [panelTab, setPanelTab] = useState<PanelTab>("approvals");
  // The keyboard goes with a user who asks for the terminal: to the one that shows, or to
  // its tab, where the one to come takes it (GUI-012).
  const [terminalAsked, setTerminalAsked] = useState(0);
  const toTerminal = () => setTerminalAsked((n) => n + 1);
  useLayoutEffect(() => {
    if (terminalAsked === 0) return;
    const panel = layoutBox.current?.querySelector(".panel");
    (panel?.querySelector<HTMLElement>(".terminal-box textarea") ?? panel?.querySelector<HTMLElement>(".tab-terminal"))?.focus();
  }, [terminalAsked]);
  // The commands an untrusted project's hooks would run, shown before the
  // user trusts it (EXT-005).
  // Kept as found and worded at each render, so a change of language shows at once.
  const [trustSettings, setTrustSettings] = useState<ProjectSettings | null>(null);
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
          return EngineService.SetProjectTrust(project.root, true, s.trustDigest).then(onProjectsChanged);
        })
        .catch((err) => onError(t("trust.unreadable", { name: project.name, error: String(err) })));
      return;
    }
    const list = trustHooks.join("\n");
    if (step === "confirm" && !(await askUser(t("trust.confirm", { name: project.name, list })))) return;
    EngineService.SetProjectTrust(project.root, true, trustSettings?.trustDigest ?? "").then(onProjectsChanged).catch(onError);
  };
  // Trust is taken back as it is given, by the user: the project's instructions,
  // .freeloop/ settings, hooks and skills stop applying, and trusting again approves
  // its hooks as they are then (SEC-006).
  const distrust = async () => {
    if (!project?.trusted) return;
    if (!(await askUser(t("trust.stopConfirm", { name: project.name })))) return;
    EngineService.SetProjectTrust(project.root, false, "").then(onProjectsChanged).catch(onError);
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
  // Or the user puts the banner away (HRN-020): stuck_dismissed in the transcript clears
  // it, and the message box takes the focus the × had.
  const dismissStuck = () =>
    EngineService.DismissStuck(session.id)
      .then(() => input.current?.focus())
      .catch(onError);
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
  // Kept for the session until sent or deleted, wherever the user goes meanwhile (SES-023).
  const draft = useSyncExternalStore(subscribeKept, () => draftOf(session.id));
  const setDraft = (next: Change<string>) => rememberDraft(session.id, next);
  useEffect(() => {
    const later = setTimeout(() => storeDraft(session.id, draft, EngineService.RedactText), 400);
    return () => clearTimeout(later);
  }, [session.id, draft]);
  // Leaving before the pause is over still writes it.
  useEffect(() => () => void storeDraft(session.id, draftOf(session.id), EngineService.RedactText), [session.id]);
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
  // The session's MCP servers, its workflow and the project's AFK run, and the slash
  // commands they make (MCP-007, WFL-002, WFL-008).
  const { mcp, refreshMcp, workflows, loadWorkflows, workflow, setWorkflow, afkRun, commands } = useSessionCommands({ session, view, modeAllowed, loc, onError });
  // MCP servers start in the background, so a picker opening asks again.
  const refreshMcpNow = useEffectEvent(refreshMcp);
  const slashClosed = slash === null;
  useEffect(() => {
    if (!slashClosed) refreshMcpNow();
  }, [slashClosed]);
  // What goes with the next message besides its text, kept until sent.
  const { attached, setAttached, pictures, dragging, setDragging, textFiles, setTextFiles, copied, setCopied, addFiles, copying, chooseFiles, dropPicture } = useAttachments(session.id, onError);
  // The resource picker's search, and the open prompt form.
  const [attaching, setAttaching] = useState<string | null>(null);
  // A click anywhere else closes the resource picker; its plug button toggles it.
  const attachPicker = useRef<HTMLDivElement>(null);
  const attachButton = useRef<HTMLButtonElement>(null);
  useDismissOpen(attaching !== null, attachPicker, attachButton, () => setAttaching(null));
  // typed is the /name typed in the box for it, "" when it was chosen elsewhere.
  const [promptForm, setPromptForm] = useState<{ command: SlashCommand; values: Record<string, string>; typed: string } | null>(null);
  // clearSent empties the box of the text a message took, once the engine has it, and
  // keeps what was typed since.
  const clearSent = (text: string) => forgetSent(session.id, { text }, EngineService.RedactText);
  // An MCP prompt runs at once; what leaves the box is the /name typed for it, if it was.
  const runPrompt = (c: SlashCommand, values: Record<string, string>, typed: string) => {
    if (!c.prompt) return;
    holdBottom.current = false;
    EngineService.RunMCPPrompt(session.id, c.prompt.server, c.prompt.name, values)
      .then((r) => {
        setPromptForm(null);
        if (typed) clearSent(typed);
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
  // Where the caret goes once the box shows the text a change put in it, with the focus:
  // placed as the text is drawn, never a frame later. A busy machine gets its frames late
  // and a window behind others none, and a late one moved the caret in what was typed
  // since, so dictated words went to the end of the box.
  const [caretTo, setCaretTo] = useState<{ text: string; at: number } | null>(null);
  useLayoutEffect(() => {
    const el = input.current;
    if (!caretTo || !el || el.value !== caretTo.text) return;
    el.focus();
    el.setSelectionRange(caretTo.at, caretTo.at);
  }, [caretTo]);
  // putText replaces the text and puts the caret at its end.
  const putText = (text: string) => {
    setDraft(text);
    setCaretAtEnd(true);
    setCaretTo({ text, at: text.length });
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
    setCaretTo({ text, at: caret });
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
    // Now, and again once the list is drawn, in case closing the palette moved it.
    input.current?.focus();
  };
  // Not a frame later: a late frame took the focus from a dialog opened since.
  useLayoutEffect(() => {
    if (historyOpen) input.current?.focus();
  }, [historyOpen]);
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
  // putIn makes the change a command, a stage or a rewind brings to the box (boxChange):
  // what is typed is replaced only once the user agrees (issue 118).
  const putIn = async (text: string, typedInBox = false) => {
    const change = boxChange(draftOf(session.id), text, typedInBox);
    if (!change) return input.current?.focus();
    if (change.ask && !(await askUser(t("composer.replaceDraft", { text: firstLine(text).trim().slice(0, 60) })))) return;
    putText(change.put);
  };
  // A command chosen as its /name is typed in the box (typedInBox), or from the palette
  // or a workflow, which leave what is typed.
  const chooseCommand = (c: SlashCommand, typedInBox = false) => {
    setSlash(null);
    if (c.mode) {
      setMode(c.mode);
      if (typedInBox) void putIn("", true);
      return;
    }
    if (c.prompt) {
      const word = typedInBox ? commandWord(draft) : "";
      if (c.prompt.arguments.length > 0) setPromptForm({ command: c, values: {}, typed: word });
      else runPrompt(c, {}, word);
      return;
    }
    void putIn(`/${c.name} `, typedInBox);
  };
  const choose = (path: string) => {
    const el = input.current;
    if (!el || !mention) return;
    const r = insertMention(draft, mention, el.selectionStart, path);
    setDraft(r.text);
    setMention(null);
    setCaretTo({ text: r.text, at: r.caret });
  };

  // Following the end, drawing earlier and later items, and a search hit's place.
  const { holdBottom, conversation, lastTop, lastInput, pointerDown, readerInput, readerMovedUp, toTheEnd, start, until, drawnRuns, drawEarlier, drawLater, drawTheEnd, focused, setAim, aims } = useConversationScroll({ view, focus, layoutBox });

  // A request waiting out of view is announced at the conversation's edge, since the
  // approval keys answer only a card on screen (issue 107). The control scrolls to the
  // card and decides nothing; the keys' grace period then runs from when it shows.
  const firstWaiting = view.waiting[0];
  const firstDrawnKey = drawnRuns[0]?.items[0]?.key;
  const approvalAt = useApprovalPlace(conversation, view.waiting.length, firstWaiting && firstDrawnKey !== undefined && Number(firstWaiting.key) < Number(firstDrawnKey) ? "above" : "below");
  const showApproval = () => {
    const box = conversation.current;
    const card = firstApproval(box);
    if (!box || !card) {
      // Not drawn: the jump a search hit makes draws it and what is around it.
      if (firstWaiting) setAim({ seq: Number(firstWaiting.key), n: ++aims.current });
      return;
    }
    const go = () => {
      if (!card.isConnected) return;
      holdBottom.current = true;
      revealApproval(card);
      // At the end the view goes on following it.
      holdBottom.current = settledPlace(true, toTheEnd(box));
    };
    go();
    // Items above have estimated heights until drawn; once more when they settle.
    setTimeout(go, 80);
  };

  useEffect(() => {
    if (!view.running) setQueued(0);
  }, [view.running]);

  // What the engine was given and has not taken yet. It belongs to the session, so one
  // that is left and opened again still says that its message is on the way, and does not
  // offer to send it a second time.
  const [sending, setSending] = useKept(session.id, "sending", 0);
  const accepting = sending > 0;
  const untilTaken = (sent: Promise<unknown>) => {
    setSending((n) => n + 1);
    void sent.catch(onError).finally(() => setSending((n) => Math.max(0, n - 1)));
  };
  // runStage has the engine run a stage of the session's workflow; typed, what was
  // typed leaves the box once accepted.
  // A stage the workflow's model set could not start, and why (WFL-014).
  const [blocked, setBlocked] = useState<{ command: string; text: string; typed: string | null; why: string } | null>(null);
  const runStage = (command: string, text: string, typed: string | null, onCurrent = false) => {
    holdBottom.current = false;
    const run = onCurrent ? EngineService.RunStageOnCurrent : EngineService.RunStage;
    untilTaken(
      run(session.id, command, text).then((res) => {
        if (res.blocked) {
          setBlocked({ command, text, typed, why: res.blocked });
          return;
        }
        setBlocked(null);
        if (typed !== null) clearSent(typed);
      }),
    );
  };
  // The stage strip's Next button (WFL-008): a stage that needs to know what it is
  // about waits in the composer for it; an AFK run opens its dialog; any other runs.
  const nextStage = (stage: { command: string; kind?: string; needsInput?: boolean }) => {
    if (!workflow) return;
    if (stage.kind === "afk") return onRunAFK?.(session.projectRoot, workflow.id, session.id);
    if (stage.needsInput) {
      void putIn(`/${stage.command} `);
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
      chooseCommand(prompt, true);
      return;
    }
    holdBottom.current = false;
    const sent = { attached, pictures, textFiles, copied } satisfies ComposerExtras;
    const typedText = draft;
    const images = pictures.map((p) => ({ mediaType: p.mediaType, data: p.data }));
    // Until the engine takes the message, which waits for an agent to
    // start (the first start may download it), the composer says so and
    // takes no second one. What is typed or attached meanwhile stays.
    const copies = copied.map((c) => ({ name: c.name, path: c.path }));
    const taken =
      attached.length > 0 || images.length > 0 || textFiles.length > 0 || copies.length > 0
        ? EngineService.PromptWith(session.id, { text, resources: attached, images, files: textFiles, copied: copies })
        : EngineService.Prompt(session.id, text);
    untilTaken(
      taken.then((r) => {
        forgetSent(session.id, { text: typedText, extras: sent }, EngineService.RedactText);
        sent.pictures.forEach((p) => URL.revokeObjectURL(p.url));
        if (r.queued) setQueued((n) => n + 1);
      }),
    );
  };

  const compactNow = () => {
    holdBottom.current = false;
    untilTaken(EngineService.Prompt(session.id, "/compact"));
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
      else if (action === "command") chooseCommand(slashMatches[Math.min(pick, slashMatches.length - 1)], true);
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
        chooseCommand(slashMatches[Math.min(pick, n - 1)], true);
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
    // ⇧↩ in a list starts its next item, or ends the list on an item left empty
    // (continueList). The change goes in as typing does, so undo takes it back.
    if (e.key === "Enter" && e.shiftKey && !e.altKey && !e.ctrlKey && !e.metaKey) {
      const el = e.currentTarget;
      const edit = continueList(el.value, el.selectionStart, el.selectionEnd);
      if (!edit) return;
      e.preventDefault();
      el.setSelectionRange(edit.from, edit.to);
      if (!(edit.insert ? document.execCommand("insertText", false, edit.insert) : document.execCommand("delete"))) {
        const text = el.value.slice(0, edit.from) + edit.insert + el.value.slice(edit.to);
        const at = edit.from + edit.insert.length;
        setDraft(text);
        recall.current = null;
        setCaretAtEnd(at === text.length);
        setCaretTo({ text, at });
      }
      return;
    }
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
  // A shell the app opens for the user can be long in coming, as a sign-in's in a container
  // yet to start. It has the keyboard, unless a message was begun meanwhile.
  const showShell = (opened: Promise<unknown>) => {
    const draft = draftOf(session.id);
    return opened
      .then(() => {
        setTerminalNonce((n) => n + 1);
        showPanel("terminal", draftOf(session.id) === draft);
      })
      .catch(onError);
  };
  const typeInstall = (o: OptimizerInfo) => showShell(EngineService.TypeOptimizerInstall(session.id, o.id).then(() => setOptimizerHelp(null)));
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
    // The message rewound to comes back to the box, in place of a draft once the user
    // agrees; one the app wrote does not, and leaves the draft.
    return EngineService.Rewind(session.id, seq)
      .then(() => (text ? putIn(text) : undefined))
      .catch(onError);
  };
  // What an item calls is the same functions from one render to the next, each going to
  // the latest, so ItemView can compare them and still skip an item that did not change.
  // The agent's own command to sign in, in a terminal tab (HRN-022).
  const signIn = () => showShell(EngineService.SignInAgent(session.id));
  // A review of the diff is added to what is already typed, for the user to edit and send.
  const review = (text: string) => {
    const now = draftOf(session.id);
    putText(now.trim() ? `${now.trimEnd()}\n\n${text}` : text);
  };
  const latestActions = useRef({ onError, rewind, fork, signIn, review });
  useLayoutEffect(() => {
    latestActions.current = { onError, rewind, fork, signIn, review };
  });
  const itemActions = useMemo(
    () => ({
      onError: (err: unknown) => latestActions.current.onError(err),
      onRewind: (seq: number, text: string) => void latestActions.current.rewind(seq, text),
      onFork: (seq: number) => void latestActions.current.fork(seq),
      onSignIn: () => void latestActions.current.signIn(),
      onReview: (text: string) => latestActions.current.review(text),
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
  // What the session's helpers cost, priced by the engine from their own transcripts,
  // read again when one of them changes state (HRN-023).
  // What a subagent of the agent's own used is among this session's own, or said to be
  // missing there (PRV-008).
  const helperKey = view.panel.helpers.filter((h) => !h.own).map((h) => h.sessionId + ":" + h.state).join(",");
  const [helpersCost, setHelpersCost] = useState<{ sid: string; cost: HelpersCostInfo } | null>(null);
  useEffect(() => {
    if (!helperKey) return;
    let live = true;
    EngineService.HelpersCost(session.id)
      .then((cost) => live && setHelpersCost({ sid: session.id, cost }))
      .catch(() => {});
    return () => {
      live = false;
    };
  }, [session.id, helperKey, prices]);
  const ownCost = partial ? t("session.earlier.counting") : costText(costs.session, costs.calls, view.measured);
  const costLabel = !partial && helperKey && helpersCost?.sid === session.id ? withHelpers(ownCost, costs.session, costs.calls, helpersCost.cost) : ownCost;

  // Everything this view shows a control for, for the palette (GUI-014).
  const showPanel = (tab: PanelTab, keyboard = true) => {
    setPanelTab(tab);
    if (!panelOpen) togglePanel();
    if (tab === "terminal" && keyboard) toTerminal();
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
  const runApp = () => showShell(EngineService.RunWorktreeScript(session.id));
  const rewindable = view.rewindable;
  const actionPrefix = `session:${session.id}:`;
  const act = (id: string, title: string, run: () => void, extra: Partial<PaletteItem> = {}): PaletteItem => ({
    id: actionPrefix + id,
    title,
    group: "This session",
    run,
    ...extra,
  });
  const decideOnce = (tool: ToolItem, o: PermissionOption) => {
    EngineService.Decide({ requestId: tool.permission!.requestId, optionId: o.optionId, reason: "", scope: "session" }).catch(onError);
  };
  const actions = () => !active ? [] : [
    ...waitingTools.flatMap((tool) => {
      const { allow, deny } = rowAnswers(tool, COMMAND_ROOM);
      const title = visibleCommand(tool.title);
      const denies = deny ? [act(`deny:${tool.toolCallId}`, t("session.palette.deny", { title }), () => decideOnce(tool, deny), { group: "Approval", keywords: "reject no" })] : [];
      // A search for "allow" finds the way to the card of what cannot be allowed here.
      const show = act(`show:${tool.toolCallId}`, t("session.palette.showRequest", { title }), () => showTool(tool.toolCallId), { group: "Approval", keywords: allow ? "" : "allow approve yes" });
      if (!allow) return [show, ...denies];
      // What it would allow: the call's title need not say the command.
      const command = visibleCommand(tool.permission?.command ?? "");
      return [act(`allow:${tool.toolCallId}`, t("session.palette.allowOnce", { title: command }), () => decideOnce(tool, allow), { group: "Approval", keywords: "approve yes", whole: true }), ...denies, show];
    }),
    ...(view.running ? [act("stop", t(watched ? "session.watched.stop" : "session.stopTurn"), () => EngineService.Cancel(session.id).catch(onError), { keywords: "cancel interrupt" })] : []),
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
        if ((await askUser(t("session.rewindConfirm")))) rewind(u.checkpointSeq!, fromApp(u.via) ? "" : u.text);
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
  ];
  usePaletteActions(() => (watched ? actions().filter((a) => WATCHING.test(a.id.slice(actionPrefix.length))) : actions()));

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
      <section className="session" data-file-drop-target={watched ? undefined : "session"} data-session-id={session.id}>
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
              <HoldBadge sessionId={session.id} by={session.heldBy} agent={harness && !harness.ownCommands ? "" : (harness?.name ?? source.name)} onOpenSettings={onOpenSettings && (() => onOpenSettings("environments"))} />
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
                {t(watched ? "session.header.ownSubagent" : "session.header.subagent")}{" "}
                <button className="link" onClick={() => openSessionEvent(session.parentId)}>
                  {t("session.header.openParent")}
                </button>
              </p>
            )}
            {!watched && <Tags tags={session.tags ?? []} known={knownTags} adding={tagging} onAdding={setTagging} onChange={setTags} />}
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
            {!watched && (
              <button className="icon-button" aria-label={t("session.panel")} onClick={togglePanel} aria-pressed={panelOpen && (active || !split)} title={t("session.panelTip")}>
                <PanelRightIcon />
              </button>
            )}
            <details className="export-menu" ref={moreMenu}>
              <summary className="icon-button" aria-label={t("session.moreLabel")} title={t("session.more")}>
                <MoreIcon />
              </summary>
              <div className="export-options">
                {otherProfiles.length > 0 && !watched && (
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
                {runCommand && !watched && (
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
                {!watched && <button onClick={fromMenu(() => setTagging(true))}>{t("session.menu.tag")}</button>}
                <button onClick={fromMenu(() => exportAs("markdown"))}>{t("session.exportMarkdown")}</button>
                <button onClick={fromMenu(() => exportAs("json"))}>{t("session.exportJson")}</button>
                {!watched && (
                  <>
                    <button onClick={fromMenu(archive)}>{t(archived ? "session.menu.unarchive" : "session.menu.archive")}</button>
                    {project?.trusted && <button onClick={fromMenu(distrust)}>{t("trust.stop")}</button>}
                    <hr />
                    <button className="danger" onClick={fromMenu(remove)}>
                      {t("session.menu.delete")}
                    </button>
                  </>
                )}
              </div>
            </details>
            {onClosePane && (
              <button className="icon-button pane-close" onClick={onClosePane} aria-label={t("session.closePane")} title={t("session.closePane")}>
                <CloseIcon />
              </button>
            )}
          </div>
        </header>
        {optimizerWarning && !warningDismissed && !watched && (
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
              <Options of={providers} />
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
        {untrusted && !watched && (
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
        {mode === "auto" && !watched && (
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
                <Options of={otherProfiles} />
              </select>
            )}
            <button className="icon-button stuck-dismiss" aria-label={t("session.dismiss")} title={t("session.stuck.dismissTip")} onClick={dismissStuck}>
              <CloseIcon />
            </button>
          </div>
        )}
        {mode === "bypass" && !watched && (
          <div className="banner error banner-slim" role="status" title={t("session.bypass.tip")}>
            <InfoIcon /> {t("session.bypass.banner")}
          </div>
        )}

        <div className="sr-only" role="status" aria-live="polite">
          {active && announcement}
        </div>
        {approvalAt === "above" && <ApprovalJump side="above" onShow={showApproval} />}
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
          {view.items.length === 0 && !partial && !watched && <p className="muted empty">{t("session.empty")}</p>}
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
        {approvalAt === "below" && <ApprovalJump side="below" onShow={showApproval} />}

        {promptForm && promptForm.command.prompt && (
          <form
            className="banner prompt-form"
            aria-label={t("session.prompt.label", { name: promptForm.command.name })}
            onSubmit={(e) => {
              e.preventDefault();
              runPrompt(promptForm.command, promptForm.values, promptForm.typed);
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
        {watched ? (
          <SubagentBar session={session} view={view} onError={onError} />
        ) : (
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
            <div ref={attachPicker} className="mention-picker attach-picker" role="dialog" aria-label={t("composer.resourcePicker.label")}>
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
                {mcp !== null && (mcp.resources ?? []).length === 0 && <li className="muted">{resourceNote(mcp)}</li>}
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
              {onOpenSettings && (
                <button
                  className="link attach-picker-add"
                  onClick={() => {
                    setAttaching(null);
                    onOpenSettings("mcp");
                  }}
                >
                  {t("composer.resourcePicker.add")}
                </button>
              )}
            </div>
          )}
          <AttachmentChips pictures={pictures} dropPicture={dropPicture} textFiles={textFiles} setTextFiles={setTextFiles} copied={copied} setCopied={setCopied} copying={copying} attached={attached} setAttached={setAttached} />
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
                    chooseCommand(c, true);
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
                      <Options of={workflows} label={(w) => w.reason ? t("composer.workflow.notApproved", { name: w.name }) : w.name} />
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
                      <Options of={optimizers} label={(o) => o.available ? o.name : t("composer.optimizer.unavailable", { name: o.name })} />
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
              {/* What goes with the message and Send stay together: short of room, they
                  move to a line of their own as one, and Send is never left alone. */}
              <span className="composer-tools">
                {/* Always there, also for adding a server: the picker says why it lists nothing. */}
                <button
                  ref={attachButton}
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
              </span>
            </div>
          </div>
        </div>
        )}
      </section>
      {panelOpen && (active || !split) && !watched && (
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
          onSignIn={harness?.signIn ? signIn : undefined}
          onJump={(seq) => setAim({ seq, n: ++aims.current })}
          onReview={itemActions.onReview}
          onClose={togglePanel}
          onError={itemActions.onError}
        />
      )}
    </div>
  );
}

