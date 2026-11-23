import { useState } from "preact/hooks";

export const dayMs = 86400000;
export const isoDay = (time: number) => new Date(time).toISOString().slice(0, 10);
export type HistoryRange = { from: string; to: string };
export function presetRange(days: number, today = isoDay(Date.now())): HistoryRange {
  return { from: days ? isoDay(Date.parse(today) - (days - 1) * dayMs) : "", to: today };
}

export function RangeControls({
  range,
  first,
  change,
}: {
  range: HistoryRange;
  first: string;
  change: (value: HistoryRange) => void;
}) {
  const [editing, setEditing] = useState(false);
  const [from, setFrom] = useState("");
  const [to, setTo] = useState("");
  const today = isoDay(Date.now());
  const label = (value: string) =>
    new Date(value).toLocaleDateString(undefined, {
      month: "short",
      day: "numeric",
      year: "numeric",
      timeZone: "UTC",
    });
  return (
    <div style={{ marginBottom: 12 }}>
      <div class="row" style={{ flexWrap: "wrap", gap: 4 }}>
        {[7, 30, 90, 0].map((days) => {
          const preset = presetRange(days, today);
          return (
            <button
              type="button"
              class="btn sm"
              aria-pressed={range.from === preset.from && range.to === preset.to}
              onClick={() => {
                change(preset);
                setEditing(false);
              }}
            >
              {days ? `${days}D` : "All"}
            </button>
          );
        })}
        <button
          type="button"
          class="btn sm"
          aria-expanded={editing}
          onClick={() => {
            setFrom(range.from || first);
            setTo(range.to);
            setEditing(!editing);
          }}
        >
          Custom
        </button>
        <small style={{ color: "var(--muted)", marginLeft: "auto" }}>
          {label(range.from || first)} – {label(range.to)} · UTC
        </small>
      </div>
      {editing && (
        <form
          class="row"
          style={{ flexWrap: "wrap", marginTop: 8 }}
          onSubmit={(e) => {
            e.preventDefault();
            change({ from, to });
            setEditing(false);
          }}
        >
          <label>
            From{" "}
            <input
              type="date"
              required
              value={from}
              max={to || today}
              onInput={(e) => setFrom(e.currentTarget.value)}
            />
          </label>
          <label>
            To{" "}
            <input
              type="date"
              required
              value={to}
              min={from}
              max={today}
              onInput={(e) => setTo(e.currentTarget.value)}
            />
          </label>
          <button class="btn sm" type="submit">
            Apply
          </button>
        </form>
      )}
    </div>
  );
}
