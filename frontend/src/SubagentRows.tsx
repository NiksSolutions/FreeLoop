import type { Session } from "./api.ts";
import { HoldMark } from "./Hold.tsx";
import { t } from "./i18n.ts";
import { primaryKey } from "./platform.ts";
import type { Source } from "./source.ts";
import SourceMark from "./SourceMark.tsx";
import StatusDot from "./StatusDot.tsx";

// SubagentRows is what the sidebar lists under a session: the helpers working for it
// (HRN-014, HRN-023), and the subagents its agent started by itself while they work or wait
// for the user (HRN-025), the first few of them unless the user asks for all.
export default function SubagentRows({
  title,
  rows,
  more,
  all,
  onAll,
  current,
  shown,
  sourceOf,
  tipOf,
  onOpen,
  onKeyboard,
}: {
  // The session's.
  title: string;
  rows: readonly Session[];
  // How many of its agent's own there are beyond the first few, and whether all are listed.
  more: number;
  all: boolean;
  onAll: (all: boolean) => void;
  // The session on the screen, and those in a pane.
  current: string;
  shown: ReadonlySet<string>;
  sourceOf: (s: Session) => Source;
  tipOf: (s: Session) => string;
  onOpen: (sid: string, where: "active" | "new") => void;
  // The row that has the keyboard, "" for none: one at rest stays until it leaves, so the
  // keyboard keeps its place.
  onKeyboard: (sid: string) => void;
}) {
  if (rows.length === 0) return null;
  return (
    <ul className="subagents" aria-label={t("sidebar.row.subagents", { title })}>
      {rows.map((c) => (
        <li key={c.id}>
          <button
            className="session-row session-child"
            aria-current={current === c.id ? "true" : undefined}
            data-shown={shown.has(c.id) ? "" : undefined}
            title={tipOf(c) || undefined}
            onFocus={() => onKeyboard(c.id)}
            onBlur={() => onKeyboard("")}
            onClick={(e) => onOpen(c.id, primaryKey(e) ? "new" : "active")}
          >
            <SourceMark source={sourceOf(c)} detail={c.model || undefined} />
            <StatusDot status={c.status} />
            <span className="session-title">{c.title.replace(/^(Helper|Subagent): /, "")}</span>
            <HoldMark by={c.heldBy} />
          </button>
        </li>
      ))}
      {more > 0 && (
        <li>
          <button className="link subagents-more" aria-expanded={all} onClick={() => onAll(!all)}>
            {all ? t("sidebar.row.fewerSubagents") : t("sidebar.row.moreSubagents", { count: more })}
          </button>
        </li>
      )}
    </ul>
  );
}
