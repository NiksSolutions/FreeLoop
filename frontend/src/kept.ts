// What the user put into a session's view and has not used yet: the text of a message and
// what goes with it, a commit message, comments on a plan (SES-023). It belongs to the
// session and not to the view, which goes whenever another session, a page or another tab
// of the panel is shown. What ends later, a message being taken or a file being read,
// changes it here too, so the next view finds it as it is and not as the last one left it.
// In memory only; drafts.ts writes a message's text for a restart.

// Change is a new value, or what makes it from the one kept now.
export type Change<T> = T | ((now: T) => T);

const kept = new Map<string, Map<string, unknown>>();
const views = new Set<() => void>();

// subscribeKept tells a view of every change, for useSyncExternalStore.
export function subscribeKept(view: () => void): () => void {
  views.add(view);
  return () => void views.delete(view);
}

const tell = () => views.forEach((view) => view());

// keptOf is what is kept for a session under a name, or empty when nothing is.
export function keptOf<T>(sid: string, name: string, empty: T): T {
  const own = kept.get(sid);
  return own?.has(name) ? (own.get(name) as T) : empty;
}

// keep changes it. A function gets what is kept now, not what a view last drew.
export function keep<T>(sid: string, name: string, empty: T, next: Change<T>) {
  const now = keptOf(sid, name, empty);
  const value = typeof next === "function" ? (next as (now: T) => T)(now) : next;
  if (Object.is(value, now)) return;
  if (!kept.has(sid)) kept.set(sid, new Map());
  kept.get(sid)!.set(name, value);
  tell();
}

// forgetKept is for a session deleted.
export function forgetKept(sid: string) {
  if (kept.delete(sid)) tell();
}
