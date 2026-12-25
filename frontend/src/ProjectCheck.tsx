import { useEffect, useEffectEvent, useState } from "react";
import { visibleCommand } from "./a11y.ts";
import { t } from "./i18n.ts";
import { EngineService, type ProjectCheckInfo } from "./api.ts";

// ProjectCheck shows and sets a project's check (HRN-024) in the new-session form, beside
// its worktree scripts: the command Freeloop runs when a turn that changed files ends.

export default function ProjectCheck({ projectId, onError }: { projectId: string; onError: (err: unknown) => void }) {
  const [info, setInfo] = useState<ProjectCheckInfo | null>(null);
  const [editing, setEditing] = useState(false);
  const [command, setCommand] = useState("");
  const load = () =>
    EngineService.ProjectCheck(projectId)
      .then((i) => {
        setInfo(i);
        setCommand(i.app.command);
      })
      .catch(onError);
  const loadNow = useEffectEvent(load);
  useEffect(() => {
    loadNow();
  }, [projectId]);
  if (!info) return null;
  const save = () =>
    EngineService.SetProjectCheck(projectId, { command })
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
