import { Events } from "@wailsio/runtime";
import { useEffect, useEffectEvent, useRef, useState } from "react";
import { efficiency, forecast, type ActivityRow, type EffRow } from "./activity.ts";
import { compact, weeks as weeksOf } from "./analytics.ts";
import { EngineService, EVENT_NAME, type UsageRow, type WorkReport } from "./api.ts";
import { formatCost } from "./cost.ts";
import { locale, numberFormat, t } from "./i18n.ts";
import { EfficiencyFigures, Tile } from "./UsageInsights.tsx";
import { EFFICIENCY_DAYS, period } from "./usagePane.ts";
import { commitChange, tokensOf as commitTokens, weekStats } from "./workcost.ts";

// The usage pane's efficiency view (GUI-038): what a turn takes over the last 30 days,
// the figures the usage page's Efficiency tab opens on, then what a commit cost in the
// latest week that had one and which models take the most per turn. The rest, per
// project and week by week, is the page's.

type Named = { id: string; name: string };
const SETTLE_MS = 2000;
const TOP = 5;
// As the usage page reads: the month so far is needed for the projection.
const FETCH_DAYS = 62;
const WEEKS = 26;
const signed = (ratio: number) => numberFormat({ style: "percent", maximumFractionDigits: 0, signDisplay: "exceptZero" }).format(ratio);
const weekLabel = (monday: string) => t("work.weekOf", { day: new Date(`${monday}T12:00:00`).toLocaleDateString(locale(), { month: "short", day: "numeric" }) });

export default function PaneEfficiency({ providers, harnesses, onError }: { providers: readonly Named[]; harnesses: readonly Named[]; onError: (err: unknown) => void }) {
  const [usage, setUsage] = useState<(UsageRow & EffRow)[] | null>(null);
  const [until, setUntil] = useState("");
  const [activity, setActivity] = useState<ActivityRow[]>([]);
  const [work, setWork] = useState<WorkReport | null>(null);
  const latest = useRef(0);
  const failed = useEffectEvent((err: unknown) => onError(err));
  useEffect(() => {
    let live = true;
    let settle: ReturnType<typeof setTimeout> | undefined;
    let more: ReturnType<typeof setTimeout> | undefined;
    const load = () => {
      const ask = ++latest.current;
      const current = () => live && ask === latest.current;
      EngineService.UsageReport(FETCH_DAYS)
        .then((r) => {
          if (!current() || !r) return;
          setUsage((r.rows ?? []) as (UsageRow & EffRow)[]);
          setUntil(r.until);
        })
        .catch(failed);
      // A long history is counted in steps: ask again until none is left.
      const turns = () =>
        EngineService.ActivityReport(EFFICIENCY_DAYS)
          .then((r) => {
            if (!current() || !r) return;
            setActivity((r.rows ?? []) as ActivityRow[]);
            if (r.pending > 0) more = setTimeout(turns, 200);
          })
          .catch(failed);
      turns();
      EngineService.WorkCost(WEEKS)
        .then((r) => current() && setWork(r))
        .catch(failed);
    };
    load();
    const off = Events.On(EVENT_NAME, ({ data: ev }) => {
      if (ev?.type !== "usage_update") return;
      clearTimeout(settle);
      settle = setTimeout(load, SETTLE_MS);
    });
    return () => {
      live = false;
      clearTimeout(settle);
      clearTimeout(more);
      off();
    };
  }, []);

  const range = <p className="muted">{t("paneEfficiency.range", { days: EFFICIENCY_DAYS })}</p>;
  if (usage === null || !until) return <div className="pane-range pane-efficiency">{range}</div>;
  const agent = (r: UsageRow) =>
    r.harnessId && r.harnessId !== "builtin" ? (harnesses.find((h) => h.id === r.harnessId)?.name ?? r.harnessId) : (providers.find((x) => x.id === r.providerId)?.name ?? (r.providerId || t("app.source.unknown")));
  // As on the usage page: a row with no tokens holds only turns an agent reported nothing for.
  const counted = usage.filter((r) => r.inputTokens + r.outputTokens + r.cacheReadTokens + r.cacheWriteTokens > 0);
  const p = period(counted, EFFICIENCY_DAYS, until);
  const models = efficiency(p.rows, activity, (r) => r.model || t("recentUsage.modelNotReported", { name: agent(r) }));
  if (models.length === 0)
    return (
      <div className="pane-range pane-efficiency">
        {range}
        <p className="muted">{t("insights.efficiency.none")}</p>
      </div>
    );

  // What a commit cost in the latest week with one (GUI-051), and how that has moved.
  const commits = work?.commits ?? [];
  const priced = commits.some((c) => !c.unpriced);
  const weeks = work ? weeksOf(work.since, until) : [];
  const last = weekStats(weeks, commits, work?.spend ?? [], true)
    .reverse()
    .find((s) => s.commits > 0);
  const change = commitChange(weeks, commits, (c) => (priced ? c.cost : commitTokens(c, true)));

  const perTurn = models.filter((m) => m.turns > 0).sort((a, b) => b.tokensPerTurn - a.tokensPerTurn).slice(0, TOP);
  const most = Math.max(1, ...perTurn.map((m) => m.tokensPerTurn));
  return (
    <div className="pane-range pane-efficiency">
      {range}
      <EfficiencyFigures models={models} pace={forecast(counted, until)} today={until} />
      {last && (
        <div className="usage-figures">
          <Tile label={t(priced ? "work.median" : "work.medianTokens")} value={priced ? formatCost(last.median) : compact(last.medianTokens)} note={weekLabel(last.week)} />
        </div>
      )}
      {change && <p className="muted">{t("work.change", { change: signed(change.ratio), recent: change.recent, earlier: change.earlier })}</p>}
      {perTurn.length > 0 && (
        <section className="pane-shares" aria-label={t("insights.efficiency.byModel")}>
          <h3>
            {t("insights.efficiency.tokensPerTurn")} · {t("insights.efficiency.byModel")}
          </h3>
          <ul>
            {perTurn.map((m, i) => (
              <li key={m.key}>
                <span className="pane-share-name" title={m.key}>
                  {m.key}
                </span>
                <span className="usage-share" aria-hidden="true">
                  <span style={{ width: `${(m.tokensPerTurn / most) * 100}%`, background: `var(--series-${i + 1})` }} />
                </span>
                <span className="pane-share-value">{compact(m.tokensPerTurn)}</span>
              </li>
            ))}
          </ul>
        </section>
      )}
    </div>
  );
}
