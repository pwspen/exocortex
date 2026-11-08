import { useEffect, useRef, useState } from "preact/hooks";
import type { AppState, UsageReport, UsageRow } from "../shared/api";
import { api } from "../shared/api";
import { Gauge } from "../shared/components";
import { fail, showToast } from "../shared/events";
import { compact, money, quotaName } from "../shared/format";
import "./usage.css";

type Measure = "billed" | "equivalent" | "tokens";

const measures: { id: Measure; label: string }[] = [
  { id: "billed", label: "Billed" },
  { id: "equivalent", label: "API equivalent" },
  { id: "tokens", label: "Tokens" },
];

const showMeasure = (m: Measure, n: number) => (m === "tokens" ? compact(n) : money(n));

// The next round number at or above n, so the axis reads cleanly.
function roundUp(n: number): number {
  const e = 10 ** Math.floor(Math.log10(n));
  const f = n / e;
  return (f <= 1 ? 1 : f <= 2 ? 2 : f <= 5 ? 5 : 10) * e;
}

function UsageBars({ report, measure }: { report: UsageReport; measure: Measure }) {
  const [hover, setHover] = useState<number | null>(null);
  const box = useRef<HTMLDivElement>(null);
  const rows = report.buckets;
  const peak = Math.max(...rows.map((r) => r[measure]), 0);
  if (peak === 0) return <div class="empty">Nothing to show for this measure in this period.</div>;
  const top = roundUp(peak);
  const shortTimes = report.period === "hour" || report.period === "day";
  const when = (r: UsageRow) => {
    const d = new Date(Number(r.key));
    return shortTimes
      ? d.toLocaleTimeString([], { hour: "numeric", minute: "2-digit" })
      : d.toLocaleDateString([], { month: "short", day: "numeric" });
  };
  const move = (e: MouseEvent) => {
    const r = box.current?.getBoundingClientRect();
    if (r) setHover(Math.min(Math.floor(((e.clientX - r.left) / r.width) * rows.length), rows.length - 1));
  };
  const shown = hover === null ? undefined : rows[hover];
  const first = rows[0];
  const last = rows[rows.length - 1];
  return (
    <div class="usage-chart">
      <div class="usage-axis">
        <span>{showMeasure(measure, top)}</span>
        <span>{showMeasure(measure, top / 2)}</span>
        <span>{showMeasure(measure, 0)}</span>
      </div>
      <div class="usage-plot">
        {/* biome-ignore lint/a11y/noStaticElementInteractions: hover only; the tables below hold the same data */}
        <div ref={box} class="usage-bars" onMouseMove={move} onMouseLeave={() => setHover(null)}>
          {rows.map((r) => (
            <div key={r.key} class="usage-slot">
              {r[measure] > 0 && <i style={{ height: `${(r[measure] / top) * 100}%` }} />}
            </div>
          ))}
          {shown && hover !== null && (
            <div class="tip" style={{ left: `min(${(hover / rows.length) * 100}%, calc(100% - 170px))` }}>
              {when(shown)} · {showMeasure(measure, shown[measure])}
            </div>
          )}
        </div>
        {first && last && (
          <div class="usage-times">
            <span>{when(first)}</span>
            <span>{when(last)}</span>
          </div>
        )}
      </div>
    </div>
  );
}

function UsageTable({ title, rows, link }: { title: string; rows: UsageRow[]; link?: boolean }) {
  if (rows.length === 0) return null;
  return (
    <>
      <h2>{title}</h2>
      <table class="usage-table">
        <thead>
          <tr>
            <th />
            <th>Billed</th>
            <th>API equivalent</th>
            <th>In</th>
            <th>Out</th>
            <th>Cache read</th>
            <th>Cache write</th>
          </tr>
        </thead>
        <tbody>
          {rows.map((r) => (
            <tr key={r.key}>
              <td>{link ? <a href={`#/c/${r.key}`}>{r.label}</a> : r.label}</td>
              <td>
                {money(r.billed)}
                {r.unknown_billed ? " + unknown" : ""}
              </td>
              <td>
                {money(r.equivalent)}
                {r.unknown_equivalent ? " + unknown" : ""}
              </td>
              <td>{compact(r.input)}</td>
              <td>{compact(r.output)}</td>
              <td>{compact(r.cache_read)}</td>
              <td>{compact(r.cache_write)}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </>
  );
}

export function UsagePage({
  state,
  tick,
  onSaved,
}: {
  state: AppState | null;
  tick: number;
  onSaved: () => void;
}) {
  const [period, setPeriod] = useState("week");
  const [measure, setMeasure] = useState<Measure>("billed");
  const [report, setReport] = useState<UsageReport | null>(null);
  const [limit, setLimit] = useState("");
  const [budgetPeriod, setBudgetPeriod] = useState("");
  const meter = state?.meter;
  useEffect(() => {
    api<UsageReport>(`/api/usage?period=${period}`).then(setReport).catch(fail);
  }, [period, tick]);
  const shownLimit = limit || String(meter?.limit ?? "");
  const shownPeriod = budgetPeriod || meter?.period || "day";
  const saveBudget = async () => {
    try {
      await api("/api/usage/budget", "PUT", { limit: Number(shownLimit), period: shownPeriod });
      onSaved();
      showToast("Saved");
    } catch (e) {
      fail(e);
    }
  };
  return (
    <div class="page">
      <h1>Usage</h1>
      <p class="sub">
        Billed is what API logins cost. API equivalent prices subscription use at API rates, which is useful
        for comparison but isn't money you paid.
      </p>
      <div class="pills" style={{ marginBottom: 14 }}>
        {[
          ["hour", "Hour"],
          ["day", "Day"],
          ["week", "Week"],
          ["month", "Month"],
          ["all", "All"],
        ].map(([id, label]) => (
          <button
            key={id}
            type="button"
            class={`pill ${period === id ? "on" : ""}`}
            onClick={() => setPeriod(id ?? "week")}
          >
            {label}
          </button>
        ))}
      </div>
      {report && report.period === period && (
        <>
          <div class="tiles">
            <div>
              <div class="stat">
                {money(report.total.billed)}
                {report.total.unknown_billed ? " + unknown" : ""}
              </div>
              <div class="sub">Billed</div>
            </div>
            <div>
              <div class="stat">
                {money(report.total.equivalent)}
                {report.total.unknown_equivalent ? " + unknown" : ""}
              </div>
              <div class="sub">API equivalent</div>
            </div>
            <div>
              <div class="stat">{compact(report.total.tokens)}</div>
              <div class="sub">Tokens</div>
            </div>
            <div>
              <div class="stat">{compact(report.total.cache_read)}</div>
              <div class="sub">Cached tokens read</div>
            </div>
          </div>
          {meter && meter.quota.length > 0 && (
            <>
              <h2>Subscription limits</h2>
              {meter.quota.map((q) => (
                <div key={`${q.agent}/${q.name}`} class="quota">
                  <span>
                    {state?.agents.find((a) => a.id === q.agent)?.name ?? q.agent ?? "Claude"}{" "}
                    {quotaName(q.name)}
                  </span>
                  <Gauge used={q.used} />
                  <span>
                    {Math.round(q.used * 100)}% · resets{" "}
                    {new Date(q.resets).toLocaleString([], {
                      weekday: "short",
                      hour: "numeric",
                      minute: "2-digit",
                    })}
                  </span>
                </div>
              ))}
            </>
          )}
          {report.total.turns === 0 ? (
            <div class="empty">No agent turns in this period.</div>
          ) : (
            <>
              <h2 class="row">
                Over time
                <span class="spacer" />
                <span class="pills">
                  {measures.map((m) => (
                    <button
                      key={m.id}
                      type="button"
                      class={`pill ${measure === m.id ? "on" : ""}`}
                      onClick={() => setMeasure(m.id)}
                    >
                      {m.label}
                    </button>
                  ))}
                </span>
              </h2>
              <UsageBars report={report} measure={measure} />
              <UsageTable title="Projects" rows={report.projects} />
              <UsageTable title="Models" rows={report.models} />
              <UsageTable title="Biggest chats" rows={report.chats} link />
              <UsageTable title="Dictation, decisions and small tasks" rows={report.flows ?? []} />
            </>
          )}
        </>
      )}
      <h2>Budget bar</h2>
      <p class="sub">The bar at the top of the app shows billed dollars against this limit.</p>
      <div class="row">
        <label class="row">
          Limit in dollars
          <input
            class="field"
            style={{ width: 90 }}
            type="number"
            min="0"
            step="any"
            value={shownLimit}
            onInput={(e) => setLimit(e.currentTarget.value)}
          />
        </label>
        <label class="row">
          Over the last
          <select
            class="field"
            style={{ width: "auto" }}
            value={shownPeriod}
            onChange={(e) => setBudgetPeriod(e.currentTarget.value)}
          >
            <option value="hour">Hour</option>
            <option value="day">Day</option>
            <option value="week">Week</option>
            <option value="month">Month</option>
          </select>
        </label>
        <button type="button" class="btn primary" onClick={saveBudget}>
          Save
        </button>
      </div>
    </div>
  );
}
