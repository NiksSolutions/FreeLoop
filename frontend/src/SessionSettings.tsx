import { useEffect, useEffectEvent, useRef, useState, type FormEvent, type ReactNode } from "react";
import ContextLimit from "./ContextLimit.tsx";
import ModelSees from "./ModelSees.tsx";
import SessionCheck from "./SessionCheck.tsx";
import { EngineService, type PolicyOverview, type ProviderInfo, type Rule, type Session, type SessionTools } from "./api.ts";
import { locale, t, type PlainKey } from "./i18n.ts";
import { ModeSelect, OptionSelect, useSessionOptions, type ModeChoice } from "./SessionControls.tsx";
import { folderRows, foldersNote, isProtectRule, rememberedElsewhere, runsOnRows, userProtected, type SettingRow, type SourceNames } from "./sessionSettings.ts";
import { HELD_BY, optimizerCounts, type SessionView } from "./transcript.ts";
import { useSteady } from "./steady.ts";

// SessionSettings is the session panel's Settings tab (GUI-055, issue 093): everything
// the session was made with and runs with now, in five groups, with the controls the
// composer's row has for what can change, the same for every harness (HRN-001).

// The Settings pages a group links to.
export type SettingsPage = "environments" | "mcp" | "skills";

interface Props {
  session: Session;
  view: SessionView;
  turns: number;
  names: SourceNames;
  environmentName: string;
  provider?: ProviderInfo;
  modes: ModeChoice;
  onOtherModel: () => void;
  // Continue with another profile or harness: what More actions lists.
  canContinue: boolean;
  onContinue: () => void;
  onOpenSettings?: (page: SettingsPage) => void;
  configVersion: number;
  costLabel: string;
  onJump: (seq: number) => void;
  onError: (err: unknown) => void;
}

// A rule's effect, as the list says it.
const EFFECT: Record<string, PlainKey> = { allow: "panel.rule.allow", deny: "panel.rule.deny" };

// How many of what the policy held are listed; the count covers them all.
const HELD_SHOWN = 50;

function Rows({ rows }: { rows: SettingRow[] }) {
  return (
    <dl className="panel-info">
      {rows.map((r) => (
        <div key={r.label}>
          <dt>{t(r.label)}</dt>
          <dd>{r.code ? <code>{r.value}</code> : r.value}</dd>
        </div>
      ))}
    </dl>
  );
}

function Group({ id, heading, children }: { id: string; heading: PlainKey; children: ReactNode }) {
  return (
    <section className="settings-group" aria-labelledby={`session-settings-${id}`}>
      <h3 id={`session-settings-${id}`}>{t(heading)}</h3>
      {children}
    </section>
  );
}

export default function SessionSettings(p: Props) {
  const { session, view, onError } = p;
  const { report, loading, choose, load } = useSessionOptions(session.id, view.models + view.settings, p.onOtherModel, onError);
  const options = report?.options ?? [];
  const [tools, setTools] = useState<SessionTools | null>(null);
  const failed = useEffectEvent((err: unknown) => onError(err));
  // Again when the folders change: a running agent's then differ from what it started with.
  const folderList = (session.folders ?? []).join("\n");
  useEffect(() => {
    EngineService.SessionTools(session.id)
      .then(setTools)
      .catch(failed);
  }, [session.id, p.configVersion, view.status, folderList]);
  const link = (page: SettingsPage, name: PlainKey) =>
    p.onOpenSettings && (
      <button type="button" className="link" title={t("panel.settings.changeTip", { page: t(name) })} onClick={() => p.onOpenSettings?.(page)}>
        {t("panel.settings.change")}
      </button>
    );

  return (
    <>
      <Group id="runs-on" heading="panel.settings.runsOn">
        <Rows rows={runsOnRows(session, p.names, options)} />
        <div className="session-settings-controls">
          {options.map((o) => (
            <OptionSelect key={o.id} o={o} onChoose={choose} named />
          ))}
          {report?.unknown && (
            <button type="button" onClick={load} disabled={loading} title={t("controls.loadHint")}>
              {loading ? t("controls.loading") : t("controls.load")}
            </button>
          )}
          {report?.note && <span className="muted session-control-note">{report.note}</span>}
        </div>
        {p.canContinue && (
          <p>
            <button type="button" disabled={view.running} title={t("panel.settings.continueWithTip")} onClick={p.onContinue}>
              {t("panel.settings.continueWith")}
            </button>
          </p>
        )}
      </Group>
      <Group id="permissions" heading="panel.settings.permissions">
        <div className="session-settings-controls">
          <ModeSelect {...p.modes} named />
        </div>
        <ProtectedPaths session={session} view={view} configVersion={p.configVersion} onError={onError} />
        <SessionRules session={session} view={view} configVersion={p.configVersion} onError={onError} />
      </Group>
      <Group id="folders" heading="panel.settings.folders">
        <Rows rows={folderRows(session)} />
        <AddedFolders session={session} tools={tools} onError={onError} />
        <p className="muted">{t(foldersNote(session))}</p>
      </Group>
      <Group id="tools" heading="panel.settings.tools">
        <dl className="panel-info">
          <div>
            <dt>{t("settings.defaults.environment")}</dt>
            <dd>
              {p.environmentName} {link("environments", "settings.page.environments")}
              {session.heldBy === "outside" && <span className="warn-text hold-note">{t("hold.outsideTitle")}</span>}
            </dd>
          </div>
          <div>
            <dt>{t("settings.page.mcp")}</dt>
            <dd>
              {tools && ((tools.mcpServers ?? []).length > 0 ? (tools.mcpServers ?? []).join(", ") : t("panel.settings.mcpNone"))} {link("mcp", "settings.page.mcp")}
            </dd>
          </div>
          <div>
            <dt>{t("settings.page.skills")}</dt>
            <dd>
              {tools && ((tools.skills ?? []).length > 0 ? (tools.skills ?? []).join(", ") : t("panel.settings.skillsNone"))} {link("skills", "settings.page.skills")}
            </dd>
          </div>
        </dl>
        {tools?.started && (
          <>
            <p className="muted">
              {t("panel.settings.started")} {tools.changed && <strong>{t("panel.settings.changed")}</strong>}
            </p>
            {/* SES-026: so a running agent takes up what changed (issue 098). */}
            <p>
              {tools.restartPending ? (
                <span className="muted" role="status">
                  {t("panel.settings.restartPending")}
                </span>
              ) : (
                <button
                  type="button"
                  title={t("panel.settings.restartTip")}
                  onClick={() =>
                    EngineService.RestartAgent(session.id)
                      .then(() => EngineService.SessionTools(session.id))
                      .then(setTools)
                      .catch(onError)
                  }
                >
                  {t("panel.settings.restart")}
                </button>
              )}
            </p>
          </>
        )}
        <SessionCheck session={session} configVersion={p.configVersion} onError={onError} />
      </Group>
      <Group id="details" heading="panel.settings.details">
        <Details {...p} />
      </Group>
      <ModelSees records={view.modelContext} />
    </>
  );
}

// ProtectedPaths are the paths no tool may touch in this session (SEC-022, issue 094):
// those the user protected, for this session or for all, each with Remove, the way to
// add one, and the ones built into the app, which no setting removes.
// AddedFolders are the folders the user gave the session besides its own (ENV-011),
// each with Remove and Remember for this project (issue 097), and Add a folder…, whose
// picker the engine opens: the page names no path. A session that cannot take one yet
// says why, as the engine words it (HRN-001).
function AddedFolders({ session, tools, onError }: { session: Session; tools: SessionTools | null; onError: (err: unknown) => void }) {
  const folders = session.folders ?? [];
  const [refusal, setRefusal] = useState<string | null>(null);
  const [remembered, setRemembered] = useState<string[]>([]);
  const [nextStart, setNextStart] = useState(false);
  const failed = useEffectEvent((err: unknown) => onError(err));
  const shown = (f: { refusal: string; remembered: string[] | null; nextStart: boolean }) => {
    setRefusal(f.refusal);
    setRemembered(f.remembered ?? []);
    setNextStart(f.nextStart);
  };
  const listed = folders.join("\n");
  useEffect(() => {
    let live = true;
    EngineService.SessionFolders(session.id)
      .then((f) => live && shown(f))
      .catch(failed);
    return () => {
      live = false;
    };
  }, [session.id, listed]);
  const add = () => EngineService.AddSessionFolder(session.id).catch(onError);
  const remove = (path: string) => EngineService.RemoveSessionFolder(session.id, path).catch(onError);
  const remember = (path: string, on: boolean) => EngineService.RememberSessionFolder(session.id, path, on).then(shown).catch(onError);
  const elsewhere = rememberedElsewhere(folders, remembered);
  return (
    <>
      {folders.length > 0 && (
        <>
          <h4>{t("panel.settings.added")}</h4>
          <ul className="panel-list added-folders">
            {folders.map((f) => (
              <li key={f} className="row wrap">
                <code>{f}</code>
                <label className="row muted" title={t("panel.settings.rememberTip")}>
                  <input type="checkbox" checked={remembered.includes(f)} onChange={(e) => remember(f, e.target.checked)} /> {t("panel.settings.remember")}
                </label>
                <button type="button" className="link" aria-label={t("panel.settings.removeFolder", { path: f })} onClick={() => remove(f)}>
                  {t("common.remove")}
                </button>
              </li>
            ))}
          </ul>
        </>
      )}
      {tools?.started && folders.length > 0 && <p className="muted">{t(tools.foldersDirect ? "panel.settings.foldersGiven" : "panel.settings.foldersViaApp")}</p>}
      {nextStart && <p className="muted">{t("panel.settings.foldersNextStart")}</p>}
      {elsewhere.length > 0 && (
        <>
          <h4>{t("panel.settings.rememberedOnly")}</h4>
          <ul className="panel-list remembered-folders">
            {elsewhere.map((f) => (
              <li key={f} className="row">
                <code>{f}</code>
                <button type="button" className="link" aria-label={t("panel.settings.forgetFor", { path: f })} onClick={() => remember(f, false)}>
                  {t("panel.settings.forget")}
                </button>
              </li>
            ))}
          </ul>
        </>
      )}
      {refusal === "" && (
        <>
          <p className="muted">{t("panel.settings.addedHint")}</p>
          <p>
            <button type="button" onClick={add}>
              {t("panel.settings.addFolder")}
            </button>
          </p>
        </>
      )}
      {refusal && <p className="muted">{t("panel.settings.noFolders", { why: refusal })}</p>}
    </>
  );
}

function ProtectedPaths({ session, view, configVersion, onError }: { session: Session; view: SessionView; configVersion: number; onError: (err: unknown) => void }) {
  const [rules, setRules] = useState<Rule[]>([]);
  const [builtin, setBuiltin] = useState<PolicyOverview | null>(null);
  const [path, setPath] = useState("");
  const [global, setGlobal] = useState(false);
  const failed = useEffectEvent((err: unknown) => onError(err));
  const load = () =>
    EngineService.ListRules(session.id)
      .then((list) => setRules(userProtected(list ?? [])))
      .catch(onError);
  const loadNow = useEffectEvent(load);
  useEffect(() => {
    loadNow();
  }, [session.id, configVersion, view.settings]);
  useEffect(() => {
    EngineService.PolicyOverview({ sessionId: session.id } as never)
      .then(setBuiltin)
      .catch(failed);
  }, [session.id]);
  const protect = (e: FormEvent) => {
    e.preventDefault();
    EngineService.ProtectPath(session.id, path, global)
      .then(() => {
        setPath("");
        load();
      })
      .catch(onError);
  };
  const remove = (r: Rule) => (r.scope === "session" ? EngineService.DeleteSessionRule(session.id, r) : EngineService.DeleteRule(r)).then(load).catch(onError);
  const box = useRef<HTMLUListElement>(null);
  const steady = useSteady(box, rules.map((r) => r.path).join("\n"));
  return (
    <>
      <h4>{t("rules.protected.title")}</h4>
      <p className="muted">{t("panel.protect.hint")}</p>
      {rules.length === 0 && <p className="muted">{t("panel.protect.none")}</p>}
      <ul className="panel-list protected-paths" ref={box} onClickCapture={steady}>
        {rules.map((r) => (
          <li key={`${r.scope}:${r.path}`} className="row">
            <code>{r.path}</code>
            <span className="muted">{r.scope === "session" ? t("panel.protect.forSession") : t("panel.protect.forAll")}</span>
            <button type="button" className="link" aria-label={t("panel.protect.removeFor", { path: r.path ?? "" })} onClick={() => remove(r)}>
              {t("common.remove")}
            </button>
          </li>
        ))}
      </ul>
      <form className="protect-path row wrap" onSubmit={protect}>
        <input value={path} onChange={(e) => setPath(e.target.value)} aria-label={t("panel.protect.path")} placeholder={t("panel.protect.placeholder")} />
        <button
          type="button"
          onClick={() =>
            EngineService.ChooseFolder()
              .then((p) => p && setPath(p))
              .catch(onError)
          }
        >
          {t("newSession.choose")}
        </button>
        <select value={global ? "global" : "session"} onChange={(e) => setGlobal(e.target.value === "global")} aria-label={t("panel.protect.scope")}>
          <option value="session">{t("panel.protect.forSession")}</option>
          <option value="global">{t("panel.protect.forAll")}</option>
        </select>
        <button type="submit" disabled={!path.trim()}>
          {t("panel.protect.button")}
        </button>
      </form>
      {builtin && (
        <details className="protected-builtin">
          <summary>{t("panel.protect.builtin")}</summary>
          <p className="muted">{t("rules.protected.always")}</p>
          <ul className="policy-paths">
            {(builtin.protected ?? []).map((x) => (
              <li key={x}>
                <code>{x}</code>
              </li>
            ))}
          </ul>
          <p className="muted">
            {t("rules.protected.neverWritten", { paths: (builtin.neverWritten ?? []).join(", ") })}{" "}
            {t("rules.protected.actedOnLater", { paths: (builtin.actedOnLater ?? []).join(", ") })} {t("rules.protected.secrets")}
          </p>
        </details>
      )}
    </>
  );
}

// SessionRules lists the session's own rules; the Approvals tab adds and removes them.
function SessionRules({ session, view, configVersion, onError }: { session: Session; view: SessionView; configVersion: number; onError: (err: unknown) => void }) {
  const [rules, setRules] = useState<Rule[]>([]);
  // Refetched when a decision may have saved a rule or the files changed.
  const saved = view.items.filter((i) => i.kind === "tool" && i.permission?.decided?.persisted).length;
  const failed = useEffectEvent((err: unknown) => onError(err));
  useEffect(() => {
    EngineService.ListRules(session.id)
      .then((list) => setRules((list ?? []).filter((r) => r.scope === "session" && !isProtectRule(r))))
      .catch(failed);
  }, [session.id, saved, configVersion, view.settings]);
  return (
    <>
      <h4>{t("panel.sessionRules.title")}</h4>
      {rules.length === 0 && <p className="muted">{t("panel.sessionRules.none")}</p>}
      <ul className="panel-list">
        {rules.map((r, i) => (
          <li key={i} className="row">
            <span className={`decision decision-${r.effect === "deny" ? "denied" : "allowed"}`}>{EFFECT[r.effect] ? t(EFFECT[r.effect]) : r.effect}</span>
            <code>
              {r.tool}
              {r.command ? `: ${r.command}` : r.path ? `: ${r.path}` : ""}
            </code>
          </li>
        ))}
      </ul>
      {rules.length > 0 && <p className="muted">{t("panel.sessionRules.note")}</p>}
    </>
  );
}

// Details is the rest of what Info showed: status, git, usage, what the policy held,
// the optimizer's savings, ports and IDs.
function Details({ session, view, turns, costLabel, onJump, onError }: Props) {
  // What the token optimizer did (HRN-019). Its savings are its own report, which
  // not every optimizer has, so no answer shows only the count.
  const optimized = optimizerCounts(view, !!session.optimizer);
  const [savings, setSavings] = useState<{ input: number; saved: number } | null>(null);
  useEffect(() => {
    if (!session.optimizer) return setSavings(null);
    EngineService.OptimizerSavings(session.id)
      .then((s) => setSavings(s && s.input > 0 ? s : null))
      .catch(() => setSavings(null));
  }, [session.id, session.optimizer, turns]);
  const u = view.usage;
  // Each row's label is a catalogue key, translated as it renders. The thousands of
  // tokens are written as they always were, 1000k rather than 1,000k.
  const rows: [PlainKey, ReactNode][] = [
    ["panel.info.status", view.status ?? session.status],
    ...((session.tags ?? []).length > 0 ? ([["tags.label", (session.tags ?? []).join(", ")]] as [PlainKey, ReactNode][]) : []),
    ["panel.info.branch", view.git?.repo ? view.git.branch || t("panel.info.detached") : t("panel.info.noRepo")],
    ["panel.info.baseCommit", session.baseCommit ? <code title={session.baseCommit}>{session.baseCommit.slice(0, 12)}</code> : t("panel.info.none")],
    ["panel.info.turns", turns],
    ["panel.info.inputTokens", u.inputTokens.toLocaleString(locale())],
    ["panel.info.cacheTokens", `${u.cacheReadTokens.toLocaleString(locale())} / ${u.cacheWriteTokens.toLocaleString(locale())}`],
    ["panel.info.outputTokens", u.outputTokens.toLocaleString(locale())],
    ...(view.context
      ? ([
          [
            "panel.info.context",
            view.context.window > 0
              ? t("panel.info.contextShare", { share: Math.round((100 * view.context.tokens) / view.context.window), window: String(Math.round(view.context.window / 1000)) })
              : t("panel.info.contextTokens", { tokens: String(Math.round(view.context.tokens / 1000)) }),
          ],
        ] as [PlainKey, ReactNode][])
      : []),
    ...(session.providerId && session.model
      ? ([["panel.info.contextLimit", <ContextLimit key={`${session.providerId}/${session.model}`} providerId={session.providerId} model={session.model} onError={onError} />]] as [PlainKey, ReactNode][])
      : []),
    ["panel.info.cost", costLabel],
    ["panel.info.held", view.held.length === 0 ? t("panel.info.heldNone") : t("panel.info.heldCount", { count: view.held.length })],
    ...(session.optimizer
      ? ([
          [
            "pending.kind.optimizer",
            savings
              ? t("panel.info.optimizerSaved", { rewritten: optimized.rewritten, commands: optimized.commands, saved: savings.saved, input: savings.input })
              : t("panel.info.optimizer", { rewritten: optimized.rewritten, commands: optimized.commands }),
          ],
        ] as [PlainKey, ReactNode][])
      : []),
    ...(session.portBase > 0 ? ([["panel.info.ports", `${session.portBase}–${session.portBase + 9}`]] as [PlainKey, ReactNode][]) : []),
    ["panel.info.sessionId", <code>{session.id}</code>],
  ];
  return (
    <>
      <dl className="panel-info">
        {rows.map(([k, v]) => (
          <div key={k}>
            <dt>{t(k)}</dt>
            <dd>{v}</dd>
          </div>
        ))}
      </dl>
      {view.held.length > 0 && (
        <>
          <h4>{t("panel.info.held")}</h4>
          <ul className="panel-list held-list">
            {view.held
              .slice(-HELD_SHOWN)
              .reverse()
              .map((h, i) => (
                <li key={`${h.seq}-${i}`}>
                  <button className="link" title={t("panel.held.show")} onClick={() => onJump(h.seq)}>
                    <code>{h.what}</code>
                  </button>
                  <div className="muted">
                    {HELD_BY[h.kind] ?? h.kind.replace(/_/g, " ")}
                    {h.reason ? `: ${h.reason}` : ""}
                  </div>
                </li>
              ))}
          </ul>
          {view.held.length > HELD_SHOWN && <p className="muted">{t("panel.held.latest", { shown: HELD_SHOWN, total: view.held.length })}</p>}
        </>
      )}
    </>
  );
}
