// What is typed in a session's composer stays until it is sent or deleted (SES-023). A
// view that goes away, for Settings say, takes its state with it, so the text and what is
// attached are kept here. The text also goes to the page's storage, for a restart, redacted
// by the engine as transcripts are: a key pasted into a draft must not reach the disk.
// Attachments stay in memory only: pictures are large, and files may be anything.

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

const texts = new Map<string, string>();
const extras = new Map<string, unknown>();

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
  const kept = texts.get(sid);
  if (kept !== undefined) return kept;
  try {
    return store()?.getItem(PREFIX + sid) ?? "";
  } catch {
    return "";
  }
}

// rememberDraft keeps the text in memory. An empty one is deleted, from storage as well.
export function rememberDraft(sid: string, text: string) {
  if (text) {
    texts.set(sid, text);
    return;
  }
  texts.set(sid, "");
  attempt((s) => s.removeItem(PREFIX + sid));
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
  if (texts.get(sid) === text) attempt((s) => s.setItem(PREFIX + sid, safe));
}

export function extrasOf<T>(sid: string): T | undefined {
  return extras.get(sid) as T | undefined;
}

export function rememberExtras(sid: string, value: unknown) {
  extras.set(sid, value);
}

// forgetDraft is for a session deleted.
export function forgetDraft(sid: string) {
  rememberDraft(sid, "");
  extras.delete(sid);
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
  const text = unsentText(draftOf(sid), sent.text);
  rememberDraft(sid, text);
  if (text) void storeDraft(sid, text, redact);
  const kept = extras.get(sid);
  if (!sent.extras || !kept || typeof kept !== "object") return;
  const next: Record<string, unknown> = { ...kept };
  for (const [name, list] of Object.entries(sent.extras)) {
    const now = next[name];
    if (Array.isArray(now)) next[name] = unsentOf(now, list);
  }
  extras.set(sid, next);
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
