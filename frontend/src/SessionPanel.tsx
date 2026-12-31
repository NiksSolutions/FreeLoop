import SessionSettings, { type SettingsPage } from "./SessionSettings.tsx";
import type { ModeChoice } from "./SessionControls.tsx";
import type { SourceNames } from "./sessionSettings.ts";
import { lazy, memo, Suspense, useEffect, useEffectEvent, useLayoutEffect, useRef, useState, type ReactNode } from "react";
import { visibleCommand } from "./a11y.ts";
import { scrollMotion, tabAfterKey } from "./a11y.ts";
import { describeRule } from "./Rules.tsx";
import RuleCall, { AllowsMCPNote, StarNote, useRuleForm } from "./RuleCall.tsx";
import { newRule } from "./rules.ts";
import { EngineService, type EnvironmentInfo, type ProviderInfo, type Rule, type Session } from "./api.ts";
import { ownInOrder, panelData, type HelperInfo, type SessionView, type ToolItem } from "./transcript.ts";
import { AskedBy, openSessionEvent } from "./ToolView.tsx";
import { HOLD_PLACE } from "./scrollPlace.ts";
import Splitter from "./Splitter.tsx";
import { clampPanel, PANEL_MIN, panelMax, setPanelWidth } from "./sizes.ts";
import DiffPanel from "./DiffPanel.tsx";
import { PlanPanel } from "./PlanReview.tsx";
import { planVersions } from "./planView.ts";
import FilesPanel from "./FilesPanel.tsx";
import { locale, t, type PlainKey } from "./i18n.ts";
import { AllowedIcon, CloseIcon, DiffIcon, FolderIcon, ForkIcon, GlobeIcon, NavIcon, PlanIcon, PlusIcon, TerminalIcon } from "./icons.tsx";
import { Short } from "./ShortTable.tsx";
import { tNodes } from "./i18nNodes.tsx";
// xterm.js is large; it loads when a terminal is first shown.
const TerminalPanel = lazy(() => import("./TerminalPanel.tsx"));
import PreviewPanel from "./PreviewPanel.tsx";
import { PathText } from "./PathText.tsx";
import { useSteady } from "./steady.ts";

// SessionPanel is the right panel of the main window (GUI-001): approvals,
// the diff against the session's base commit (GUI-005), and the session's
// details. It reads the same
// folded transcript as the conversation, so it never disagrees with it.

export type Tab = "approvals" | "plan" | "helpers" | "diff" | "files" | "terminal" | "preview" | "settings";

// Each tab's icon, which stands alone where the names do not fit.
const TAB_ICON: Record<Tab, ReactNode> = {
  approvals: <AllowedIcon />,
  plan: <PlanIcon />,
  helpers: <ForkIcon />,
  diff: <DiffIcon />,
  files: <FolderIcon />,
  terminal: <TerminalIcon />,
  preview: <GlobeIcon />,
  settings: <NavIcon name="general" />,
};

// fitTabs shows the tabs' names where they fit beside each other, the chosen tab's
// alone where only that fits, and icons alone in the narrowest panel. The tabs used to
// wrap onto a second row, which took a line from every view at the panel's usual
// width. The three are tried in one go, so nothing in between is drawn.
function fitTabs(list: HTMLElement) {
  for (const names of ["all", "chosen", "none"]) {
    list.dataset.names = names;
    if (list.scrollWidth <= list.clientWidth) return;
  }
}

// A rule's effect, as the list in the panel says it.
const EFFECT: Record<string, PlainKey> = { allow: "panel.rule.allow", deny: "panel.rule.deny" };
// Where a rule comes from, a session's own first: what is nearest to the work in hand
// is read first, and the rules for every session, often the longest list, last.
const RULE_GROUPS: { scope: string; title: PlainKey }[] = [
  { scope: "session", title: "panel.rules.forSession" },
  { scope: "project", title: "panel.rules.from.project" },
  { scope: "profile", title: "panel.rules.from.profile" },
  { scope: "environment", title: "panel.rules.from.environment" },
  { scope: "global", title: "panel.rules.forAll" },
];

// How a decision went and who made it, as the engine names them.
const OUTCOME = {
  allowed: "panel.decided.allowed",
  denied: "panel.decided.denied",
  cancelled: "panel.decided.cancelled",
} as const;
const ACTOR: Record<string, PlainKey> = {
  user: "panel.actor.user",
  mode: "panel.actor.mode",
  protected_path: "panel.actor.protectedPath",
  policy: "panel.actor.policy",
  rule: "panel.actor.rule",
  hook: "panel.actor.hook",
};
const SAVED_SCOPE: Record<string, PlainKey> = { session: "panel.scope.session", global: "panel.scope.global", project: "panel.scope.project" };

// decisionText says how a tool call was decided and by whom: "denied by rule".
function decisionText(outcome: string, actor: string): string {
  const who = ACTOR[actor] ? t(ACTOR[actor]) : actor;
  return Object.hasOwn(OUTCOME, outcome) ? t(OUTCOME[outcome as keyof typeof OUTCOME], { actor: who }) : t("panel.decided.other", { outcome, actor: who });
}

interface Props {
  // Shows a moment of the session in the conversation.
  onJump: (seq: number) => void;
  session: Session;
  tab: Tab;
  onTab: (t: Tab) => void;
  view: SessionView;
  provider?: ProviderInfo;
  environment?: EnvironmentInfo;
  configVersion: number;
  // The session's estimated cost, as the Settings tab shows it.
  costLabel: string;
  // What the Settings tab names and changes (GUI-055).
  names: SourceNames;
  modes: ModeChoice;
  onOtherModel: () => void;
  canContinue: boolean;
  onContinue: () => void;
  onOpenSettings?: (page: SettingsPage) => void;
  // Puts a review of the diff into the composer (GUI-019).
  onReview: (text: string) => void;
  // Changes when a terminal was opened elsewhere, to show it.
  terminalNonce: number;
  // Runs the agent's own sign-in in a terminal tab (HRN-022), for an agent that has one.
  onSignIn?: () => void;
  onClose: () => void;
  onError: (err: unknown) => void;
}

// showTool opens a tool card in the conversation and scrolls to it: in the
// active pane of the workspace (GUI-017), which is the one the panel,
// the palette and the keyboard act on.
export function showTool(toolCallId: string) {
  const sel = `[data-tool-call="${CSS.escape(toolCallId)}"]`;
  const el = document.querySelector(`.pane-active ${sel}`) ?? document.querySelector(sel);
  if (!el) return;
  if (el instanceof HTMLDetailsElement) el.open = true;
  // It may be inside a collapsed run of tool calls.
  for (let up = el.parentElement; up; up = up.parentElement) if (up instanceof HTMLDetailsElement) up.open = true;
  el.closest(".conversation")?.dispatchEvent(new Event(HOLD_PLACE));
  el.scrollIntoView({ block: "center", behavior: scrollMotion() });
}

// What the panel says of a helper's state; one it does not know is shown as given.
const HELPER_STATE: Record<string, PlainKey> = {
  working: "panel.helpers.working",
  done: "panel.helpers.done",
  failed: "panel.helpers.failed",
  stopped: "panel.helpers.stopped",
  waiting: "panel.helpers.waiting",
};

// OWN_SHOWN is how many subagents of the agent's own the tab lists before the user asks for
// the rest: a long session can have hundreds.
const OWN_SHOWN = 30;

// Helpers is the panel's Helpers tab: the sessions this one started to work for it, in the
// order started, each with its state and a link to it (HRN-023), and the subagents its
// agent started by itself (HRN-025).
function Helpers({ helpers }: { helpers: readonly HelperInfo[] }) {
  const [all, setAll] = useState(false);
  const started = helpers.filter((h) => !h.own);
  const own = ownInOrder(helpers);
  const listed = own.slice(0, all ? undefined : OWN_SHOWN);
  return (
    <>
      {started.length > 0 && (
        <>
          {own.length > 0 && <h3>{t("panel.tab.helpers")}</h3>}
          <p className="muted">{t("panel.helpers.intro")}</p>
          <ul className="helper-list">
            {started.map((h) => (
              <HelperRow key={h.sessionId} h={h} />
            ))}
          </ul>
        </>
      )}
      {own.length > 0 && (
        <>
          {started.length > 0 && <h3>{t("panel.helpers.own")}</h3>}
          <p className="muted">{t("panel.helpers.ownIntro")}</p>
          <ul className="helper-list">
            {listed.map((h) => (
              <HelperRow key={h.sessionId} h={h} />
            ))}
          </ul>
          {listed.length < own.length && (
            <button className="link" onClick={() => setAll(true)}>
              {t("panel.helpers.all", { count: own.length })}
            </button>
          )}
        </>
      )}
    </>
  );
}

const atWork = (h: HelperInfo) => h.state === "working" || h.state === "waiting";

function HelperRow({ h }: { h: HelperInfo }) {
  return (
    <li className="helper-row">
      <button className="link" onClick={() => openSessionEvent(h.sessionId)}>
        {h.name || t(h.own ? "panel.helpers.ownUnnamed" : "panel.helpers.unnamed")}
      </button>
      <span className={`helper-state helper-${h.state}`}>
        {Object.hasOwn(HELPER_STATE, h.state) ? t(HELPER_STATE[h.state]) : h.state}
        {h.state !== "working" && !h.own && ` · ${t(h.told ? "panel.helpers.told" : "panel.helpers.untold")}`}
      </span>
      {h.state === "waiting" && (
        <button className="link" onClick={() => openSessionEvent(h.sessionId)}>
          {t("panel.helpers.answer")}
        </button>
      )}
    </li>
  );
}

export default function SessionPanel({ session, tab, onTab: setTab, view, provider, environment, configVersion, costLabel, names, modes, onOtherModel, canContinue, onContinue, onOpenSettings, onReview, terminalNonce, onSignIn, onClose, onError, onJump }: Props) {
  const data = panelData(view);
  const plans = planVersions(view.items);
  // What a subagent of the agent's own asks waits in this session itself, under Approvals.
  const waitingHelpers = data.helpers.filter((h) => h.state === "waiting" && !h.own).length;
  const workingHelpers = data.helpers.filter(atWork).length;
  // Uncommitted files, from the latest git state.
  const dirty = view.git?.repo && view.git.dirty > 0 ? view.git.dirty : 0;
  // The panel's width, dragged by its left edge (GUI-032). Each tab has a usual width.
  const panelBox = useRef<HTMLElement>(null);
  const [width, setWidth] = useState(PANEL_MIN);
  useLayoutEffect(() => {
    if (panelBox.current) setWidth(panelBox.current.offsetWidth);
  }, [tab]);
  const available = () => panelBox.current?.parentElement?.clientWidth ?? window.innerWidth;
  const dragWidth = (px: number) => {
    const next = clampPanel(px, available());
    setPanelWidth(next);
    setWidth(next);
  };
  // After a draw that changed what the strip says (a badge, the Plan tab, another
  // language), the tab chosen or the fonts, which App sets on the page, and whenever the
  // strip's width changes. Not after every draw: it lays the page out up to three times,
  // and a streaming reply draws 50 a second.
  const tablist = useRef<HTMLDivElement>(null);
  const fitted = useRef("");
  useLayoutEffect(() => {
    const list = tablist.current;
    const now = tab + list?.textContent + document.documentElement.style.cssText;
    if (!list || fitted.current === now) return;
    fitted.current = now;
    fitTabs(list);
  });
  useEffect(() => {
    const list = tablist.current;
    if (!list) return;
    const seen = new ResizeObserver(() => fitTabs(list));
    seen.observe(list);
    return () => seen.disconnect();
  }, []);

  return (
    <aside ref={panelBox} className={tab === "plan" || tab === "diff" || tab === "files" || tab === "terminal" || tab === "preview" ? "panel panel-wide" : "panel"} aria-label={t("panel.label")}>
      <Splitter
        className="splitter-panel"
        label={t("panel.width")}
        value={width}
        min={PANEL_MIN}
        max={panelMax(available())}
        // Dragged or pressed to the right, it gets narrower.
        step={-16}
        fromPointer={(x) => (panelBox.current?.getBoundingClientRect().right ?? x) - x}
        onChange={dragWidth}
        onReset={() => {
          setPanelWidth(null);
          setWidth(panelBox.current?.offsetWidth ?? PANEL_MIN);
        }}
      />
      <div className="panel-tabs">
        <div
          ref={tablist}
          className="panel-tablist"
          role="tablist"
          aria-label={t("panel.tabs")}
          onKeyDown={(e) => {
            const tabs = [...e.currentTarget.querySelectorAll<HTMLElement>('[role="tab"]')];
            const next = tabAfterKey(e.key, tabs.indexOf(e.target as HTMLElement), tabs.length);
            if (next < 0) return;
            e.preventDefault();
            tabs[next].focus();
          }}
        >
          <TabButton id="approvals" tab={tab} setTab={setTab} name={t("panel.tab.approvals")}>
            {data.pending.length > 0 && <span className="badge badge-waiting_permission">{data.pending.length}</span>}
          </TabButton>
          {plans.length > 0 && (
            <TabButton id="plan" tab={tab} setTab={setTab} name={t("panel.tab.plan")}>
              {plans.at(-1)?.state === "waiting" && <span className="badge badge-waiting_permission">1</span>}
            </TabButton>
          )}
          {data.helpers.length > 0 && (
            <TabButton id="helpers" tab={tab} setTab={setTab} name={t("panel.tab.helpers")}>
              {waitingHelpers > 0 ? <span className="badge badge-waiting_permission">{waitingHelpers}</span> : workingHelpers > 0 && <span className="tab-count">{workingHelpers}</span>}
            </TabButton>
          )}
          <TabButton id="diff" tab={tab} setTab={setTab} name={t("panel.tab.diff")}>
            {dirty > 0 && <span className="tab-count">{dirty}</span>}
          </TabButton>
          <TabButton id="files" tab={tab} setTab={setTab} name={t("panel.tab.files")} />
          <TabButton id="terminal" tab={tab} setTab={setTab} name={t("panel.tab.terminal")} />
          <TabButton id="preview" tab={tab} setTab={setTab} name={t("panel.tab.preview")} />
          {/* The session's own settings, not something it shows: always the app's gear
              alone, at the strip's end beside the button that hides the panel. */}
          <TabButton id="settings" tab={tab} setTab={setTab} name={t("panel.tab.settings")} iconOnly />
        </div>
        <button className="panel-close" onClick={onClose} aria-label={t("panel.hide")} title={t("panel.hide")}>
          <CloseIcon />
        </button>
      </div>
      <div className="panel-body" role="tabpanel" id="panel-body" aria-labelledby={`panel-tab-${tab}`}>
        {tab === "approvals" && <Approvals session={session} configVersion={configVersion} settings={view.settings} pending={data.pending} decided={data.decided} locale={locale()} onError={onError} />}
        {tab === "plan" && <PlanPanel sid={session.id} items={view.items} onError={onError} />}
        {tab === "helpers" && <Helpers helpers={data.helpers} />}
        {tab === "diff" && <DiffPanel session={session} gitKey={JSON.stringify(view.git)} agentEdits={data.changes} locale={locale()} onReview={onReview} onError={onError} />}
        {tab === "files" && <FilesPanel session={session} gitKey={JSON.stringify(view.git) + data.changes.length} agentEdits={data.changes} locale={locale()} onError={onError} />}
        {tab === "terminal" && (
          <Suspense fallback={<p className="muted">{t("panel.loading")}</p>}>
            <TerminalPanel key={terminalNonce} session={session} agent={names.harness} onSignIn={onSignIn} onError={onError} />
          </Suspense>
        )}
        {tab === "preview" && <PreviewPanel session={session} onError={onError} />}
        {tab === "settings" && (
          <SessionSettings
            session={session}
            view={view}
            turns={data.turns}
            names={names}
            environmentName={environment?.name ?? (session.environmentId || t("settings.defaults.local"))}
            provider={provider}
            modes={modes}
            onOtherModel={onOtherModel}
            canContinue={canContinue}
            onContinue={onContinue}
            onOpenSettings={onOpenSettings}
            configVersion={configVersion}
            costLabel={costLabel}
            onJump={onJump}
            onError={onError}
          />
        )}
      </div>
    </aside>
  );
}

// A tab: its icon, its name, and what it counts. The name stays in the page where the
// strip shows icons alone (fitTabs), out of sight, so the tab is still called by it.
function TabButton({ id, tab, setTab, name, iconOnly, children }: { id: Tab; tab: Tab; setTab: (t: Tab) => void; name: string; iconOnly?: boolean; children?: ReactNode }) {
  return (
    <button
      role="tab"
      id={`panel-tab-${id}`}
      aria-selected={tab === id}
      aria-controls={tab === id ? "panel-body" : undefined}
      tabIndex={tab === id ? 0 : -1}
      className={`tab tab-${id}${tab === id ? " tab-on" : ""}`}
      aria-label={iconOnly ? name : undefined}
      title={name}
      onClick={(e) => {
        // A terminal takes the keyboard from its tab, which not every click gives it to.
        e.currentTarget.focus();
        setTab(id);
      }}
    >
      {TAB_ICON[id]}
      {!iconOnly && <span className="tab-name">{name}</span>}
      {children}
    </button>
  );
}

// What a session allows and denies without asking, and changing it (SEC-002): the
// rules by where they come from, the session's own first, and a long list opening on
// its first rows. Where a rule holds is its group's heading, so a row is the rule alone.
function SessionRules({ session, version, onError }: { session: Session; version: string; onError: (err: unknown) => void }) {
  const [rules, setRules] = useState<Rule[]>([]);
  const [adding, setAdding] = useState(false);
  const load = () =>
    EngineService.ListRules(session.id)
      .then((list) => setRules(list ?? []))
      .catch(onError);
  const loadNow = useEffectEvent(load);
  useEffect(() => {
    loadNow();
  }, [session.id, version]);
  const { form, ready, add, change } = useRuleForm(
    { effect: "allow", tool: "shell", pattern: "", scope: "session" },
    (rule) => (rule.scope === "session" ? EngineService.AddSessionRule(session.id, rule) : EngineService.AddRule(rule)).then(load),
    onError,
    true,
  );
  const remove = (r: Rule) => (r.scope === "session" ? EngineService.DeleteSessionRule(session.id, r) : EngineService.DeleteRule(r)).then(load).catch(onError);
  // A scope the list does not know is a group of its own, under the engine's name for it.
  const known = new Set(RULE_GROUPS.map((g) => g.scope));
  const groups = [
    ...RULE_GROUPS.map((g) => ({ scope: g.scope, title: t(g.title) })),
    ...[...new Set(rules.map((r) => String(r.scope)))].filter((scope) => !known.has(scope)).map((scope) => ({ scope, title: scope })),
  ]
    // Deny rules first in each group: they win, and a long group shows only its first rows.
    .map((g) => ({ ...g, rules: rules.filter((r) => String(r.scope) === g.scope).sort((a, b) => Number(b.effect === "deny") - Number(a.effect === "deny")) }))
    .filter((g) => g.rules.length > 0);
  const box = useRef<HTMLDivElement>(null);
  const steady = useSteady(box, rules.map(describeRule).join("\n"));
  return (
    <div data-rules={session.id} ref={box} onClickCapture={steady}>
      <div className="panel-heading">
        <h3>{t("panel.rules.title")}</h3>
        <button type="button" className="link panel-add" aria-expanded={adding} onClick={() => setAdding(!adding)}>
          <PlusIcon />
          {t("panel.rules.addOne")}
        </button>
      </div>
      {adding && (
        <form className="session-rule-form" onSubmit={add}>
          <p className="muted">{t("panel.rules.intro")}</p>
          <select value={form.effect} onChange={(e) => change({ effect: e.target.value })} aria-label={t("panel.rules.effect")}>
            <option value="allow">{t("panel.rules.allow")}</option>
            <option value="deny">{t("panel.rules.deny")}</option>
          </select>
          <RuleCall brief tool={form.tool} pattern={form.pattern} version={version} onChange={change} />
          <select value={form.scope} onChange={(e) => change({ scope: e.target.value })} aria-label={t("panel.rules.appliesTo")}>
            <option value="session">{t("panel.rules.forSession")}</option>
            <option value="global">{t("panel.rules.forAll")}</option>
          </select>
          <button type="submit" disabled={!ready}>
            {t("panel.rules.add")}
          </button>
          <AllowsMCPNote effect={form.effect} tool={form.tool} />
          <StarNote rule={newRule(form)} />
        </form>
      )}
      {rules.length === 0 && <p className="muted">{t("panel.rules.none")}</p>}
      {groups.map((g) => (
        <section key={g.scope} className="panel-rule-group" aria-label={g.title}>
          <h4>
            {g.title}
            <span className="tab-count">{g.rules.length}</span>
          </h4>
          <Short rows={g.rules}>
            {(shown) => (
              <ul className="panel-list panel-rows">
                {shown.map((r, i) => (
                  <li key={i} className="panel-rule">
                    <span className={`decision decision-${r.effect === "deny" ? "denied" : "allowed"}`}>{EFFECT[r.effect] ? t(EFFECT[r.effect]) : r.effect}</span>
                    <code>
                      <RuleText rule={r} />
                    </code>
                    {(r.scope === "session" || r.scope === "global") && (
                      <button type="button" className="panel-rule-remove" onClick={() => remove(r)} aria-label={t("panel.rules.remove", { rule: describeRule(r) })} title={t("common.remove")}>
                        <CloseIcon />
                      </button>
                    )}
                    {r.pending && <span className="muted panel-rule-note">{t("panel.rules.pending")}</span>}
                    {r.credential && <span className="warn-text panel-rule-note">{t("rules.credential")}</span>}
                    <StarNote rule={r} className="panel-rule-note" />
                  </li>
                ))}
              </ul>
            )}
          </Short>
        </section>
      ))}
    </div>
  );
}

// A rule as the list shows it: its tool, then its command or path, which wraps between
// its folders and words rather than inside a name.
function RuleText({ rule }: { rule: Rule }) {
  const pattern = rule.command || rule.path;
  if (!pattern) return <>{describeRule(rule)}</>;
  return (
    <>
      <span className="panel-rule-tool">{`${rule.tool}: `}</span>
      <PathText path={pattern} />
    </>
  );
}

// Pending is a waiting request in short. Quick answers only; the card in the conversation
// has the note, the scope for "Allow always" and the keyboard shortcuts.
function Pending({ item, onError }: { item: ToolItem; onError: (err: unknown) => void }) {
  const box = useRef<HTMLLIElement>(null);
  const steady = useSteady(box, item.permission?.requestId);
  const decide = (kind: string) => {
    const opt = item.permission?.options.find((o) => (kind === "reject" ? o.kind.startsWith("reject") : o.kind === kind));
    // A form is sent from its card, with its answers.
    if (!opt || (item.permission?.form && kind !== "reject")) return;
    EngineService.Decide({ requestId: item.permission!.requestId, optionId: opt.optionId, reason: "", scope: "session" }).catch(onError);
  };
  return (
    <li ref={box} onClickCapture={steady} className="panel-pending">
      <button className="link" onClick={() => showTool(item.toolCallId)}>
        {visibleCommand(item.title)}
      </button>
      <AskedBy asker={item.permission?.asker} />
      {item.permission?.command && <code>{visibleCommand(item.permission.command)}</code>}
      {item.permission?.paths?.map((p) => (
        <code key={p}>
          <PathText path={p} />
        </code>
      ))}
      <div className="row">
        {item.permission?.form ? (
          <button className="primary" onClick={() => showTool(item.toolCallId)}>
            {t("panel.approvals.answer")}
          </button>
        ) : (
          <button className="primary" onClick={() => decide("allow_once")}>
            {t("panel.approvals.allowOnce")}
          </button>
        )}
        <button className="danger" onClick={() => decide("reject")}>
          {item.permission?.form ? t("panel.approvals.decline") : t("panel.approvals.deny")}
        </button>
        {!item.permission?.form && <button onClick={() => showTool(item.toolCallId)}>{t("panel.approvals.more")}</button>}
      </div>
    </li>
  );
}

const Approvals = memo(function Approvals({
  session,
  configVersion,
  settings,
  pending,
  decided,
  onError,
}: {
  session: Session;
  configVersion: number;
  settings: number;
  pending: ToolItem[];
  decided: ToolItem[];
  // The language, so that its change draws the tab again.
  locale: string;
  onError: (err: unknown) => void;
}) {
  const saved = decided.filter((item) => item.permission?.decided?.persisted).length;
  return (
    <>
      {pending.length === 0 ? (
        <p className="muted panel-quiet">{t("panel.approvals.nothing")}</p>
      ) : (
        <>
          <h3>{t("panel.approvals.waiting")}</h3>
          <ul className="panel-list">
            {pending.map((item) => (
              <Pending key={item.toolCallId} item={item} onError={onError} />
            ))}
          </ul>
        </>
      )}
      {/* What was decided here before the rules: it is this session's own, and the
          rules for every session can be a long list. */}
      <h3>{t("panel.approvals.decided")}</h3>
      {decided.length === 0 && <p className="muted">{t("panel.approvals.noDecisions")}</p>}
      <Short rows={decided}>
        {(shown) => (
          <ul className="panel-list panel-rows">
            {shown.map((item) => {
              const d = item.permission!.decided!;
              return (
                <li key={item.toolCallId} className="panel-decision">
                  <button type="button" className="panel-jump" title={t("panel.held.show")} onClick={() => showTool(item.toolCallId)}>
                    {item.title}
                  </button>
                  <div className="panel-decision-how">
                    <span className={`decision decision-${d.outcome}`}>{decisionText(d.outcome, d.actor)}</span>
                    <AskedBy asker={item.permission!.asker} />
                    {d.reason && <span className="muted">{d.reason}</span>}
                    {d.persisted && (
                      <span className="muted">
                        {tNodes("panel.approvals.savedRule", {
                          rule: <code>{visibleCommand(d.persisted.command || d.persisted.path || d.persisted.tool)}</code>,
                          scope: SAVED_SCOPE[d.persisted.scope] ? t(SAVED_SCOPE[d.persisted.scope]) : d.persisted.scope,
                        })}
                      </span>
                    )}
                  </div>
                </li>
              );
            })}
          </ul>
        )}
      </Short>
      <SessionRules session={session} version={`${configVersion} ${settings} ${saved}`} onError={onError} />
    </>
  );
});
