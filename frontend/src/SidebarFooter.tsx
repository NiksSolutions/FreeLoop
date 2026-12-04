// The sidebar's footer: the icons for Needs attention, the Board, the queue, usage with
// today's cost, and help, then the layouts of the panes and Settings. Taken out of
// App.tsx, which says what is shown and does what each opens. It shows in the main
// window only, so the usage icon can always be dragged into a pane.
import { ariaKeys, bindingOf, keyLabel } from "./shortcuts.ts";
import { formatCost } from "./cost.ts";
import { SESSION_DRAG_TYPE } from "./Workspace.tsx";
import * as ws from "./workspace.ts";
import { budgetLine, budgetName, worst } from "./budgets.ts";
import { BellIcon, BoardIcon, BookIcon, NavIcon as Icon, QueueIcon, UsageIcon } from "./icons.tsx";
import { inSettings } from "./settings.ts";
import type { BudgetState, DayCost } from "./api.ts";
import { t } from "./i18n.ts";

export default function SidebarFooter({
  screenKind,
  onOpen,
  onSettings,
  attentionCount,
  onAttention,
  queueWaiting,
  today,
  budgets,
  layout,
  onLayout,
}: {
  // The kind of screen shown, which its icon says is current.
  screenKind: string;
  onOpen: (kind: "board" | "queue" | "usage" | "help") => void;
  // Opens Settings, or leaves it when it shows.
  onSettings: () => void;
  attentionCount: number;
  onAttention: () => void;
  queueWaiting: number;
  today: DayCost | null;
  budgets: BudgetState[];
  layout: number;
  onLayout: (n: 1 | 2 | 3 | 4) => void;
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
          className="icon-button footer-queue"
          aria-label={queueWaiting > 0 ? t("sidebar.queue.waiting", { count: queueWaiting }) : t("app.queue")}
          title={t("sidebar.queue.title")}
          aria-current={screenKind === "queue" ? "page" : undefined}
          onClick={() => onOpen("queue")}
        >
          <QueueIcon />
          {queueWaiting > 0 && (
            <span className="footer-badge" aria-hidden="true">
              {queueWaiting}
            </span>
          )}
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
        {/* At the right end, over Settings: the four icons before the cost stand over
            the four layout icons, and the two pages about the app itself stack. */}
        <button className="icon-button footer-help" aria-label={t("app.help")} title={t("sidebar.help.title")} aria-current={screenKind === "help" ? "page" : undefined} onClick={() => onOpen("help")}>
          <BookIcon />
        </button>
      </div>
      <div className="footer-row">
        <div className="layout-switch" role="group" aria-label={t("sidebar.layout")}>
          {([1, 2, 3, 4] as const).map((n) => (
            <button
              key={n}
              className="ghost"
              aria-pressed={layout === n}
              aria-label={n === 1 ? t("app.layout.onePane") : t("sidebar.layout.panes", { count: n })}
              title={n === 1 ? t("sidebar.layout.oneSession") : t("sidebar.layout.sessions", { count: n })}
              onClick={() => onLayout(n)}
            >
              <Icon name={`panes-${n}`} />
            </button>
          ))}
        </div>
        {/* Alone at the lower right, under the cost, so it is always where the eye
            looks for it, and the four layout icons stay under the four above. */}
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
