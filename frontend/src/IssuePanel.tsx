import { useEffect, useEffectEvent, useRef, useState } from "react";
import { EngineService, type IssueDetail, type NewIssue } from "./api.ts";
import { issueCostLine, stepLabel } from "./afk.ts";
import { laneTitle, shortId, since, type Lane } from "./board.ts";
import { IssueForm } from "./IssueForms.tsx";
import { Markdown } from "./Markdown.tsx";
import { typeLabel } from "./backlog.ts";
import { t } from "./i18n.ts";

// The Board's panel for one issue (GUI-016). Its text as Markdown, the file, what it waits on
// and holds up, and the sessions that worked on it and reviewed it, each opening that
// session. An open issue can be worked on in a session of the user's own, and an issue can
// be marked done or opened again, edited and deleted, each in a commit of its own (OQ-066),
// unless a run has it: then the panel says why not. The text is the agent's, untrusted, and
// goes through the Markdown renderer, never as HTML.
export default function IssuePanel({
  root,
  workflowId,
  issueId,
  column,
  standing,
  others,
  onClose,
  onOpen,
  onChanged,
  onWorkOn,
  onRemove,
  onError,
}: {
  root: string;
  workflowId: string;
  issueId: string;
  column: Lane;
  // How the project's run stands, with this issue and as a whole: the issue is read again
  // when that moves, since it decides what may be changed.
  standing: string;
  // The backlog's other issues, for what this one waits on.
  others: { id: string; title: string; status: string }[];
  onClose: () => void;
  onOpen: (sessionId: string) => void;
  onChanged: () => void;
  onWorkOn?: (issue: IssueDetail) => void;
  // Deletes the issue once the user says yes, and says whether it did.
  onRemove?: (issue: IssueDetail) => Promise<boolean>;
  onError: (err: unknown) => void;
}) {
  const [detail, setDetail] = useState<IssueDetail | null>(null);
  const close = useRef<HTMLButtonElement>(null);
  const failed = useEffectEvent((err: unknown) => {
    onError(err);
    onClose();
  });
  // The issue as it was when its form was opened: saving over a file that changed since is
  // refused, whatever the panel has read again in between.
  const [editing, setEditing] = useState<IssueDetail | null>(null);
  const [busy, setBusy] = useState(false);
  // Read again after each change the panel makes.
  const [version, setVersion] = useState(0);
  useEffect(() => {
    let current = true;
    EngineService.IssueDetail(root, workflowId, issueId)
      .then((d) => current && setDetail(d))
      .catch((err) => {
        if (!current) return;
        failed(err);
      });
    return () => {
      current = false;
    };
  }, [root, workflowId, issueId, column, standing, version]);
  // A change to the issue's file; one that fails is said and leaves everything as it was.
  const change = (p: Promise<unknown>) => {
    setBusy(true);
    return p
      .then(() => {
        setEditing(null);
        onChanged();
      })
      .catch((err) => {
        onError(err);
        throw err;
      })
      .finally(() => {
        setBusy(false);
        setVersion((v) => v + 1);
      });
  };
  const done = detail?.status === "done";
  const locked = !!detail?.locked || busy;
  // The keyboard reaches the panel first, and Escape closes it.
  useEffect(() => {
    close.current?.focus();
  }, [issueId]);
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== "Escape" || e.defaultPrevented) return;
      e.preventDefault();
      onClose();
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [onClose]);
  return (
    <aside className="issue-panel" aria-label={t("board.detail.label", { id: shortId(issueId) })}>
      <header className="issue-panel-head">
        <h3>{detail?.title ?? shortId(issueId)}</h3>
        <button ref={close} className="icon-button" aria-label={t("board.detail.close")} title={t("board.detail.close")} onClick={onClose}>
          <span aria-hidden="true">×</span>
        </button>
      </header>
      {!detail && <p className="muted">{t("board.detail.loading")}</p>}
      {detail && (
        <>
          <p className="issue-meta">
            <span className="issue-id">{shortId(detail.id)}</span>
            <span className={`tag backlog-type-${detail.type}`}>{typeLabel({ type: detail.type } as never)}</span>
            <span className="muted">{laneTitle(column)}</span>
          </p>
          <p className="muted issue-panel-file">
            {t("board.detail.file")}: <code>{detail.path}</code>
          </p>
          {(detail.waitsOn ?? []).length > 0 && (
            <p className="muted">
              {t("board.detail.waitsOn")}: {(detail.waitsOn ?? []).map(shortId).join(", ")}
            </p>
          )}
          {(detail.blocks ?? []).length > 0 && (
            <p className="muted">
              {t("board.detail.blocks")}: {(detail.blocks ?? []).map(shortId).join(", ")}
            </p>
          )}
          {editing ? (
            <IssueForm
              initial={{ title: editing.title, type: editing.type, blockedBy: editing.blockedBy ?? [], body: editing.text }}
              others={others.filter((o) => o.status !== "done" || (editing.blockedBy ?? []).includes(o.id))}
              submit={t("common.save")}
              onSubmit={(n: NewIssue) => change(EngineService.EditIssue(root, workflowId, editing.id, editing.version, n))}
              onCancel={() => setEditing(null)}
            />
          ) : (
            <>
              <div className="row issue-panel-actions" role="group" aria-label={t("board.detail.actions")}>
                {!done && onWorkOn && (
                  <button className="primary" disabled={locked} title={t("board.detail.workOnTitle")} onClick={() => onWorkOn(detail)}>
                    {t("board.detail.workOn")}
                  </button>
                )}
                <button disabled={locked} onClick={() => change(EngineService.SetIssueDone(root, workflowId, detail.id, detail.version, !done)).catch(() => {})}>
                  {t(done ? "board.detail.reopen" : "board.detail.markDone")}
                </button>
                <button disabled={locked} onClick={() => setEditing(detail)}>
                  {t("board.detail.edit")}
                </button>
                {!done && onRemove && (
                  <button disabled={locked} onClick={() => onRemove(detail).then((gone) => gone && onClose())}>
                    {t("board.remove")}
                  </button>
                )}
              </div>
              {detail.locked && <p className="muted issue-panel-locked">{t("board.detail.locked", { reason: detail.locked })}</p>}
              <div className="issue-panel-text">
                <Markdown text={detail.text} />
              </div>
            </>
          )}
          <h4>{t("board.detail.sessions")}</h4>
          {detail.cost && <p className="muted issue-panel-cost">{issueCostLine(detail.cost)}</p>}
          {(detail.sessions ?? []).length === 0 && <p className="muted">{t("board.detail.noSessions")}</p>}
          <ul className="issue-panel-sessions">
            {(detail.sessions ?? []).map((s) => (
              <li key={s.sessionId}>
                <button className="link" onClick={() => onOpen(s.sessionId)}>
                  {s.title}
                </button>
                <span className="muted">
                  {" · "}
                  {t(s.kind === "review" ? "board.detail.kind.review" : s.kind === "merge" ? "board.detail.kind.merge" : "board.detail.kind.issue")}
                  {" · "}
                  {stepLabel({ issue: detail.id, title: "", state: s.state })}
                  {" · "}
                  {since(s.startedAt)}
                </span>
              </li>
            ))}
          </ul>
        </>
      )}
    </aside>
  );
}
