import type { Subscription } from "./api.ts";
import { t } from "./i18n.ts";

// The subscriptions to edit beside the prices and budgets (PRV-016): a plan paid by the
// month for an agent that signs in itself. The built-in agent runs on the app's own
// providers, so it has none.
export default function SubscriptionTable({ subscriptions, harnesses, onChange }: { subscriptions: Subscription[]; harnesses: { id: string; name: string }[]; onChange: (s: Subscription[]) => void }) {
  const agents = harnesses.filter((h) => h.id !== "builtin");
  const set = (i: number, patch: Partial<Subscription>) => onChange(subscriptions.map((s, j) => (j === i ? { ...s, ...patch } : s)));
  const free = agents.find((a) => !subscriptions.some((s) => s.agent === a.id));
  return (
    <>
      <p className="muted">{t("subscriptions.intro")}</p>
      {subscriptions.map((s, i) => (
        <div key={i} className="row budget-row">
          <select aria-label={t("subscriptions.agent")} value={s.agent} onChange={(e) => set(i, { agent: e.target.value })}>
            {/* One whose preset is gone still shows, under its ID. */}
            {!agents.some((a) => a.id === s.agent) && <option value={s.agent}>{s.agent}</option>}
            {agents.map((a) => (
              <option key={a.id} value={a.id}>
                {a.name}
              </option>
            ))}
          </select>
          <input aria-label={t("subscriptions.name")} value={s.name} placeholder={t("subscriptions.namePlaceholder")} onChange={(e) => set(i, { name: e.target.value })} />
          <input
            aria-label={t("subscriptions.monthly")}
            type="number"
            min="0.01"
            step="0.01"
            value={s.price || ""}
            placeholder="200.00"
            onChange={(e) => set(i, { price: Number(e.target.value) })}
          />
          <button type="button" className="danger" onClick={() => onChange(subscriptions.filter((_, j) => j !== i))}>
            {t("common.remove")}
          </button>
        </div>
      ))}
      {free && (
        <button type="button" onClick={() => onChange([...subscriptions, { agent: free.id, name: "", price: 0 }])}>
          {t("subscriptions.add")}
        </button>
      )}
    </>
  );
}
