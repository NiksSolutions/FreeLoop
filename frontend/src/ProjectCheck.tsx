import { useEffect, useEffectEvent, useState } from "react";
import { visibleCommand } from "./a11y.ts";
import { t } from "./i18n.ts";
import { tNodes } from "./i18nNodes.tsx";
import { EngineService, type ProjectCheckInfo } from "./api.ts";

// ProjectCheck shows and sets a project's check (HRN-024) in the new-session form, beside
// its worktree scripts: the command Freeloop runs when a turn that changed files ends, how
// often a failure goes back to the agent and how long the command may take. What is set
// here overrides the project's .freeloop/check.yaml field by field. A file changed since it
// was approved applies in nothing until approved in Settings, and says so.

const FILE = ".freeloop/check.yaml";

// given is what a number field says, or null for an empty one.
const given = (typed: string): number | null => (typed.trim() === "" ? null : Number(typed));

export default function ProjectCheck({ projectId, onError }: { projectId: string; onError: (err: unknown) => void }) {
  const [info, setInfo] = useState<ProjectCheckInfo | null>(null);
  const [editing, setEditing] = useState(false);
  const [form, setForm] = useState({ command: "", rounds: "", minutes: "" });
  const load = () =>
    EngineService.ProjectCheck(projectId)
      .then((i) => {
        setInfo(i);
        setForm({ command: i.app.command, rounds: i.app.rounds == null ? "" : String(i.app.rounds), minutes: i.app.minutes ? String(i.app.minutes) : "" });
      })
      .catch(onError);
  const loadNow = useEffectEvent(load);
  useEffect(() => {
    loadNow();
  }, [projectId]);
  if (!info) return null;
  const command = info.effective.command;
  const save = () =>
    EngineService.SetProjectCheck(projectId, { command: form.command, rounds: given(form.rounds), minutes: given(form.minutes) ?? 0 })
      .then(() => {
        setEditing(false);
        load();
      })
      .catch(onError);

  return (
    <div className="worktree-scripts project-check">
      {info.repoError && <p className="banner warn">{info.repoError}</p>}
      {info.repoWaiting && <p className="banner warn">{tNodes("projectCheck.waiting", { file: <code>{FILE}</code> })}</p>}
      {!editing && (
        <p className="muted">
          {command ? (
            <>
              {t("projectCheck.label")} <code>{visibleCommand(command)}</code> · {info.app.command ? t("worktreeScripts.fromApp") : FILE}
            </>
          ) : (
            t("projectCheck.none")
          )}{" "}
          <button type="button" className="link" onClick={() => setEditing(true)}>
            {t(command ? "projectCheck.edit" : "projectCheck.add")}
          </button>
        </p>
      )}
      {editing && (
        <div className="worktree-scripts-form">
          <p className="muted">{tNodes("projectCheck.intro", { file: <code>{FILE}</code> })}</p>
          <label>
            {t("projectCheck.command")} <span className="muted">{t("projectCheck.commandHint")}</span>
            <input value={form.command} placeholder={info.repo.command} autoFocus onChange={(e) => setForm({ ...form, command: e.target.value })} />
          </label>
          <label>
            {t("projectCheck.rounds")} <span className="muted">{t("projectCheck.roundsHint")}</span>
            <input type="number" min={0} max={info.maxRounds} step={1} value={form.rounds} placeholder={String(info.repo.rounds ?? info.defaultRounds)} onChange={(e) => setForm({ ...form, rounds: e.target.value })} />
          </label>
          <label>
            {t("projectCheck.minutes")} <span className="muted">{t("projectCheck.minutesHint")}</span>
            <input type="number" min={1} max={info.maxMinutes} step={1} value={form.minutes} placeholder={String(info.repo.minutes || info.defaultMinutes)} onChange={(e) => setForm({ ...form, minutes: e.target.value })} />
          </label>
          <div className="row">
            <button type="button" className="primary" onClick={save}>
              {t("common.save")}
            </button>
            <button type="button" onClick={() => (setEditing(false), load())}>
              {t("common.cancel")}
            </button>
          </div>
        </div>
      )}
    </div>
  );
}
