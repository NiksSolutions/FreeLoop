import { AllowedIcon, FileIcon, GlobeIcon, PenIcon, RuleIcon, SearchIcon, TerminalIcon } from "./icons.tsx";
import { useEffect, useEffectEvent, useRef, useState } from "react";
import { editMark, kindMark, quietCommand, toolStatusLabel, visibleCommand, visibleText } from "./a11y.ts";
import { EngineService } from "./api.ts";
import { McpFormView, useMcpForm } from "./McpForm.tsx";
import { approvalHint, approvalKey, coveredByDialog, formLabel, isTextField, keyTime, optionKind, optionLabel } from "./shortcuts.ts";
import { approvalSince, noteApprovalTarget } from "./approvalSight.ts";
import { awaitingDecision, hookFailedText, noRuleNote, phoneName, shownDiff, type Asker, type Item, type PermissionOption, type ToolContent } from "./transcript.ts";
import { planText } from "./planView.ts";
import { callInput } from "./forms.ts";
import { proposedEdit } from "./attentionview.ts";
import { useSteady } from "./steady.ts";
import { PathText } from "./PathText.tsx";
import { PlanCard, PlanDecision } from "./PlanReview.tsx";
import { t, type PlainKey } from "./i18n.ts";
import { tNodes } from "./i18nNodes.tsx";

// ToolView is one tool call in the conversation: what it asked and did and,
// while it waits, the approval card (GUI-006).

// Who decided a call, by the engine's name; one the app does not know shows as named.
const ACTOR: Record<string, PlainKey> = {
  user: "tool.actor.user",
  rule: "tool.actor.rule",
  mode: "tool.actor.mode",
  protected_path: "tool.actor.protectedPath",
  hook: "tool.actor.hook",
  policy: "tool.actor.policy",
};
const actorName = (actor: string) => (ACTOR[actor] ? t(ACTOR[actor]) : actor);

// What a saved rule's scope is called; another scope shows as named.
const SCOPE: Record<string, PlainKey> = { session: "tool.scope.session", global: "tool.scope.global" };

// decisionText says how a call that did not go ahead was decided: "denied by rule".
function decisionText(outcome: string, actor: string): string {
  if (actor === "sandbox") return t("tool.decision.sandboxed");
  const name = actorName(actor);
  if (outcome === "denied") return t("tool.decision.denied", { actor: name });
  if (outcome === "cancelled") return t("tool.decision.cancelled", { actor: name });
  return t("tool.decision.other", { outcome, actor: name });
}

export default function ToolView({ sid, item, roots = [], onError }: { sid: string; item: Extract<Item, { kind: "tool" }>; roots?: string[]; onError: (err: unknown) => void }) {
  const waiting = awaitingDecision(item);
  const [reason, setReason] = useState("");
  const [scope, setScope] = useState("session");
  const decided = item.permission?.decided;
  const shownDecision = decided && decided.actor !== "policy" && !(decided.actor === "mode" && decided.outcome === "allowed");
  const edited = editMark(item.toolKind, item.status);
  // A call of a kind with an icon shows it; the tool's own name, shown for the built-in
  // agent's calls, then goes into the icon's tooltip, still there for writing a rule.
  const marked = edited ?? kindMark(item.toolKind);
  const named = !item.tool.startsWith("acp:");
  const markName = marked && named ? `${marked} · ${item.tool}` : marked;
  const shownName = named && !marked ? item.tool : "";

  const form = item.permission?.form;
  // Until the answer comes back as an event, the buttons stay disabled, as in the
  // attention view: a double click, or a key and then a click, answered twice, and the
  // second said there was no such request. The ref holds before the next render does.
  const sent = useRef("");
  const [sentFor, setSentFor] = useState("");
  const busy = !!item.permission && sentFor === item.permission.requestId;
  const decide = (optionId: string, answers?: Record<string, unknown>) => {
    const id = item.permission!.requestId;
    if (sent.current === id) return;
    sent.current = id;
    setSentFor(id);
    EngineService.Decide({ requestId: id, optionId, reason, scope, answers }).catch((err) => {
      sent.current = "";
      setSentFor("");
      onError(err);
    });
  };
  const mcpForm = useMcpForm(form, item.permission?.requestId);
  const choose = (o: PermissionOption) => mcpForm.choose(o.optionId, o.kind, decide);
  const offersAlways = item.permission?.options.some((o) => o.kind === "allow_always");

  // A plan reads as a document, from either agent (GUI-043).
  const plan = planText(item);

  // Shortcuts (GUI-006) go to the first waiting card of the active pane, and only
  // while it is on screen (issue 107).
  const box = useRef<HTMLDivElement>(null);
  const decideNow = useEffectEvent((optionId: string) => decide(optionId));
  // A waiting card that comes or goes can change the one the keys answer, and so does
  // another request on the same call: its grace period is its own.
  const requestId = item.permission?.requestId;
  const steady = useSteady(box, waiting ? requestId : undefined);
  useEffect(() => {
    if (!waiting) return;
    noteApprovalTarget();
    return noteApprovalTarget;
  }, [waiting, requestId]);
  useEffect(() => {
    // A keypress never sends a form, nor decides a plan: each is answered through its
    // own controls, which say what follows.
    if (!waiting || form || plan !== null || busy) return;
    const onKey = (e: globalThis.KeyboardEvent) => {
      // Only the first waiting card of the active pane (GUI-017).
      const pane = box.current?.closest(".pane");
      if (pane && !pane.classList.contains("pane-active")) return;
      if (!box.current || (pane ?? document).querySelector(".approval") !== box.current) return;
      const now = keyTime(e);
      // A card out of view, or inside a collapsed tool card, takes no key and leaves
      // the key to whatever else it was meant for: a key never decides what the user
      // has not seen. The grace period runs from when the card came into view.
      const since = approvalSince(box.current, now);
      if (since === null) return;
      const key = approvalKey(e, { inField: isTextField(e.target), covered: coveredByDialog(box.current), since, now });
      const opt = key && item.permission?.options.find((o) => optionKind(o.kind) === key.kind);
      if (!opt) return;
      e.preventDefault();
      if (!key.early) decideNow(opt.optionId);
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [waiting, form, plan, busy, item.permission]);

  // A token optimizer ran this command in a shorter form (HRN-019).
  const via = item.via ?? item.content.find((c) => c.via)?.via;
  // An agent's questions read as questions (HRN-021), and what else it gave the call shows
  // as any other call's input does.
  const { questions, rest } = callInput(item.input, item.permission);
  // An edit reads as its change (GUI-006), until the call's result brings its own diff.
  const edit = plan === null ? proposedEdit(item.toolKind, item.input) : null;
  const resultDiff = item.content.some((c) => c.type === "diff");
  // The session that does what the call stands for, such as a subagent's (HRN-014, HRN-025),
  // is a click away on the card's line. A call that names several has them in the card.
  const links = item.content.map(linkedSession).filter((sid) => sid !== "");
  const session = links.length === 1 ? links[0] : "";
  // A closed card draws its line only, and what it holds once it is opened: a long
  // conversation drew every command's input and output folded away (issue 046).
  const startsOpen = waiting || plan !== null;
  const [opened, setOpened] = useState(false);

  return (
    <details
      data-tool-call={item.toolCallId}
      className={`tool tool-${item.status} ${waiting ? "tool-waiting" : ""}`}
      open={startsOpen || undefined}
      onToggle={(e) => {
        if (e.currentTarget.open) setOpened(true);
      }}
    >
      <summary>
        <span className={`dot dot-${item.status}`} aria-hidden="true" />
        <span className="sr-only">{toolStatusLabel(item.status, waiting)} </span>
        {/* What waits for a decision shows all of the command. */}
        <span className="tool-title">{visibleCommand(waiting ? item.title : quietCommand(item.title, roots))}</span>
        {/* While it waits, the request below says who asks. */}
        {!waiting && item.permission?.asker && <span className="muted">· {visibleCommand(item.permission.asker.name)}</span>}
        {(shownName || via) && (
          // One piece of text, so it reads "shell · via RTK" and not three apart.
          <span className="muted">{[shownName, via && `· ${t("tool.via", { name: via })}`].filter(Boolean).join(" ")}</span>
        )}
        {shownDecision &&
          (decided.outcome === "allowed" ? (
            // What went ahead is a small mark; what the policy held keeps its words (GUI-042).
            <span
              className={`decision decision-allowed decision-icon`}
              role="img"
              aria-label={decided.actor === "sandbox" ? t("tool.decision.sandboxed") : t("tool.decision.allowedBy", { actor: actorName(decided.actor) })}
              title={decided.actor === "sandbox" ? t("tool.decision.sandboxTitle") : t("tool.decision.allowedByTitle", { actor: actorName(decided.actor) })}
            >
              {decided.actor === "rule" ? <RuleIcon /> : <AllowedIcon />}
            </span>
          ) : (
            <span className={`decision decision-${decided.outcome}`}>{decisionText(decided.outcome, decided.actor)}</span>
          ))}
        {shownDecision && phoneName(decided.via) && <span className="muted decision-via"> · {t("tool.decision.fromPhone", { name: phoneName(decided.via) })}</span>}
        {markName && (
          // A file edit gets a pen, whatever allowed it, green once it went through and
          // red when it failed; a command, a read, a search or the web its grey icon.
          <span
            className={`decision decision-icon kind-mark ${edited ? `edit-mark edit-mark-${item.status}` : ""}`}
            role="img"
            aria-label={markName}
            title={markName}
          >
            <KindIcon kind={item.toolKind} />
          </span>
        )}
        {session && <SessionLink sid={session} />}
      </summary>
      {(startsOpen || opened) && (
        <>
          {/* The form shows them while it waits; after, the questions stay readable. */}
          {plan === null && questions && !waiting && (
            <ul className="agent-questions">
              {questions.map((q, i) => (
                <li key={i}>
                  {q.question} <span className="muted">{q.options.join(" · ")}</span>
                </li>
              ))}
            </ul>
          )}
          {plan !== null ? (
            <PlanCard text={plan} />
          ) : edit ? (
            <>
              {!resultDiff && (
                <div className="diff">
                  <DiffLines oldText={edit.oldText} newText={edit.newText} />
                </div>
              )}
              {/* The input it came as stays one click away. */}
              <details className="tool-input-raw">
                <summary className="muted">{t("attention.input")}</summary>
                <pre className="tool-input">{visibleText(JSON.stringify(item.input, null, 2))}</pre>
              </details>
            </>
          ) : (
            // An agent need not say what a call was given; then there is no box for it.
            rest != null && <pre className="tool-input">{visibleText(JSON.stringify(rest, null, 2))}</pre>
          )}
          {item.content
            // An external agent sends the plan again as text: once is enough.
            .filter((c) => plan === null || (c.content?.text ?? "").trim() !== plan.trim())
            .filter((c) => !session || linkedSession(c) !== session)
            .map((c, i) => (
              <ContentView key={i} c={c} waiting={waiting} />
            ))}
          {shownDecision && decided.reason && <p className="muted">{decided.reason}</p>}
          {decided?.persisted && (
            <p className="muted">
              {tNodes("tool.savedRule", {
                rule: <code>{visibleCommand(decided.persisted.command || decided.persisted.path || decided.persisted.tool)}</code>,
                scope: SCOPE[decided.persisted.scope] ? t(SCOPE[decided.persisted.scope]) : decided.persisted.scope,
              })}
            </p>
          )}
          {waiting && plan !== null && (
            <div className="approval plan-approval" role="group" aria-label={t("tool.approvePlan")} data-request={requestId} ref={box} onClickCapture={steady}>
              <AskedBy asker={item.permission?.asker} />
              <PlanDecision sid={sid} item={item} onError={onError} />
            </div>
          )}
          {waiting && plan === null && (
            <div className="approval" role="group" aria-label={form ? t("tool.formAsks", { server: form.server }) : t("tool.approveCall")} data-request={requestId} ref={box} onClickCapture={steady}>
              <AskedBy asker={item.permission?.asker} />
              {form && <McpFormView form={form} state={mcpForm} />}
              {item.permission?.detail && <p className="approval-detail">{visibleText(item.permission.detail)}</p>}
              {item.permission?.command && (
                <p>{tNodes("tool.runCommand", { command: <code>{visibleCommand(item.permission.command)}</code> })}</p>
              )}
              {item.permission?.paths?.map((p) => (
                <p key={p} className="muted">
                  <code>
                    <PathText path={p} />
                  </code>
                </p>
              ))}
              {item.permission?.hookFailed && <p className="warn-text">{visibleCommand(hookFailedText(item.permission.hookFailed))}</p>}
              {noRuleNote(item.permission?.noRule, scope) && <p className="muted">{noRuleNote(item.permission?.noRule, scope)}</p>}
              {!form && <input aria-label={t("tool.note")} placeholder={t("tool.notePlaceholder")} value={reason} onChange={(e) => setReason(e.target.value)} />}
              <div className="approval-buttons">
                {offersAlways && (
                  <select value={scope} onChange={(e) => setScope(e.target.value)} aria-label={t("tool.alwaysScope")}>
                    <option value="session">{t("tool.alwaysSession")}</option>
                    <option value="global">{t("tool.alwaysGlobal")}</option>
                  </select>
                )}
                {item.permission!.options.map((o) => {
                  const kind = optionKind(o.kind);
                  const hint = kind ? approvalHint(kind) : null;
                  return (
                    <button
                      key={o.optionId}
                      className={o.kind.startsWith("allow") ? "primary" : "danger"}
                      disabled={busy}
                      onClick={() => choose(o)}
                      title={hint && !form ? t("tool.shortcut", { keys: hint }) : undefined}
                    >
                      {form ? formLabel(o.kind) : optionLabel(o.kind, o.name)}
                      {hint && !form && <kbd aria-hidden="true">{hint.split(" ")[0]}</kbd>}
                    </button>
                  );
                })}
              </div>
            </div>
          )}
        </>
      )}
    </details>
  );
}

// AskedBy says which subagent of the agent's own a request is from (HRN-025), with a link
// to its session.
export function AskedBy({ asker }: { asker?: Asker | null }) {
  if (!asker) return null;
  const name = visibleCommand(asker.name) || t("panel.helpers.ownUnnamed");
  return (
    <p className="muted asked-by">
      {tNodes("tool.askedBy", {
        name: asker.sessionId ? (
          <button className="link" onClick={() => openSessionEvent(asker.sessionId)}>
            {name}
          </button>
        ) : (
          name
        ),
      })}
    </p>
  );
}

// KindIcon draws the icon of a call's kind (GUI-042), for the kinds kindMark names.
function KindIcon({ kind }: { kind: string }) {
  switch (kind) {
    case "edit":
      return <PenIcon />;
    case "execute":
      return <TerminalIcon />;
    case "read":
      return <FileIcon />;
    case "search":
      return <SearchIcon />;
    case "fetch":
      return <GlobeIcon />;
  }
  return null;
}

// DiffLines draws a change line by line, what it adds and removes marked.
export function DiffLines({ oldText, newText }: { oldText: string; newText: string }) {
  return (
    <pre>
      {shownDiff(oldText, newText).map((l, i) => (
        <div key={i} className={l.sign === "+" ? "add" : l.sign === "-" ? "del" : ""}>
          {l.sign} {l.text}
        </div>
      ))}
    </pre>
  );
}

// ContentView is one piece of what a call holds: what the agent says of it while it waits
// for a decision, which is read before it is allowed, and its result after.
function ContentView({ c, waiting }: { c: ToolContent; waiting: boolean }) {
  if (c.type === "diff") {
    return (
      <div className="diff">
        <div className="muted">{visibleCommand(c.path ?? "")}</div>
        <DiffLines oldText={c.oldText ?? ""} newText={c.newText ?? ""} />
      </div>
    );
  }
  if (c.type === "terminal_output") {
    return (
      <pre className="tool-output">
        <span className="muted">
          {t("tool.exit", { code: String(c.exitCode ?? "") })}
          {c.via && ` · ${t("tool.viaCommand", { name: c.via, command: String(c.command) })}`}
        </span>
        {"\n"}
        {c.output}
      </pre>
    );
  }
  const session = linkedSession(c);
  if (session) return <SessionLink sid={session} name={c.content?.name} />;
  return <pre className="tool-output">{waiting ? visibleText(c.content?.text ?? "") : c.content?.text}</pre>;
}

const SESSION_URI = "freeloop://session/";

// linkedSession is the session a piece of a call's content links to, "" for none.
function linkedSession(c: ToolContent): string {
  return c.content?.type === "resource_link" && c.content.uri?.startsWith(SESSION_URI) ? c.content.uri.slice(SESSION_URI.length) : "";
}

function SessionLink({ sid, name }: { sid: string; name?: string }) {
  return (
    <button className="link tool-session" onClick={() => openSessionEvent(sid)}>
      {name || t("tool.openSession")}
    </button>
  );
}

// openSessionEvent asks the app to open a session, from anywhere in the
// view.
export const OPEN_SESSION_DOM_EVENT = "freeloop-open-session";
export function openSessionEvent(sid: string) {
  window.dispatchEvent(new CustomEvent(OPEN_SESSION_DOM_EVENT, { detail: sid }));
}
