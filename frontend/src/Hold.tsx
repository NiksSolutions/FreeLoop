import { useRef, useState } from "react";
import { EngineService, errorText, type SessionHold } from "./api.ts";
import { holdLines, holdLook, type HoldLook } from "./hold.ts";
import { t } from "./i18n.ts";
import { AlertIcon, BoxIcon, ServerIcon } from "./icons.tsx";
import { useDismiss } from "./useDismiss.ts";

const icon = (look: HoldLook) => (look.icon === "box" ? <BoxIcon /> : look.icon === "alert" ? <AlertIcon /> : <ServerIcon />);

// HoldMark says in the sidebar what holds a session, such as a sandbox (GUI-058): a small
// mark after its title, with the words in its tooltip and accessible name.
export function HoldMark({ by }: { by?: string }) {
  const look = holdLook(by);
  if (!look) return null;
  return (
    <span className={`hold-mark hold-${look.tone}`} role="img" aria-label={t(look.title)} title={t(look.title)}>
      {icon(look)}
    </span>
  );
}

// HoldBadge says it in the session's header, in a word, and opens to what the session may
// do: read when it opens, so it is what holds the session now. agent is as holdLines takes it.
export function HoldBadge({ sessionId, by, agent, onOpenSettings }: { sessionId: string; by?: string; agent: string; onOpenSettings?: () => void }) {
  const menu = useRef<HTMLDetailsElement>(null);
  const [hold, setHold] = useState<SessionHold | null>(null);
  const [failed, setFailed] = useState("");
  useDismiss(menu);
  const look = holdLook(by);
  if (!look) return null;
  const read = () => {
    if (!menu.current?.open) return;
    setFailed("");
    EngineService.SessionHold(sessionId)
      .then(setHold)
      .catch((err) => setFailed(errorText(err)));
  };
  return (
    <details className="hold-badge" ref={menu} onToggle={read}>
      <summary className={`hold-${look.tone}`} aria-label={t(look.label)} title={t(look.title)}>
        {icon(look)}
        <span className="hold-label">{t(look.label)}</span>
      </summary>
      <div className="hold-details">
        {hold && <strong>{hold.environment}</strong>}
        {hold && holdLines(hold, agent).map((line) => <p key={line}>{line}</p>)}
        {failed && <p className="error-text">{failed}</p>}
        {onOpenSettings && (
          <button type="button" className="link" onClick={onOpenSettings}>
            {t("hold.settings")}
          </button>
        )}
      </div>
    </details>
  );
}
