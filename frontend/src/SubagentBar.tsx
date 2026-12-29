import { EngineService, type Session } from "./api.ts";
import { t } from "./i18n.ts";
import { StopIcon } from "./icons.tsx";
import { openSessionEvent } from "./ToolView.tsx";
import { TodoList } from "./TranscriptItem.tsx";
import type { SessionView } from "./transcript.ts";

// SubagentBar stands where a session has its message box, in that of a subagent an agent
// started by itself (HRN-025): only that agent can write to it, and the user can stop it.
export default function SubagentBar({ session, view, onError }: { session: Session; view: SessionView; onError: (err: unknown) => void }) {
  return (
    <div className="composer">
      {view.plan.length > 0 && <TodoList entries={view.plan} running={view.running} thisTurn={view.planThisTurn} />}
      <div className="composer-box subagent-bar">
        <p className="muted">
          {t("session.watched")}{" "}
          <button className="link" onClick={() => openSessionEvent(session.parentId)}>
            {t("session.header.openParent")}
          </button>
        </p>
        {view.running && (
          <button
            className="danger icon-button"
            aria-label={t("session.watched.stop")}
            title={t("session.watched.stop")}
            onClick={() => EngineService.Cancel(session.id).catch(onError)}
          >
            <StopIcon />
          </button>
        )}
      </div>
    </div>
  );
}
