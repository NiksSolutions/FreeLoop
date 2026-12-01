import { IMAGE_TYPES } from "./images.ts";
import { locale, t } from "./i18n.ts";

// Files attached to a message from anywhere on the Mac (SES-019). A picture goes
// to the model as a picture and text goes in the message, within the limits of the
// engine's other attachments. A file dropped on a session or chosen with Attach comes
// by its path, and the engine copies one too large or not text into the project, where
// the agent reads it (engine/attach.go); one pasted has no path, so it says what to do.

export const MAX_FILES = 20;
export const MAX_FILE_BYTES = 256 << 10;
export const MAX_FILES_TOTAL = 1 << 20;

export function isPicture(type: string): boolean {
  return IMAGE_TYPES.includes(type);
}

// textOf returns a file's bytes as text, or null when they are not text.
export function textOf(bytes: Uint8Array): string | null {
  if (bytes.includes(0)) return null;
  try {
    return new TextDecoder("utf-8", { fatal: true }).decode(bytes);
  } catch {
    return null;
  }
}

export interface TextFile {
  name: string;
  text: string;
}

// addText adds a file to those already attached, beside others copied, or says why
// it cannot be.
export function addText(list: TextFile[], name: string, bytes: Uint8Array, others = 0): { list: TextFile[]; error?: string } {
  if (bytes.length > MAX_FILE_BYTES) return { list, error: t("attach.tooLarge", { name }) };
  const text = textOf(bytes);
  if (text === null) return { list, error: t("attach.notText", { name }) };
  if (list.length + others >= MAX_FILES) return { list, error: t("attach.tooMany", { max: MAX_FILES }) };
  if (list.reduce((n, f) => n + f.text.length, 0) + text.length > MAX_FILES_TOTAL) return { list, error: t("attach.overLimit", { name }) };
  return { list: [...list.filter((f) => f.name !== name), { name, text }] };
}

// CopiedFile is a file the engine copied into the session's folder, which goes with
// the message as its path.
export interface CopiedFile {
  name: string;
  path: string;
  bytes: number;
}

// addCopied adds a copy to those for the next message, once, within the files a
// message takes with its text files.
export function addCopied(list: CopiedFile[], texts: TextFile[], f: CopiedFile): { list: CopiedFile[]; error?: string } {
  if (list.some((c) => c.path === f.path)) return { list };
  if (list.length + texts.length >= MAX_FILES) return { list, error: t("attach.tooMany", { max: MAX_FILES }) };
  return { list: [...list, f] };
}

// fileSize is a size in kilobytes, or megabytes with one decimal, as the language writes it.
export function fileSize(bytes: number): string {
  const mb = bytes >= 1 << 20;
  const n = mb ? bytes / (1 << 20) : Math.max(1, Math.round(bytes / 1024));
  return new Intl.NumberFormat(locale(), { style: "unit", unit: mb ? "megabyte" : "kilobyte", unitDisplay: "short", maximumFractionDigits: mb ? 1 : 0 }).format(n);
}

// Dropped is a drop's paths as cmd/freeloop sends them (DroppedFiles).
export interface Dropped {
  files: string[] | null;
  target: string;
  sessionId: string;
}

// droppedHere reports a drop of files on the pane of the session sid.
export function droppedHere(d: Dropped | null | undefined, sid: string): boolean {
  return !!d && d.target === "session" && d.sessionId === sid && (d.files?.length ?? 0) > 0;
}

// pathsComeNatively reports a window where a drop's paths reach the app as well as its
// files the page: on Windows WebView2 gives both, and the app attaches them by path, so
// the page leaves them. On a Mac and Linux the app takes a drop of files from the
// desktop before the page sees it.
export function pathsComeNatively(w: unknown = globalThis): boolean {
  const g = w as { chrome?: { webview?: { postMessageWithAdditionalObjects?: unknown } }; _wails?: { flags?: { enableFileDrop?: boolean } } };
  return typeof g.chrome?.webview?.postMessageWithAdditionalObjects === "function" && g._wails?.flags?.enableFileDrop !== false;
}
