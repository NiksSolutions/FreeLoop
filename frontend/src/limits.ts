// An account's limits as agents reported them (GUI-028). Pure, so limits.test.ts
// covers it. A report comes back with a model call, so what is shown may be old.
import { locale, numberFormat, t, type PlainKey } from "./i18n.ts";

export type LimitPeriodRow = {
  source: string;
  window: string;
  label: string;
  resetsAt: string | Date;
  used: number;
  peak: number;
  lastReport: string | Date;
  warned: number;
  refused: number;
  // Where the run stood at the start of the stretch its pace is read over.
  pace?: { from: string | Date; used: number; long: boolean } | null;
};

export type CurrentLimit = {
  key: string;
  source: string;
  label: string;
  // The share used, or null when the run reported has reset and nothing has since.
  used: number | null;
  resetsAt: Date;
  lastReport: Date;
  state: "ok" | "warning" | "refused" | "reset";
  pace: { from: Date; used: number; long: boolean } | null;
};

const time = (t: string | Date) => new Date(t).getTime() || 0;
const keyOf = (p: LimitPeriodRow) => `${p.source} ${p.window}`;

// A share this high is called close, whatever the agent has said so far: it warns
// late, and some reports never do.
const CLOSE_PERCENT = 80;

// currentLimits is each limit's newest run, the soonest to reset first. Parallel
// sessions report in any order, so a run in progress shows its peak: use only rises
// until the reset.
export function currentLimits(periods: readonly LimitPeriodRow[], now: Date = new Date()): CurrentLimit[] {
  const newest = new Map<string, LimitPeriodRow>();
  for (const p of periods) {
    const had = newest.get(keyOf(p));
    if (!had || time(p.resetsAt) > time(had.resetsAt)) newest.set(keyOf(p), p);
  }
  const out = [...newest.values()].map((p): CurrentLimit => {
    const over = time(p.resetsAt) <= now.getTime();
    const state = over ? "reset" : p.refused > 0 ? "refused" : p.warned > 0 || p.peak >= CLOSE_PERCENT ? "warning" : "ok";
    return {
      key: keyOf(p),
      source: p.source,
      label: p.label,
      used: over ? null : p.peak,
      resetsAt: new Date(p.resetsAt),
      lastReport: new Date(p.lastReport),
      state,
      pace: p.pace ? { from: new Date(p.pace.from), used: p.pace.used, long: p.pace.long } : null,
    };
  });
  return out.sort((a, b) => a.resetsAt.getTime() - b.resetsAt.getTime() || a.key.localeCompare(b.key));
}

export type LimitSummary = { key: string; source: string; label: string; runs: number; averagePeak: number; highest: number; closeRuns: number; refusedRuns: number };

// limitSummaries says how each limit has gone over the runs that have finished: the
// one in progress would only pull the averages down.
export function limitSummaries(periods: readonly LimitPeriodRow[], now: Date = new Date()): LimitSummary[] {
  const groups = new Map<string, LimitPeriodRow[]>();
  for (const p of periods) {
    if (time(p.resetsAt) > now.getTime()) continue;
    groups.set(keyOf(p), [...(groups.get(keyOf(p)) ?? []), p]);
  }
  return [...groups.entries()]
    .map(([key, runs]) => ({
      key,
      source: runs[0].source,
      label: runs[0].label,
      runs: runs.length,
      averagePeak: runs.reduce((n, r) => n + r.peak, 0) / runs.length,
      highest: Math.max(...runs.map((r) => r.peak)),
      closeRuns: runs.filter((r) => r.warned > 0 || r.peak >= CLOSE_PERCENT).length,
      refusedRuns: runs.filter((r) => r.refused > 0).length,
    }))
    .sort((a, b) => a.key.localeCompare(b.key));
}

// percentText is a share used, in the locale's style: 11%, 11 %.
export function percentText(used: number): string {
  const percent = numberFormat({ style: "percent", maximumFractionDigits: 0 });
  return used > 0 && used < 1 ? t("limits.under", { percent: percent.format(0.01) }) : percent.format(Math.round(used) / 100);
}

// STALE_MINUTES is when a limit's report is old enough to say how old.
export const STALE_MINUTES = 10;

// reportAge says how old a report is, or "" while it is fresh: a fresh figure needs no
// note, an old one may be out of date (GUI-028).
export function reportAge(lastReport: string | Date, now: Date, since: (t: string | Date, now: Date) => string): string {
  const minutes = (now.getTime() - new Date(lastReport).getTime()) / 60000;
  return minutes < STALE_MINUTES ? "" : t("limits.reported", { ago: since(lastReport, now) });
}

// resetText says when a limit starts over, in words.
export function resetText(resetsAt: Date, now: Date = new Date()): string {
  const minutes = Math.round((resetsAt.getTime() - now.getTime()) / 60000);
  if (minutes <= 0) return t("limits.hasReset");
  if (minutes < 60) return t("limits.resetsInMinutes", { minutes });
  const hours = Math.floor(minutes / 60);
  if (hours < 24) return t("limits.resetsInHours", { hours, minutes: minutes % 60 });
  const days = Math.floor(hours / 24);
  return t("limits.resetsInDays", { count: days, hours: hours % 24 });
}

// What a limit's state says beside its meter, as a catalogue key; nothing while it is ok.
export const LIMIT_STATE_LABEL: Record<CurrentLimit["state"], PlainKey | null> = {
  ok: null,
  warning: "limits.state.warning",
  refused: "limits.state.refused",
  reset: "limits.state.reset",
};

// A forecast needs a stretch this long to read a pace from, and this much of a rise:
// a few minutes of one busy session say little about the hours to come.
const MIN_STRETCH_MS = { short: 20 * 60000, long: 6 * 3600000 };
const MIN_RISE = 1;

// When the limit would be reached at the pace of late, or what share it would stand at
// when it resets.
export type LimitForecast = { reachedAt: Date } | { atReset: number };

// limitForecast carries a run's pace forward (GUI-028): the rise since the start of its
// stretch, over the time up to now, so a pause slows the pace instead of freezing it.
// It says nothing without enough to go on, or once the limit is reached. Use outside
// the app takes from the same limit unseen, so this is the pace of the reports only.
export function limitForecast(l: CurrentLimit, now: Date = new Date()): LimitForecast | null {
  if (!l.pace || l.used === null || l.used >= 100 || l.state === "refused" || l.state === "reset") return null;
  const stretch = now.getTime() - l.pace.from.getTime();
  const rise = l.used - l.pace.used;
  if (stretch < (l.pace.long ? MIN_STRETCH_MS.long : MIN_STRETCH_MS.short) || rise < MIN_RISE) return null;
  const perMs = rise / stretch;
  const reached = now.getTime() + (100 - l.used) / perMs;
  if (reached < l.resetsAt.getTime()) return { reachedAt: new Date(reached) };
  return { atReset: l.used + perMs * (l.resetsAt.getTime() - now.getTime()) };
}

// forecastText says a forecast in words: a time today, or a weekday and a time.
export function forecastText(f: LimitForecast, now: Date = new Date()): string {
  if ("atReset" in f) return t("limits.forecast.atReset", { percent: percentText(f.atReset) });
  const today = f.reachedAt.toDateString() === now.toDateString();
  const when = f.reachedAt.toLocaleString(locale(), today ? { hour: "2-digit", minute: "2-digit" } : { weekday: "short", hour: "2-digit", minute: "2-digit" });
  return t("limits.forecast.reached", { when });
}
