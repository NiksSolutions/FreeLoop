import { useEffect, useState } from "react";
import { EngineService, type SubscriptionValue } from "./api.ts";
import { formatCost } from "./cost.ts";
import { monthText, priceLine, projected, subscriptionNotes, subscriptionTitle, timesText, weeklyText } from "./subscriptions.ts";
import { t, type PlainKey } from "./i18n.ts";

const COLUMNS: PlainKey[] = ["subscriptions.col.month", "subscriptions.col.worth", "subscriptions.col.times", "subscriptions.col.weekly"];

// What each subscription's agent did, month by month, priced as if paid per token,
// against what the plan costs (PRV-016). Read again when the settings change, as the
// budgets are.
export default function Subscriptions({ onDeclare, onOpenPrices, settingsRevision }: { onDeclare: () => void; onOpenPrices: () => void; settingsRevision?: number }) {
  const [list, setList] = useState<SubscriptionValue[] | null>(null);
  useEffect(() => {
    const load = () =>
      EngineService.Subscriptions()
        .then((l) => setList(l ?? []))
        .catch(() => setList([]));
    load();
    const every = setInterval(load, 60_000);
    return () => clearInterval(every);
  }, [settingsRevision]);
  if (!list) return null;
  if (list.length === 0) {
    return (
      <p className="muted usage-note">
        {t("subscriptions.none")}{" "}
        <button className="link" onClick={onDeclare}>
          {t("subscriptions.declare")}
        </button>
      </p>
    );
  }
  return (
    <div className="subscriptions">
      {list.map((s) => {
        const months = s.months ?? [];
        const notes = subscriptionNotes(months);
        return (
          <div key={s.agent} className="usage-card subscription">
            <div className="subscription-head">
              <strong>{subscriptionTitle(s)}</strong>
              <span className="muted">{priceLine(s.price)}</span>
            </div>
            <table className="subscription-months">
              <thead>
                <tr>
                  {COLUMNS.map((key) => (
                    <th key={key} scope="col">
                      {t(key)}
                    </th>
                  ))}
                </tr>
              </thead>
              <tbody>
                {months.map((m) => {
                  const pace = projected(m);
                  return (
                    <tr key={m.month}>
                      <th scope="row">{monthText(m)}</th>
                      <td>
                        {formatCost(m.cost)}
                        {pace !== null && <span className="muted subscription-pace">{t("subscriptions.pace", { value: formatCost(pace) })}</span>}
                      </td>
                      <td>
                        {timesText(m.cost, s.price)}
                        {pace !== null && <span className="muted subscription-pace">{t("subscriptions.pace", { value: timesText(pace, s.price) })}</span>}
                      </td>
                      <td>{weeklyText(m.weeklyPeak)}</td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
            {notes.map((note) => (
              <p key={note} className="muted usage-note">
                {note}
              </p>
            ))}
            {months.some((m) => m.unpriced) && (
              <button className="link" onClick={onOpenPrices}>
                {t("subscriptions.addPrices")}
              </button>
            )}
          </div>
        );
      })}
    </div>
  );
}
