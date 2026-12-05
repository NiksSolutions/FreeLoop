// What a subscription's agent did, month by month, priced as if paid per token
// (PRV-016), in words. Pure, so subscriptions.test.ts covers it.
import { formatCost } from "./cost.ts";
import { locale, numberFormat, t } from "./i18n.ts";
import { percentText } from "./limits.ts";

export interface MonthLike {
  // YYYY-MM, in local time.
  month: string;
  cost: number;
  daysGone: number;
  daysIn: number;
  unpriced: boolean;
  unreported: number;
  // The highest share of a weekly limit reported, or -1 with none.
  weeklyPeak: number;
}

// inProgress says the month has days still to come.
export const inProgress = (m: Pick<MonthLike, "daysGone" | "daysIn">) => m.daysGone < m.daysIn;

// projected is what the month in progress comes to at its pace so far; null for a month
// that has ended.
export function projected(m: Pick<MonthLike, "cost" | "daysGone" | "daysIn">): number | null {
  return inProgress(m) && m.daysGone > 0 ? (m.cost / m.daysGone) * m.daysIn : null;
}

// timesText is a cost as a multiple of the price: 3.2×.
export function timesText(cost: number, price: number): string {
  const times = price > 0 ? cost / price : 0;
  const format = numberFormat({ minimumFractionDigits: 1, maximumFractionDigits: 1 });
  if (times > 0 && times < 0.05) return t("subscriptions.under", { times: format.format(0.1) });
  return t("subscriptions.times", { times: format.format(times) });
}

// monthText names a month with its year, and says when it is not over.
export function monthText(m: Pick<MonthLike, "month" | "daysGone" | "daysIn">): string {
  const month = new Date(`${m.month}-15T12:00:00`).toLocaleDateString(locale(), { month: "long", year: "numeric" });
  return inProgress(m) ? t("subscriptions.soFar", { month }) : month;
}

// weeklyText is the highest weekly limit reached, or that none was reported.
export function weeklyText(peak: number): string {
  return peak < 0 ? t("subscriptions.noLimit") : percentText(peak);
}

// subscriptionTitle names the plan and its agent, or the agent alone.
export function subscriptionTitle(s: { name: string; agentName: string }): string {
  return s.name.trim() ? t("subscriptions.title", { name: s.name.trim(), agent: s.agentName }) : s.agentName;
}

// subscriptionNotes say what the figures leave out, so the work was worth more.
export function subscriptionNotes(months: readonly MonthLike[]): string[] {
  const notes: string[] = [];
  if (months.some((m) => m.unpriced)) notes.push(t("subscriptions.unpriced"));
  const count = months.reduce((n, m) => n + m.unreported, 0);
  if (count > 0) notes.push(t("subscriptions.unreported", { count }));
  return notes;
}

// priceLine is what the plan costs, in words.
export const priceLine = (price: number) => t("subscriptions.price", { price: formatCost(price) });
