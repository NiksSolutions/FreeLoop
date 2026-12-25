import { useEffect, useEffectEvent, useState } from "react";
import { visibleCommand } from "./a11y.ts";
import { EngineService, type ProjectCheckInfo, type Session } from "./api.ts";
import { t } from "./i18n.ts";
import { tNodes } from "./i18nNodes.tsx";

// SessionCheck is the project's check in the session's Settings tab (HRN-024): the
// command, where it comes from, and a switch for this session. A project without one shows
// nothing, and neither does a helper's or a review's session, whose turns run none.

const FILE = ".freeloop/check.yaml";

export default function SessionCheck({ session, configVersion, onError }: { session: Session; configVersion: number; onError: (err: unknown) => void }) {
  const [info, setInfo] = useState<ProjectCheckInfo | null>(null);
  const failed = useEffectEvent((err: unknown) => onError(err));
  useEffect(() => {
    if (!session.projectId || session.parentId) return;
    let live = true;
    EngineService.ProjectCheck(session.projectId)
      .then((i) => live && setInfo(i))
      .catch(failed);
    return () => {
      live = false;
    };
  }, [session.id, session.projectId, session.parentId, session.status, configVersion]);
  if (!info?.trusted || !(info.effective.command || info.repoWaiting || info.repoError)) return null;
  const command = info.effective.command;
  return (
    <div className="session-check">
      <h4>{t("panel.settings.check")}</h4>
      {info.repoError && <p className="banner warn">{info.repoError}</p>}
      {info.repoWaiting && <p className="banner warn">{tNodes("projectCheck.waiting", { file: <code>{FILE}</code> })}</p>}
      {command && (
        <>
          <p>
            <code>{visibleCommand(command)}</code> <span className="muted">· {info.app.command ? t("worktreeScripts.fromApp") : FILE}</span>
          </p>
          <label className="row" title={t("panel.settings.checkTip")}>
            <input type="checkbox" checked={!session.checkOff} onChange={(e) => EngineService.SetSessionCheck(session.id, e.target.checked).catch(onError)} /> {t("panel.settings.checkSwitch")}
          </label>
        </>
      )}
    </div>
  );
}
