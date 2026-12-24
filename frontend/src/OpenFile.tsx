import { useEffect, useEffectEvent, useLayoutEffect, useRef, useState, type KeyboardEvent } from "react";
import { EngineService, type FileView } from "./api.ts";
import { ask } from "./ask.ts";
import { boxText, editOf, keepEdit, storeEdit, typed, type DocEdit } from "./docEdits.ts";
import { Markdown } from "./Markdown.tsx";
import { isMarkdownFile, isPdfFile } from "./paths.ts";
import PdfView from "./PdfView.tsx";
import { PathEnds } from "./PathText.tsx";
import { ariaKeys, chord, primaryOnly } from "./platform.ts";
import { t } from "./i18n.ts";
import { BackIcon } from "./icons.tsx";

// OpenFile is the file chosen in the Files tab (GUI-013): Markdown formatted, or in a box
// to edit it (GUI-057); a PDF in WebKit's view; anything else as its text. What is typed is
// saved only when the user says so, and kept until then wherever they go (docEdits.ts). A
// file that changed on disk meanwhile, by the agent as a rule, is never written over unasked.

interface Props {
  sessionId: string;
  // The file as it was read when it was chosen.
  first: FileView;
  // Changes when the agent or git may have changed files.
  gitKey: string;
  onBack: () => void;
  // Whether the file has something not saved.
  onUnsaved: (path: string, unsaved: boolean) => void;
  onError: (err: unknown) => void;
}

export default function OpenFile({ sessionId, first, gitKey, onBack, onUnsaved, onError }: Props) {
  const path = first.path;
  const [file, setFile] = useState(first);
  const [edit, setEdit] = useState(() => editOf(sessionId, path));
  // Markdown opens formatted, whatever the last file was set to, unless it was left half edited.
  const [source, setSource] = useState(edit !== null);
  const [saving, setSaving] = useState(false);
  const [said, setSaid] = useState("");
  const markdown = isMarkdownFile(path) && !file.binary;
  const editable = markdown && (file.readOnly === "" || edit !== null);
  const changed = edit !== null && edit.base !== file.version;

  const change = (next: DocEdit | null) => {
    keepEdit(sessionId, path, next);
    setEdit(next);
    onUnsaved(path, next !== null);
  };
  // take shows the file as it now is on disk.
  const take = (now: FileView) => {
    setFile((old) => (old.version === now.version && old.readOnly === now.readOnly ? old : now));
    const mine = editOf(sessionId, path);
    if (mine && mine.text === boxText(now.text)) change(null);
  };

  // The file is read again when the agent or git may have changed it, and when the user
  // comes back to the window, perhaps from their editor. The last one asked for counts.
  const asked = useRef(0);
  const read = () => {
    if (isPdfFile(path) || file.binary) return;
    const n = ++asked.current;
    EngineService.ViewFile(sessionId, path)
      .then((now) => n === asked.current && take(now))
      .catch(() => {}); // Deleted, say: what was read stays on screen.
  };
  const readAgain = useEffectEvent(read);
  const seen = useRef(gitKey);
  useEffect(() => {
    if (seen.current === gitKey) return;
    seen.current = gitKey;
    readAgain();
  }, [gitKey]);
  useEffect(() => {
    const back = () => readAgain();
    window.addEventListener("focus", back);
    return () => window.removeEventListener("focus", back);
  }, []);

  useEffect(() => {
    if (!edit) return;
    const later = setTimeout(() => storeEdit(sessionId, path, EngineService.RedactText), 600);
    return () => clearTimeout(later);
  }, [sessionId, path, edit]);
  // Leaving before the pause is over still writes it.
  useEffect(() => () => void storeEdit(sessionId, path, EngineService.RedactText), [sessionId, path]);

  // Between formatted and the box the user stays about where they were in the file.
  const view = useRef<HTMLDivElement>(null);
  const box = useRef<HTMLTextAreaElement>(null);
  const place = useRef<number | null>(null);
  const show = (src: boolean) => {
    if (src === source) return;
    const el = box.current ?? view.current;
    place.current = el ? el.scrollTop / Math.max(1, el.scrollHeight - el.clientHeight) : 0;
    setSource(src);
    setSaid("");
    if (src && !edit) read();
  };
  useLayoutEffect(() => {
    const el = box.current ?? view.current;
    if (el && place.current !== null) el.scrollTop = place.current * (el.scrollHeight - el.clientHeight);
    place.current = null;
  }, [source]);

  // save writes the text over the version it was written from, or, when the user says so,
  // over the one there now.
  const save = (over = false) => {
    if (!edit || saving || (changed && !over)) return;
    const sent = edit.text;
    setSaving(true);
    asked.current++;
    EngineService.SaveFile(sessionId, path, over ? file.version : edit.base, sent)
      .then((r) => {
        asked.current++;
        setFile(r.file);
        if (r.changed) return; // Now it shows as changed, and the user decides.
        // What was typed while it was being written is still to be saved.
        const now = editOf(sessionId, path);
        change(now && now.text !== sent ? { base: r.file.version, text: now.text } : null);
        setSaid(t("files.saved"));
        if (document.activeElement === document.body || view.current?.contains(document.activeElement)) box.current?.focus({ preventScroll: true });
      })
      .catch(onError)
      .finally(() => setSaving(false));
  };
  const discard = async () => {
    if (!(await ask(t("files.discardQuestion", { path })))) return;
    change(null);
    read();
  };
  const onKeyDown = (e: KeyboardEvent) => {
    if (!editable || e.key.toLowerCase() !== "s" || !primaryOnly(e)) return;
    e.preventDefault();
    e.stopPropagation();
    save();
  };

  const editing = editable && source;
  return (
    <div className="file-view" ref={view} onKeyDown={onKeyDown}>
      {/* The file's name and what can be done with it stay in sight while it scrolls. */}
      <div className="file-view-head">
        <button type="button" className="file-back" onClick={onBack} aria-label={t("files.back")} title={t("files.back")}>
          <BackIcon />
        </button>
        <PathEnds path={path} />
        {edit && <span className="file-unsaved-note">{t("files.unsaved")}</span>}
        {markdown && (
          <div className="file-view-switch" role="group" aria-label={t("files.show")}>
            <button type="button" aria-pressed={!source} onClick={() => show(false)}>
              {t("files.formatted")}
            </button>
            <button type="button" aria-pressed={source} onClick={() => show(true)}>
              {editable ? t("files.edit") : t("files.source")}
            </button>
          </div>
        )}
        {(editing || edit) && (
          <button type="button" className="primary file-save" disabled={!edit || saving || changed} title={chord("S")} aria-keyshortcuts={ariaKeys("Meta+S")} onClick={() => save()}>
            {t("files.save")}
          </button>
        )}
        {edit ? (
          <button type="button" className="link" disabled={saving} onClick={discard}>
            {t("files.discard")}
          </button>
        ) : isPdfFile(path) ? (
          <button type="button" className="link" onClick={() => EngineService.OpenPDF(sessionId, path).catch(onError)}>
            {t("files.openPreview")}
          </button>
        ) : (
          <button type="button" className="link" onClick={() => EngineService.OpenFile(sessionId, path).catch(onError)}>
            {t("files.openEditor")}
          </button>
        )}
        <span className="sr-only" role="status">
          {said}
        </span>
      </div>
      {changed && (
        <div className="banner warn file-changed" role="alert">
          <span>{t("files.changedMeanwhile")}</span>
          <button type="button" disabled={saving} onClick={() => change(null)}>
            {t("files.takeTheirs")}
          </button>
          <button type="button" disabled={saving} onClick={() => save(true)}>
            {t("files.keepMine")}
          </button>
        </div>
      )}
      {isPdfFile(path) ? (
        <PdfView sessionId={sessionId} path={path} />
      ) : file.binary ? (
        <p className="muted">{t("files.binary", { size: file.size })}</p>
      ) : editing ? (
        <textarea
          ref={box}
          className="file-edit"
          aria-label={t("files.editing", { path })}
          value={edit?.text ?? boxText(file.text)}
          onChange={(e) => {
            setSaid("");
            change(typed(file, edit, e.target.value));
          }}
        />
      ) : markdown && !source ? (
        <div className="file-markdown">
          <Markdown text={edit?.text ?? file.text} />
        </div>
      ) : (
        <>
          {markdown && file.readOnly === "place" && <p className="muted">{t("files.readOnly.place")}</p>}
          {markdown && file.readOnly === "text" && <p className="muted">{t("files.readOnly.text")}</p>}
          <pre className="file-text">
            {file.text.replace(/\n$/, "").split("\n").map((line, i) => (
              <div key={i}>
                <span className="file-line" aria-hidden="true">
                  {i + 1}
                </span>
                {line}
              </div>
            ))}
          </pre>
        </>
      )}
      {file.truncated && !isPdfFile(path) && <p className="muted">{markdown ? t("files.truncatedMarkdown") : t("files.truncated")}</p>}
    </div>
  );
}
