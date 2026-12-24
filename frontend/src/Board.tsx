import type { ReactNode } from "react";
import { useRef, useState } from "react";
import { backlogGroups, capDone, cardMeta, groupTitle, LANES, laneTitle, placeIssues, readCollapsed, rowsFor, rowState, waitingIssues, writeCollapsed, type IssueCard } from "./board.ts";
import { scrollMotion } from "./a11y.ts";
import { costAmount, runCostLine, runLine, stepLabel, waitingStep } from "./afk.ts";
import { counts } from "./backlog.ts";
import type { BacklogInfo, IssueDetail, NewIssue } from "./api.ts";
import { ChevronIcon } from "./icons.tsx";
import { IssueForm, SendBack } from "./IssueForms.tsx";
import IssuePanel from "./IssuePanel.tsx";
import { t } from "./i18n.ts";

// The Board is a scrum board of workflow issues (GUI-016): one row per project with a
// backlog, and in it one card per issue, in Backlog, Working, In review or Done. Where
// an issue stands follows its file and the AFK run's step for it, so a card is never
// dragged; issues are added to Backlog here, and changed from a card's panel, each in a
// commit. The sessions behind a card are reached from it, and the sidebar and Needs
// attention keep the ordinary sessions.
export default function Board({
  backlogs,
  waiting = {},
  renderRequest,
  qa = {},
  onQADone,
  onSendBack,
  onMergeRun,
  onTrust,
  onStartWorkflow,
  onHelp,
  onError = () => {},
  onOpen,
  onArchive,
  onAddIssue,
  onRemoveIssue,
  onWorkOn,
  onChanged = () => {},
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
  // The user checked an issue a run finished (WFL-006): it moves to Done; or sends it back
  // with what is still wrong (WFL-016).
  onQADone?: (runId: string, issue: string) => void;
  onSendBack?: (runId: string, issue: string, note: string) => Promise<unknown>;
  // Merges an ended run's branch into the project's checkout, and says what came of it;
  // nothing when the user did not go through with it.
  onMergeRun?: (b: BacklogInfo) => Promise<string | undefined>;
  // Trusts a project whose row says it is not trusted, so its backlog can be read (SEC-006).
  onTrust?: (b: BacklogInfo) => void;
  // With no backlog anywhere: start a session with a workflow, or read how they work.
  onStartWorkflow?: () => void;
  onHelp?: () => void;
  onError?: (err: unknown) => void;
  onOpen: (sessionId: string) => void;
  onArchive?: (b: BacklogInfo) => void;
  // Adds an issue to a row's Backlog, and deletes one no run works on, saying whether it
  // did (GUI-016).
  onAddIssue?: (b: BacklogInfo, issue: NewIssue) => Promise<unknown>;
  onRemoveIssue?: (b: BacklogInfo, issue: { id: string; title: string }) => Promise<boolean>;
  // Starts a session of the user's own on an issue.
  onWorkOn?: (b: BacklogInfo, issue: IssueDetail) => void;
  // An issue was changed in its panel.
  onChanged?: () => void;
  // Controls for a project's row, such as its AFK run (WFL-005).
  backlogActions?: (b: BacklogInfo) => ReactNode;
}) {
  const total = backlogs.reduce((n, b) => n + (b.issues ?? []).length, 0);
  const placed = backlogs.map((b) => placeIssues(b.issues, b.run, waiting, !b.unmerged && b.run?.state !== "running" && b.run?.state !== "paused"));
  const page = useRef<HTMLDivElement>(null);
  // The issue whose panel is open, and what had the focus before, to give it back.
  const [detail, setDetail] = useState<{ projectId: string; id: string } | null>(null);
  const opener = useRef<HTMLElement | null>(null);
  const openDetail = (b: BacklogInfo, card: IssueCard) => {
    opener.current = document.activeElement instanceof HTMLElement ? document.activeElement : null;
    setDetail({ projectId: b.projectId, id: card.id });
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
  // The open panel's project and card as they are now: gone once the issue is deleted.
  const at = detail ? backlogs.findIndex((b) => b.projectId === detail.projectId) : -1;
  const shown = at >= 0 ? LANES.flatMap((lane) => placed[at][lane]).find((c) => c.id === detail!.id) : undefined;
  // What merging a run's branch came to, by project, until another run has one.
  const [merged, setMerged] = useState<Record<string, string>>({});
  const [merging, setMerging] = useState("");
  const merge = (b: BacklogInfo) => {
    if (!onMergeRun) return;
    setMerging(b.projectId);
    onMergeRun(b)
      .then((said) => said && setMerged((m) => ({ ...m, [b.projectId]: said })))
      .catch(onError)
      .finally(() => setMerging(""));
  };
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
                    <button className="link board-lane-archive" onClick={() => onArchive(b)} title={archiveTitle(b)}>
                      {b.finished > b.finishedPrds ? t("board.archive", { count: b.finished - b.finishedPrds }) : t("board.archivePrds", { count: b.finishedPrds })}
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
              {b.unmerged ? (
                // What an ended run leaves the user to do: check its issues, then merge its
                // branch, without which no other run starts (OQ-040).
                <p className="board-lane-status board-lane-merge">
                  <span>{b.unmerged.toCheck > 0 ? t("board.merge.toCheck", { count: b.unmerged.toCheck, branch: b.unmerged.branch }) : t("board.merge.ready", { branch: b.unmerged.branch })}</span>
                  {b.unmerged.toCheck === 0 && b.unmerged.sessionId && onMergeRun && (
                    <button className="primary" disabled={merging === b.projectId} onClick={() => merge(b)}>
                      {t("board.merge.button")}
                    </button>
                  )}
                  {b.unmerged.sessionId && (
                    <button className="link" onClick={() => onOpen(b.unmerged!.sessionId)}>
                      {t("board.merge.open")}
                    </button>
                  )}
                </p>
              ) : (
                merged[b.projectId] && b.run?.state !== "running" && b.run?.state !== "paused" && (
                  <p className="ok board-lane-status" role="status">
                    {merged[b.projectId]}
                  </p>
                )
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
                      <IssueForm others={(b.issues ?? []).filter((it) => it.status !== "done")} submit={t("board.addIssue")} onSubmit={(issue) => onAddIssue(b, issue).then(() => setAdding(""))} onCancel={() => setAdding("")} />
                    )}
                    {(lane === "backlog" ? backlogGroups(cols.backlog) : [{ group: null, cards: lane === "done" ? done.shown : cols[lane] }]).map(({ group, cards }) => (
                      <div key={group ?? lane} className={`board-group board-group-${group ?? lane}`}>
                        {group && (
                          <h4>
                            {groupTitle(group)} <span className="muted">{cards.length}</span>
                          </h4>
                        )}
                        <ul>
                          {cards.map((card) => (
                            <li key={card.id}>
                              <Issue
                                card={card}
                                onDetail={() => openDetail(b, card)}
                                onOpen={onOpen}
                                reply={b.run ? qa[`${b.run.id}:${card.id}`]?.reply : undefined}
                                onQADone={b.run && onQADone ? () => onQADone(b.run!.id, card.id) : undefined}
                                onSendBack={b.run && onSendBack ? (note) => onSendBack(b.run!.id, card.id, note) : undefined}
                                request={card.waiting > 0 && card.asking ? renderRequest?.(card.asking) : null}
                              />
                            </li>
                          ))}
                        </ul>
                      </div>
                    ))}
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
      {shown && (
        <IssuePanel
          key={`${detail!.projectId}:${shown.id}`}
          root={backlogs[at].projectRoot}
          workflowId={backlogs[at].workflowId}
          issueId={shown.id}
          column={shown.column}
          standing={[shown.step?.state, backlogs[at].run?.state, backlogs[at].unmerged?.branch].join(" ")}
          others={(backlogs[at].issues ?? []).filter((it) => it.id !== shown.id)}
          onClose={closeDetail}
          onOpen={onOpen}
          onChanged={onChanged}
          onWorkOn={onWorkOn && ((d) => onWorkOn(backlogs[at], d))}
          onRemove={onRemoveIssue && ((d) => onRemoveIssue(backlogs[at], d))}
          onError={onError}
        />
      )}
    </div>
  );
}

// archiveTitle says what "Archive finished" takes, and why its number is not Done's.
function archiveTitle(b: BacklogInfo): string {
  const parts = [t("board.archiveTitle")];
  if (b.finishedPrds > 0) parts.push(t("board.archive.prds", { count: b.finishedPrds }));
  if (b.keptDone > 0) parts.push(t("board.archive.kept", { count: b.keptDone }));
  return parts.join("\n");
}

// Issue is one card: the title in at most two lines, one line saying which issue it is,
// who does it and what it waits on or how long it has worked, then a mark or an action
// only where one applies. The whole title and the file are in the hover text.
function Issue({ card, onDetail, onOpen, request, reply, onQADone, onSendBack }: { card: IssueCard; onDetail: () => void; onOpen: (sessionId: string) => void; request?: ReactNode; reply?: string; onQADone?: () => void; onSendBack?: (note: string) => Promise<unknown> }) {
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
      {card.sentBack !== undefined && <span className="issue-mark issue-mark-sent-back">{t("board.sentBack")}</span>}
      {card.review === "qa" && step?.sentBack && <span className="issue-mark muted">{step.note}</span>}
      {card.stopped !== undefined && <span className="issue-mark issue-mark-stopped">{card.stopped ? t("board.stopped", { reason: card.stopped }) : t("board.stoppedHere")}</span>}
      {request}
      {card.note && <span className="issue-mark muted">{card.note}</span>}
      {waiting && <span className="issue-mark backlog-step-waiting">{t("board.afkStep", { step: stepLabel(step!) })}</span>}
      {(step?.sessionId || (card.review === "qa" && onQADone)) && (
        <span className="issue-actions">
          {card.review === "qa" && onQADone && (
            <button className="primary" onClick={onQADone}>
              {t("attention.qaFinished")}
            </button>
          )}
          {card.review === "qa" && onSendBack && <SendBack title={card.title} before={step?.sentBack} onSend={onSendBack} />}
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
        </span>
      )}
    </div>
  );
}
