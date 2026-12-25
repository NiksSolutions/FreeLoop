import { useEffect, useEffectEvent, useState } from "react";
import { visibleCommand } from "./a11y.ts";
import { t } from "./i18n.ts";
import { EngineService, type ProjectCheckInfo } from "./api.ts";

// ProjectCheck shows and sets a project's check (HRN-024) in the new-session form, beside
// its worktree scripts: the command Freeloop runs when a turn that changed files ends, how
// often a failure goes back to the agent and how long the command may take.

// given is what a number field says, or null for the default, which a project keeps
// following: an empty field, or the default itself.
function given(typed: string, otherwise: number): number | null {
  const n = Number(typed);
  return typed.trim() === "" || n === otherwise ? null : n;
}

export default function ProjectCheck({ projectId, onError }: { projectId: string; onError: (err: unknown) => void }) {
  const [info, setInfo] = useState<ProjectCheckInfo | null>(null);
  const [editing, setEditing] = useState(false);
  const [command, setCommand] = useState("");
  // As typed, so that a field can be empty while it is changed.
  const [rounds, setRounds] = useState("");
  const [minutes, setMinutes] = useState("");
  const load = () =>
    EngineService.ProjectCheck(projectId)
      .then((i) => {
        setInfo(i);
        setCommand(i.app.command);
        setRounds(String(i.app.rounds ?? i.defaultRounds));
        setMinutes(String(i.app.minutes || i.defaultMinutes));
      })
      .catch(onError);
  const loadNow = useEffectEvent(load);
  useEffect(() => {
    loadNow();
  }, [projectId]);
  if (!info) return null;
  const save = () =>
    EngineService.SetProjectCheck(projectId, { command, rounds: given(rounds, info.defaultRounds), minutes: given(minutes, info.defaultMinutes) ?? 0 })
      .then(() => {
        setEditing(false);
        load();
      })
      .catch(onError);

  return (
    <div className="worktree-scripts project-check">
      {!editing && (
        <p className="muted">
          {info.effective.command ? (
            <>
              {t("projectCheck.label")} <code>{visibleCommand(info.effective.command)}</code>
            </>
          ) : (
            t("projectCheck.none")
          )}{" "}
          <button type="button" className="link" onClick={() => setEditing(true)}>
            {t(info.effective.command ? "projectCheck.edit" : "projectCheck.add")}
          </button>
        </p>
      )}
      {editing && (
        <div className="worktree-scripts-form">
          <p className="muted">{t("projectCheck.intro")}</p>
          <label>
            {t("projectCheck.command")} <span className="muted">{t("projectCheck.commandHint")}</span>
            <input value={command} autoFocus onChange={(e) => setCommand(e.target.value)} />
          </label>
          <label>
            {t("projectCheck.rounds")} <span className="muted">{t("projectCheck.roundsHint")}</span>
            <input type="number" min={0} max={info.maxRounds} step={1} value={rounds} onChange={(e) => setRounds(e.target.value)} />
          </label>
          <label>
            {t("projectCheck.minutes")} <span className="muted">{t("projectCheck.minutesHint")}</span>
            <input type="number" min={1} max={info.maxMinutes} step={1} value={minutes} onChange={(e) => setMinutes(e.target.value)} />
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
