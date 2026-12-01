import { useEffect, useEffectEvent, useRef, useState } from "react";
import { EngineService, type NodeNeed, type NodeStatus } from "./api.ts";
import { size } from "./Dictation.tsx";
import { t } from "./i18n.ts";

// The Node.js Freeloop downloads for the agents that need one (HRN-022): where an
// agent says the login PATH has no Node.js new enough, a button downloads the
// pinned build from nodejs.org into the app's own folder, and the agents that need
// it run on it. One download serves every agent, so a page holds one useNode and
// gives it to each NodeOffer.

export interface NodeDownload {
  status: NodeStatus | null;
  install: () => void;
  cancel: () => void;
  remove: () => void;
}

// useNode follows the app's Node.js, asking every half second while it downloads,
// and calls onReady once it is there, so the page can look at its agents again.
export function useNode(onReady: () => void, onError: (err: unknown) => void): NodeDownload {
  const [status, setStatus] = useState<NodeStatus | null>(null);
  const refresh = () => EngineService.NodeStatus().then(setStatus).catch(onError);
  const refreshNow = useEffectEvent(refresh);
  useEffect(() => {
    refreshNow();
  }, []);
  const downloading = status?.state === "downloading";
  const report = useEffectEvent((s: NodeStatus) => setStatus(s));
  useEffect(() => {
    if (!downloading) return;
    const timer = setInterval(() => EngineService.NodeStatus().then(report).catch(() => {}), 500);
    return () => clearInterval(timer);
  }, [downloading]);
  // Told when a download this page saw or asked for ends ready, not for one that
  // was there already.
  const was = useRef(status?.state);
  const asked = useRef(false);
  const ready = useEffectEvent(() => onReady());
  useEffect(() => {
    if (status?.state === "ready" && (was.current === "downloading" || asked.current)) {
      asked.current = false;
      ready();
    }
    was.current = status?.state;
  }, [status?.state]);
  return {
    status,
    install: () => {
      asked.current = true;
      EngineService.InstallNode().then(refresh).catch(onError);
    },
    cancel: () => EngineService.CancelNodeInstall().then(refresh).catch(onError),
    remove: () => EngineService.RemoveNode().then(refresh).then(onReady).catch(onError),
  };
}

// needText says what an agent lacks.
function needText(need: NodeNeed): string {
  if (need.found) return t("node.old", { found: need.found, needs: need.needs ?? 0 });
  return need.needs ? t("node.missingVersion", { needs: need.needs }) : t("node.missing");
}

// NodeOffer is one agent's want of Node.js, with the download that meets it.
export function NodeOffer({ need, node }: { need: NodeNeed; node: NodeDownload }) {
  const st = node.status;
  // Once it is there, the page looks at its agents again and this offer goes.
  const offered = st?.state === "missing" || st?.state === "failed";
  return (
    <div className="node-offer">
      <p className="error-text">{needText(need)}</p>
      {st?.state === "downloading" && (
        <div className="node-progress" role="status">
          <progress max={st.size} value={st.received} aria-label={t("node.progress")} />
          <p className="row wrap">
            <span>{t("node.received", { received: size(st.received), total: size(st.size) })}</span>
            <button type="button" onClick={node.cancel}>{t("node.stop")}</button>
          </p>
        </div>
      )}
      {offered && (
        <>
          <p className="row">
            <button type="button" className="primary" onClick={node.install}>
              {t("node.install", { version: st!.version, size: size(st!.size) })}
            </button>
          </p>
          <p className="muted">{t("node.from")}</p>
        </>
      )}
      {st?.state === "failed" && (
        <p className="error-text" role="alert">
          {t("node.failed", { error: st.error ?? "" })}
        </p>
      )}
    </div>
  );
}

// NodeInstalled says that the app's Node.js is there, with a way to remove it.
export function NodeInstalled({ node }: { node: NodeDownload }) {
  if (node.status?.state !== "ready") return null;
  return (
    <p className="muted row">
      <span>{t("node.installed", { version: node.status.version, folder: node.status.folder })}</span>
      <button type="button" onClick={node.remove}>{t("common.remove")}</button>
    </p>
  );
}
