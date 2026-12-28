import { useCallback, useSyncExternalStore } from "react";
import { keep, keptOf, subscribeKept, type Change } from "./kept.ts";

// useKept is useState for what belongs to a session and not to the view that shows it
// (kept.ts): it is there when the view is opened again, and a change made once the view is
// gone reaches the next one. empty is what it starts with, the same object at every render.
export function useKept<T>(sid: string, name: string, empty: T): [T, (next: Change<T>) => void] {
  const value = useSyncExternalStore(subscribeKept, () => keptOf(sid, name, empty));
  const change = useCallback((next: Change<T>) => keep(sid, name, empty, next), [sid, name, empty]);
  return [value, change];
}
