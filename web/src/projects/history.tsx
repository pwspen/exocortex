import type { ComponentChildren } from "preact";
import { useEffect, useRef, useState } from "preact/hooks";
import type { StartChat } from "../chat/start";
import type { Commit, LOCPoint, ProjectDetail } from "../shared/api";
import { api } from "../shared/api";
import { EditBars } from "../shared/components";
import { ActivityPlot } from "./activity-plot";
import { CodeMap, coveragePct } from "./code-map";
import { CodeTimeline } from "./code-timeline";
import { FrictionPanel } from "./friction";
import { dayMs, type HistoryRange, RangeControls } from "./history-range";
import { compact, frameStyle, gridTicks, panelStyle, svgStyle, usePlotSize } from "./plot-frame";
import "./history.css";

// The LOC chart and the commit list share hover by commit.
const W = 800;
const L = 44;

type HistoryAxis = "commits" | "time";
export function historyPositions(
  points: LOCPoint[],
  axis: HistoryAxis,
  width = W,
  range?: HistoryRange,
): number[] {
  // Long histories are sampled, so commits are spaced by their position in history.
  const values = points.map((p, i) => (axis === "time" ? p.time : (p.n ?? i + 1)));
  const timed = axis === "time" && range;
  const min = timed ? Date.parse(timed.from) : Math.min(...values);
  const span = (timed ? Date.parse(timed.to) + dayMs : Math.max(...values)) - min;
  if (timed && values.length) values[0] = min; // The opening tree can predate this window.
  return points.map((_, i) =>
    Number.isFinite(span) && span > 0
      ? L + (((values[i] ?? min) - min) / span) * (width - L - 10)
      : L + (i / Math.max(points.length - 1, 1)) * (width - L - 10),
  );
}
export function historyNearest(positions: number[], x: number): number {
  return positions.reduce(
    (best, value, i) => (Math.abs(value - x) < Math.abs((positions[best] ?? x) - x) ? i : best),
    0,
  );
}

const otherLang = "Other";

// A fixed palette slot per language, the same table as langSlots in plot.go.
const langSlots: Record<string, number> = {
  Go: 1,
  TypeScript: 2,
  Python: 3,
  JavaScript: 4,
  Rust: 5,
  CSS: 6,
  HTML: 7,
  Shell: 8,
  C: 5,
  "C++": 6,
  Java: 7,
  Kotlin: 8,
  Swift: 1,
  Ruby: 2,
  SQL: 3,
};

export const langColor = (lang: string) =>
  langSlots[lang] ? `var(--lang-${langSlots[lang]})` : "var(--lang-other)";

// langLines mirrors plot.go: languages that ever reach 2% of the peak total,
// largest now first, then Other. One language gets none, since it is the total.
export function langLines(points: LOCPoint[]): string[] {
  const last = points[points.length - 1];
  if (!last) return [];
  let peak = 0;
  const top: Record<string, number> = {};
  for (const p of points) {
    peak = Math.max(peak, p.total);
    for (const [l, n] of Object.entries(p.by_lang ?? {})) top[l] = Math.max(top[l] ?? 0, n);
  }
  const all = Object.entries(top).filter(([, n]) => n > 0);
  const shown = all.filter(([, n]) => n * 50 >= peak).map(([l]) => l);
  const now = (l: string) => last.by_lang?.[l] ?? 0;
  shown.sort((a, b) => now(b) - now(a) || (a < b ? -1 : 1));
  if (all.length > shown.length) shown.push(otherLang);
  return shown.length < 2 ? [] : shown;
}

// langCount is one line's value; Other is what the shown languages leave.
export function langCount(p: LOCPoint, lang: string, shown: string[]): number {
  if (lang !== otherLang) return p.by_lang?.[lang] ?? 0;
  return shown.reduce((n, l) => n - (p.by_lang?.[l] ?? 0), p.total);
}

function LOCChart({
  points,
  hover,
  langs,
  axis,
  range,
  onHover,
}: {
  points: LOCPoint[];
  hover: number | null;
  langs: string[];
  axis: HistoryAxis;
  range: HistoryRange;
  onHover?: (sha: string | null) => void;
}) {
  const { ref, width: W, height: H } = usePlotSize();
  const positions = historyPositions(points, axis, W, range);
  const B = 24;
  const ticks = gridTicks(Math.max(...points.map((p) => p.total)), H);
  const maxY = ticks.at(-1) ?? 1;
  const x = (i: number) => positions[i] ?? L;
  const y = (v: number) => H - B - (v / maxY) * (H - B - 10);
  const path = (value: (p: LOCPoint) => number) => {
    const segments = points.map((point, i) => {
      const px = x(i).toFixed(1),
        py = y(value(point)).toFixed(1);
      if (!i) return `M${px} ${py}`;
      // Between consecutive commits the tree is constant. Interpolate across sampled history.
      return point.n === (points[i - 1]?.n ?? 0) + 1 ? `H${px}V${py}` : `L${px} ${py}`;
    });
    if (axis === "time") segments.push(`H${W - 10}`);
    return segments.join("");
  };
  const start = Date.parse(range.from);
  const duration = Date.parse(range.to) + dayMs - start;
  const firstN = points[0]?.n ?? 0,
    lastN = points.at(-1)?.n ?? firstN;
  const subdivisions = Math.max(1, Math.min(6, Math.floor(W / 90) - 1));
  const domainSteps = axis === "commits" ? lastN - firstN : duration === dayMs ? 24 : duration / dayMs - 1;
  const steps = Math.max(0, Math.min(subdivisions, domainSteps));
  const shown = hover === null ? null : (points[hover] ?? null);
  const shownX = hover === null ? 0 : x(hover);
  // Coverage shares the plot on its own 0–100% scale, drawn only through the commits whose tests ran.
  const yCov = (c: { covered: number; total: number }) => H - B - (c.covered / c.total) * (H - B - 10);
  const coverage = points
    .map((p, i) => (p.coverage?.total ? `${x(i).toFixed(1)} ${yCov(p.coverage).toFixed(1)}` : ""))
    .filter(Boolean);
  const coveragePath = coverage.length ? `M${coverage.join("L")}` : "";
  return (
    // biome-ignore lint/a11y/noStaticElementInteractions: The commit list also exposes hover through keyboard focus.
    <div
      ref={ref}
      class="chart"
      style={frameStyle}
      onMouseMove={(e) => {
        const px = e.clientX - e.currentTarget.getBoundingClientRect().left;
        onHover?.(points[historyNearest(positions, px)]?.commit ?? null);
      }}
      onMouseLeave={() => onHover?.(null)}
    >
      <svg
        viewBox={`0 0 ${W} ${H}`}
        style={svgStyle}
        role="img"
        aria-label={axis === "time" ? "Lines of code over time" : "Lines of code per commit"}
      >
        {ticks.map((t) => (
          <g key={t}>
            <line class="grid" x1={L} x2={W - 10} y1={y(t)} y2={y(t)} vector-effect="non-scaling-stroke" />
            <text class="axis" x={L - 6} y={y(t) + 4} text-anchor="end">
              {compact(t)}
            </text>
          </g>
        ))}
        {Array.from({ length: steps + 1 }, (_, i) => {
          const f = i / Math.max(steps, 1);
          const date = new Date(start + f * (duration - 1));
          let label = `#${Math.round(firstN + f * (lastN - firstN))}`;
          if (axis === "time")
            label =
              duration === dayMs
                ? date.toISOString().slice(11, 16)
                : date.toLocaleDateString(
                    undefined,
                    duration > 365 * dayMs
                      ? { month: "short", year: "numeric", timeZone: "UTC" }
                      : { month: "short", day: "numeric", timeZone: "UTC" },
                  );
          return (
            <text
              key={i}
              class="axis"
              x={L + f * (W - L - 10)}
              y={H - 3}
              text-anchor={f === 0 ? "start" : f === 1 ? "end" : "middle"}
            >
              {label}
            </text>
          );
        })}
        {langs.map((l) => (
          <path
            key={l}
            class="lang"
            style={{ stroke: langColor(l) }}
            d={path((p) => langCount(p, l, langs))}
            vector-effect="non-scaling-stroke"
          />
        ))}
        <path class="line" d={path((p) => p.total)} vector-effect="non-scaling-stroke" />
        {coveragePath && (
          <>
            <path class="coverage" d={coveragePath} vector-effect="non-scaling-stroke" />
            <text class="axis" x={W - 12} y={yCov({ covered: 1, total: 1 }) + 10} text-anchor="end">
              100% covered
            </text>
          </>
        )}
        {points.length === 1 && <circle class="mark" cx={x(0)} cy={y(points[0]?.total ?? 0)} r={3} />}
        {shown && (
          <>
            <line class="cross" x1={shownX} x2={shownX} y1={10} y2={H} vector-effect="non-scaling-stroke" />
            <circle class="mark" cx={shownX} cy={y(shown.total)} r={4} />
          </>
        )}
      </svg>
      {shown && (
        <div class="tip" style={{ left: `min(${(shownX / W) * 100}%, calc(100% - 220px))` }}>
          {shown.total.toLocaleString()} lines · {shown.commit.slice(0, 7) || "Opening balance"} ·{" "}
          {new Date(shown.time).toLocaleDateString(undefined, { timeZone: "UTC" })}
          {langs.map((l) => (
            <div key={l} class="tip-lang">
              <i class="loc-swatch" style={{ background: langColor(l) }} />
              {l} <b>{langCount(shown, l, langs).toLocaleString()}</b>
            </div>
          ))}
          {shown.coverage?.total ? (
            <div class="tip-lang">
              <i class="loc-swatch coverage-swatch" />
              Coverage <b>{coveragePct(shown.coverage)}</b>
            </div>
          ) : null}
        </div>
      )}
    </div>
  );
}

type CommitHover = { hovered?: string | null; onHover?: (sha: string | null) => void };

function CodePlots({
  plots,
  controls,
  loading,
}: {
  controls: ComponentChildren;
  loading: boolean;
  plots: { id: string; label: string; content: ComponentChildren }[];
}) {
  const [selected, setSelected] = useState(plots[0]?.id);
  return (
    <div class="code-plots">
      <fieldset class="row code-plots-options" aria-label="Project history plots">
        {plots.map(({ id, label }) => (
          <button
            key={id}
            type="button"
            class="btn"
            aria-pressed={id === selected}
            onClick={() => setSelected(id)}
          >
            {label}
          </button>
        ))}
      </fieldset>
      {selected !== "files" && controls}
      <div class="code-plots-body">
        {plots.map(({ id, content }) => (
          <div key={id} class="code-plots-panel" hidden={id !== selected}>
            {loading && id !== "files" ? <p class="sub">Loading history…</p> : content}
          </div>
        ))}
      </div>
    </div>
  );
}

// History is the LOC chart, with one crosshair shared with the commit list.
function History({
  points,
  pending,
  hovered,
  onHover,
  slug,
  range,
}: { range: HistoryRange; points: LOCPoint[]; pending?: number; slug: string } & CommitHover) {
  const key = `exo.history-axis.${slug}`;
  const [axis, setAxis] = useState<HistoryAxis>(() => {
    try {
      return localStorage.getItem(key) === "commits" ? "commits" : "time";
    } catch {
      return "time";
    }
  });

  const index = points.findIndex((p) => p.commit === hovered);
  const hover = index < 0 ? null : index;
  const last = points.at(-1);
  const first = points[0];
  if (pending || !last || !first)
    return <p class="sub">{pending ? `Counting ${pending} commits…` : "No line counts available."}</p>;
  const signed = (n: number) => n.toLocaleString(undefined, { signDisplay: "exceptZero" });
  const measured = points.findLast((p) => p.coverage?.total);
  const lines = points.length > 1 ? langLines(points) : [];
  const langs = lines.length
    ? lines.map((l) => [l, langCount(last, l, lines)] as const)
    : [...new Set([...Object.keys(first.by_lang ?? {}), ...Object.keys(last.by_lang ?? {})])]
        .map((l) => [l, langCount(last, l, lines)] as const)
        .sort((a, b) => b[1] - a[1]);
  return (
    <div style={panelStyle}>
      <div class="row" style={{ alignItems: "baseline", flexWrap: "wrap" }}>
        <strong class="stat">{last.total.toLocaleString()}</strong>
        <span>lines of code</span>
        <small style={{ color: "var(--muted)" }}>{signed(last.total - first.total)} in range</small>
        {measured && (
          <small style={{ color: "var(--muted)" }}>
            <i class="loc-swatch coverage-swatch" />
            {coveragePct(measured.coverage)} covered
          </small>
        )}
        <button
          type="button"
          class="btn sm"
          style={{ marginLeft: "auto" }}
          title="Switch between equal commit spacing and elapsed time"
          onClick={() => {
            const next = axis === "commits" ? "time" : "commits";
            setAxis(next);
            try {
              localStorage.setItem(key, next);
            } catch {
              /* Storage can be unavailable. */
            }
          }}
        >
          X-axis: {axis === "commits" ? "Commits" : "Date & time"} ⇄
        </button>
      </div>
      <div class="row" style={{ gap: 10, flexWrap: "wrap" }}>
        {langs.map(([l, n]) => (
          <small key={l}>
            <i class="loc-swatch" style={{ background: langColor(l) }} />
            {l} {n.toLocaleString()} ({signed(n - langCount(first, l, lines))})
          </small>
        ))}
      </div>

      <LOCChart points={points} hover={hover} langs={lines} axis={axis} range={range} onHover={onHover} />
    </div>
  );
}

export function CommitRow({ commit: c, hovered, onHover }: { commit: Commit } & CommitHover) {
  return (
    <details
      class={`history-commit ${hovered === c.sha ? "highlighted" : ""}`}
      onMouseEnter={() => onHover?.(c.sha)}
      onMouseLeave={() => onHover?.(null)}
      onFocusIn={() => onHover?.(c.sha)}
      onFocusOut={() => onHover?.(null)}
    >
      <summary>
        <EditBars adds={c.adds} dels={c.dels} />
        <span class="history-title">{c.title}</span>
      </summary>
      <div class="history-description">
        <div class="sub">
          {c.sha.slice(0, 8)} · {new Date(c.time).toLocaleString()}
        </div>
        <strong>{c.title}</strong>
        {c.body && <p>{c.body}</p>}
        {c.chat && <a href={`#/c/${c.chat}`}>Open conversation</a>}
      </div>
    </details>
  );
}
// Fetch the displayed depth plus one sentinel from fixed-size API pages.
export async function historyRows(
  page: (skip: number) => Promise<Commit[]>,
  limit: number,
): Promise<Commit[]> {
  const rows: Commit[] = [];
  while (rows.length < limit) {
    const next = await page(rows.length);
    rows.push(...next.slice(0, 30));
    if (next.length <= 30) break;
    if (rows.length >= limit) {
      rows.push(...next.slice(30, 31));
      break;
    }
  }
  return rows;
}

function CommitHistory({
  slug,
  base,
  tick,
  hovered,
  onHover,
}: { slug: string; base: string; tick: number } & CommitHover) {
  const [commits, setCommits] = useState<Commit[]>([]);
  const [more, setMore] = useState(false);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState("");
  const depth = useRef(30);
  const request = useRef(0);
  const refresh = async (limit: number) => {
    const version = ++request.current;
    setLoading(true);
    setError("");
    try {
      const rows = await historyRows(
        (skip) => api<Commit[]>(`/api/projects/${slug}/history?skip=${skip}`),
        limit,
      );
      if (version !== request.current) return;
      setCommits(rows.slice(0, limit));
      setMore(rows.length > limit);
    } catch (e) {
      if (version === request.current) setError(String(e));
    } finally {
      if (version === request.current) setLoading(false);
    }
  };
  useEffect(() => {
    void refresh(depth.current);
    return () => {
      request.current++;
    };
  }, [slug, base, tick]);
  const load = () => {
    depth.current += 30;
    void refresh(depth.current);
  };
  return (
    <section class="project-history" aria-label="Recent commits">
      <h2>Recent commits</h2>
      <p class="sub">{base}</p>
      {error && <div class="notice bad">{error}</div>}
      {commits.map((c) => (
        <CommitRow key={c.sha} commit={c} hovered={hovered} onHover={onHover} />
      ))}
      {!commits.length && !error && <p class="sub">{loading ? "Loading commits…" : "No commits to show."}</p>}
      {more && (
        <button type="button" class="btn" disabled={loading} onClick={load}>
          {loading ? "Loading…" : "Load more"}
        </button>
      )}
    </section>
  );
}

export function ProjectHistory({
  d,
  tick,
  range,
  change,
  loading,
  startChat,
}: {
  d: ProjectDetail;
  tick: number;
  range: HistoryRange;
  change: (r: HistoryRange) => void;
  loading: boolean;
  startChat: StartChat;
}) {
  const slug = d.project.slug;
  const first =
    [d.loc_start, d.usage_start, range.to].filter((date): date is string => !!date).sort()[0] ?? range.to;
  const bounds = { ...range, from: range.from || first };
  const [hovered, setHovered] = useState<string | null>(null);
  return (
    <div class="page project-page">
      <div class="project-main">
        <h2>Project history</h2>

        <CodePlots
          key={slug}
          controls={<RangeControls range={range} first={first} change={change} />}
          loading={loading}
          plots={[
            {
              id: "lines",
              label: "Lines of code",
              content: d.loc_error ? (
                <p class="notice bad">{d.loc_error}</p>
              ) : (
                <History
                  range={bounds}
                  slug={slug}
                  points={d.loc ?? []}
                  pending={d.loc_pending}
                  hovered={hovered}
                  onHover={setHovered}
                />
              ),
            },
            {
              id: "files",
              label: "Code by folder and file",
              content: <CodeMap snapshot={d.loc_snapshot} coverage={d.coverage} rootName={d.project.name} />,
            },
            {
              id: "timeline",
              label: "Code over time",
              content: d.loc_error ? (
                <p class="notice bad">{d.loc_error}</p>
              ) : (
                <CodeTimeline
                  slug={slug}
                  range={bounds}
                  rootName={d.project.name}
                  version={`${d.loc_pending ?? 0}:${d.loc?.length ?? 0}:${d.loc?.[d.loc.length - 1]?.commit ?? ""}`}
                />
              ),
            },
            {
              id: "commits",
              label: "Commits",
              content:
                d.loc_error && !d.loc_start ? (
                  <p class="notice bad">{d.loc_error}</p>
                ) : (
                  <ActivityPlot mode="commits" range={bounds} commits={d.commits_per_day ?? []} usage={[]} />
                ),
            },
            {
              id: "usage",
              label: "Usage",
              content: d.usage_error ? (
                <p class="notice bad">{d.usage_error}</p>
              ) : (
                <ActivityPlot mode="usage" range={bounds} usage={d.usage_days ?? []} commits={[]} />
              ),
            },
            {
              id: "friction",
              label: "Friction",
              content: (
                <FrictionPanel
                  slug={slug}
                  range={bounds}
                  friction={d.friction}
                  commits={d.commits_per_day ?? []}
                  error={d.friction_error}
                  startChat={startChat}
                />
              ),
            },
          ]}
        />
      </div>
      <CommitHistory
        key={`${slug}:${d.project.base}`}
        slug={slug}
        base={d.project.base}
        tick={tick}
        hovered={hovered}
        onHover={setHovered}
      />
    </div>
  );
}
