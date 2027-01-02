import { visibleCommand, visibleText } from "./a11y.ts";
import { optionLabel, formLabel } from "./shortcuts.ts";
import { useEffect, useMemo, useRef, useState, type ComponentProps } from "react";
import { EngineService, type AttentionItem, type PermissionRequest } from "./api.ts";
import { approvalPlace } from "./approvalSight.ts";
import { commandSaysAll, currentOf, keyAnswers, moved, oldestFirst, proposedEdit } from "./attentionview.ts";
import { since } from "./board.ts";
import { approvalClock, approvalKey, coveredByDialog, isTextField, keyTime, optionKind } from "./shortcuts.ts";
import { isPlan } from "./planView.ts";
import { hookFailedText, noRuleNote } from "./transcript.ts";
import { AskedBy, DiffLines } from "./ToolView.tsx";
import { McpFormView, useMcpForm } from "./McpForm.tsx";
import { basename } from "./paths.ts";
import { PathText } from "./PathText.tsx";
import { SendBack } from "./IssueForms.tsx";
import { useSteady } from "./steady.ts";
import { t } from "./i18n.ts";

// Attention is the list of every session that needs the user, across
// projects (GUI-002): pending approvals answered inline, failed turns with
// their error, and a jump to each session.

interface Props {
  items: AttentionItem[];
  onOpen: (sessionId: string) => void;
  // A session continued elsewhere (HRN-020), with the text for its box.
  onContinued?: (sessionId: string, text: string) => void;
  onChanged: () => void;
  onError: (err: unknown) => void;
}

export default function Attention({ items, onOpen, onContinued, onChanged, onError }: Props) {
  const waiting = items.reduce((n, it) => n + (it.requests?.length ?? 0), 0);
  const asking = items.filter((it) => (it.requests?.length ?? 0) > 0).length;
  const failed = items.filter((it) => it.session.status === "error" && !it.qa).length;
  // Issues an AFK run finished, waiting for the user's QA (WFL-006).
  const qa = items.filter((it) => it.qa).length;
  const parts = [
    waiting > 0 && t("attention.requests", { count: waiting, sessions: t("attention.sessions", { count: asking }) }),
    failed > 0 && t("attention.failed", { count: failed }),
    qa > 0 && t("attention.qa", { count: qa }),
  ].filter(Boolean);
  // J and K, or the arrows, choose the request the approval keys act on. The keys
  // listen on the window, so answering one, which removes its buttons, loses nothing.
  const queue = useMemo(() => oldestFirst(items.map((it) => it.requests)), [items]);
  const [chosen, setChosen] = useState<string | null>(null);
  const current = currentOf(queue, chosen);
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.metaKey || e.ctrlKey || e.altKey || isTextField(e.target)) return;
      const by = e.key === "j" || e.key === "ArrowDown" ? 1 : e.key === "k" || e.key === "ArrowUp" ? -1 : 0;
      if (by === 0 || queue.length === 0) return;
      e.preventDefault();
      setChosen(moved(queue, current, by));
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [queue, current]);
  return (
    <div className="page attention">
      <h2>{t("app.needsAttention")}</h2>
      <p className="muted">
        {items.length === 0 ? t("attention.empty") : parts.length > 0 ? `${parts.join("; ")}.` : t("attention.reply")}
        {queue.length > 1 && ` ${t("attention.moveKeys")}`}
      </p>
      {items.map((it) =>
        it.qa ? (
          <Item key={`${it.session.id}:qa:${it.qa.issue}`} className="card attention-item attention-qa" aria-label={t("attention.qaLabel", { title: it.qa.title })}>
            <header className="attention-head">
              <div>
                <span className="muted attention-project">{it.projectName || basename(it.session.projectRoot)}</span>
                <h3>
                  <span className="badge attention-qa-badge">{t("attention.qaBadge")}</span> {it.qa.title}
                </h3>
              </div>
              <button onClick={() => onOpen(it.session.id)}>{t("attention.openSession")}</button>
            </header>
            <p className="muted">
              {it.qa.branch ? t("attention.qaDoneOnBranch", { path: it.qa.path, branch: it.qa.branch }) : t("attention.qaDone", { path: it.qa.path })}
              {it.qa.note ? ` ${it.qa.note}` : ""}
            </p>
            {it.qa.reply && (
              <blockquote className="attention-qa-review">
                <span className="muted">{t("attention.review")}</span> {it.qa.reply}
              </blockquote>
            )}
            <p className="row">
              {it.qa.reviewId && <button onClick={() => onOpen(it.qa!.reviewId)}>{t("attention.openReview")}</button>}
              <button
                className="primary"
                onClick={() =>
                  EngineService.QADone(it.qa!.runId, it.qa!.issue)
                    .then(onChanged)
                    .catch(onError)
                }
              >
                {t("attention.qaFinished")}
              </button>
              <SendBack
                title={it.qa.title}
                before={it.qa.sentBack}
                onSend={(note) =>
                  EngineService.SendBack(it.qa!.runId, it.qa!.issue, note)
                    .then(onChanged)
                    .catch((err) => {
                      onError(err);
                      throw err;
                    })
                }
              />
            </p>
          </Item>
        ) : (
        <Item key={it.session.id} className={`card attention-item attention-status-${it.session.status}`} aria-label={it.session.title}>
          <header className="attention-head">
            <div>
              <span className="muted attention-project">{it.projectName || basename(it.session.projectRoot)}</span>
              <h3>{it.session.title}</h3>
              {it.parent && (
                <p className="muted attention-parent">
                  {t("attention.helperOf")}{" "}
                  <button className="link" onClick={() => onOpen(it.parent!.id)}>
                    {it.parent.title}
                  </button>
                </p>
              )}
            </div>
            <button onClick={() => onOpen(it.session.id)}>{t("attention.openSession")}</button>
          </header>
          {(it.requests ?? []).map((r) => (
            <RequestView key={r.requestId} req={r} current={r.requestId === current} onOpen={() => onOpen(it.session.id)} onError={onError} />
          ))}
          {it.stuck && (
            <div className="attention-error">
              <p className="error-text">{t("session.stuck.detail", { detail: it.stuck.detail })}</p>
              {it.stuck.profileId && !it.stuck.auto && (
                <button
                  onClick={() =>
                    EngineService.HandOff(it.session.id, it.stuck!.profileId!, it.stuck!.reason)
                      .then((r) => (onContinued ? onContinued(r.session.id, r.continue) : onOpen(r.session.id)))
                      .catch(onError)
                  }
                >
                  {t("session.stuck.continueOn", { profile: it.stuck.profileName ?? "" })}
                </button>
              )}
              {it.stuck.auto && <span className="muted">{t("attention.continuesOn", { profile: it.stuck.profileName ?? "" })}</span>}
            </div>
          )}
          {it.session.status === "error" && (
            <div className="attention-error">
              <p className="error-text">{it.error || t("attention.turnFailed")}</p>
              <button
                onClick={() =>
                  EngineService.DismissError(it.session.id)
                    .then(onChanged)
                    .catch(onError)
                }
              >
                {t("session.dismiss")}
              </button>
            </div>
          )}
          {it.session.status === "waiting_input" && (it.requests ?? []).length === 0 && <p className="muted">{t("attention.agentWaiting")}</p>}
        </Item>
        ),
      )}
    </div>
  );
}

// Item is one card of the list. QA done and Dismiss take a card away as an answer does.
function Item(props: ComponentProps<"section">) {
  const box = useRef<HTMLElement>(null);
  return <section {...props} ref={box} onClickCapture={useSteady(box, "item")} />;
}

// RequestView answers one request. When current, the approval keys answer it. A plan
// is answered in its session, where it reads in full and its choices say what follows.
export function RequestView({ req, current, onOpen, onError }: { req: PermissionRequest; current?: boolean; onOpen?: () => void; onError: (err: unknown) => void }) {
  // An answered request leaves the list on the next refresh; until then its buttons stay
  // disabled. The one that moves up takes no click at first (useSteady).
  const [busy, setBusy] = useState(false);
  const [reason, setReason] = useState("");
  const [scope, setScope] = useState("session");
  const options = req.options ?? [];
  const mcpForm = useMcpForm(req.form, req.requestId);
  const decide = (optionId: string, answers?: Record<string, unknown>) => {
    setBusy(true);
    EngineService.Decide({ requestId: req.requestId, optionId, reason, scope, answers }).catch((err) => {
      setBusy(false);
      onError(err);
    });
  };
  const plan = isPlan(req);
  const box = useRef<HTMLDivElement>(null);
  const steady = useSteady(box, req.requestId);
  // The keys' grace period runs from when this became the request they answer.
  const currentSince = useRef(0);
  useEffect(() => {
    if (!current) return;
    currentSince.current = approvalClock();
    box.current?.scrollIntoView?.({ block: "nearest" });
  }, [current]);
  // A form is answered by filling it in and a plan in its session, not by a key.
  useEffect(() => {
    if (!current || busy || req.form || plan) return;
    const onKey = (e: KeyboardEvent) => {
      // A card out of view, or a key pressed in another request's card, answers
      // nothing and leaves the key to what it was meant for.
      if (!box.current || !keyAnswers(e.target, box.current, approvalPlace(box.current) === "shown")) return;
      const now = keyTime(e);
      const key = approvalKey(e, { inField: isTextField(e.target), covered: coveredByDialog(box.current), since: currentSince.current, now });
      const option = key && options.find((o) => optionKind(o.kind) === key.kind);
      if (!option) return;
      e.preventDefault();
      if (!key.early) mcpForm.choose(option.optionId, option.kind, decide);
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  });
  const edit = req.command ? null : proposedEdit(req.kind, req.input);
  return (
    <div ref={box} onClickCapture={steady} className={current ? "attention-request attention-current" : "attention-request"} aria-current={current ? "true" : undefined}>
      <div>
        <strong>{visibleCommand(req.title)}</strong> <span className="muted">{req.tool}</span>
        {req.createdAt && <span className="muted"> · {t("attention.waitingSince", { ago: since(req.createdAt) })}</span>}
      </div>
      <AskedBy asker={req.subagent} />
      {req.command && <code className="attention-command">{visibleCommand(req.command)}</code>}
      {req.detail && <p className="approval-detail">{visibleText(req.detail)}</p>}
      {req.paths?.map((p) => (
        <code key={p} className="attention-command">
          <PathText path={p} />
        </code>
      ))}
      {req.hookFailed && <p className="warn-text">{visibleCommand(hookFailedText(req.hookFailed))}</p>}
      {noRuleNote(req.noRule, scope) && <p className="muted">{noRuleNote(req.noRule, scope)}</p>}
      {edit && (
        <div className="diff">
          <DiffLines oldText={edit.oldText} newText={edit.newText} />
        </div>
      )}
      {/* An edit's diff shows its text, not the rest of its input, replace_all among it. */}
      {req.input && !commandSaysAll(req) && (
        <details>
          <summary className="muted">{t("attention.input")}</summary>
          <pre className="tool-input">{visibleText(JSON.stringify(req.input, null, 2))}</pre>
        </details>
      )}
      {req.form && <McpFormView form={req.form} state={mcpForm} idPrefix={`form-${req.requestId}`} />}
      {plan ? (
        <p className="row attention-plan">
          <span className="muted">{t("attention.planInSession")}</span>
          {onOpen && <button onClick={onOpen}>{t("attention.reviewPlan")}</button>}
        </p>
      ) : (
        <>
          {!req.form && <input aria-label={t("tool.note")} placeholder={t("tool.notePlaceholder")} value={reason} onChange={(e) => setReason(e.target.value)} />}
          <div className="approval-buttons">
            {options.some((o) => o.kind === "allow_always") && (
              <select value={scope} onChange={(e) => setScope(e.target.value)} aria-label={t("tool.alwaysScope")}>
                <option value="session">{t("tool.alwaysSession")}</option>
                <option value="global">{t("tool.alwaysGlobal")}</option>
              </select>
            )}
            {options.map((o) => (
              <button
                key={o.optionId}
                disabled={busy}
                className={o.kind.startsWith("allow") ? "primary" : "danger"}
                title={o.kind === "allow_always" && !noRuleNote(req.noRule, scope) ? t("attention.savesRule") : undefined}
                onClick={() => mcpForm.choose(o.optionId, o.kind, decide)}
              >
                {req.form ? formLabel(o.kind) : optionLabel(o.kind, o.name)}
              </button>
            ))}
          </div>
        </>
      )}
    </div>
  );
}
