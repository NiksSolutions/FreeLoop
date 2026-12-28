import { useState, type ReactNode } from "react";
import { t } from "./i18n.ts";

// A long table opens on its first rows, with a button for the rest: the usage page
// is read from the top, and a table of forty tools pushes what follows off screen.
// A table one row longer than the top is shown whole, as the button would take the row.
const TOP_ROWS = 5;

export function Short<T>({ rows, children }: { rows: T[]; children: (shown: T[]) => ReactNode }) {
  const [all, setAll] = useState(false);
  const long = rows.length > TOP_ROWS + 1;
  return (
    <>
      {children(long && !all ? rows.slice(0, TOP_ROWS) : rows)}
      {long && (
        <p className="usage-more">
          <button className="link" aria-expanded={all} onClick={() => setAll(!all)}>
            {all ? t("usagePage.showFewer") : t("usagePage.showAll", { count: rows.length })}
          </button>
        </p>
      )}
    </>
  );
}
