import { forgetKept, keep, keptOf, type Change } from "./kept.ts";

// What is typed in a session's composer stays until it is sent or deleted (SES-023), kept
// for the session as what is attached to it is (kept.ts). The text also goes to the page's
// storage, for a restart, redacted by the engine as transcripts are: a key pasted into a
// draft must not reach the disk. Attachments stay in memory only: pictures are large, and
// files may be anything.

// The name the text is kept under for its session.
const TEXT = "text";
const PREFIX = "freeloop.draft.";
// Longer than this stays in memory only, so one huge paste cannot fill the storage.
const MAX_STORED = 64 * 1024;

type DraftStorage = Pick<Storage, "getItem" | "setItem" | "removeItem" | "key" | "length">;

let storage: DraftStorage | null = null;
function store(): DraftStorage | null {
  if (storage) return storage;
  try {
    return globalThis.localStorage ?? null;
  } catch {
    return null;
  }
}

// useDraftStorage replaces the page's storage, for tests.
export function useDraftStorage(s: DraftStorage | null) {
  storage = s;
}

// attempt does something with the page's storage, if there is one that takes it.
export const attempt = (act: (s: DraftStorage) => void) => {
  try {
    const s = store();
    if (s) act(s);
  } catch {
    // Only for a restart: it is still kept in memory.
  }
};

// draftOf returns what was being typed in a session.
export function draftOf(sid: string): string {
  const typed = keptOf<string | null>(sid, TEXT, null);
  if (typed !== null) return typed;
  try {
    return store()?.getItem(PREFIX + sid) ?? "";
  } catch {
    return "";
  }
}

// rememberDraft changes the text in memory. An empty one is deleted, from storage as well.
export function rememberDraft(sid: string, next: Change<string>) {
  keep(sid, TEXT, draftOf(sid), next);
  if (!draftOf(sid)) attempt((s) => s.removeItem(PREFIX + sid));
}

// startDraft puts text in a new session's composer: a fork's message, or a continued
// session's. Kept as the session's draft from then on, so a draft cleared or changed
// stays as it was left when the session is opened again.
export function startDraft(sid: string, text: string) {
  rememberDraft(sid, text);
}

// storeDraft writes the text for a restart, if it is still the text once redacted.
export async function storeDraft(sid: string, text: string, redact: (s: string) => Promise<string>) {
  if (!text || text.length > MAX_STORED) {
    if (text) attempt((s) => s.removeItem(PREFIX + sid));
    return;
  }
  let safe: string;
  try {
    safe = await redact(text);
  } catch {
    return; // Not redacted means not written.
  }
  if (draftOf(sid) === text) attempt((s) => s.setItem(PREFIX + sid, safe));
}

// forgetDraft is for a session deleted: whatever was kept for it goes.
export function forgetDraft(sid: string) {
  attempt((s) => s.removeItem(PREFIX + sid));
  forgetKept(sid);
}

// unsentText is what stays in the box once the engine took a message: what was typed
// after the text sent. Text changed inside what was sent stays whole: nothing typed is
// thrown away unasked.
export function unsentText(now: string, sent: string): string {
  const head = sent.trim();
  const rest = now.trimStart();
  return rest.startsWith(head) ? rest.slice(head.length).trimStart() : now;
}

// commandWord is the /name at the start of the box, with any space before it; "" for none.
export function commandWord(draft: string): string {
  return /^\s*\/\S*/.exec(draft)?.[0] ?? "";
}

// boxChange is what choosing a command, a workflow's stage or a rewind does to the box:
// the text to put in it, and whether to ask first, or null to leave it. text is what it
// brings: a command's "/name ", a rewound message, "" for none (a mode, an MCP prompt).
// Chosen as its name is typed, it takes the name's place and what follows stays. Chosen
// anywhere else, what is typed is the user's: text goes into an empty box at once, and in
// place of a draft once the user agrees (issue 118).
export function boxChange(draft: string, text: string, typedInBox: boolean): { put: string; ask?: true } | null {
  if (typedInBox) return { put: text + draft.slice(commandWord(draft).length).trimStart() };
  if (!text || draft.trim() === text.trim()) return null;
  return draft.trim() ? { put: text, ask: true } : { put: text };
}

// unsentOf is what was attached since a message was sent.
export function unsentOf<T>(now: readonly T[], sent: readonly T[]): T[] {
  return now.filter((x) => !sent.includes(x));
}

// forgetSent clears what a message took once the engine has it, and only that. Taking a
// first message can take long, while an agent starts or downloads; what is typed or
// attached meanwhile stays, in memory and in storage. The extras are the lists of what
// the message carried, by the name they are kept under; lists not named stay as they are.
export function forgetSent(sid: string, sent: { text: string; extras?: Record<string, readonly unknown[]> }, redact: (s: string) => Promise<string>) {
  rememberDraft(sid, (now) => unsentText(now, sent.text));
  const text = draftOf(sid);
  if (text) void storeDraft(sid, text, redact);
  for (const [name, list] of Object.entries(sent.extras ?? {})) keep<readonly unknown[]>(sid, name, [], (now) => unsentOf(now, list));
}

// pruneDrafts removes what is stored for sessions that no longer exist.
export function pruneDrafts(exists: (sid: string) => boolean) {
  attempt((s) => {
    const gone: string[] = [];
    for (let i = 0; i < s.length; i++) {
      const key = s.key(i);
      if (key?.startsWith(PREFIX) && !exists(key.slice(PREFIX.length))) gone.push(key);
    }
    gone.forEach((key) => s.removeItem(key));
  });
}
