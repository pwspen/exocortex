import type { ComponentChildren } from "preact";
import { useEffect, useRef, useState } from "preact/hooks";
import type { Commit, LOCPoint, ProjectDetail } from "../shared/api";
import { api } from "../shared/api";
import { EditBars } from "../shared/components";
import { CodeMap } from "./code-map";
import { DailyCommits } from "./daily-commits";
import "./history.css";

// The LOC chart and the commit list share hover by commit.
const W = 800;
const L = 44;
const colX = (i: number, n: number) => L + (i / Math.max(n - 1, 1)) * (W - L - 10);

type HistoryAxis = "commits" | "time";
export function historyPositions(points: LOCPoint[], axis: HistoryAxis): number[] {
  // Long histories are sampled, so commits are spaced by their position in history.
  const values = points.map((p, i) => (axis === "time" ? p.time : (p.n ?? i + 1)));
  const min = Math.min(...values);
  const span = Math.max(...values) - min;
  return points.map((_, i) =>
    Number.isFinite(span) && span > 0
      ? L + (((values[i] ?? min) - min) / span) * (W - L - 10)
      : colX(i, points.length),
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
  positions,
  axis,
}: {
  points: LOCPoint[];
  hover: number | null;
  langs: string[];
  positions: number[];
  axis: HistoryAxis;
}) {
  const H = 170;
  const B = 22;
  const last = points[points.length - 1];
  if (!last) return null;
  const maxY = Math.max(...points.map((p) => p.total), 1);
  const ticks = [0, maxY / 2, maxY].map((v) => Math.round(v));
  const x = (i: number) => positions[i] ?? L;
  const y = (v: number) => H - B - (v / maxY) * (H - B - 10);
  const line = (value: (p: LOCPoint) => number) =>
    points.map((p, i) => `${i ? "L" : "M"}${x(i).toFixed(1)} ${y(value(p)).toFixed(1)}`).join("");
  const path = line((p) => p.total);
  const shown = hover === null ? null : (points[hover] ?? null);
  const shownX = hover === null ? 0 : x(hover);
  return (
    <div class="chart">
      <svg
        viewBox={`0 0 ${W} ${H}`}
        preserveAspectRatio="none"
        role="img"
        aria-label={axis === "time" ? "Lines of code over time" : "Lines of code per commit"}
      >
        {ticks.map((t) => (
          <g key={t}>
            <line class="grid" x1={L} x2={W - 10} y1={y(t)} y2={y(t)} vector-effect="non-scaling-stroke" />
            <text class="axis" x={L - 6} y={y(t) + 4} text-anchor="end">
              {t.toLocaleString()}
            </text>
          </g>
        ))}
        {axis === "time" &&
          [0, 0.5, 1].map((fraction) => {
            const times = points.map((p) => p.time);
            const min = Math.min(...times);
            const max = Math.max(...times);
            const date = new Date(min + fraction * (max - min));
            return (
              <text
                class="axis"
                x={L + fraction * (W - L - 10)}
                y={H - 3}
                text-anchor={fraction === 0 ? "start" : fraction === 1 ? "end" : "middle"}
              >
                {max - min < 86400000
                  ? date.toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" })
                  : date.toLocaleDateString()}
              </text>
            );
          })}
        {langs.map((l) => (
          <path
            key={l}
            class="lang"
            style={{ stroke: langColor(l) }}
            d={line((p) => langCount(p, l, langs))}
            vector-effect="non-scaling-stroke"
          />
        ))}
        <path class="line" d={path} vector-effect="non-scaling-stroke" />
        {shown && (
          <>
            <line class="cross" x1={shownX} x2={shownX} y1={10} y2={H} vector-effect="non-scaling-stroke" />
            <circle class="mark" cx={shownX} cy={y(shown.total)} r={4} />
          </>
        )}
      </svg>
      {shown && (
        <div class="tip" style={{ left: `min(${(shownX / W) * 100}%, calc(100% - 220px))` }}>
          {shown.total.toLocaleString()} lines · {shown.commit.slice(0, 7)} ·{" "}
          {new Date(shown.time).toLocaleDateString()}
          {langs.map((l) => (
            <div key={l} class="tip-lang">
              <i class="loc-swatch" style={{ background: langColor(l) }} />
              {l} <b>{langCount(shown, l, langs).toLocaleString()}</b>
            </div>
          ))}
        </div>
      )}
    </div>
  );
}

// syncLabel summarizes GitHub sync for the project's subtitle. Errors show
// separately, as a notice.
type CommitHover = { hovered?: string | null; onHover?: (sha: string | null) => void };

function CodePlots({ plots }: { plots: { id: string; label: string; content: ComponentChildren }[] }) {
  const [selected, setSelected] = useState(plots[0]?.id);
  return (
    <div class="code-plots">
      <fieldset class="row code-plots-options" aria-label="Code plots">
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
      <div class="code-plots-body">
        {plots.map(({ id, content }) => (
          <div key={id} class="code-plots-panel" hidden={id !== selected}>
            {content}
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
}: { points: LOCPoint[]; pending?: number; slug: string } & CommitHover) {
  const key = `exo.history-axis.${slug}`;
  const [axis, setAxis] = useState<HistoryAxis>(() => {
    try {
      return localStorage.getItem(key) === "time" ? "time" : "commits";
    } catch {
      return "commits";
    }
  });
  const positions = historyPositions(points, axis);
  const index = points.findIndex((p) => p.commit === hovered);
  const hover = index < 0 ? null : index;
  const box = useRef<HTMLDivElement>(null);
  const last = points[points.length - 1];
  if (!last) {
    return <p class="sub">{pending ? `Counting ${pending} commits…` : "No line counts available."}</p>;
  }
  const move = (e: MouseEvent) => {
    const r = box.current?.getBoundingClientRect();
    if (!r) return;
    const x = ((e.clientX - r.left) / r.width) * W;
    onHover?.(points[historyNearest(positions, x)]?.commit ?? null);
  };
  const lines = points.length > 1 ? langLines(points) : [];
  const langs = lines.length
    ? lines.map((l) => [l, langCount(last, l, lines)] as const)
    : Object.entries(last.by_lang ?? {}).sort((a, b) => b[1] - a[1]);
  return (
    <div>
      <div class="row">
        <span class="stat">{last.total.toLocaleString()}</span>
        <span class="sub" style={{ margin: 0 }}>
          lines of code{langs.length > 0 ? ":" : ""}
          {langs.map(([l, n], i) => (
            <span key={l}>
              {i ? ", " : " "}
              {lines.length > 0 && <i class="loc-swatch" style={{ background: langColor(l) }} />}
              {l} {n.toLocaleString()}
            </span>
          ))}
        </span>
      </div>
      <button
        type="button"
        class="history-axis"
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
      {pending ? <p class="sub">Counting {pending} more commits…</p> : null}
      {points.length > 1 && (
        // biome-ignore lint/a11y/noStaticElementInteractions: hover only; the table of values is in the stat above
        <div ref={box} onMouseMove={move} onMouseLeave={() => onHover?.(null)}>
          <LOCChart points={points} hover={hover} langs={lines} positions={positions} axis={axis} />
        </div>
      )}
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

export function ProjectHistory({ d, tick }: { d: ProjectDetail; tick: number }) {
  const slug = d.project.slug;
  const [hovered, setHovered] = useState<string | null>(null);
  return (
    <div class="page project-page">
      <div class="project-main">
        <h2>Code</h2>
        {d.loc_error && <div class="notice bad">{d.loc_error}</div>}
        <CodePlots
          key={slug}
          plots={[
            {
              id: "lines",
              label: "Lines of code",
              content: (
                <History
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
              content: <CodeMap snapshot={d.loc_snapshot} rootName={d.project.name} />,
            },
            {
              id: "commits",
              label: "Commits per day",
              content: <DailyCommits days={d.commits_per_day} />,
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
