import type { FormEvent, ReactNode } from "react";
import { useRef, useState } from "react";
import { capDone, cardMeta, LANES, type Lane, laneTitle, placeIssues, readCollapsed, rowsFor, rowState, waitingIssues, writeCollapsed, type IssueCard } from "./board.ts";
import { scrollMotion } from "./a11y.ts";
import { costAmount, runCostLine, runLine, stepLabel, waitingStep } from "./afk.ts";
import { counts } from "./backlog.ts";
import type { BacklogInfo, NewIssue } from "./api.ts";
import { ChevronIcon } from "./icons.tsx";
import IssuePanel from "./IssuePanel.tsx";
import { t } from "./i18n.ts";

// The Board is a scrum board of workflow issues (GUI-016): one row per project with a
// backlog, and in it one card per issue, in Backlog, Working, In review or Done. Where
// an issue stands follows its file and the AFK run's step for it, so a card is never
// dragged; issues are added to Backlog and deleted from it here, each in a commit. The
// sessions behind a card are reached from it, and the sidebar and Needs attention keep
// the ordinary sessions.
export default function Board({
  backlogs,
  waiting = {},
  renderRequest,
  qa = {},
  onQADone,
  onTrust,
  onStartWorkflow,
  onHelp,
  onError = () => {},
  onOpen,
  onArchive,
  onAddIssue,
  onRemoveIssue,
  backlogActions,
}: {
  // Trusted projects' workflow backlogs (WFL-004).
  backlogs: BacklogInfo[];
  // How many requests each session has waiting for the user (GUI-002), by session.
  waiting?: Record<string, number>;
  // The request a session waits on longest, answered on its card.
  renderRequest?: (sessionId: string) => ReactNode;
  // What the review of an issue ready for QA answered, by run and issue ("run:issue").
  qa?: Record<string, { reply: string }>;
  // The user checked an issue a run finished (WFL-006): it moves to Done.
  onQADone?: (runId: string, issue: string) => void;
  // Trusts a project whose row says it is not trusted, so its backlog can be read (SEC-006).
  onTrust?: (b: BacklogInfo) => void;
  // With no backlog anywhere: start a session with a workflow, or read how they work.
  onStartWorkflow?: () => void;
  onHelp?: () => void;
  onError?: (err: unknown) => void;
  onOpen: (sessionId: string) => void;
  onArchive?: (b: BacklogInfo) => void;
  // Adds an issue to a row's Backlog, and deletes one no run works on (GUI-016).
  onAddIssue?: (b: BacklogInfo, issue: NewIssue) => Promise<unknown>;
  onRemoveIssue?: (b: BacklogInfo, card: IssueCard) => void;
  // Controls for a project's row, such as its AFK run (WFL-005).
  backlogActions?: (b: BacklogInfo) => ReactNode;
}) {
  const total = backlogs.reduce((n, b) => n + (b.issues ?? []).length, 0);
  const placed = backlogs.map((b) => placeIssues(b.issues, b.run, waiting));
  const page = useRef<HTMLDivElement>(null);
  // The issue whose panel is open, and what had the focus before, to give it back.
  const [detail, setDetail] = useState<{ root: string; workflowId: string; id: string; column: Lane } | null>(null);
  const opener = useRef<HTMLElement | null>(null);
  const openDetail = (b: BacklogInfo, card: IssueCard) => {
    opener.current = document.activeElement instanceof HTMLElement ? document.activeElement : null;
    setDetail({ root: b.projectRoot, workflowId: b.workflowId, id: card.id, column: card.column });
  };
  const closeDetail = () => {
    setDetail(null);
    requestAnimationFrame(() => opener.current?.focus());
  };
  // Which rows the user collapsed (kept by project), which show all of Done, and the
  // project filter.
  const store = typeof localStorage === "undefined" ? undefined : localStorage;
  const [collapsed, setCollapsed] = useState<string[]>(() => readCollapsed(store));
  const [allDone, setAllDone] = useState<string[]>([]);
  const [filter, setFilter] = useState("");
  // The row whose Backlog shows the form for a new issue.
  const [adding, setAdding] = useState("");
  const toggle = (id: string) =>
    setCollapsed((list) => {
      const next = list.includes(id) ? list.filter((x) => x !== id) : [...list, id];
      writeCollapsed(store, next);
      return next;
    });
  const shownRows = rowsFor(backlogs.map((b, i) => ({ projectId: b.projectId, b, cols: placed[i] })), filter);
  // Only what the filter shows: the count's link goes to the first of them.
  const waitingNow = shownRows.reduce((n, r) => n + waitingIssues(r.cols), 0);
  return (
    <div className="board-page" ref={page}>
      <div className="board-main">
      <header className="board-header">
        <h2>{t("app.board")}</h2>
        <span className="muted">{t("board.issueCount", { count: total })}</span>
        {backlogs.length > 1 && (
          <label className="board-filter">
            <span className="sr-only">{t("board.filter.label")}</span>
            <select value={backlogs.some((b) => b.projectId === filter) ? filter : ""} onChange={(e) => setFilter(e.target.value)}>
              <option value="">{t("board.filter.all")}</option>
              {backlogs.map((b) => (
                <option key={b.projectId} value={b.projectId}>
                  {b.projectName}
                </option>
              ))}
            </select>
          </label>
        )}
        {waitingNow > 0 && (
          // What matters most, first: the agents that wait for an answer, and a way to the first.
          <button className="link board-waiting" onClick={() => page.current?.querySelector(".issue-needs")?.scrollIntoView({ block: "center", behavior: scrollMotion() })}>
            {t("board.waitingCount", { count: waitingNow })}
          </button>
        )}
      </header>
      {backlogs.length === 0 && (
        <div className="board-empty-board">
          <p className="muted board-empty">{t("board.noBacklogs")}</p>
          <p className="muted board-empty">{t("board.empty.how")}</p>
          <p className="row">
            {onStartWorkflow && (
              <button className="primary" onClick={onStartWorkflow}>
                {t("board.empty.start")}
              </button>
            )}
            {onHelp && (
              <button className="link" onClick={onHelp}>
                {t("board.empty.help")}
              </button>
            )}
          </p>
        </div>
      )}
      <div className="board-lanes">
        {shownRows.map(({ b, cols }) => {
          // A project the user has not trusted: a row with nothing read, and the way to trust it.
          if (!b.trusted) {
            return (
              <section key={b.projectId} className="board-lane board-lane-untrusted" aria-label={t("board.backlogOf", { project: b.projectName })}>
                <header className="board-lane-head">
                  <div className="board-lane-title">
                    <strong>{b.projectName}</strong>
                    <span className="muted"> · {t("board.untrusted")}</span>
                  </div>
                  {onTrust && (
                    <button className="primary" onClick={() => onTrust(b)}>
                      {t("trust.banner.button")}
                    </button>
                  )}
                </header>
              </section>
            );
          }
          const n = counts(b.issues);
          const { open, forced } = rowState(collapsed.includes(b.projectId), waitingIssues(cols));
          const done = capDone(cols.done, allDone.includes(b.projectId));
          return (
            <section key={b.projectId} className={open ? "board-lane board-lane-open" : "board-lane"} aria-label={t("board.backlogOf", { project: b.projectName })}>
              <header className="board-lane-head">
                <div className="board-lane-title">
                  <button
                    className="icon-button board-lane-toggle"
                    aria-expanded={open}
                    aria-label={t(open ? "board.collapse" : "board.expand", { project: b.projectName })}
                    title={t(open ? "board.collapse" : "board.expand", { project: b.projectName })}
                    disabled={forced}
                    onClick={() => toggle(b.projectId)}
                  >
                    <ChevronIcon />
                  </button>
                  <strong>{b.projectName}</strong>
                  <span className="muted">
                    {" · "}
                    {t("board.backlogCounts", { open: n.open, ready: n.afkReady })}
                    {b.uncommitted ? ` · ${t("board.notCommitted")}` : ""}
                  </span>
                </div>
                <div className="board-lane-actions">
                  {b.finished > 0 && onArchive && (
                    <button className="link board-lane-archive" onClick={() => onArchive(b)} title={t("board.archiveTitle")}>
                      {t("board.archive", { count: b.finished })}
                    </button>
                  )}
                  {backlogActions?.(b)}
                </div>
              </header>
              {b.run && (
                // How the run stands, in one quiet line: a run whose issue waits says so in
                // the warning colour, since nothing else moves until it starts; what it cost
                // is its total, the parts and models in its tooltip (WFL-015).
                <p className="board-lane-status" role="status">
                  <span className={waitingStep(b.run) ? "backlog-run-line backlog-run-waiting" : "backlog-run-line"}>{runLine(b.run)}</span>
                  {b.runCost && runCostLine(b.runCost) && (
                    <>
                      {" · "}
                      <span className="backlog-run-cost" title={runCostLine(b.runCost)}>
                        {t("board.runCost", { cost: costAmount({ cost: b.runCost.total, unpriced: b.runCost.unpriced, models: null }) })}
                      </span>
                    </>
                  )}
                </p>
              )}
              {forced && <p className="muted board-lane-note">{t("board.openBecauseWaiting")}</p>}
              {open && (
              <div className="board-lane-columns">
                {LANES.map((lane) => (
                  <div key={lane} className={`board-col board-col-${lane}`} role="group" aria-label={laneTitle(lane)}>
                    <h3>
                      {laneTitle(lane)} <span className="muted">{cols[lane].length}</span>
                      {lane === "backlog" && onAddIssue && (
                        <button className="link board-add-issue" aria-expanded={adding === b.projectId} onClick={() => setAdding(adding === b.projectId ? "" : b.projectId)}>
                          {t("board.addIssue")}
                        </button>
                      )}
                    </h3>
                    {lane === "backlog" && adding === b.projectId && onAddIssue && (
                      <AddIssue open={(b.issues ?? []).filter((it) => it.status !== "done")} onAdd={(issue) => onAddIssue(b, issue).then(() => setAdding(""))} onCancel={() => setAdding("")} />
                    )}
                    <ul>
                      {(lane === "done" ? done.shown : cols[lane]).map((card) => (
                        <li key={card.id}>
                          <Issue card={card} onRemove={card.column === "backlog" && (!card.step || card.step.state === "failed") && onRemoveIssue ? () => onRemoveIssue(b, card) : undefined} onDetail={() => openDetail(b, card)} onOpen={onOpen} reply={b.run ? qa[`${b.run.id}:${card.id}`]?.reply : undefined} onQADone={b.run && onQADone ? () => onQADone(b.run!.id, card.id) : undefined} request={card.waiting > 0 && card.asking ? renderRequest?.(card.asking) : null} />
                        </li>
                      ))}
                    </ul>
                    {lane === "done" && (done.hidden > 0 || allDone.includes(b.projectId)) && cols.done.length > 5 && (
                      <button className="link board-done-more" onClick={() => setAllDone((l) => (l.includes(b.projectId) ? l.filter((x) => x !== b.projectId) : [...l, b.projectId]))}>
                        {done.hidden > 0 ? t("board.showAllDone", { count: cols.done.length }) : t("board.showFewerDone")}
                      </button>
                    )}
                  </div>
                ))}
              </div>
              )}
            </section>
          );
        })}
      </div>
      </div>
      {detail && <IssuePanel root={detail.root} workflowId={detail.workflowId} issueId={detail.id} column={detail.column} onClose={closeDetail} onOpen={onOpen} onError={onError} />}
    </div>
  );
}

// Issue is one card: the title in at most two lines, one line saying which issue it is,
// who does it and what it waits on or how long it has worked, then a mark or an action
// only where one applies. The whole title and the file are in the hover text.
function Issue({ card, onDetail, onOpen, onRemove, request, reply, onQADone }: { card: IssueCard; onDetail: () => void; onOpen: (sessionId: string) => void; onRemove?: () => void; request?: ReactNode; reply?: string; onQADone?: () => void }) {
  const [id, type, ...more] = cardMeta(card);
  const step = card.step;
  const waiting = !!step?.waiting && (step.state === "working" || step.state === "merging");
  return (
    <div className={`board-card issue-card backlog-card issue-${card.column} backlog-${card.state}${card.waiting > 0 ? " issue-needs" : ""}${card.review ? ` issue-review-${card.review}` : ""}`} role="group" aria-label={`${id}: ${card.title}`} title={card.hover} onClick={(e) => !(e.target as HTMLElement).closest("button, a, input, select, textarea, form, summary") && onDetail()}>
      <button className="issue-title" onClick={onDetail} aria-haspopup="dialog">
        {card.title}
      </button>
      <span className="issue-meta">
        <span className="issue-id">{id}</span>
        <span className={`tag backlog-type-${card.type}`}>{type}</span>
        {more.map((m) => (
          <span key={m} className="muted">
            {m}
          </span>
        ))}
      </span>
      {card.waiting > 0 && <span className="issue-mark issue-mark-needs">{t("board.waiting")}</span>}
      {card.review === "reviewing" && <span className="issue-mark muted">{t("board.review.agent")}</span>}
      {card.review === "to_merge" && <span className="issue-mark muted">{t("board.review.toMerge")}</span>}
      {card.review === "merging" && !waiting && <span className="issue-mark muted">{t("board.review.merging")}</span>}
      {card.review === "qa" && <span className="issue-mark issue-mark-qa">{t("board.review.qa")}</span>}
      {card.review === "qa" && reply && <span className="issue-reply muted">{reply}</span>}
      {card.stopped !== undefined && <span className="issue-mark issue-mark-stopped">{card.stopped ? t("board.stopped", { reason: card.stopped }) : t("board.stoppedHere")}</span>}
      {request}
      {card.note && <span className="issue-mark muted">{card.note}</span>}
      {waiting && <span className="issue-mark backlog-step-waiting">{t("board.afkStep", { step: stepLabel(step!) })}</span>}
      {(step?.sessionId || (card.review === "qa" && onQADone) || onRemove) && (
        <span className="issue-actions">
          {card.review === "qa" && onQADone && (
            <button className="primary" onClick={onQADone}>
              {t("attention.qaFinished")}
            </button>
          )}
          {step?.sessionId && (
            <button className="link" onClick={() => onOpen(step.sessionId!)}>
              {t("board.openSession")}
            </button>
          )}
          {card.review && step?.reviewId && (
            <button className="link" onClick={() => onOpen(step.reviewId!)}>
              {t("attention.openReview")}
            </button>
          )}
          {card.review && step?.mergeId && (
            <button className="link" onClick={() => onOpen(step.mergeId!)}>
              {t("board.openMerge")}
            </button>
          )}
          {onRemove && (
            <button className="link" aria-label={t("board.removeNamed", { title: card.title })} onClick={onRemove}>
              {t("board.remove")}
            </button>
          )}
        </span>
      )}
    </div>
  );
}

// AddIssue is the form for a new issue at the top of a row's Backlog: its title, who
// does it, the open issues it waits on and its text, which the engine writes as the
// backlog's next issue file and commits.
function AddIssue({ open, onAdd, onCancel }: { open: { id: string; title: string }[]; onAdd: (issue: NewIssue) => Promise<unknown>; onCancel: () => void }) {
  const [issue, setIssue] = useState<NewIssue>({ title: "", type: "afk", blockedBy: [], body: "" });
  const [busy, setBusy] = useState(false);
  const submit = (e: FormEvent) => {
    e.preventDefault();
    setBusy(true);
    onAdd(issue).finally(() => setBusy(false));
  };
  const waitsOn = (id: string, on: boolean) => setIssue({ ...issue, blockedBy: on ? [...(issue.blockedBy ?? []), id] : (issue.blockedBy ?? []).filter((x) => x !== id) });
  return (
    <form className="board-card board-add" onSubmit={submit} onKeyDown={(e) => e.key === "Escape" && onCancel()}>
      <input aria-label={t("board.add.title")} placeholder={t("board.add.title")} value={issue.title} onChange={(e) => setIssue({ ...issue, title: e.target.value })} required autoFocus />
      <select aria-label={t("board.add.type")} value={issue.type} onChange={(e) => setIssue({ ...issue, type: e.target.value })}>
        <option value="afk">{t("backlog.type.afk")}</option>
        <option value="human">{t("backlog.type.human")}</option>
      </select>
      {open.length > 0 && (
        <details>
          <summary>{t("board.add.waitsOn", { count: (issue.blockedBy ?? []).length })}</summary>
          {open.map((it) => (
            <label key={it.id} className="row">
              <input type="checkbox" checked={(issue.blockedBy ?? []).includes(it.id)} onChange={(e) => waitsOn(it.id, e.target.checked)} /> {it.title}
            </label>
          ))}
        </details>
      )}
      <textarea aria-label={t("board.add.body")} placeholder={t("board.add.body")} rows={3} value={issue.body} onChange={(e) => setIssue({ ...issue, body: e.target.value })} />
      <div className="row">
        <button type="submit" className="primary" disabled={busy || !issue.title.trim()}>
          {t("board.addIssue")}
        </button>
        <button type="button" onClick={onCancel}>
          {t("common.cancel")}
        </button>
      </div>
    </form>
  );
}
