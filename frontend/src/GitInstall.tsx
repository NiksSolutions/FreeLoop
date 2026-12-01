import { useEffect, useEffectEvent, useState } from "react";
import { EngineService, type GitStatus } from "./api.ts";
import { size } from "./Dictation.tsx";
import { t } from "./i18n.ts";

// Git for Windows on the user's click (OQ-043): on Windows every command runs
// through Git Bash, and a fresh Windows has none, so the first-run guide and the
// new-session form say so and offer to install it. The engine downloads the pinned
// installer from GitHub and runs it for the user's account; once Git Bash is there
// this says so once and the app goes on without a restart. Off Windows, and where
// Git is there already, it shows nothing. Its buttons are type="button": in the
// new-session form a plain button submits the form, which a click on Install did
// (found on Windows, 2026-12-01).
export function GitOffer({ onError }: { onError: (err: unknown) => void }) {
  const [status, setStatus] = useState<GitStatus | null>(null);
  const [asked, setAsked] = useState(false);
  const refresh = () => EngineService.GitStatus().then(setStatus).catch(onError);
  const refreshNow = useEffectEvent(refresh);
  useEffect(() => {
    refreshNow();
  }, []);
  const busy = status?.state === "downloading" || status?.state === "installing";
  const report = useEffectEvent((s: GitStatus) => setStatus(s));
  useEffect(() => {
    if (!busy) return;
    const timer = setInterval(() => EngineService.GitStatus().then(report).catch(() => {}), 500);
    return () => clearInterval(timer);
  }, [busy]);

  const st = status;
  if (!st || st.state === "unneeded" || st.state === "unsupported" || (st.state === "ready" && !asked)) return null;
  if (st.state === "ready") {
    return (
      <p className="muted" role="status">
        {t("git.done", { version: st.version })}
      </p>
    );
  }
  const install = () => {
    setAsked(true);
    EngineService.InstallGit().then(refresh).catch(onError);
  };
  return (
    <div className="node-offer git-offer">
      <p className="error-text">{t("git.missing")}</p>
      {st.state === "downloading" && (
        <div className="node-progress" role="status">
          <progress max={st.size} value={st.received} aria-label={t("git.progress")} />
          <p className="row wrap">
            <span>{t("git.received", { received: size(st.received), total: size(st.size) })}</span>
            <button type="button" onClick={() => EngineService.CancelGitInstall().then(refresh).catch(onError)}>{t("git.stop")}</button>
          </p>
        </div>
      )}
      {st.state === "installing" && (
        <p className="muted" role="status">
          {t("git.installing")}
        </p>
      )}
      {(st.state === "missing" || st.state === "failed") && (
        <>
          <p className="row">
            <button type="button" className="primary" onClick={install}>
              {t("git.install", { version: st.version, size: size(st.size) })}
            </button>
          </p>
          <p className="muted">{t("git.from")}</p>
        </>
      )}
      {st.state === "failed" && (
        <p className="error-text" role="alert">
          {t("git.failed", { error: st.error ?? "" })}
        </p>
      )}
    </div>
  );
}
