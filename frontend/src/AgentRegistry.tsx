import { Browser } from "@wailsio/runtime";
import { useEffect, useEffectEvent, useState } from "react";
import { EngineService, type RegistryAgent } from "./api.ts";
import { visibleCommand } from "./a11y.ts";
import { action, matches, runs } from "./agentRegistry.ts";
import { ask } from "./ask.ts";
import { t } from "./i18n.ts";
import { tNodes } from "./i18nNodes.tsx";

// AgentRegistry browses an ACP agent registry and adds its agents as presets
// (HRN-015). Nothing connects until the user sets its address. Anyone can publish
// there, so adding says exactly what will run and that the agent was not tried with
// Freeloop; the engine adds it only as it was shown.

export const OFFICIAL_AGENT_REGISTRY = "https://cdn.agentclientprotocol.com/registry/v1/latest/registry.json";

interface Props {
  onChanged: () => void;
  onClose: () => void;
  onError: (err: unknown) => void;
}

export default function AgentRegistry({ onChanged, onClose, onError }: Props) {
  const [address, setAddress] = useState<string | null>(null);
  const [typed, setTyped] = useState("");
  const [filter, setFilter] = useState("");
  const [agents, setAgents] = useState<RegistryAgent[] | null>(null);
  const [busy, setBusy] = useState("");

  const failed = useEffectEvent((err: unknown) => onError(err));
  const load = () => {
    setAgents(null);
    EngineService.AgentRegistry()
      .then((l) => setAgents(l ?? []))
      .catch((err) => {
        setAgents([]);
        onError(err);
      });
  };
  const loadNow = useEffectEvent(load);
  useEffect(() => {
    EngineService.AgentRegistryAddress()
      .then((a) => {
        setAddress(a);
        if (a) loadNow();
      })
      .catch(failed);
  }, []);

  const use = (url: string) =>
    EngineService.SetAgentRegistryAddress(url)
      .then(() => {
        setAddress(url);
        if (url) load();
      })
      .catch(onError);
  const add = async (a: RegistryAgent) => {
    const r = runs(a);
    const what = r.download ? `${r.line}\n${t("agents.registry.download", { archive: r.download.archive, sha: r.download.sha })}` : r.line;
    if (!(await ask(t("agents.registry.ask", { name: visibleCommand(a.name), version: a.version, runs: what, warning: t("agents.registry.untriedLong") })))) return;
    setBusy(a.id);
    EngineService.AddRegistryAgent(a.id, a.digest)
      .then(() => {
        onChanged();
        load();
      })
      .catch(onError)
      .finally(() => setBusy(""));
  };
  const remove = async (a: RegistryAgent) => {
    if (!(await ask(t("agents.registry.removeAsk", { name: a.name })))) return;
    EngineService.RemoveRegistryAgent(a.id)
      .then(() => {
        onChanged();
        load();
      })
      .catch(onError);
  };

  if (address === null) return null;
  if (!address) {
    return (
      <section className="page">
        <h2>{t("agents.registry.title")}</h2>
        <div className="card form">
          <p>{t("agents.registry.privacy")}</p>
          <div className="row">
            <button className="primary" onClick={() => use(OFFICIAL_AGENT_REGISTRY)}>
              {t("agents.registry.useOfficial")}
            </button>
            <button onClick={onClose}>{t("common.back")}</button>
          </div>
          <p className="muted">{tNodes("agents.registry.wouldConnect", { url: <code>{OFFICIAL_AGENT_REGISTRY}</code> })}</p>
          <label>
            {t("agents.registry.other")}
            <input value={typed} onChange={(e) => setTyped(e.target.value)} placeholder="https://registry.example.com/registry.json" />
          </label>
          <button disabled={!typed.trim()} onClick={() => use(typed.trim())}>
            {t("agents.registry.useAddress")}
          </button>
        </div>
      </section>
    );
  }
  const shown = (agents ?? []).filter((a) => matches(a, filter));
  return (
    <section className="page">
      <h2>{t("agents.registry.title")}</h2>
      <p className="muted">
        {tNodes("agents.registry.from", { address: <code>{address}</code> })}{" "}
        <button type="button" className="link" onClick={() => use("")}>
          {t("agents.registry.change")}
        </button>
      </p>
      <div className="row">
        <input aria-label={t("agents.registry.filter")} value={filter} onChange={(e) => setFilter(e.target.value)} placeholder={t("agents.registry.filter")} />
        <button type="button" onClick={onClose}>
          {t("common.back")}
        </button>
      </div>
      {agents === null && <p className="muted">{t("agents.registry.loading")}</p>}
      {agents !== null && shown.length === 0 && <p className="muted">{t("agents.registry.nothing")}</p>}
      <ul className="provider-list registry-list" aria-label={t("agents.registry.list")}>
        {shown.map((a) => {
          const does = action(a);
          return (
            <li key={a.id} className="card">
              <div>
                <strong>{a.name}</strong> <span className="muted">{a.version}</span>
                {a.added && <span className="badge warn">{t("agents.registry.untried")}</span>}
                <p>{a.description}</p>
                {a.how && <code className="mcp-cmd">{runs(a).line}</code>}
                {a.repository && (
                  <div>
                    <button type="button" className="link" onClick={() => Browser.OpenURL(a.repository ?? "").catch(onError)}>
                      {t("agents.registry.repository")}
                    </button>
                  </div>
                )}
                {does === "builtIn" && <div className="muted">{t("agents.registry.builtIn")}</div>}
                {does === "unavailable" && <div className="muted">{t("agents.registry.cannot", { why: a.unavailable ?? "" })}</div>}
                {a.added && <div className="muted">{t("agents.registry.added", { version: a.added })}</div>}
              </div>
              <div className="row wrap">
                {(does === "add" || does === "update") && (
                  <button className="primary" disabled={busy !== ""} onClick={() => add(a)} aria-label={t("agents.registry.addLabel", { name: a.name })}>
                    {busy === a.id ? t("agents.registry.adding") : does === "add" ? t("agents.registry.add") : t("agents.registry.update", { version: a.version })}
                  </button>
                )}
                {a.added && <button onClick={() => remove(a)}>{t("agents.registry.remove")}</button>}
              </div>
            </li>
          );
        })}
      </ul>
    </section>
  );
}
