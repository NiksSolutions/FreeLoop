import { useLayoutEffect, useRef, useState, type KeyboardEvent } from "react";
import { tabAfterKey } from "./a11y.ts";
import { niceTicks, type Day } from "./analytics.ts";
import { t } from "./i18n.ts";

// UsageChart draws usage over time as stacked columns, one per day or week
// (PRV-008). Each column is its own hover and focus target, and its readout
// lists every series; the dashboard's tables carry the same numbers.

export interface Series {
  key: string;
  label: string;
  color: string; // a CSS colour, normally var(--series-n)
}

interface Props {
  data: Day[];
  series: Series[];
  format: (v: number) => string;
  bucketLabel: (day: string) => string;
  // A shorter label for the axis, when bucketLabel is long.
  axisLabel?: (day: string) => string;
  label: string; // what the chart shows, for screen readers
  // Take the height of the space it is given, in a pane, rather than its own.
  fill?: boolean;
}

const DEFAULT_HEIGHT = 220;
const MIN_HEIGHT = 120;
const PAD = { top: 10, right: 8, bottom: 26, left: 48 };
const MIN_WIDTH = 120;
const TIP_HALF = 130; // half of the readout's widest
const GAP = 2; // the surface gap between stacked segments
const MAX_BAR = 24;

export default function UsageChart({ data, series, format, bucketLabel, axisLabel = bucketLabel, label, fill = false }: Props) {
  const box = useRef<HTMLDivElement>(null);
  // Measured before the first paint: a guess wider than a narrow pane would stand out
  // of it for a frame.
  const [width, setWidth] = useState(0);
  const [height, setHeight] = useState(DEFAULT_HEIGHT);
  const [hover, setHover] = useState<number | null>(null);
  useLayoutEffect(() => {
    const el = box.current;
    if (!el) return;
    const measure = () => {
      // Never wider than its box, so a narrow pane neither clips it nor scrolls.
      setWidth(Math.max(MIN_WIDTH, el.clientWidth));
      if (fill) setHeight(Math.max(MIN_HEIGHT, el.clientHeight));
    };
    measure();
    const ro = new ResizeObserver(measure);
    ro.observe(el);
    return () => ro.disconnect();
  }, [fill]);

  const max = Math.max(0, ...data.map((d) => d.total));
  const ticks = niceTicks(max);
  const top = ticks[ticks.length - 1] || 1;
  // The value labels get the room the widest needs, so "$1,250" is not cut off.
  const font = box.current ? axisFont(box.current) : "";
  const left = Math.max(PAD.left, Math.ceil(Math.max(0, ...ticks.map((t) => labelWidth(format(t), font)))) + 14);
  const plotW = Math.max(1, width - left - PAD.right);
  const plotH = height - PAD.top - PAD.bottom;
  const slot = plotW / Math.max(1, data.length);
  const bar = Math.max(2, Math.min(MAX_BAR, slot * 0.68));
  const y = (v: number) => PAD.top + plotH - (v / top) * plotH;
  // Show a date label every so many columns, so they never collide.
  const every = Math.max(1, Math.ceil(data.length / Math.max(1, Math.floor(plotW / 72))));

  const columns = data.map((d, i) => {
    const x = left + i * slot + (slot - bar) / 2;
    let base = PAD.top + plotH;
    const parts: { key: string; y: number; h: number; color: string }[] = [];
    d.values.forEach((v, s) => {
      if (v <= 0) return;
      const h = (v / top) * plotH;
      parts.push({ key: series[s]?.key ?? String(s), y: base - h, h, color: series[s]?.color ?? "var(--series-other)" });
      base -= h;
    });
    return { x, parts, d };
  });

  // One stop in the Tab order, however many days are shown; the arrow keys
  // walk the columns (NFR-A11Y-001).
  const [cursor, setCursor] = useState(Number.MAX_SAFE_INTEGER);
  const onKey = (e: KeyboardEvent<SVGSVGElement>) => {
    const at = data.findIndex((_, i) => i === Math.min(cursor, data.length - 1));
    const next = tabAfterKey(e.key, at, data.length);
    if (next < 0) return;
    e.preventDefault();
    e.currentTarget.querySelectorAll<SVGRectElement>(".usage-hit")[next]?.focus();
  };
  // What a screen reader says of a column: its bucket and total, then each series' share.
  const readout = (d: Day) => [`${bucketLabel(d.day)}: ${format(d.total)}`, ...d.values.flatMap((v, s) => (v > 0 ? [`${series[s]?.label} ${format(v)}`] : []))].join(", ");
  const tip = hover !== null ? data[hover] : null;
  // The readout stays inside the chart: past its edge it would make the card scroll.
  const tipHalf = Math.min(TIP_HALF, width / 2);
  const tipLeft = hover !== null ? Math.min(Math.max(left + hover * slot + slot / 2, tipHalf), width - tipHalf) : 0;

  return (
    <div className={fill ? "usage-chart usage-chart-fill" : "usage-chart"} ref={box}>
      <svg width={width} height={height} role="group" aria-label={label} onPointerLeave={() => setHover(null)} onKeyDown={onKey}>
        {ticks.map((t) => (
          <g key={t}>
            <line className="usage-grid" x1={left} x2={width - PAD.right} y1={y(t)} y2={y(t)} />
            <text className="usage-axis" x={left - 8} y={y(t)} dy="0.32em" textAnchor="end">
              {format(t)}
            </text>
          </g>
        ))}
        {columns.map(({ x, parts, d }, i) => (
          <g key={d.day} className={hover === i ? "usage-col usage-col-on" : "usage-col"}>
            {parts.map((p, j) => {
              // The top segment gets the rounded data-end; each segment
              // leaves a surface gap below the next.
              const isTop = j === parts.length - 1;
              const h = Math.max(1, p.h - (isTop ? 0 : GAP));
              const r = isTop ? Math.min(4, h / 2, bar / 2) : 0;
              return <path key={p.key} d={column(x, p.y + (isTop ? 0 : GAP), bar, h, r)} fill={p.color} />;
            })}
            {(data.length - 1 - i) % every === 0 && (
              <text className="usage-axis" x={inside(x + bar / 2, labelWidth(axisLabel(d.day), font), width)} y={height - 8} textAnchor="middle">
                {axisLabel(d.day)}
              </text>
            )}
            <rect
              className="usage-hit"
              x={left + i * slot}
              y={PAD.top}
              width={slot}
              height={plotH}
              role="img"
              tabIndex={i === Math.min(cursor, data.length - 1) ? 0 : -1}
              aria-label={readout(d)}
              onPointerMove={() => setHover(i)}
              onMouseMove={() => setHover(i)}
              onFocus={() => {
                setHover(i);
                setCursor(i);
              }}
              onBlur={() => setHover(null)}
            />
          </g>
        ))}
        <line className="usage-baseline" x1={left} x2={width - PAD.right} y1={PAD.top + plotH} y2={PAD.top + plotH} />
      </svg>
      {tip && (
        <div className="usage-tip" style={{ left: tipLeft }} aria-hidden="true">
          <div className="usage-tip-head">
            <strong>{format(tip.total)}</strong> <span className="muted">{bucketLabel(tip.day)}</span>
          </div>
          {tip.values.map((v, s) =>
            v > 0 ? (
              <div key={series[s]?.key ?? s} className="usage-tip-row">
                <span className="usage-key-line" style={{ background: series[s]?.color }} />
                <strong>{format(v)}</strong> <span className="muted">{series[s]?.label}</span>
              </div>
            ) : null,
          )}
          {tip.total === 0 && <div className="muted">{t("chart.noUse")}</div>}
        </div>
      )}
    </div>
  );
}

// axisFont is the font the axis labels are drawn in (.usage-axis), for measuring them.
function axisFont(el: HTMLElement): string {
  const rem = parseFloat(getComputedStyle(document.documentElement).fontSize) || 14;
  return `${(rem * 11) / 14}px ${getComputedStyle(el).fontFamily}`;
}

let pen: CanvasRenderingContext2D | null | undefined;

// labelWidth is how wide text is in font; an estimate until the chart has a box. The
// axis draws figures tabular (.usage-axis), each as wide as the widest, while a canvas
// measures them as they are: measured so, "11:20" came out narrower than drawn and
// stood out of the chart at some hours (CI's app check, 2026-11-27).
function labelWidth(text: string, font: string): number {
  if (pen === undefined) pen = typeof document === "undefined" ? null : document.createElement("canvas").getContext("2d");
  if (!pen || !font) return text.length * 6.6;
  const p = pen;
  p.font = font;
  const figure = Math.max(...[..."0123456789"].map((d) => p.measureText(d).width));
  const figures = text.replace(/[^0-9]/g, "").length;
  return p.measureText(text.replace(/[0-9]/g, "")).width + figures * figure;
}

// inside moves a label's centre so the whole label stays within 0 and width.
function inside(centre: number, w: number, width: number): number {
  return Math.min(Math.max(centre, w / 2 + 1), width - w / 2 - 1);
}

// path joins the commands and numbers of an SVG path.
const path = (...parts: (string | number)[]) => parts.join("");

// column is a bar from (x, y) of width w and height h whose top corners are
// rounded by r and whose base is square.
function column(x: number, y: number, w: number, h: number, r: number): string {
  if (r <= 0) return path("M", x, ",", y, "h", w, "v", h, "h", -w, "Z");
  return path("M", x, ",", y + h, "V", y + r, "Q", x, ",", y, " ", x + r, ",", y, "H", x + w - r, "Q", x + w, ",", y, " ", x + w, ",", y + r, "V", y + h, "Z");
}
