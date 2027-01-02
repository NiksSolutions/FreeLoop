import { visibleCommand } from "./a11y.ts";
import { useEffect, useEffectEvent, useState } from "react";
import { EngineService, modeName, type Config, type WorkflowSkill, type WorkflowStatus } from "./api.ts";
import { stageAction } from "./workflows.ts";
import { t, type PlainKey } from "./i18n.ts";
import { tNodes } from "./i18nNodes.tsx";
import ModelSets from "./ModelSets.tsx";
import { Options } from "./Options.tsx";
import { os } from "./platform.ts";
import { settingsSaver } from "./settingsSaver.ts";

// The Settings page for workflows (WFL-001, WFL-003): what each one's stages do,
// the skills it uses and what its AFK run will want allowed. Listing them runs
// nothing; a file's workflow is used only once approved as it is, and its skills
// install only when asked, into FreeLoop's own skill store.

interface Props {
  config: Config;
  // Rises when a config file changes, such as a file in workflows/.
  version: number;
  onSaved: (c: Config) => void;
  onError: (err: unknown) => void;
}

const SKILL_STATE: Record<string, PlainKey> = {
  installed: "workflows.skill.installed",
  changed: "workflows.skill.changed",
  outdated: "workflows.skill.outdated",
  other: "workflows.skill.other",
  missing: "workflows.skill.missing",
};

// stageLine says what a stage does, in which mode and with which skill.
function stageLine(kind: string, mode?: string, skill?: string): string {
  const action = stageAction(kind);
  if (mode && skill) return t("workflows.stage.inModeWithSkill", { action, mode: modeName(mode), skill });
  if (mode) return t("workflows.stage.inMode", { action, mode: modeName(mode) });
  if (skill) return t("workflows.stage.withSkill", { action, skill });
  return action;
}

// The sessions AFK runs start go through a queue (SES-025): this many at once, under
// the agents' account limits and the budgets, and none while paused. Why an issue
// waits shows on its Board card.
function RunSessions({ config, onError }: { config: Config; onError: (err: unknown) => void }) {
  const [q, setQ] = useState<{ paused: boolean; limit: number } | null>(null);
  const take = (v: unknown) => setQ(v as { paused: boolean; limit: number });
  const failed = useEffectEvent((err: unknown) => onError(err));
  useEffect(() => {
    EngineService.Queue().then(take).catch(failed);
  }, []);
  if (!q) return null;
  const limit = q.limit > 0 ? q.limit : 3;
  return (
    <section className="card" aria-label={t("queue.title")}>
      <h3>{t("queue.title")}</h3>
      <p className="muted">{t("queue.intro")}</p>
      <div className="row wrap">
        <label className="row">
          {t("queue.atOnce")}
          <input type="number" min={1} max={20} value={limit} onChange={(e) => EngineService.SetQueue(q.paused, Number(e.target.value)).then(take).catch(onError)} style={{ width: "4em" }} />
        </label>
        <button onClick={() => EngineService.SetQueue(!q.paused, q.limit).then(take).catch(onError)}>{q.paused ? t("queue.resume") : t("queue.pause")}</button>
        {q.paused && <span role="status">{t("queue.paused")}</span>}
      </div>
      <label className="row">
        <input type="checkbox" checked={!config.afk?.letSleep} onChange={(e) => settingsSaver.change({ afk: { letSleep: !e.target.checked } }).catch(onError)} />
        {t("queue.awake")}
      </label>
      <p className="muted">
        {t("queue.awakeHint")} {t(os === "mac" ? "phone.keepAwake.noteMac" : "phone.keepAwake.note")}
      </p>
    </section>
  );
}

export default function Workflows({ config, version, onSaved, onError }: Props) {
  const [list, setList] = useState<WorkflowStatus[] | null>(null);
  const [installing, setInstalling] = useState("");
  const [installed, setInstalled] = useState<Record<string, string>>({});
  const refresh = () =>
    EngineService.ListWorkflows()
      .then((l) => setList(l ?? []))
      .catch(onError);
  const refreshNow = useEffectEvent(refresh);
  useEffect(() => {
    refreshNow();
  }, [version]);

  const approve = (w: WorkflowStatus) =>
    EngineService.ApproveWorkflow(w.id, w.fingerprint)
      .then((c) => {
        onSaved(c);
        refresh();
      })
      .catch(onError);
  const install = (w: WorkflowStatus) => {
    setInstalling(w.id);
    // What was written and the list that shows it installed come in one render: set
    // apart, the card said "Installed …" beside "not installed" until the list came.
    EngineService.InstallWorkflowSkills(w.id)
      .then((names) =>
        EngineService.ListWorkflows().then((l) => {
          setList(l ?? []);
          setInstalled((old) => ({ ...old, [w.id]: names?.length ? t("workflows.installed", { names: names.join(", ") }) : t("workflows.nothingToInstall") }));
        }),
      )
      .catch(onError)
      .finally(() => setInstalling(""));
  };
  const setDefault = (id: string) => EngineService.SetDefaultWorkflow(id).then(onSaved).catch(onError);
  // WFL-013: the model set a workflow uses, kept in config.yaml, not in its file.
  const setModelSet = (w: WorkflowStatus, id: string) =>
    EngineService.SetWorkflowModelSet(w.id, id)
      .then((c) => {
        onSaved(c);
        refresh();
      })
      .catch(onError);
  const needsInstall = (skills: WorkflowSkill[] | null) => (skills ?? []).some((s) => s.shipped && (s.state === "missing" || s.state === "outdated"));

  return (
    <section className="page">
      <RunSessions config={config} onError={onError} />
      <h2>{t("settings.page.workflows")}</h2>
      <p className="muted">{t("workflows.intro")}</p>
      <div className="card form">
        <label>
          {t("workflows.forNewSessions")}
          <select value={config.defaults.workflow ?? ""} onChange={(e) => setDefault(e.target.value)}>
            <option value="">{t("workflows.off")}</option>
            <Options of={list ?? []} label={(w) => w.needsApproval ? t("composer.workflow.notApproved", { name: w.name }) : w.name} />
          </select>
          <span className="muted">{t("workflows.forNewSessionsHint")}</span>
        </label>
      </div>
      <ModelSets version={version} onSaved={(c) => {
        onSaved(c);
        refresh();
      }} onError={onError} />
      {list === null && <p className="muted">{t("workflows.loading")}</p>}
      {(list ?? []).map((w) => (
        <div className="card workflow-card" key={w.id} aria-label={w.name}>
          <h3>{w.name}</h3>
          {w.description && <p>{w.description}</p>}
          <p className="muted">
            {w.source ? t("workflows.fromFile", { source: w.source }) : t("workflows.builtIn")}{" "}
            {tNodes("workflows.backlog", { folder: <code>{w.backlog || "backlog"}</code>, prds: <code>{"prds/"}</code>, issues: <code>{"issues/"}</code> })}
          </p>
          {w.needsApproval && (
            <>
              <p>{t("workflows.notApproved")}</p>
              <p className="row">
                <button onClick={() => approve(w)}>{t("pending.approve")}</button>
              </p>
            </>
          )}
          <div className="form">
            <label>
              {t("workflows.modelSet")}
              <select value={w.modelSet ?? ""} onChange={(e) => setModelSet(w, e.target.value)}>
                <option value="">{t("workflows.modelSet.none")}</option>
                <Options of={config.modelSets ?? []} />
              </select>
              <span className="muted">{t("workflows.modelSet.hint")}</span>
            </label>
          </div>
          <h4>{t("workflows.stages")}</h4>
          <ol className="workflow-stages">
            {(w.stages ?? []).map((s) => (
              <li key={s.command}>
                <code>/{s.command}</code> {s.title}
                <span className="muted"> · {stageLine(s.kind, s.mode, s.skill)}</span>
              </li>
            ))}
          </ol>
          {(w.skills ?? []).length > 0 && (
            <>
              <h4>{t("workflows.skills")}</h4>
              <ul className="workflow-skills">
                {(w.skills ?? []).map((s) => (
                  <li key={s.name}>
                    <code>{s.name}</code> <span className={s.state === "missing" ? "error-text" : "muted"}>{SKILL_STATE[s.state] ? t(SKILL_STATE[s.state]) : s.state}</span>
                    {s.off && <span className="muted"> · {t("workflows.skill.off")}</span>}
                  </li>
                ))}
              </ul>
              {needsInstall(w.skills) && (
                <p className="row">
                  <button className="primary" disabled={installing === w.id} onClick={() => install(w)}>
                    {installing === w.id ? t("workflows.installing") : t("workflows.install")}
                  </button>
                  <span className="muted">{t("workflows.installNote")}</span>
                </p>
              )}
              {installed[w.id] && <p className="muted">{installed[w.id]}</p>}
            </>
          )}
          {(w.stages ?? []).some((s) => s.kind === "afk") && (
            <>
              <h4>{t("workflows.afkRun")}</h4>
              <p className="muted">
                {(w.afk.atOnce ?? 1) > 1
                  ? t(w.afk.sandbox ? "workflows.afk.planSeveralSandboxed" : "workflows.afk.planSeveral", { mode: modeName(w.afk.mode || "accept_edits"), count: w.afk.maxIssues || 10, atOnce: w.afk.atOnce ?? 1 })
                  : t(w.afk.sandbox ? "workflows.afk.planSandboxed" : "workflows.afk.plan", { mode: modeName(w.afk.mode || "accept_edits"), count: w.afk.maxIssues || 10 })}{" "}
                {w.review.off ? t("workflows.afk.noReview") : t("workflows.afk.review")}
              </p>
              {(w.afk.commands ?? []).length > 0 && (
                <p className="muted">
                  {tNodes("workflows.afk.commands", {
                    commands: (w.afk.commands ?? []).map((c, i) => (
                      <span key={c}>
                        {i > 0 && ", "}
                        <code>{visibleCommand(c)}</code>
                      </span>
                    )),
                  })}
                </p>
              )}
            </>
          )}
        </div>
      ))}
      <p className="muted">
        {tNodes("workflows.addAnother", { folder: <code>{"workflows"}</code> })} {tNodes("workflows.fields", { doc: <code>{"docs/DEVELOPING.md"}</code> })}
      </p>
    </section>
  );
}
