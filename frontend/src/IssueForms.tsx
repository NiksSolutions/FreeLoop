import type { FormEvent } from "react";
import { useState } from "react";
import type { NewIssue } from "./api.ts";
import { shortId } from "./board.ts";
import { t } from "./i18n.ts";

// The Board's forms: an issue's own fields, for a new one and for one being edited
// (GUI-016), and what is still wrong with one sent back after QA (WFL-016).

// IssueForm holds an issue's title, who does it, the issues it waits on and its text. It
// stays open with what was typed when saving fails, which the caller reports.
export function IssueForm({ initial, others, submit, onSubmit, onCancel }: { initial?: NewIssue; others: { id: string; title: string }[]; submit: string; onSubmit: (issue: NewIssue) => Promise<unknown>; onCancel: () => void }) {
  const [issue, setIssue] = useState<NewIssue>(initial ?? { title: "", type: "afk", blockedBy: [], body: "" });
  const [busy, setBusy] = useState(false);
  const blockedBy = issue.blockedBy ?? [];
  const save = (e: FormEvent) => {
    e.preventDefault();
    setBusy(true);
    onSubmit(issue)
      .catch(() => {})
      .finally(() => setBusy(false));
  };
  const waitsOn = (id: string, on: boolean) => setIssue({ ...issue, blockedBy: on ? [...blockedBy, id] : blockedBy.filter((x) => x !== id) });
  return (
    <form
      className="board-card board-add"
      onSubmit={save}
      onKeyDown={(e) => {
        if (e.key !== "Escape") return;
        // Closes the form alone, not the panel it may stand in.
        e.preventDefault();
        onCancel();
      }}
    >
      <input aria-label={t("board.add.title")} placeholder={t("board.add.title")} value={issue.title} onChange={(e) => setIssue({ ...issue, title: e.target.value })} required autoFocus />
      <select aria-label={t("board.add.type")} value={issue.type} onChange={(e) => setIssue({ ...issue, type: e.target.value })}>
        <option value="afk">{t("backlog.type.afk")}</option>
        <option value="human">{t("backlog.type.human")}</option>
      </select>
      {others.length > 0 && (
        <details>
          <summary>{t("board.add.waitsOn", { count: blockedBy.length })}</summary>
          {others.map((it) => (
            <label key={it.id} className="row">
              <input type="checkbox" checked={blockedBy.includes(it.id)} onChange={(e) => waitsOn(it.id, e.target.checked)} /> {shortId(it.id)} {it.title}
            </label>
          ))}
        </details>
      )}
      <textarea aria-label={t("board.add.body")} placeholder={t("board.add.body")} rows={initial ? 14 : 3} value={issue.body} onChange={(e) => setIssue({ ...issue, body: e.target.value })} />
      <div className="row">
        <button type="submit" className="primary" disabled={busy || !issue.title.trim()}>
          {submit}
        </button>
        <button type="button" onClick={onCancel}>
          {t("common.cancel")}
        </button>
      </div>
    </form>
  );
}

// SendBack is QA's other answer: a button, then a form for what is still wrong. What the
// user wrote before is there again when the run ended before the issue was done again.
export function SendBack({ title, before, onSend }: { title: string; before?: string; onSend: (note: string) => Promise<unknown> }) {
  const [open, setOpen] = useState(false);
  const [note, setNote] = useState(before ?? "");
  const [busy, setBusy] = useState(false);
  if (!open) {
    return (
      <button type="button" aria-label={t("sendBack.named", { title })} onClick={() => setOpen(true)}>
        {t("sendBack.open")}
      </button>
    );
  }
  const send = (e: FormEvent) => {
    e.preventDefault();
    setBusy(true);
    onSend(note)
      .then(() => setOpen(false))
      .catch(() => {})
      .finally(() => setBusy(false));
  };
  return (
    <form
      className="send-back"
      aria-label={t("sendBack.named", { title })}
      onSubmit={send}
      onKeyDown={(e) => {
        if (e.key !== "Escape") return;
        e.preventDefault();
        e.stopPropagation();
        setOpen(false);
      }}
    >
      <textarea aria-label={t("sendBack.note")} placeholder={t("sendBack.note")} rows={3} value={note} onChange={(e) => setNote(e.target.value)} autoFocus />
      <span className="muted">{t("sendBack.hint")}</span>
      <span className="row">
        <button type="submit" className="primary" disabled={busy || !note.trim()}>
          {t("sendBack.send")}
        </button>
        <button type="button" onClick={() => setOpen(false)}>
          {t("common.cancel")}
        </button>
      </span>
    </form>
  );
}
