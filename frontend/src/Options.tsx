import type { ReactNode } from "react";

// Options are a select's options, one per item: its id is the value, and it is shown by
// its name, or by what label makes of it.
export function Options<T extends { id: string; name?: ReactNode }>({ of, label = (x) => x.name }: { of: readonly T[]; label?: (x: T) => ReactNode }) {
  return of.map((x) => (
    <option key={x.id} value={x.id}>
      {label(x)}
    </option>
  ));
}
