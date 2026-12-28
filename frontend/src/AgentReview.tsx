import { useEffect, useEffectEvent, useState } from "react";
import { EngineService, type Profile, type ReviewInfo, type Session } from "./api.ts";
import { openSessionEvent } from "./ToolView.tsx";
import { useKept } from "./useKept.ts";
import { t } from "./i18n.ts";
import { Options } from "./Options.tsx";

// AgentReview is the Diff tab's review by a second agent (HRN-018): another
// profile reads the session's changes in a read-only session of its own,
// and its findings go to this session's message box only when asked.

const WORKING = new Set(["running", "waiting_permission", "waiting_input", "queued"]);

export default function AgentReview({ session, gitKey, onMessage, onError }: { session: Session; gitKey: string; onMessage: (text: string) => void; onError: (err: unknown) => void }) {
  const [profiles, setProfiles] = useState<Profile[]>([]);
  const [profileId, setProfileId] = useState("");
  const [focus, setFocus] = useKept(session.id, "agent-review-focus", "");
  const [reviews, setReviews] = useState<ReviewInfo[]>([]);
  const [busy, setBusy] = useState(false);
  const load = () =>
    EngineService.Reviews(session.id)
      .then((r) => setReviews(r ?? []))
      .catch(onError);
  const loadNow = useEffectEvent(load);
  const failed = useEffectEvent((err: unknown) => onError(err));
  // The profile to start with is the first other than the session's, read once per load.
  const ownProfile = useEffectEvent(() => session.profileId);
  useEffect(() => {
    loadNow();
    Promise.resolve(EngineService.ListProfiles())
      .then((list) => {
        const all = list ?? [];
        // Read here and not in the update below: React runs that while it draws, where
        // an effect's event may not be called, and the pane failed (React's error 440).
        const own = ownProfile();
        setProfiles(all);
        // Another profile than the session's is the point of a second opinion.
        setProfileId((id) => id || all.find((p) => p.id !== own)?.id || all[0]?.id || "");
      })
      .catch(failed);
  }, [session.id, gitKey]);
  // A review that was just asked for has not started yet, so one without a
  // reply counts as under way too.
  const waiting = reviews.some((r) => WORKING.has(r.session.status) || !r.reply);
  useEffect(() => {
    if (!waiting) return;
    const timer = setInterval(() => loadNow(), 3000);
    return () => clearInterval(timer);
  }, [waiting, session.id]);

  const ask = () => {
    setBusy(true);
    EngineService.RequestReview({ sessionId: session.id, profileId, label: profiles.find((p) => p.id === profileId)?.name ?? profileId, focus })
      .then(() => {
        setFocus("");
        return load();
      })
      .catch(onError)
      .finally(() => setBusy(false));
  };
  const applyFindings = (id: string) => EngineService.ReviewFindings(id).then(onMessage).catch(onError);

  return (
    <section className="agent-review" aria-label={t("review.label")}>
      <h3>{t("review.title")}</h3>
      <p className="muted">{t("review.intro")}</p>
      <div className="row wrap">
        <select aria-label={t("review.reviewer")} value={profileId} onChange={(e) => setProfileId(e.target.value)}>
          <Options of={profiles} />
        </select>
        <input aria-label={t("review.focus")} placeholder={t("review.focusPlaceholder")} value={focus} onChange={(e) => setFocus(e.target.value)} />
        <button disabled={busy || !profileId} onClick={ask}>
          {busy ? t("review.starting") : t("review.ask")}
        </button>
      </div>
      {reviews.length > 0 && (
        <ul className="agent-review-list">
          {reviews.map((r) => (
            <li key={r.session.id}>
              <div className="row">
                <strong>{r.session.title.replace(/^Review: /, "")}</strong>
                <span className={`badge badge-${r.session.status}`}>{WORKING.has(r.session.status) || !r.reply ? t("review.reviewing") : t("review.done")}</span>
              </div>
              {r.reply && <p className="agent-review-reply">{r.reply}</p>}
              <div className="row">
                <button className="link" onClick={() => openSessionEvent(r.session.id)}>
                  {t("review.open")}
                </button>
                {r.reply && !WORKING.has(r.session.status) && (
                  <button onClick={() => applyFindings(r.session.id)} title={t("review.useTitle")}>
                    {t("review.use")}
                  </button>
                )}
              </div>
            </li>
          ))}
        </ul>
      )}
    </section>
  );
}
