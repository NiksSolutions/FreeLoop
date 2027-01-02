// The sidebar's footer: the icons for Needs attention, the Board, usage with
// today's cost, and help, then the layouts of the panes and Settings. Taken out of
// App.tsx, which says what is shown and does what each opens. It shows in the main
// window only, so the usage icon can always be dragged into a pane.
import { ariaKeys, bindingOf, keyLabel } from "./shortcuts.ts";
import { formatCost } from "./cost.ts";
import { SESSION_DRAG_TYPE } from "./Workspace.tsx";
import * as ws from "./workspace.ts";
import { budgetLine, budgetName, worst } from "./budgets.ts";
import { BellIcon, BoardIcon, BookIcon, NavIcon as Icon, UsageIcon } from "./icons.tsx";
import { inSettings } from "./settings.ts";
import type { BudgetState, DayCost } from "./api.ts";
import { t } from "./i18n.ts";

// sessionsIn says what a layout icon shows; the two with three sessions say how they stand.
function sessionsIn(a: ws.Arrangement): string {
  if (a === 1) return t("sidebar.layout.oneSession");
  if (a === 3) return t("sidebar.layout.threeStacked");
  if (a === "columns") return t("sidebar.layout.threeColumns");
  return t("sidebar.layout.sessions", { count: a });
}

export default function SidebarFooter({
  screenKind,
  onOpen,
  onSettings,
  attentionCount,
  onAttention,
  today,
  budgets,
  layout,
  onLayout,
}: {
  // The kind of screen shown, which its icon says is current.
  screenKind: string;
  onOpen: (kind: "board" | "usage" | "help") => void;
  // Opens Settings, or leaves it when it shows.
  onSettings: () => void;
  attentionCount: number;
  onAttention: () => void;
  today: DayCost | null;
  budgets: BudgetState[];
  // How the panes stand, and another way chosen.
  layout: ws.Arrangement;
  onLayout: (arrangement: ws.Arrangement) => void;
}) {
  return (
    <footer>
      <div className="footer-links">
        {/* With something waiting, the attention link above takes the bell's place; its
            cell stays, so the icons below remain in columns under these. */}
        {attentionCount > 0 && <span className="footer-gap" aria-hidden="true" />}
        {attentionCount === 0 && (
          <button
            aria-current={screenKind === "attention" ? "page" : undefined}
            aria-keyshortcuts={ariaKeys(bindingOf("attention"))}
            title={bindingOf("attention") ? t("sidebar.attention.key", { key: keyLabel(bindingOf("attention")) }) : t("sidebar.attention")}
            onClick={onAttention}
            className="icon-button"
            aria-label={t("sidebar.attention")}
          >
            <BellIcon />
          </button>
        )}
        <button className="icon-button" aria-label={t("app.board")} title={t("app.board")} aria-current={screenKind === "board" ? "page" : undefined} onClick={() => onOpen("board")}>
          <BoardIcon />
        </button>
        <button
          aria-current={screenKind === "usage" ? "page" : undefined}
          className="icon-button"
          aria-label={t("app.usage")}
          title={t("sidebar.usage.title")}
          draggable
          onDragStart={(e) => {
            e.dataTransfer.setData(SESSION_DRAG_TYPE, ws.USAGE_PANE);
            e.dataTransfer.effectAllowed = "move";
          }}
          onClick={() => onOpen("usage")}
        >
          <UsageIcon />
        </button>
        {/* Shown once anything is priced today, and whenever a budget is near or reached (PRV-017). */}
        {((today && (today.models ?? []).some((m) => m.priced)) || worst(budgets) !== "") && (
          <button
            className={`footer-cost${worst(budgets) ? ` footer-cost-${worst(budgets)}` : ""}`}
            title={[
              t("sidebar.cost.title"),
              ...budgets.filter((b) => b.level).map((b) => `${budgetName(b)}: ${budgetLine(b)}`),
            ].join("\n")}
            onClick={() => onOpen("usage")}
          >
            {`≈ ${formatCost(today?.cost ?? 0)}${today && ((today.models ?? []).some((m) => !m.priced) || (today.unreported ?? 0) > 0) ? "+" : ""}`}
          </button>
        )}
        {/* At the right end, over Settings: the icons before the cost stand over the
            first layout icons, and the two pages about the app itself stack. */}
        <button className="icon-button footer-help" aria-label={t("app.help")} title={t("sidebar.help.title")} aria-current={screenKind === "help" ? "page" : undefined} onClick={() => onOpen("help")}>
          <BookIcon />
        </button>
      </div>
      <div className="footer-row">
        <div className="layout-switch" role="group" aria-label={t("sidebar.layout")}>
          {ws.ARRANGEMENTS.map((a) => (
            <button
              key={a}
              className="ghost"
              aria-pressed={layout === a}
              aria-label={a === 1 ? t("app.layout.onePane") : a === "columns" ? t("app.layout.threeColumns") : t("sidebar.layout.panes", { count: a })}
              title={sessionsIn(a)}
              onClick={() => onLayout(a)}
            >
              <Icon name={`panes-${a}`} />
            </button>
          ))}
        </div>
        {/* Alone at the lower right, under the cost, so it is always where the eye
            looks for it, and the layout icons start under the ones above. */}
        <button
          className="settings-link icon-button"
          aria-label={t("settings.title")}
          aria-current={inSettings(screenKind) ? "page" : undefined}
          aria-keyshortcuts={ariaKeys(bindingOf("settings"))}
          title={bindingOf("settings") ? t("sidebar.settings.key", { key: keyLabel(bindingOf("settings")) }) : t("settings.title")}
          onClick={onSettings}
        >
          <Icon name="general" />
        </button>
      </div>
    </footer>
  );
}
