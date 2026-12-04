import { useMemo, useState } from "preact/hooks";
import type { CommitDay, FrictionDay, ProjectUsageDay } from "../shared/api";
import { dayMs, type HistoryRange, isoDay } from "./history-range";
import { compact, frameStyle, gridTicks, panelStyle, svgStyle, usePlotSize } from "./plot-frame";

const fmt = (n: number) => n.toLocaleString();
const tokens = (b: ProjectUsageDay) => b.input + b.output + b.cache_write;
const parts = [
  ["input", "Input", "var(--accent)"],
  ["output", "Output", "var(--lang-2)"],
  ["cache_write", "Cache writes", "var(--lang-3)"],
] as const;
const frictionParts = [
  ["denied", "Denied tool calls", "var(--bad)"],
  ["dismissed", "Dismissed work", "var(--lang-2)"],
  ["unmerged", "Closed unmerged", "var(--lang-3)"],
] as const;
const friction = (b: FrictionDay) => b.denied + b.dismissed + b.unmerged;

export function activityBuckets(
  range: HistoryRange,
  width: number,
  commits: CommitDay[],
  usage: ProjectUsageDay[],
  frictionDays: FrictionDay[] = [],
) {
  const { from, to } = range;
  const days = (Date.parse(to) - Date.parse(from)) / dayMs + 1;
  const capacity = Math.max(7, Math.floor((width - 60) / 9));
  const unit =
    days <= capacity ? "day" : days <= capacity * 7 ? "week" : days <= capacity * 31 ? "month" : "year";
  const buckets: (ProjectUsageDay & CommitDay & FrictionDay & { end: string })[] = [];
  let start = Date.parse(from);
  const stop = Date.parse(to) + dayMs;
  while (start < stop) {
    const next = new Date(start);
    if (unit === "year") next.setUTCFullYear(next.getUTCFullYear() + 1, 0, 1);
    else if (unit === "month") next.setUTCMonth(next.getUTCMonth() + 1, 1);
    else next.setUTCDate(next.getUTCDate() + (unit === "day" ? 1 : 7 - ((next.getUTCDay() + 6) % 7)));
    const end = Math.min(stop, next.getTime());
    buckets.push({
      date: isoDay(start),
      end: isoDay(end - dayMs),
      count: 0,
      input: 0,
      output: 0,
      cache_write: 0,
      cache_read: 0,
      turns: 0,
      denied: 0,
      dismissed: 0,
      unmerged: 0,
    });
    start = end;
  }
  // Activity rows are sparse. Calendar buckets include quiet periods.
  const locate = (date: string) => {
    let lo = 0,
      hi = buckets.length;
    while (lo < hi) {
      const mid = (lo + hi) >>> 1;
      if ((buckets[mid]?.end ?? "") < date) lo = mid + 1;
      else hi = mid;
    }
    const b = buckets[lo];
    return b && date >= b.date ? b : undefined;
  };
  for (const row of commits) {
    const b = locate(row.date);
    if (b) b.count += row.count;
  }
  for (const row of usage) {
    const b = locate(row.date);
    if (b) {
      for (const key of ["input", "output", "cache_write", "cache_read", "turns"] as const)
        b[key] += row[key];
    }
  }
  for (const row of frictionDays) {
    const b = locate(row.date);
    if (b) for (const key of ["denied", "dismissed", "unmerged"] as const) b[key] += row[key];
  }
  return { buckets, unit };
}
const shortDate = (date: string) =>
  new Date(date).toLocaleDateString(undefined, { timeZone: "UTC", month: "short", day: "numeric" });
// Friction plots the person's corrections stacked by kind, against the
// commits that landed in the same range: corrections per landed commit is the
// number that should fall as exo improves.
export function ActivityPlot({
  range,
  commits,
  usage,
  friction: frictionDays = [],
  mode,
}: {
  range: HistoryRange;
  commits: CommitDay[];
  usage: ProjectUsageDay[];
  friction?: FrictionDay[];
  mode: "usage" | "commits" | "friction";
}) {
  const { ref, width, height } = usePlotSize();
  const { buckets, unit } = useMemo(
    () => activityBuckets(range, width, commits, usage, frictionDays),
    [range.from, range.to, width, commits, usage, frictionDays],
  );
  const [hovered, setHovered] = useState<string | null>(null);
  const [focused, setFocused] = useState<string | null>(null);
  const focusIndex = Math.max(
    0,
    buckets.findIndex((bar) => bar.date === focused),
  );
  const b = buckets.find((b) => b.date === (hovered ?? focused));
  const isUsage = mode === "usage";
  const isFriction = mode === "friction";
  const stacked = isUsage ? parts : isFriction ? frictionParts : null;
  const value = (b: (typeof buckets)[number]) => (isUsage ? tokens(b) : isFriction ? friction(b) : b.count);
  const total = buckets.reduce((sum, b) => sum + value(b), 0);
  const active = commits.filter((day) => day.count > 0).length;
  const landed = commits.reduce((sum, day) => sum + day.count, 0);
  const turns = usage.reduce((sum, d) => sum + d.turns, 0);
  const ticks = gridTicks(
    buckets.reduce((max, b) => Math.max(max, value(b)), 0),
    height,
  );
  const left = 44,
    right = 8,
    top = 10,
    bottom = height - 24;
  const step = (width - left - right) / Math.max(1, buckets.length);
  const y = (n: number) => bottom - ((bottom - top) * n) / (ticks.at(-1) ?? 1);
  const unitName = (n: number) =>
    isUsage
      ? n === 1
        ? "token"
        : "tokens"
      : isFriction
        ? n === 1
          ? "correction"
          : "corrections"
        : n === 1
          ? "commit"
          : "commits";
  const detail = (b: (typeof buckets)[number]) =>
    `${b.date}${b.end !== b.date ? ` – ${b.end}` : ""} · ${fmt(value(b))} ${unitName(value(b))}` +
    (isUsage
      ? ` · ${fmt(b.turns)} ${b.turns === 1 ? "turn" : "turns"} · ${fmt(b.input)} input · ${fmt(b.output)} output · ${fmt(b.cache_write)} cache writes · ${fmt(b.cache_read)} cache reads`
      : isFriction
        ? ` · ${fmt(b.denied)} denied · ${fmt(b.dismissed)} dismissed · ${fmt(b.unmerged)} closed unmerged`
        : "");
  const labels = new Set([0, Math.floor((buckets.length - 1) / 2), buckets.length - 1]);
  return (
    <div style={panelStyle}>
      <div class="row" style={{ alignItems: "baseline", flexWrap: "wrap" }}>
        <strong class="stat">{fmt(total)}</strong> <span>{unitName(total)}</span>
        <small style={{ color: "var(--muted)" }}>
          {isUsage
            ? `${fmt(turns)} recorded ${turns === 1 ? "turn" : "turns"}`
            : isFriction
              ? landed
                ? `${(total / landed).toFixed(2)} per landed commit`
                : "no commits landed"
              : `${fmt(active)} active ${active === 1 ? "day" : "days"}`}{" "}
          · per {unit}
        </small>
      </div>
      {isUsage && (
        <div class="row" style={{ flexWrap: "wrap" }}>
          {parts.map(([key, label, color]) => (
            <small key={key}>
              <i class="loc-swatch" style={{ background: color }} />
              {label} {compact(usage.reduce((sum, d) => sum + d[key], 0))}
            </small>
          ))}
          <small>Cache reads {compact(usage.reduce((sum, d) => sum + d.cache_read, 0))} (excluded)</small>
        </div>
      )}
      {isFriction && (
        <div class="row" style={{ flexWrap: "wrap" }}>
          {frictionParts.map(([key, label, color]) => (
            <small key={key}>
              <i class="loc-swatch" style={{ background: color }} />
              {label} {fmt(frictionDays.reduce((sum, d) => sum + d[key], 0))}
            </small>
          ))}
        </div>
      )}
      <div ref={ref} class="chart" style={frameStyle}>
        <svg
          style={svgStyle}
          viewBox={`0 0 ${width} ${height}`}
          aria-label={
            isUsage ? "Project token usage" : isFriction ? "Project friction" : "Project commit activity"
          }
        >
          {ticks.map((n) => (
            <g key={n}>
              <line class="grid" x1={left} x2={width - right} y1={y(n)} y2={y(n)} />
              <text class="axis" x={left - 6} y={y(n) + 4} text-anchor="end">
                {compact(n)}
              </text>
            </g>
          ))}
          {buckets.map((bar, i) => {
            const x = left + i * step;
            let base = 0;
            return (
              <g key={bar.date}>
                {/* biome-ignore lint/a11y/noInteractiveElementToNoninteractiveRole: Focus exposes the exact bucket values. */}
                <g
                  tabIndex={i === focusIndex ? 0 : -1}
                  role="img"
                  aria-label={detail(bar)}
                  onFocus={() => {
                    setHovered(null);
                    setFocused(bar.date);
                  }}
                  onBlur={() => setFocused(null)}
                  onPointerEnter={() => setHovered(bar.date)}
                  onPointerLeave={() => setHovered(null)}
                  onKeyDown={(e) => {
                    if (e.key !== "ArrowLeft" && e.key !== "ArrowRight") return;
                    e.preventDefault();
                    const items =
                      e.currentTarget.ownerSVGElement?.querySelectorAll<SVGElement>("g[tabindex]");
                    items?.[i + (e.key === "ArrowLeft" ? -1 : 1)]?.focus();
                  }}
                  onClick={() => setHovered(bar.date)}
                >
                  <rect
                    x={x}
                    y={top}
                    width={step}
                    height={bottom - top}
                    fill={b === bar ? "var(--line)" : "transparent"}
                  />
                  {stacked ? (
                    stacked.map(([key, , color]) => {
                      base += bar[key];
                      return (
                        <rect
                          key={key}
                          x={x + step * 0.12}
                          width={step * 0.76}
                          y={y(base)}
                          height={bottom - y(bar[key])}
                          fill={color}
                        />
                      );
                    })
                  ) : (
                    <rect
                      x={x + step * 0.12}
                      width={step * 0.76}
                      y={y(bar.count)}
                      height={bottom - y(bar.count)}
                      fill="var(--accent)"
                    />
                  )}
                </g>
                {labels.has(i) && (
                  <text
                    class="axis"
                    x={i === 0 ? left : i === buckets.length - 1 ? width - right : x + step / 2}
                    y={height - 4}
                    text-anchor={i === 0 ? "start" : i === buckets.length - 1 ? "end" : "middle"}
                  >
                    {unit === "year"
                      ? bar.date.slice(0, 4)
                      : unit === "month"
                        ? bar.date.slice(0, 7)
                        : shortDate(bar.date)}
                  </text>
                )}
              </g>
            );
          })}
        </svg>
      </div>
      <small style={{ color: "var(--muted)", minHeight: "1.5em" }}>
        {b
          ? detail(b)
          : !total
            ? isUsage
              ? "No tokens recorded in this range."
              : isFriction
                ? "No corrections in this range."
                : "No commits in this range."
            : "\u00a0"}
      </small>
    </div>
  );
}
