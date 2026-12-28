// What goes with the next message besides its text (SES-015, SES-019, MCP-007): pictures,
// text files, files the engine copied into the project and MCP resources, kept for each
// session until sent, and their chips over the message box. Taken out of SessionView.tsx,
// which sends them with the text.
import { Events } from "@wailsio/runtime";
import { useEffect, useEffectEvent, useState } from "react";
import { EngineService, FILES_DROPPED_EVENT_NAME, type ResourceRef } from "./api.ts";
import { prepareImage, type PreparedImage } from "./imageprep.ts";
import { windowSession } from "./windows.ts";
import { addCopied, addText, droppedHere, fileSize, isPicture, type CopiedFile, type Dropped, type TextFile } from "./attach.ts";
import { keptOf } from "./kept.ts";
import { useKept } from "./useKept.ts";
import { MAX_IMAGES, room } from "./images.ts";
import { CloseIcon } from "./icons.tsx";
import { t } from "./i18n.ts";

export type KeptPicture = PreparedImage & { id: number };
// The lists a message takes along, by the names they are kept under for their session.
export type ComposerExtras = { attached: ResourceRef[]; pictures: KeptPicture[]; textFiles: TextFile[]; copied: CopiedFile[] };

let pictureCount = 0;
const NONE: never[] = [];

export function useAttachments(sessionId: string, onError: (err: unknown) => void) {
  // Kept for the session, so a file still being read when it is left is there afterwards.
  const [attached, setAttached] = useKept<ResourceRef[]>(sessionId, "attached", NONE);
  // Pictures for the next message (SES-015), already scaled down.
  const [pictures, setPictures] = useKept<KeptPicture[]>(sessionId, "pictures", NONE);
  // What is attached now, for what ends long after the view was drawn.
  const now = <K extends keyof ComposerExtras>(name: K): ComposerExtras[K] => keptOf<ComposerExtras[K]>(sessionId, name, NONE);
  const [dragging, setDragging] = useState(false);
  const addPictures = (files: File[]) => {
    const take = files.filter((f) => f.type.startsWith("image/")).slice(0, room(now("pictures").length, files.length));
    if (files.some((f) => f.type.startsWith("image/")) && take.length === 0) onError(new Error(t("attach.tooManyPictures", { max: MAX_IMAGES })));
    for (const f of take) {
      prepareImage(f)
        .then((p) => setPictures((list) => (list.length >= MAX_IMAGES ? (URL.revokeObjectURL(p.url), list) : [...list, { ...p, id: ++pictureCount }])))
        .catch(onError);
    }
  };
  const dropPicture = (id: number) =>
    setPictures((list) => {
      list.filter((p) => p.id === id).forEach((p) => URL.revokeObjectURL(p.url));
      return list.filter((p) => p.id !== id);
    });
  // Text files for the next message (SES-019), and files the engine copied into the
  // project, which go as their paths.
  const [textFiles, setTextFiles] = useKept<TextFile[]>(sessionId, "textFiles", NONE);
  const [copied, setCopied] = useKept<CopiedFile[]>(sessionId, "copied", NONE);
  const addFiles = (files: File[]) => {
    addPictures(files.filter((f) => isPicture(f.type)));
    for (const f of files.filter((f) => !isPicture(f.type))) {
      f.arrayBuffer()
        .then((b) => {
          const bytes = new Uint8Array(b);
          setTextFiles((list) => {
            const r = addText(list, f.name, bytes, now("copied").length);
            if (r.error) onError(new Error(r.error));
            return r.list;
          });
        })
        .catch(onError);
    }
  };
  // Files by their paths, dropped on the pane or chosen with Attach: the engine says
  // what each is, and copies one too large or not text into the project.
  const [copying, setCopying] = useKept(sessionId, "copying", 0);
  const attachPaths = (paths: string[]) => {
    if (paths.length === 0) return;
    setCopying((n) => n + paths.length);
    EngineService.AttachFiles(sessionId, paths)
      .then((list) => {
        for (const a of list ?? []) {
          if (a.error) onError(new Error(a.error));
          else if (a.kind === "picture") {
            const bytes = Uint8Array.from(atob(a.data), (c) => c.charCodeAt(0));
            addPictures([new File([bytes], a.name, { type: a.type })]);
          } else if (a.kind === "text") {
            const bytes = new TextEncoder().encode(a.text);
            setTextFiles((list) => {
              const r = addText(list, a.name, bytes, now("copied").length);
              if (r.error) onError(new Error(r.error));
              return r.list;
            });
          } else if (a.kind === "copied") {
            setCopied((list) => {
              const r = addCopied(list, now("textFiles"), { name: a.name, path: a.path, bytes: a.bytes });
              if (r.error) onError(new Error(r.error));
              return r.list;
            });
          }
        }
      })
      .catch(onError)
      .finally(() => setCopying((n) => Math.max(0, n - paths.length)));
  };
  // Only the main window takes drops by their paths; a session's own window has the
  // page's, and leaves the event, sent to every window, to the main one.
  const takeDrop = useEffectEvent((d: Dropped) => !windowSession(window.location.search) && droppedHere(d, sessionId) && attachPaths(d.files ?? []));
  useEffect(() => Events.On(FILES_DROPPED_EVENT_NAME, ({ data }) => takeDrop(data as Dropped)), []);
  const chooseFiles = () =>
    EngineService.ChooseAttachments()
      .then((paths) => attachPaths(paths ?? []))
      .catch(onError);
  return { attached, setAttached, pictures, dragging, setDragging, textFiles, setTextFiles, copied, setCopied, addFiles, copying, chooseFiles, dropPicture };
}

type Attachments = ReturnType<typeof useAttachments>;

// AttachmentChips shows what goes with the next message, each with a button to remove it.
export function AttachmentChips({
  pictures,
  dropPicture,
  textFiles,
  setTextFiles,
  copied,
  setCopied,
  copying,
  attached,
  setAttached,
}: Pick<Attachments, "pictures" | "dropPicture" | "textFiles" | "setTextFiles" | "copied" | "setCopied" | "copying" | "attached" | "setAttached">) {
  return (
    <>
    {pictures.length > 0 && (
      <ul className="picture-strip" aria-label={t("composer.pictures")}>
        {pictures.map((p, i) => (
          <li key={p.id}>
            <img src={p.url} alt={t("composer.picture", { n: i + 1 })} />
            <button className="picture-remove" aria-label={t("composer.removePicture", { n: i + 1 })} title={t("common.remove")} onClick={() => dropPicture(p.id)}>
              <CloseIcon />
            </button>
          </li>
        ))}
      </ul>
    )}
    {textFiles.length > 0 && (
      <ul className="attachments" aria-label={t("composer.files")}>
        {textFiles.map((f) => (
          <li key={f.name} className="chip" title={t("composer.fileSize", { count: f.text.length })}>
            {f.name}
            <button className="link" aria-label={t("composer.remove", { name: f.name })} onClick={() => setTextFiles((list) => list.filter((x) => x !== f))} title={t("common.remove")}>
              <CloseIcon />
            </button>
          </li>
        ))}
      </ul>
    )}
    {copied.length > 0 && (
      <ul className="attachments" aria-label={t("composer.copied")}>
        {copied.map((f) => (
          <li key={f.path} className="chip" title={t("composer.copiedTip", { size: fileSize(f.bytes), path: f.path })}>
            {f.name}
            <button className="link" aria-label={t("composer.remove", { name: f.name })} onClick={() => setCopied((list) => list.filter((x) => x !== f))} title={t("common.remove")}>
              <CloseIcon />
            </button>
          </li>
        ))}
      </ul>
    )}
    {copying > 0 && (
      <p className="muted attach-copying" role="status">
        {t("composer.copying", { count: copying })}
      </p>
    )}
    {attached.length > 0 && (
      <ul className="attachments" aria-label={t("composer.attached")}>
        {attached.map((a) => (
          <li key={`${a.server} ${a.uri}`} className="chip" title={a.uri}>
            {a.server}: {a.name || a.uri}
            <button className="link" aria-label={t("composer.remove", { name: a.name || a.uri })} onClick={() => setAttached(attached.filter((x) => x !== a))} title={t("common.remove")}>
              <CloseIcon />
            </button>
          </li>
        ))}
      </ul>
    )}
    </>
  );
}
