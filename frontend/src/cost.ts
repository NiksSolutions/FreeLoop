// Cost estimates (PRV-008): the price table from config.yaml, then the built-in
// list prices, applied to model calls' tokens. Prices are US dollars per million
// tokens; the first entry whose provider (when set) and model pattern match
// applies, as in config.FindPrice.
import { numberFormat, t } from "./i18n.ts";

export interface PriceEntry {
  providerId: string;
  model: string;
  input: number;
  output: number;
  cacheRead: number;
  cacheWrite: number;
  // A write that lasts an hour; without it one costs as cacheWrite.
  cacheWrite1h?: number;
  // The prompt size above which a call pays the row named with LONG_PROMPT.
  longPromptOver?: number;
  // The first day (YYYY-MM-DD, local) the row holds; none, always.
  from?: string;
}

// config.LongPromptSuffix.
export const LONG_PROMPT = " (long prompt)";

export interface ModelCall {
  providerId: string;
  model: string;
  inputTokens: number;
  outputTokens: number;
  cacheReadTokens: number;
  cacheWriteTokens: number;
  // The part of cacheWriteTokens that lasts an hour.
  cacheWrite1hTokens?: number;
  // Adds what earlier calls' counts missed; it is no call itself.
  adjustment?: boolean;
  // A turn's total as an external agent counted it: several calls, so its size says
  // nothing about one prompt's.
  turn?: boolean;
  // The local day it was made (YYYY-MM-DD), whose price it pays; none, today.
  day?: string;
}

// localDay is the local date of a moment, as the engine counts usage by day.
export function localDay(at: string | Date = new Date()): string {
  const d = new Date(at);
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, "0")}-${String(d.getDate()).padStart(2, "0")}`;
}

// globMatch matches like Go's path.Match: * is any run of characters but
// "/", ? one such character, [...] a class (^ negates). A malformed
// pattern matches nothing.
export function globMatch(pattern: string, s: string): boolean {
  let re = "^";
  for (let i = 0; i < pattern.length; i++) {
    const c = pattern[i];
    if (c === "*") re += "[^/]*";
    else if (c === "?") re += "[^/]";
    else if (c === "\\" && i + 1 < pattern.length) re += escape(pattern[++i]);
    else if (c === "[") {
      const end = pattern.indexOf("]", i + 2);
      if (end < 0) return false;
      const body = pattern.slice(i + 1, end).replace(/\\/g, "\\\\");
      re += "[" + body + "]";
      i = end;
    } else re += escape(c);
  }
  try {
    return new RegExp(re + "$").test(s);
  } catch {
    return false;
  }
}

function escape(c: string): string {
  return c.replace(/[.*+?^${}()|[\]\\/]/g, "\\$&");
}

export function findPrice(prices: readonly PriceEntry[], providerId: string, model: string, day: string = localDay()): PriceEntry | null {
  const whole = matchPrice(prices, providerId, model, day);
  if (whole) return whole;
  // An agent may name a model with its provider, openai/gpt-5.5, or with its effort,
  // gpt-5.5/high, as config.FindPrice allows (PRV-008).
  // Only for an agent's usage, which names no provider (config.FindPrice does the same).
  const slash = model.indexOf("/");
  if (slash < 0 || providerId) return null;
  return matchPrice(prices, providerId, model.slice(slash + 1), day) ?? matchPrice(prices, providerId, model.slice(0, slash), day);
}

// matchPrice is the first row for the model that holds on day, as config's findPrice.
function matchPrice(prices: readonly PriceEntry[], providerId: string, model: string, day: string): PriceEntry | null {
  const first = (same: (pattern: string) => boolean): PriceEntry | null => {
    for (const p of prices) {
      if (p.from && p.from > day) continue;
      if (p.providerId && p.providerId !== providerId) continue;
      if (same(p.model)) return p;
    }
    return null;
  };
  const written = first((pattern) => pattern === model || globMatch(pattern, model));
  if (written || providerId) return written;
  // An agent may write a version's dot as a dash, or the other way round: Copilot CLI
  // names claude-opus-5.5, which the list has as claude-opus-5-5. With no price for the
  // name as written the two are read alike, for an agent's usage only, and not for a
  // pattern with a class, where a dash is a range (config's findPrice does the same).
  const dashed = model.replaceAll(".", "-");
  return first((pattern) => {
    if (pattern.includes("[")) return false;
    const p = pattern.replaceAll(".", "-");
    return p === dashed || globMatch(p, dashed);
  });
}

// pricesToday is the list prices in force on day, one row a model, by name: neither
// what a price was or will be, nor the rows for dated names, which cost as their model.
export function pricesToday<P extends PriceEntry>(prices: readonly P[], day: string = localDay()): P[] {
  const rows = new Map<string, P>();
  for (const p of prices) if (!(p.from && p.from > day) && !p.model.includes("-20*") && !rows.has(p.model)) rows.set(p.model, p);
  return [...rows.values()].sort((a, b) => a.model.localeCompare(b.model, "en", { numeric: true }));
}

export interface Estimate {
  cost: number;
  // Calls the table has no price for, which the cost leaves out.
  unpriced: number;
}

// estimate prices calls; a call that does not name its model counts as
// the session's.
export function estimate(prices: readonly PriceEntry[], calls: readonly ModelCall[], session: { providerId: string; model: string }): Estimate {
  let cost = 0;
  let unpriced = 0;
  const today = localDay();
  for (const c of calls) {
    const providerId = c.model ? c.providerId : session.providerId;
    const model = c.model || session.model;
    const day = c.day ?? today;
    const base = findPrice(prices, providerId, model, day);
    if (!base) {
      unpriced += 1;
      continue;
    }
    const prompt = c.inputTokens + c.cacheReadTokens + c.cacheWriteTokens;
    // Long-prompt prices go by one call's prompt, which a sum of calls is not.
    const long = !c.adjustment && !c.turn && base.longPromptOver && prompt > base.longPromptOver;
    const p = (long && findPrice(prices, providerId, model + LONG_PROMPT, day)) || base;
    const hour = c.cacheWrite1hTokens ?? 0;
    const write = p.cacheWrite ?? 0;
    const perMillion = c.inputTokens * p.input + c.outputTokens * p.output + c.cacheReadTokens * (p.cacheRead ?? 0) + (c.cacheWriteTokens - hour) * write + hour * (p.cacheWrite1h || write);
    cost += perMillion / 1e6;
  }
  return { cost, unpriced };
}

// A CostTally is the estimate of a list of calls, kept to go on from when the list grows.
export interface CostTally {
  cost: number;
  unpriced: number;
  // The calls that are not adjustments, and how many of the list it has counted.
  counted: number;
  upTo: number;
  first: ModelCall | undefined;
  prices: readonly PriceEntry[];
  session: { providerId: string; model: string };
}

// tallyCalls estimates calls like estimate does, counting only the calls after the ones
// prev counted when prev was made for the same prices and session and its calls are the
// start of these: a session's calls only grow, so each call is priced once.
export function tallyCalls(prev: CostTally | null, prices: readonly PriceEntry[], calls: readonly ModelCall[], session: { providerId: string; model: string }): CostTally {
  const base = prev && prev.prices === prices && prev.session.providerId === session.providerId && prev.session.model === session.model && prev.upTo <= calls.length && prev.first === calls[0] ? prev : null;
  const rest = base ? calls.slice(base.upTo) : calls;
  const e = estimate(prices, rest, session);
  return {
    cost: (base?.cost ?? 0) + e.cost,
    unpriced: (base?.unpriced ?? 0) + e.unpriced,
    counted: (base?.counted ?? 0) + rest.filter((c) => !c.adjustment).length,
    upTo: calls.length,
    first: calls[0],
    prices,
    session: { providerId: session.providerId, model: session.model },
  };
}

// formatCost writes an amount in US dollars, as provider prices are, in the locale's
// style: $146.51, 146,51 $, $ 146,51 (GUI-048).
export function formatCost(n: number): string {
  const dollars = numberFormat({ style: "currency", currency: "USD", currencyDisplay: "narrowSymbol" });
  if (n > 0 && n < 0.01) return `<${dollars.format(0.01)}`;
  return dollars.format(n);
}

// costText is a session's estimated cost in words (PRV-008): what the price table
// makes of its calls, and how the agent counted them, so a missing count never reads
// as nothing spent.
// HelpersCostInfo is what a session's helpers cost, as the engine prices it (HRN-023).
export interface HelpersCostInfo {
  cost: number;
  unpriced: boolean;
  helpers: number;
}

// withHelpers is a session's cost line with its helpers' included, and saying so: the
// sum, then how many helpers and their part. Without helpers it is the line as it was.
export function withHelpers(text: string, own: Estimate, calls: number, h: HelpersCostInfo): string {
  if (h.helpers === 0) return text;
  const more = (unpriced: boolean) => (unpriced ? "+" : "");
  const ownCost = calls > 0 ? own.cost : 0;
  const total = `≈ ${formatCost(ownCost + h.cost)}${more(h.unpriced || own.unpriced > 0)}`;
  const part = `≈ ${formatCost(h.cost)}${more(h.unpriced)}`;
  return t("cost.withHelpers", { total, part, count: h.helpers });
}

export function costText(e: Estimate, calls: number, measured: { turns: number; unreported: number }): string {
  if (calls === 0) return t(measured.unreported > 0 ? "cost.notReported" : "cost.noneYet");
  let text = e.unpriced === calls ? t("cost.noPrice") : `≈ ${formatCost(e.cost)}${e.unpriced ? "+" : ""}`;
  if (measured.turns > 0) text = t("cost.fromTurns", { cost: text });
  if (measured.unreported > 0) text = t("cost.unreported", { text, count: measured.unreported });
  return text;
}
