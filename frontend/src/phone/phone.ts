// What the phone app (GUI-052) works out without the network. Pure, so node --test
// covers it.
import type { Language } from "../i18n.ts";
import { visibleText } from "../a11y.ts";
import { commandSaysAll, proposedEdit } from "../attentionview.ts";
import { lineDiff, type Item } from "../transcript.ts";
import type { PhoneRequest } from "./api.ts";

// A request as the phone summary sends it.
export interface PhoneOption {
  optionId: string;
  name: string;
  kind: string;
}

// onceOptions are the answers the phone may give: allow or deny once. Anything
// else, as "always" or a plan's mode, is answered on the computer.
export function onceOptions(options: readonly PhoneOption[] | null | undefined): { allow?: PhoneOption; deny?: PhoneOption } {
  const list = options ?? [];
  return { allow: list.find((o) => o.kind === "allow_once"), deny: list.find((o) => o.kind === "reject_once") };
}

// requestOf is the request a call in the conversation waits for, as the summary would
// send it, or null: all that the card shows of one there, it shows here (GUI-052).
export function requestOf(item: Extract<Item, { kind: "tool" }>): PhoneRequest | null {
  const p = item.permission;
  if (!p || p.decided) return null;
  const diff = item.content.find((c) => c.type === "diff");
  return {
    requestId: p.requestId,
    sessionId: "",
    toolCallId: item.toolCallId,
    tool: item.tool,
    kind: p.kind ?? item.toolKind,
    title: item.title,
    command: p.command,
    paths: p.paths,
    input: item.input,
    change: diff && { oldText: diff.oldText ?? "", newText: diff.newText ?? "" },
    detail: p.detail,
    subagent: p.asker,
    hookFailed: p.hookFailed,
    leavesSandbox: p.leavesSandbox,
    options: p.options,
    // As the engine says it of the summary's: a form, a plan.
    onLaptop: !!p.form || (p.kind ?? item.toolKind) === "switch_mode",
  };
}

// asks is what "Allow once" would allow beyond a request's title, command and paths: an
// edit's change, line by line, and any other call's arguments as they are. Allowing from
// the phone without them allowed what nobody had been shown (review of 2026-12-23). An
// edit's change leaves out the rest of its input, such as replace_all, so that is there
// too.
export function asks(req: PhoneRequest): { change?: { sign: string; text: string }[]; input?: string } {
  if (commandSaysAll(req)) return {};
  const edit = proposedEdit(req.kind, req.input) ?? req.change;
  // An agent may give its call's input as any JSON, a plain text among it.
  const given = !!req.input && (typeof req.input !== "object" || Object.keys(req.input).length > 0);
  return {
    change: edit && lineDiff(edit.oldText, edit.newText).map((l) => ({ sign: l.sign, text: visibleText(l.text) })),
    input: given ? visibleText(JSON.stringify(req.input, null, 2)) : undefined,
  };
}

// pairCode reads the code a pairing link carries after #pair=.
export function pairCode(hash: string): string {
  const m = /(?:^#|&)pair=([A-Za-z0-9-]+)/.exec(hash);
  return m ? m[1] : "";
}

// What the computer says of a phone that sent its code: the user's answer, or that the code
// ran out without one.
export type PairAnswer = "waiting" | "allowed" | "refused" | "expired";

// untilAnswered asks for that every second until it is no longer "waiting". A try that fails,
// as while the phone changes networks, is made again as long as the code is good, for left
// seconds from now. onTry hears how each try went: the failure, or null.
export async function untilAnswered(ask: () => Promise<PairAnswer>, left: number, onTry: (failed: Error | null) => void): Promise<Exclude<PairAnswer, "waiting">> {
  const over = Date.now() + left * 1000;
  for (;;) {
    try {
      const answer = await ask();
      onTry(null);
      if (answer !== "waiting") return answer;
    } catch (err) {
      if (Date.now() >= over) return "expired";
      onTry(err as Error);
    }
    await new Promise((next) => setTimeout(next, 1000));
  }
}

// retryAfter reads the seconds the server asks the phone to wait after wrong pairing
// codes (SEC-020), at least one.
export function retryAfter(header: string | null): number {
  const n = Math.ceil(Number(header));
  return Number.isFinite(n) && n >= 1 ? n : 1;
}

// deviceName is a first name for this phone, from what the browser says it is.
export function deviceName(userAgent: string): string {
  if (/iPhone/.test(userAgent)) return "iPhone";
  if (/iPad/.test(userAgent)) return "iPad";
  if (/Android/.test(userAgent)) return "Android phone";
  return "Phone";
}

// pickLanguage is the first of the phone's languages the app speaks.
export function pickLanguage(preferred: readonly string[]): Language {
  for (const tag of preferred) {
    const lang = tag.toLowerCase().split(/[-_]/)[0];
    if (lang === "en" || lang === "de" || lang === "nl") return lang;
  }
  return "en";
}

// A server-sent message: its id and event name, and its data lines joined by newlines.
export interface SSEMessage {
  id: string;
  event: string;
  data: string;
}

// parseSSE reads the complete messages in what has come so far (rest, the unfinished
// end the last call left, plus chunk) and returns them with the new unfinished end.
// The phone reads its streams with fetch, so that its key goes as a header: the
// browser's EventSource cannot send one.
export function parseSSE(rest: string, chunk: string): { messages: SSEMessage[]; rest: string } {
  const text = (rest + chunk).replace(/\r\n?/g, "\n");
  const parts = text.split("\n\n");
  const unfinished = parts.pop() ?? "";
  const messages: SSEMessage[] = [];
  for (const part of parts) {
    let id = "";
    let event = "";
    const data: string[] = [];
    for (const line of part.split("\n")) {
      if (line === "" || line.startsWith(":")) continue;
      const i = line.indexOf(":");
      const field = i < 0 ? line : line.slice(0, i);
      const value = i < 0 ? "" : line.slice(i + 1).replace(/^ /, "");
      if (field === "id") id = value;
      else if (field === "event") event = value;
      else if (field === "data") data.push(value);
    }
    if (data.length > 0) messages.push({ id, event: event || "message", data: data.join("\n") });
  }
  return { messages, rest: unfinished };
}

// reconnectDelay is how long to wait, in milliseconds, before the nth try to take a
// dropped stream up again: half a second, doubling, up to 15 seconds.
export function reconnectDelay(attempt: number): number {
  return Math.min(500 * 2 ** attempt, 15000);
}

// A page as whileShown needs it: whether it is shown, and word when that changes.
export interface Shown {
  readonly visibilityState: DocumentVisibilityState;
  addEventListener(type: "visibilitychange", listener: () => void): void;
  removeEventListener(type: "visibilitychange", listener: () => void): void;
}

// whileShown keeps open what open opens only while the page is shown, closing it when
// the page is hidden, as when the phone locks or another app comes to the front, and
// opening it again when it is shown. The computer pushes nothing to a phone with a
// stream open, so a hidden page must hold none (issue 076). Returns how to stop.
export function whileShown(page: Shown, open: () => () => void): () => void {
  let close: (() => void) | null = null;
  const sync = () => {
    if (page.visibilityState === "hidden") {
      close?.();
      close = null;
    } else if (!close) close = open();
  };
  sync();
  page.addEventListener("visibilitychange", sync);
  return () => {
    page.removeEventListener("visibilitychange", sync);
    close?.();
    close = null;
  };
}

// applicationServerKey reads the server's push key (base64url) as the bytes a
// browser's subscribe call takes.
export function applicationServerKey(b64: string): Uint8Array<ArrayBuffer> {
  const padded = b64.replace(/-/g, "+").replace(/_/g, "/") + "=".repeat((4 - (b64.length % 4)) % 4);
  const raw = atob(padded);
  return Uint8Array.from(raw, (c) => c.charCodeAt(0));
}

// pushBody is what the phone posts of a subscription: the endpoint and its two keys,
// nothing else the browser adds.
export function pushBody(sub: { toJSON(): { endpoint?: string; keys?: Record<string, string> } }): { endpoint: string; keys: { p256dh: string; auth: string } } {
  const j = sub.toJSON();
  if (!j.endpoint || !j.keys?.p256dh || !j.keys?.auth) throw new Error("the browser's subscription is incomplete");
  return { endpoint: j.endpoint, keys: { p256dh: j.keys.p256dh, auth: j.keys.auth } };
}

// pushSupported says whether this browser can take Web Push at all. On an iPhone that
// is only the app added to the home screen (iOS 16.4 and later).
export function pushSupported(env: { serviceWorker?: unknown; PushManager?: unknown; Notification?: unknown }): boolean {
  return !!env.serviceWorker && !!env.PushManager && !!env.Notification;
}

// sessionFromHash reads the session a notification's link names after #session=. Only
// what a session ID looks like is accepted, as in the worker that makes the link.
export function sessionFromHash(hash: string): string {
  const m = /(?:^#|&)session=([A-Za-z0-9_-]{1,64})(?:&|$)/.exec(hash);
  return m ? m[1] : "";
}

// sessionHash is that end of the address for a session, "" for none.
export function sessionHash(id: string): string {
  return id && `#session=${id}`;
}

// toolCommand is the command a tool call ran, from its input, for the line a tapped tool
// call opens to (issue 057); nothing when the input names none.
export function toolCommand(input: unknown): string {
  const command = (input as { command?: unknown } | null)?.command;
  return typeof command === "string" ? command : "";
}

// pastedPictures picks the pictures out of what was pasted into the message box (issue
// 058): a screenshot copied on the phone arrives as a file of an image type, beside text
// that pastes as text.
export function pastedPictures<T extends { type: string }>(files: ArrayLike<T>): T[] {
  return Array.from(files).filter((f) => f.type.startsWith("image/"));
}
