import { visibleCommand } from "./a11y.ts";
// The items of a session's conversation, each drawn from its folded events
// (transcript.ts): messages, tool calls, turn ends and the rest, and the agent's to-do
// list over the message box. Taken out of SessionView.tsx, which lays them out.
import { Browser, Clipboard } from "@wailsio/runtime";
import { memo, useState } from "react";
import { duration } from "./activity.ts";
import { EngineService, modeName } from "./api.ts";
import { phoneName, type Item } from "./transcript.ts";
import AttachedImages from "./AttachedImages.tsx";
import ToolView from "./ToolView.tsx";
import { shortTokens } from "./contextMeter.ts";
import { CheckIcon, CopyIcon, ForkIcon, RewindIcon } from "./icons.tsx";
import { Markdown } from "./Markdown.tsx";
import { locale, t, type PlainKey } from "./i18n.ts";
import { tNodes } from "./i18nNodes.tsx";
import { checkFollows, checkRound, checkTitle, fromApp, sentByApp, VIA_AGENT } from "./turnCheck.ts";

const STOP_LABEL: Partial<Record<string, PlainKey>> = {
  end_turn: "session.stop.endTurn",
  cancelled: "session.stop.cancelled",
  max_tokens: "session.stop.maxTokens",
  max_turns: "session.stop.maxTurns",
  refusal: "session.stop.refusal",
  error: "session.stop.error",
};

// stopLabel says why a turn ended, or the reason as the harness gave it.
function stopLabel(reason: string): string {
  const key = STOP_LABEL[reason];
  return key ? t(key) : reason;
}

// ItemView re-renders only when its item changed, which is then another object, or
// something else it draws from did: whether it is the one found, its cost, the locale its
// times and counts are written in (GUI-048), the session and roots its files are read from,
// and what it calls (the same functions unless the window gives it others).
export const ItemView = memo(function ItemView({
  sid,
  item,
  focused,
  cost,
  roots,
  onError,
  onRewind,
  onFork,
  onSignIn,
}: {
  sid: string;
  item: Item;
  focused: boolean;
  cost?: string;
  locale: string;
  roots: string[];
  onError: (err: unknown) => void;
  onRewind: (seq: number, text: string) => void;
  onFork: (seq: number) => void;
  onSignIn: () => void;
}) {
  const cls = [item.rewound && "rewound", focused && "found"].filter(Boolean).join(" ");
  return (
    <div data-item={item.key} className={cls || undefined}>
      {item.rewound && <span className="sr-only">{t("session.item.rewound")}</span>}
      <ItemBody sid={sid} item={item} cost={cost} roots={roots} onError={onError} onRewind={onRewind} onFork={onFork} onSignIn={onSignIn} />
    </div>
  );
});

function ItemBody({
  sid,
  item,
  cost,
  roots,
  onError,
  onRewind,
  onFork,
  onSignIn,
}: {
  sid: string;
  item: Item;
  cost?: string;
  roots: string[];
  onError: (err: unknown) => void;
  onRewind: (seq: number, text: string) => void;
  onFork: (seq: number) => void;
  onSignIn: () => void;
}) {
  switch (item.kind) {
    case "user":
      return (
        <div className="user-turn">
          <div className="msg msg-user">
            <h3 className="sr-only">{item.via === VIA_AGENT ? t("session.item.agent") : fromApp(item.via) ? "FreeLoop" : t("session.item.you")}</h3>
            {item.images && item.images.length > 0 && <AttachedImages sid={sid} images={item.images} />}
            {/* A failed check is on its card already, so what the agent got of it is folded. */}
            {item.via === "check" && (
              <details>
                <summary className="muted msg-via">{sentByApp(item.via)}</summary>
                {item.text}
              </details>
            )}
            {item.via !== "check" && item.text}
            {phoneName(item.via) && <div className="muted msg-via">{t("session.item.fromPhone", { name: phoneName(item.via) })}</div>}
            {item.via !== "check" && fromApp(item.via) && <div className="muted msg-via">{sentByApp(item.via)}</div>}
            {item.files.length > 0 && (
              <div className="attached" role="group" aria-label={t("session.item.attachedFiles")}>
                {item.files.map((f) => (
                  <code key={f} title={t("session.item.attachedTip")}>
                    {f}
                  </code>
                ))}
              </div>
            )}
          </div>
          <MessageActions
            text={item.text}
            onFork={item.rewound || item.via === VIA_AGENT ? undefined : () => onFork(Number(item.key))}
            rewind={item.checkpointSeq && !item.rewound ? { filesOnly: !!item.filesOnly, run: () => onRewind(item.checkpointSeq!, fromApp(item.via) ? "" : item.text) } : undefined}
          />
        </div>
      );
    case "agent":
      return (
        <div className="msg msg-agent">
          <h3 className="sr-only">{t("session.item.agent")}</h3>
          <Markdown text={item.text} />
        </div>
      );
    case "thought":
      return (
        <details className="thought">
          <summary>{t("session.item.thinking")}</summary>
          <div className="msg-thought">{item.text}</div>
        </details>
      );
    case "tool":
      return <ToolView sid={sid} item={item} roots={roots} onError={onError} />;
    case "turn_end":
      return (
        <div className={`turn-end turn-stop ${item.stopReason !== "end_turn" ? "turn-end-warn" : ""}`}>
          {/* A turn that ended as usual says only when and what it cost (GUI-042). */}
          {item.stopReason === "end_turn" ? <span className="sr-only">{t("session.stop.endTurn")} · </span> : `${stopLabel(item.stopReason)} · `}
          {new Date(item.ts).toLocaleTimeString(locale(), { hour: "2-digit", minute: "2-digit" })}
          {cost && <span title={t("session.turnCost.tip")}> · {cost}</span>}
        </div>
      );
    case "error":
      return (
        <div className="banner error">
          {item.message}
          {item.signIn && (
            <p className="row">
              <button className="primary" title={t("session.signIn.tip")} onClick={onSignIn}>
                {t("session.signIn")}
              </button>
            </p>
          )}
        </div>
      );
    case "stage":
      return <div className="workflow-stage-marker">{t("session.item.stage", { title: item.title })}</div>;
    case "mode":
      return <div className="turn-end">{t("session.item.mode", { mode: modeName(item.mode) })}</div>;
    case "model":
      return <div className="turn-end">{t("session.item.model", { model: item.model })}</div>;
    case "notice":
      return (
        <div className={item.warn ? "turn-end turn-end-warn" : "turn-end"}>
          {item.message}
          {item.host && <AllowHost sid={sid} host={item.host} onError={onError} />}
        </div>
      );
    case "setup":
      return <SetupCard sid={sid} item={item} onError={onError} />;
    case "check":
      return <CheckCard item={item} />;
    case "pull_request": {
      const title = item.url.startsWith("https://") ? (
        <a
          href={item.url}
          title={item.url}
          onClick={(e) => {
            e.preventDefault();
            Browser.OpenURL(item.url).catch(() => {});
          }}
        >
          {item.title}
        </a>
      ) : (
        <strong>{item.title}</strong>
      );
      return <div className="turn-end pr-opened">{tNodes(item.draft ? "session.item.prDraft" : "session.item.pr", { title, head: item.head, base: item.base })}</div>;
    }
    case "handoff":
      return (
        <details className="handoff">
          <summary>{tNodes(item.generated ? "session.item.handoff" : "session.item.handoffRaw", { title: <strong>{item.fromTitle}</strong> })}</summary>
          {item.generated ? <Markdown text={item.summary} /> : <pre>{item.summary}</pre>}
        </details>
      );
    case "cache_resend":
      return (
        <p className="turn-end" title={t("session.item.resendTip")}>
          {t("session.item.resend", { tokens: shortTokens(item.tokens) })}
        </p>
      );
    case "compaction":
      return (
        <details className="compaction">
          <summary className="turn-end">
            {t(item.reason === "manual" ? "session.item.compacted" : "session.item.compactedAuto", { before: item.before, after: item.after })}
          </summary>
          <div className="md">
            <Markdown text={item.summary} />
          </div>
        </details>
      );
  }
}

// MessageActions are the icon buttons under a message of the user's: copy
// it, rewind the files (and the conversation) to before it, which asks once
// more (SES-014), and fork a new session from it (SES-009). They show when
// the message is pointed at or focused.
function MessageActions({ text, onFork, rewind }: { text: string; onFork?: () => void; rewind?: { filesOnly: boolean; run: () => void } }) {
  const [copied, setCopied] = useState(false);
  const [sure, setSure] = useState(false);
  const copy = () =>
    Clipboard.SetText(text)
      .then(() => {
        setCopied(true);
        setTimeout(() => setCopied(false), 1500);
      })
      .catch(() => {});
  if (sure && rewind) {
    return (
      <div className="msg-actions msg-actions-open" role="group" aria-label={t("session.message.rewindLabel")}>
        <span className="muted">{t(rewind.filesOnly ? "session.message.restoreFiles" : "session.message.restoreAll")}</span>
        <button className="danger" onClick={rewind.run} title={rewind.filesOnly ? t("session.message.filesOnlyTip") : undefined}>
          {t("session.message.rewind")}
        </button>
        <button onClick={() => setSure(false)}>{t("session.message.keep")}</button>
      </div>
    );
  }
  return (
    <div className="msg-actions" role="group" aria-label={t("session.message.actions")}>
      <button
        className="icon-button"
        onClick={copy}
        title={t(copied ? "session.message.copied" : "session.message.copy")}
        aria-label={t(copied ? "session.message.copied" : "session.message.copyLabel")}
      >
        {copied ? <CheckIcon /> : <CopyIcon />}
      </button>
      {rewind && (
        <button className="icon-button" onClick={() => setSure(true)} title={t("session.message.rewindTip")} aria-label={t("session.message.rewindHere")}>
          <RewindIcon />
        </button>
      )}
      {onFork && (
        <button className="icon-button" onClick={onFork} title={t("session.message.forkTip")} aria-label={t("session.message.fork")}>
          <ForkIcon />
        </button>
      )}
    </div>
  );
}


// SetupCard shows the setup of the session's own worktree (SES-016): what
// was copied and run, the end of the output, and after a failure the
// choice to retry or start without it.
function SetupCard({ sid, item, onError }: { sid: string; item: Extract<Item, { kind: "setup" }>; onError: (err: unknown) => void }) {
  const [busy, setBusy] = useState(false);
  const act = (p: Promise<unknown>) => {
    setBusy(true);
    p.catch(onError).finally(() => setBusy(false));
  };
  const parts = [
    item.copied.length > 0 && t("session.setup.copied", { files: item.copied.join(", ") }),
    item.missing.length > 0 && t("session.setup.missing", { files: item.missing.join(", ") }),
  ].filter(Boolean);
  const title = t(
    item.status === "running"
      ? "session.setup.running"
      : item.status === "done"
        ? "session.setup.done"
        : item.status === "skipped"
          ? "session.setup.skipped"
          : "session.setup.failed",
  );
  return (
    <div className={`setup-card setup-${item.status}`} role={item.status === "failed" ? "alert" : undefined}>
      <div>
        <strong>{title}</strong>
        {parts.length > 0 && <span className="muted"> · {parts.join(" · ")}</span>}
      </div>
      {item.command && (
        <div className="muted">
          <code>{visibleCommand(item.command)}</code>
        </div>
      )}
      {item.error && <div className="error-text">{item.error}</div>}
      {item.output && (
        <details open={item.status === "failed"}>
          <summary className="muted">{t("session.setup.output")}</summary>
          <pre className="setup-output">{item.output}</pre>
        </details>
      )}
      {item.status === "failed" && (
        <div className="row">
          <button className="primary" disabled={busy} onClick={() => act(EngineService.RetrySetup(sid))}>
            {t("session.setup.retry")}
          </button>
          <button disabled={busy} onClick={() => act(EngineService.SkipSetup(sid))}>
            {t("session.setup.skip")}
          </button>
        </div>
      )}
    </div>
  );
}

// AllowHost lets the user allow a host the session's sandbox kept a program from, where the
// conversation says so (ENV-012).
function AllowHost({ sid, host, onError }: { sid: string; host: string; onError: (err: unknown) => void }) {
  const [busy, setBusy] = useState(false);
  const allow = () => {
    setBusy(true);
    EngineService.AllowHost(sid, host)
      .catch(onError)
      .finally(() => setBusy(false));
  };
  return (
    <button type="button" className="link allow-host" disabled={busy} title={t("session.allowHost.tip")} onClick={allow}>
      {t("session.allowHost", { host })}
    </button>
  );
}

// CheckCard shows the project's check after a turn (HRN-024): the command, how it ended
// and the end of its output, open when it did not pass.
function CheckCard({ item }: { item: Extract<Item, { kind: "check" }> }) {
  const bad = item.status === "failed" || item.status === "timeout" || item.status === "error";
  const follows = checkFollows(item);
  const facts = [checkRound(item), item.exitCode && item.exitCode > 0 ? t("session.check.exitCode", { code: item.exitCode }) : "", item.durationMs > 0 ? duration(item.durationMs) : ""].filter(Boolean);
  return (
    <div className={`check-card check-${bad ? "failed" : item.status}`} role={bad && item.sent !== "round" ? "alert" : undefined}>
      <div>
        <strong>{checkTitle(item)}</strong>
        {facts.length > 0 && <span className="muted"> · {facts.join(" · ")}</span>}
      </div>
      <div className="muted">
        <code>{visibleCommand(item.command)}</code>
      </div>
      {item.error && <div className="error-text">{item.error}</div>}
      {item.output && (
        <details open={bad}>
          <summary className="muted">{t("session.setup.output")}</summary>
          <pre className="setup-output">{item.output}</pre>
        </details>
      )}
      {follows && <div className="muted">{follows}</div>}
    </div>
  );
}

// TodoList is the agent's latest to-do list (HRN-017), from the built-in
// harness or any external agent's plan. It folds to one line once the turn
// is over. A finished list shows only during the turn that finished it.
export function TodoList({ entries, running, thisTurn }: { entries: { content: string; status: string }[]; running: boolean; thisTurn: boolean }) {
  const done = entries.filter((e) => e.status === "completed").length;
  const current = entries.find((e) => e.status === "in_progress");
  if (done === entries.length && (!running || !thisTurn)) return null;
  return (
    <details className="todo-list" open={running}>
      <summary>
        {t("session.todo", { done, total: entries.length })}
        {current ? ` · ${current.content}` : ""}
      </summary>
      <ul>
        {entries.map((e, i) => (
          <li key={i} className={`todo-${e.status}`}>
            <span aria-hidden="true">{e.status === "completed" ? "✓" : e.status === "in_progress" ? "•" : "○"}</span> {e.content}
          </li>
        ))}
      </ul>
    </details>
  );
}
