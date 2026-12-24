import { attempt } from "./drafts.ts";

// What the user changed in a Markdown file of the Files tab and has not saved (GUI-057).
// Like a message's draft (SES-023) it outlives the view: another file, tab or session
// takes the view away, not the text. It also goes to the page's storage, for a restart,
// but only whole: a text the engine would redact stays in memory, since saving a redacted
// one would write the redaction into the file.

export interface DocEdit {
  // The version of the file the text was written from (FileView.version).
  base: string;
  text: string;
}

const PREFIX = "freeloop.edit.";
// Longer than this stays in memory only: the storage is a few megabytes for everything.
const MAX_STORED = 256 * 1024;

// By session and path. null is none, whatever the storage still says.
const edits = new Map<string, DocEdit | null>();
const keyOf = (sid: string, path: string) => `${sid}/${path}`;

const drop = (key: string) => attempt((s) => s.removeItem(PREFIX + key));

function stored(key: string): DocEdit | null {
  let found: DocEdit | null = null;
  attempt((s) => {
    const e = JSON.parse(s.getItem(PREFIX + key) ?? "null");
    if (typeof e?.base === "string" && typeof e.text === "string") found = { base: e.base, text: e.text };
  });
  return found;
}

export function editOf(sid: string, path: string): DocEdit | null {
  const key = keyOf(sid, path);
  const kept = edits.get(key);
  return kept === undefined ? stored(key) : kept;
}

// keepEdit keeps what is not saved of a file; null once it is saved or discarded.
export function keepEdit(sid: string, path: string, edit: DocEdit | null) {
  edits.set(keyOf(sid, path), edit);
  if (!edit) drop(keyOf(sid, path));
}

// storeEdit writes a file's edit for a restart.
export async function storeEdit(sid: string, path: string, redact: (s: string) => Promise<string>) {
  const key = keyOf(sid, path);
  const edit = edits.get(key);
  if (!edit) return;
  let whole = false;
  try {
    whole = edit.text.length <= MAX_STORED && (await redact(edit.text)) === edit.text;
  } catch {
    // Not checked means not written.
  }
  if (edits.get(key) !== edit) return;
  // The older text goes first: were there no room for this one, it would come back.
  drop(key);
  if (whole) attempt((s) => s.setItem(PREFIX + key, JSON.stringify(edit)));
}

function storedKeys(): string[] {
  const keys: string[] = [];
  attempt((s) => {
    for (let i = 0; i < s.length; i++) {
      const key = s.key(i);
      if (key?.startsWith(PREFIX)) keys.push(key.slice(PREFIX.length));
    }
  });
  return keys;
}

// unsavedFiles lists a session's files with something not saved.
export function unsavedFiles(sid: string): string[] {
  const keys = new Set([...edits.keys(), ...storedKeys()]);
  return [...keys]
    .filter((key) => key.startsWith(sid + "/") && (edits.get(key) !== undefined ? edits.get(key) !== null : stored(key) !== null))
    .map((key) => key.slice(sid.length + 1))
    .sort();
}

// pruneEdits forgets what belongs to sessions that no longer exist.
export function pruneEdits(exists: (sid: string) => boolean) {
  for (const key of new Set([...edits.keys(), ...storedKeys()])) {
    if (exists(key.slice(0, key.indexOf("/")))) continue;
    edits.delete(key);
    drop(key);
  }
}

// boxText is a file's text as a text box holds it, every line ended by \n. The engine
// gives a file its own line endings back when it saves.
export function boxText(text: string): string {
  return text.replace(/\r\n/g, "\n");
}

// typed is the edit after the box's text became text: none when it says what the file does.
export function typed(file: { text: string; version: string }, edit: DocEdit | null, text: string): DocEdit | null {
  return text === boxText(file.text) ? null : { base: edit?.base ?? file.version, text };
}
