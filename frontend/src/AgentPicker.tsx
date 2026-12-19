import type { ReactNode } from "react";
import type { HarnessInfo, NodeNeed } from "./api.ts";
import SourceMark from "./SourceMark.tsx";
import type { Source } from "./source.ts";
import { t } from "./i18n.ts";

interface Props {
  agents: HarnessInfo[];
  // markOf is an agent's mark, the one its sessions show in the sidebar (GUI-034).
  markOf?: (harnessId: string) => Source;
  // defaultId is the agent new sessions take, whose row stands out.
  defaultId?: string;
  // action is the button an open row offers for an agent that can start here.
  action?: { label: (agent: HarnessInfo) => string; run: (agent: HarnessInfo) => void };
  // offer is what an agent that needs Node.js shows for it (HRN-022).
  offer: (need: NodeNeed) => ReactNode;
}

// AgentPicker lists the agents that sign in by themselves, on the Providers page and in
// the first-run guide (GUI-010): one panel of rows, each an agent's mark, its name and
// whether it can start here; a row opens on what the agent needs and the button that
// uses it. Agents come from their presets, never by name (HRN-001).
export default function AgentPicker({ agents, markOf, defaultId, action, offer }: Props) {
  return (
    <div className="agent-picker">
      <div className="agent-picker-head">{t("providers.agents.summary", { count: agents.length, ready: agents.filter((h) => !h.missing).length })}</div>
      <ul>
        {agents.map((h) => (
          <AgentRow key={h.id} agent={h} mark={markOf?.(h.id)} isDefault={defaultId === h.id} action={action} offer={offer} />
        ))}
      </ul>
    </div>
  );
}

function AgentRow({ agent: h, mark, isDefault, action, offer }: { agent: HarnessInfo; mark?: Source; isDefault: boolean; action: Props["action"]; offer: Props["offer"] }) {
  const status = h.node ? (
    <span className="agent-row-status warn-text">{t("providers.agents.needsNode")}</span>
  ) : h.missing ? (
    <span className="agent-row-status error-text">{t("providers.agents.unavailable")}</span>
  ) : (
    <span className="agent-row-status ok">{t("providers.agents.ready")}</span>
  );
  return (
    <li>
      <details className={isDefault ? "agent-row agent-row-default" : "agent-row"}>
        <summary>
          {mark ? <SourceMark source={mark} /> : <span className="source-mark" aria-hidden="true" />}
          <span className="agent-row-name">{h.name}</span>
          {isDefault && (
            <span className="badge" title={t("providers.agents.default")}>
              {t("providers.agents.defaultShort")}
            </span>
          )}
          {h.registry && (
            <span className="badge warn" title={t("agents.registry.untriedLong")}>
              {t("agents.registry.untried")}
            </span>
          )}
          {status}
        </summary>
        <div className="agent-row-body">
          {h.description && <p>{h.description}</p>}
          {h.notes && <p className="muted">{h.notes}</p>}
          {h.missing && !h.node && <p className="error-text">{h.missing}</p>}
          {h.node && offer(h.node)}
          {!h.missing && action && (
            <div className="row">
              <button className="primary" onClick={() => action.run(h)}>
                {action.label(h)}
              </button>
            </div>
          )}
        </div>
      </details>
    </li>
  );
}
