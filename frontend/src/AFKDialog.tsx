import { visibleCommand } from "./a11y.ts";
import { useEffect, useEffectEvent, useRef, useState } from "react";
import { EngineService, modeName, type AFKPlan, type AFKRun, type ModelChoice, type Profile, type ProfileEfforts, type ProfileModels } from "./api.ts";
import { atOnceOf, chosenIssues, commandFrom, commandOutcome, commandsFor, defaultAllow, outsideNotes, planProblem } from "./afk.ts";
import { shortId } from "./board.ts";
import { fromSetNote, keptEffort, modelOffered } from "./modelChoice.ts";
import AFKCheck from "./AFKCheck.tsx";
import ModelSelect from "./ModelSelect.tsx";
import { t } from "./i18n.ts";
import { tNodes } from "./i18nNodes.tsx";
import { useModalFocus } from "./useModalFocus.ts";
import { Options } from "./Options.tsx";

// Starting an AFK run (WFL-005): what it would do first, where, on which profiles,
// and the commands it will want, which the user can allow for the run's sessions up
// front. Nothing else is approved for it: every other request waits in Needs
// attention, as for any session (SEC-003).

interface Props {
  root: string;
  workflowId?: string;
  profiles: Profile[];
  // The session it is started from, whose cost so far is the run's planning (WFL-015).
  fromSession?: string;
  onClose: () => void;
  onStarted: (run: AFKRun) => void;
  onError: (err: unknown) => void;
}

export default function AFKDialog({ root, workflowId, profiles, fromSession, onClose, onStarted, onError }: Props) {
  const [plan, setPlan] = useState<AFKPlan | null>(null);
  const [allow, setAllow] = useState<string[]>([]);
  const [profileId, setProfileId] = useState("");
  const [reviewId, setReviewId] = useState("");
  // The models the issues and the reviews switch to; empty keeps the profile's (WFL-010).
  const [model, setModel] = useState("");
  const [reviewModel, setReviewModel] = useState("");
  // Their efforts, when the model takes one; empty keeps the profile's (WFL-012).
  const [effort, setEffort] = useState("");
  const [reviewEffort, setReviewEffort] = useState("");
  // How many issues at once, as typed (WFL-007).
  const [atOnce, setAtOnce] = useState("1");
  const [busy, setBusy] = useState(false);
  // The issues the run is to do, all of them until the user unticks one.
  const [ticked, setTicked] = useState<string[]>([]);
  // Commands the user types in to allow as well, such as a check the plan missed (WFL-009).
  const [extra, setExtra] = useState<string[]>([]);
  const [typed, setTyped] = useState("");
  // The command that becomes the project's check, of a project without one (HRN-024).
  const [check, setCheck] = useState("");
  // Pickers whose model the chosen profile cannot have, which hold Start (WFL-014).
  const [blocked, setBlocked] = useState<Record<string, boolean>>({});
  // The workflow's model set starts the pickers off (WFL-014).
  const set = plan?.modelSet ?? null;
  const setIssues = rowValue(set?.issues);
  const setReviews = rowValue(set?.reviews);
  const failed = useEffectEvent((err: unknown) => {
    onError(err);
    onClose();
  });
  const escape = useEffectEvent(() => onClose());
  // The focus starts on the dialog and moves to its first control once the plan is read.
  const box = useRef<HTMLDivElement>(null);
  useModalFocus(box, !!plan);
  useEffect(() => {
    EngineService.PrepareAFK(root, workflowId ?? "")
      .then((p) => {
        setPlan(p);
        setAtOnce(String(p.atOnce));
        setTicked((p.issues ?? []).map((i) => i.id));
        setAllow(defaultAllow(p.commands ?? []));
        setProfileId(p.profileId);
        setReviewId(p.reviewProfileId);
        setModel(rowValue(p.modelSet?.issues));
        setEffort(p.modelSet?.issues?.effort ?? "");
        setReviewModel(rowValue(p.modelSet?.reviews));
        setReviewEffort(p.modelSet?.reviews?.effort ?? "");
      })
      .catch(failed);
  }, [root, workflowId]);
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => e.key === "Escape" && escape();
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, []);
  const several = plan ? atOnceOf(atOnce, plan.atOnceMax) : undefined;
  // What a merge session wants is offered, and allowed, only when there will be merges.
  const offered = commandsFor(plan?.commands ?? [], several ?? 1);
  const issues = plan?.issues ?? [];
  const { first, left } = chosenIssues(issues, ticked);
  const start = () => {
    if (!plan || !several) return;
    setBusy(true);
    // With every issue ticked the run is told none, so it is not said to be of a choice.
    EngineService.StartAFK({ issues: ticked.length === issues.length ? [] : issues.filter((i) => ticked.includes(i.id)).map((i) => i.id), atOnce: several, projectRoot: plan.projectRoot, workflowId: plan.workflowId, profileId, reviewProfileId: reviewId, model, reviewModel, effort, reviewEffort, allow: allow.filter((c) => offered.some((o) => o.command === c)), extra, check, fromSession: fromSession ?? "" })
      .then(onStarted)
      .catch(onError)
      .finally(() => setBusy(false));
  };
  const toggle = (c: string, on: boolean) => setAllow((list) => (on ? [...list, c] : list.filter((x) => x !== c)));
  const addTyped = () => {
    const c = typed.trim().replace(/\s+/g, " ");
    if (!c) return;
    if ((plan?.commands ?? []).some((x) => x.command === c)) toggle(c, true);
    else if (!extra.includes(c)) setExtra([...extra, c]);
    setTyped("");
  };
  return (
    <div className="palette-backdrop" onMouseDown={(e) => e.target === e.currentTarget && onClose()}>
      <div ref={box} tabIndex={-1} className="afk-dialog" role="dialog" aria-modal="true" aria-label={t("afk.dialog.title")}>
        <h2>{plan ? t("afk.dialog.titleOf", { project: plan.projectName }) : t("afk.dialog.title")}</h2>
        {!plan && <p className="muted">{t("afk.dialog.reading")}</p>}
        {plan && (
          <>
            <p>
              {first ? (
                <>
                  {tNodes("afk.dialog.first", { title: <strong>{first.title}</strong>, path: <span className="muted">({first.id})</span> })}{" "}
                </>
              ) : null}
              <span className="muted">
                {t("afk.dialog.counts", { count: plan.ready, waiting: plan.waiting, human: plan.human })} {(several ?? 1) > 1 ? t("afk.dialog.severalAtOnce", { count: several ?? 1, max: plan.maxIssues }) : t("afk.dialog.oneAtATime", { max: plan.maxIssues })}
              </span>
            </p>
            {plan.problem && (
              <p className="error-text" role="alert">
                {planProblem(plan)}
              </p>
            )}
            {!plan.problem && issues.length > 0 && (
              <fieldset className="afk-commands afk-issues">
                <legend>{t("afk.dialog.issues", { count: ticked.length, total: issues.length })}</legend>
                <div className="afk-issues-list">
                  {issues.map((i) => (
                    <label key={i.id} className="row">
                      <input type="checkbox" checked={ticked.includes(i.id)} onChange={(e) => setTicked(e.target.checked ? [...ticked, i.id] : ticked.filter((x) => x !== i.id))} />
                      <span>
                        {shortId(i.id)} {i.title}
                        {left[i.id] ? (
                          <span className="backlog-step-waiting"> · {t("afk.dialog.issueLeft", { issues: left[i.id].map(shortId).join(", ") })}</span>
                        ) : (
                          (i.waitsOn ?? []).length > 0 && <span className="muted"> · {t("backlog.after", { issues: (i.waitsOn ?? []).map(shortId).join(", ") })}</span>
                        )}
                      </span>
                    </label>
                  ))}
                </div>
                <p className="row">
                  <button type="button" className="link" disabled={ticked.length === issues.length} onClick={() => setTicked(issues.map((i) => i.id))}>
                    {t("afk.dialog.issuesAll")}
                  </button>
                  <button type="button" className="link" disabled={ticked.length === 0} onClick={() => setTicked([])}>
                    {t("afk.dialog.issuesNone")}
                  </button>
                </p>
                {!first && (
                  <p className="error-text" role="status">
                    {t(ticked.length === 0 ? "afk.dialog.issuesNoneChosen" : "afk.dialog.issuesNoneReady")}
                  </p>
                )}
              </fieldset>
            )}
            {plan.held && profileId === plan.profileId && (
              <p className="error-text" role="status">
                {t("afk.dialog.held", { reason: plan.held })}
              </p>
            )}
            {plan.queuePaused && (
              <p className="error-text" role="status">
                {t("afk.dialog.queuePaused")}
              </p>
            )}
            <p className="muted">
              {t("afk.dialog.worktree")} {t("afk.dialog.mode", { mode: modeName(plan.mode) })} {t(plan.letSleep ? "afk.dialog.letSleep" : "afk.dialog.awake")} {plan.environmentNote}
            </p>
            {outsideNotes(plan, profiles, plan.reviewOff ? [profileId] : [profileId, reviewId]).map((why) => (
              <p key={why} className="warn-text" role="status">
                {why}
              </p>
            ))}
            <div className="form afk-profiles">
              <label>
                {t("afk.dialog.profileIssues")}
                <select
                  value={profileId}
                  onChange={(e) => {
                    setProfileId(e.target.value);
                    setModel(setIssues);
                  }}
                >
                  <Options of={profiles} />
                </select>
              </label>
              <ModelPicker
                label={t("afk.dialog.modelIssues")}
                root={plan.projectRoot}
                profileId={profileId}
                value={model}
                onChange={setModel}
                fromSet={{ value: setIssues, name: set?.name ?? "", why: plan.modelSetUnavailable?.issues ?? "" }}
                onReset={() => {
                  setModel(setIssues);
                  setEffort(set?.issues?.effort ?? "");
                }}
                onBlocked={(b) => setBlocked((old) => ({ ...old, issues: b }))}
                onError={onError}
              />
              <EffortPicker label={t("afk.dialog.effortIssues")} root={plan.projectRoot} profileId={profileId} model={model} value={effort} onChange={setEffort} onError={onError} />
              {!plan.reviewOff && (
                <label>
                  {t("afk.dialog.profileReviews")}
                  <select
                    value={reviewId}
                    onChange={(e) => {
                      setReviewId(e.target.value);
                      setReviewModel(setReviews);
                    }}
                  >
                    <Options of={profiles} />
                  </select>
                  <span className="muted">{t("afk.dialog.reviewHint")}</span>
                </label>
              )}
              {!plan.reviewOff && (
                <ModelPicker
                  label={t("afk.dialog.modelReviews")}
                  root={plan.projectRoot}
                  profileId={reviewId}
                  value={reviewModel}
                  onChange={setReviewModel}
                  fromSet={{ value: setReviews, name: set?.name ?? "", why: plan.modelSetUnavailable?.reviews ?? "" }}
                  onReset={() => {
                    setReviewModel(setReviews);
                    setReviewEffort(set?.reviews?.effort ?? "");
                  }}
                  onBlocked={(b) => setBlocked((old) => ({ ...old, reviews: b }))}
                  onError={onError}
                />
              )}
              {!plan.reviewOff && <EffortPicker label={t("afk.dialog.effortReviews")} root={plan.projectRoot} profileId={reviewId} model={reviewModel} value={reviewEffort} onChange={setReviewEffort} onError={onError} />}
              <label>
                {t("afk.dialog.atOnce")}
                <input type="number" min={1} max={plan.atOnceMax} step={1} value={atOnce} aria-invalid={!several} onChange={(e) => setAtOnce(e.target.value)} />
                {!several ? (
                  <span className="error-text" role="alert">
                    {t("afk.dialog.atOnceRange", { max: plan.atOnceMax })}
                  </span>
                ) : (
                  several > 1 && <span className="muted">{t("afk.dialog.atOnceHint")}</span>
                )}
                {plan.atOnceWorkflow > plan.atOnceMax && (
                  <span className="muted" role="status">
                    {t("afk.dialog.atOnceCapped", { asked: plan.atOnceWorkflow, max: plan.atOnceMax })}
                  </span>
                )}
              </label>
            </div>
            <AFKCheck plan={plan} chosen={check} onChoose={setCheck} />
            {offered.length > 0 && (
              <fieldset className="afk-commands">
                <legend>{t("afk.dialog.allow")}</legend>
                <p className="muted">{t("afk.dialog.allowHint")}</p>
                {offered.map((c) => (
                  <label key={c.command} className="row">
                    <input type="checkbox" checked={allow.includes(c.command)} disabled={c.outcome === "denied"} onChange={(e) => toggle(c.command, e.target.checked)} />
                    <code>{visibleCommand(c.command)}</code>
                    <span className="muted">
                      {commandFrom(c.from)} · {commandOutcome(c)}
                    </span>
                  </label>
                ))}
                {extra.map((c) => (
                  <label key={c} className="row">
                    <input type="checkbox" checked onChange={() => setExtra(extra.filter((x) => x !== c))} />
                    <code>{visibleCommand(c)}</code>
                    <span className="muted">{t("afk.dialog.yours")}</span>
                  </label>
                ))}
                <div className="row afk-add-command">
                  <input
                    aria-label={t("afk.dialog.another")}
                    placeholder={t("afk.dialog.anotherPlaceholder", { example: "make check-app" })}
                    value={typed}
                    onChange={(e) => setTyped(e.target.value)}
                    onKeyDown={(e) => {
                      if (e.key === "Enter") {
                        e.preventDefault();
                        addTyped();
                      }
                    }}
                  />
                  <button type="button" onClick={addTyped} disabled={!typed.trim()}>
                    {t("afk.dialog.add")}
                  </button>
                </div>
              </fieldset>
            )}
          </>
        )}
        <p className="row afk-actions">
          <button className="primary" disabled={!plan || !!plan.problem || !first || !several || busy || Object.values(blocked).some(Boolean)} onClick={start}>
            {busy ? t("afk.dialog.starting") : t("afk.dialog.start")}
          </button>
          <button onClick={onClose}>{t("common.cancel")}</button>
        </p>
      </div>
    </div>
  );
}

// ModelPicker chooses the model a profile's sessions switch to for the run: for the
// built-in agent every model of every provider that can be called unasked, the
// profile's own first, or one named by hand (WFL-011); for an external agent what it
// last said it offers.
function ModelPicker({ label, root, profileId, value, onChange, fromSet, onReset, onBlocked, onError }: { label: string; root: string; profileId: string; value: string; onChange: (v: string) => void; fromSet: { value: string; name: string; why: string }; onReset: () => void; onBlocked: (b: boolean) => void; onError: (err: unknown) => void }) {
  const [models, setModels] = useState<ProfileModels | null>(null);
  const failed = useEffectEvent((err: unknown) => onError(err));
  const blockedNow = useEffectEvent((b: boolean) => onBlocked(b));
  // The answer for a profile chosen away from is dropped: it can come after the new
  // one's, and would hold Start with the old profile's models (dry run of 5ee438d).
  useEffect(() => {
    setModels(null);
    if (!profileId) return;
    let live = true;
    EngineService.ProfileModels(root, profileId)
      .then((m) => live && setModels(m))
      .catch(failed);
    return () => {
      live = false;
    };
  }, [root, profileId]);
  // What stands in the way: the set's model gone or without its key, or one the
  // profile cannot have, as with an external agent.
  const problem = !models ? "" : fromSet.why && value === fromSet.value ? t("afk.model.unavailable", { why: fromSet.why }) : !modelOffered({ choices: models.choices ?? [], custom: !!models.custom }, value) ? t("afk.model.notOffered") : "";
  useEffect(() => blockedNow(!!problem), [problem]);
  const note = fromSetNote(fromSet.value, value, fromSet.name);
  return (
    <label>
      {label}
      <ModelSelect
        key={profileId}
        choices={models?.choices ?? []}
        custom={!!models?.custom}
        value={value}
        emptyLabel={models?.default ? t("afk.model.profileOwnNamed", { model: models.default }) : t("afk.model.profileOwn")}
        onChange={onChange}
      />
      {note && (
        <span className="muted afk-model-source">
          {note}
          {value !== fromSet.value && (
            <>
              {" · "}
              <button type="button" className="link" onClick={onReset}>
                {t("afk.model.reset")}
              </button>
            </>
          )}
        </span>
      )}
      {problem && <span className="error-text">{problem}</span>}
      {models?.note && <span className="muted">{models.note}</span>}
    </label>
  );
}

// rowValue is a model set's row as a model picker's value.
function rowValue(row?: ModelChoice | null): string {
  if (!row?.model) return "";
  return row.provider ? `${row.provider}\n${row.model}` : row.model;
}

// EffortPicker chooses the effort a run's sessions switch to on their model: the
// profile's, or a level the model offers; disabled for a model without effort.
function EffortPicker({ label, root, profileId, model, value, onChange, onError }: { label: string; root: string; profileId: string; model: string; value: string; onChange: (v: string) => void; onError: (err: unknown) => void }) {
  const [efforts, setEfforts] = useState<ProfileEfforts | null>(null);
  const failed = useEffectEvent((err: unknown) => onError(err));
  const chosen = useEffectEvent((eff: ProfileEfforts) => onChange(keptEffort(eff.choices ?? [], value)));
  useEffect(() => {
    if (!profileId) return;
    let live = true;
    EngineService.ModelEfforts(root, profileId, model)
      .then((eff) => {
        if (!live) return;
        setEfforts(eff);
        chosen(eff);
      })
      .catch(failed);
    return () => {
      live = false;
    };
  }, [root, profileId, model]);
  const choices = efforts?.choices ?? [];
  // An external agent that reported no effort has nothing to choose here.
  if (efforts?.external && choices.length === 0) return null;
  return (
    <label>
      {label}
      <select value={value} disabled={choices.length === 0} onChange={(e) => onChange(e.target.value)}>
        <option value="">{efforts?.default ? t("afk.effort.profileOwnNamed", { effort: efforts.default }) : t("afk.model.profileOwn")}</option>
        {choices.map((c) => (
          <option key={c.value} value={c.value}>
            {c.name || c.value}
          </option>
        ))}
      </select>
      {efforts && choices.length === 0 && <span className="muted">{t("afk.effort.none")}</span>}
    </label>
  );
}
