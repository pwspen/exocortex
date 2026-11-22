import { useState } from "preact/hooks";
import type { CommitDay } from "../shared/api";

const shortDate = new Intl.DateTimeFormat(undefined, {
  month: "short",
  day: "numeric",
  timeZone: "UTC",
});
const fullDate = new Intl.DateTimeFormat(undefined, { dateStyle: "long", timeZone: "UTC" });
const countLabel = (count: number) => `${count.toLocaleString()} ${count === 1 ? "commit" : "commits"}`;
const dayLabel = (day: CommitDay) => `${fullDate.format(new Date(day.date))} · ${countLabel(day.count)}`;

export function DailyCommits({ days }: { days?: CommitDay[] }) {
  const [hovered, setHovered] = useState<string>();
  const [focused, setFocused] = useState<string>();
  if (!days?.length) return <p class="sub">Commit counts unavailable.</p>;

  const shown = days.find((day) => day.date === (hovered ?? focused));
  const total = days.reduce((sum, day) => sum + day.count, 0);
  const peak = Math.max(1, ...days.map((day) => day.count));
  const ticks = peak > 1 ? [0, Math.floor(peak / 2), peak] : [0, peak];
  const width = 600;
  const left = 44;
  const right = 14;
  const top = 16;
  const baseline = 178;
  const step = (width - left - right) / days.length;
  const y = (count: number) => baseline - (count / peak) * (baseline - top);

  return (
    <div class="chart">
      <div class="row" style={{ justifyContent: "space-between", minHeight: 42 }}>
        <span class="sub" style={{ margin: 0 }}>
          Last {days.length} days · UTC
        </span>
        <span>{shown ? dayLabel(shown) : countLabel(total)}</span>
      </div>
      <svg
        viewBox={`0 0 ${width} 212`}
        fill="var(--muted)"
        font-size={14}
        style={{ height: "auto", maxHeight: 280 }}
      >
        <title>Daily commit counts</title>
        {ticks.map((tick) => (
          <g key={tick}>
            <line class="grid" x1={left} x2={width - right} y1={y(tick)} y2={y(tick)} />
            <text x={left - 8} y={y(tick)} dy=".35em" text-anchor="end">
              {tick.toLocaleString()}
            </text>
          </g>
        ))}
        {days.map((day, i) => {
          const x = left + i * step;
          return (
            // biome-ignore lint/a11y/noInteractiveElementToNoninteractiveRole: a chart bar has a name and can be focused to reveal its value.
            <g
              key={day.date}
              role="img"
              tabIndex={0}
              aria-label={dayLabel(day)}
              onPointerEnter={() => setHovered(day.date)}
              onPointerLeave={() => setHovered(undefined)}
              onFocus={() => {
                setHovered(undefined);
                setFocused(day.date);
              }}
              onBlur={() => setFocused(undefined)}
            >
              <rect
                x={x}
                y={top}
                width={step}
                height={baseline - top}
                fill={shown === day ? "var(--line)" : "transparent"}
              />
              <rect
                x={x + step * 0.15}
                y={y(day.count)}
                width={step * 0.7}
                height={baseline - y(day.count)}
                fill="var(--accent)"
              />
            </g>
          );
        })}
        {days.map((day, i) => {
          const last = i === days.length - 1;
          if (i !== 0 && i !== Math.floor(days.length / 2) && !last) return null;
          return (
            <text
              key={day.date}
              x={i === 0 ? left : last ? width - right : left + (i + 0.5) * step}
              y={baseline + 22}
              text-anchor={i === 0 ? "start" : last ? "end" : "middle"}
            >
              {shortDate.format(new Date(day.date))}
            </text>
          );
        })}
      </svg>
    </div>
  );
}
