import { useEffect, useRef, useState } from "preact/hooks";
import { Composer } from "../chat/composer";
import { newChatItems } from "../chat/tray";
import type {
  AppState,
  Attachment,
  Chat,
  CheckPolicy,
  CheckResult,
  Commit,
  ContextItem,
  Lane,
  LOCPoint,
  ProjectDetail,
  SessionInfo,
  SyncState,
} from "../shared/api";
import { api, post } from "../shared/api";
import { chatDot } from "../shared/chat";
import { ChatRow, EditBars } from "../shared/components";
import { fail, showToast } from "../shared/events";
import { ago } from "../shared/format";
import { checksShown, ProjectChecks, showChecks } from "./checks";
import "./project.css";

// The LOC chart and branch lanes share the selected horizontal scale.
const W = 800;
const L = 44;
const colX = (i: number, n: number) => L + (i / Math.max(n - 1, 1)) * (W - L - 10);

type HistoryAxis = "commits" | "time";
export function historyPositions(points: LOCPoint[], axis: HistoryAxis): number[] {
  const times = points.map((p) => p.time);
  const min = Math.min(...times);
  const span = Math.max(...times) - min;
  return points.map((_, i) =>
    axis === "time" && Number.isFinite(span) && span > 0
      ? L + (((times[i] ?? min) - min) / span) * (W - L - 10)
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
export function syncLabel(s: SyncState | undefined): string {
  if (!s) return "syncing with GitHub";
  if (s.ahead > 0 && s.behind > 0) return "diverged from GitHub";
  if (s.ahead > 0) return `${s.ahead} to push`;
  if (s.behind > 0) return `${s.behind} to pull`;
  return s.synced ? `synced ${ago(s.synced)}` : "not synced yet";
}

// laneRows stacks lanes that overlap in time onto separate rows, filling the
// first row that is free by the time each lane forks. Open lanes run to n.
export function laneRows(lanes: Lane[], n: number): number[] {
  const rows = new Array<number>(lanes.length).fill(0);
  const ends: number[] = [];
  const order = lanes.map((_, i) => i).sort((a, b) => (lanes[a]?.from ?? 0) - (lanes[b]?.from ?? 0));
  for (const i of order) {
    const l = lanes[i];
    if (!l) continue;
    const end = l.to < 0 ? n : Math.max(l.to, l.from + 1);
    let r = ends.findIndex((e) => e < l.from);
    if (r < 0) r = ends.length;
    ends[r] = end;
    rows[i] = r;
  }
  return rows;
}

const laneClass = (l: Lane) =>
  l.status === "merged"
    ? "merged"
    : l.status === "closed"
      ? "closed"
      : l.status === "working"
        ? "working"
        : "open";

function BranchLanes({
  points,
  lanes,
  hover,
  positions,
}: {
  points: LOCPoint[];
  lanes: Lane[];
  hover: number | null;
  positions: number[];
}) {
  const [over, setOver] = useState<number | null>(null);
  const n = points.length;
  if (n < 2) return null;
  const rows = laneRows(lanes, n);
  const T = 8;
  const R = 16;
  const H = T + (Math.max(-1, ...rows) + 1) * R + 6;
  const x = (i: number) => positions[Math.max(0, Math.min(n - 1, i))] ?? L;
  const now = W - 4;
  const dot = (cx: number, cy: number, cls: string, key: string | number) => (
    <line key={key} class={`dot ${cls}`} x1={cx} x2={cx} y1={cy} y2={cy} vector-effect="non-scaling-stroke" />
  );
  return (
    <div class="chart lanes">
      <svg
        viewBox={`0 0 ${W} ${H}`}
        preserveAspectRatio="none"
        style={{ height: `${H}px` }}
        role="img"
        aria-label="Chats and branches beside the base"
      >
        <line class="trunk" x1={x(0)} x2={x(n - 1)} y1={T} y2={T} vector-effect="non-scaling-stroke" />
        {n <= 200 && points.map((p, i) => dot(x(i), T, "base", p.commit))}
        {lanes.map((l, i) => {
          const y = T + ((rows[i] ?? 0) + 1) * R;
          const a = x(l.from);
          const b = l.to < 0 ? now : x(l.to);
          const d = Math.min(10, (b - a) / 3);
          const back = l.to < 0 ? "" : ` C${b - d / 2} ${y} ${b} ${y} ${b} ${T}`;
          const path = `M${a} ${T} C${a} ${y} ${a + d / 2} ${y} ${a + d} ${y} L${l.to < 0 ? b : b - d} ${y}${back}`;
          const cls = laneClass(l);
          const click = l.chat
            ? () => {
                location.hash = `#/c/${l.chat}`;
              }
            : undefined;
          return (
            // biome-ignore lint/a11y/noStaticElementInteractions: a shortcut; the same chats are listed below
            <g
              key={l.chat ?? `${l.name}-${l.to}`}
              class={`lane ${cls} ${over === i ? "over" : ""} ${click ? "link" : ""}`}
              onMouseEnter={() => setOver(i)}
              onMouseLeave={() => setOver(null)}
              onClick={click}
            >
              <path class="hit" d={path} vector-effect="non-scaling-stroke" />
              <path class="bar" d={path} vector-effect="non-scaling-stroke" />
              {(l.commits ?? []).map((c) => dot(x(c), y, cls, c))}
              {l.to < 0 && dot(now, y, cls, "now")}
            </g>
          );
        })}
        {hover !== null && (
          <line class="cross" x1={x(hover)} x2={x(hover)} y1={0} y2={H} vector-effect="non-scaling-stroke" />
        )}
      </svg>
    </div>
  );
}

// History is the LOC chart with the branch lanes under it, one crosshair across both.
type CommitHover = { hovered?: string | null; onHover?: (sha: string | null) => void };

function History({
  points,
  lanes,
  hovered,
  onHover,
  slug,
}: { points: LOCPoint[]; lanes: Lane[]; slug: string } & CommitHover) {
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
  if (!last) return null;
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
      {points.length > 1 && (
        // biome-ignore lint/a11y/noStaticElementInteractions: hover only; the table of values is in the stat above
        <div ref={box} onMouseMove={move} onMouseLeave={() => onHover?.(null)}>
          <LOCChart points={points} hover={hover} langs={lines} positions={positions} axis={axis} />
          <BranchLanes points={points} lanes={lanes} hover={hover} positions={positions} />
        </div>
      )}
    </div>
  );
}

export function ImportSessions({ slug }: { slug: string }) {
  const [list, setList] = useState<SessionInfo[] | null>(null);
  const [picked, setPicked] = useState<Set<string>>(new Set());
  const [busy, setBusy] = useState(false);
  useEffect(() => {
    api<SessionInfo[]>(`/api/projects/${slug}/sessions`).then(setList).catch(fail);
  }, [slug]);
  if (!list) return <div class="page sub">Reading Claude Code sessions</div>;
  const available = list.filter((s) => !s.imported);
  const toggle = (id: string) => {
    const next = new Set(picked);
    if (!next.delete(id)) next.add(id);
    setPicked(next);
  };
  const chosen = available.filter((s) => picked.has(s.id));
  const redactions = chosen.reduce((n, s) => n + s.redactions, 0);
  const images = chosen.reduce((n, s) => n + s.images, 0);
  const run = async () => {
    setBusy(true);
    try {
      const r = await post<{ imported: number }>(`/api/projects/${slug}/sessions`, { sessions: [...picked] });
      showToast(`Imported ${r.imported} ${r.imported === 1 ? "chat" : "chats"}`);
      location.hash = `#/p/${slug}`;
    } catch (e) {
      fail(e);
    } finally {
      setBusy(false);
    }
  };
  return (
    <div class="page">
      <h1>Import Claude Code chats</h1>
      <p class="sub">
        Chosen chats become private history in exo's database. Secrets are redacted on a best-effort basis, so
        only import what you're comfortable keeping in git. Images are left out.
      </p>
      {list.length === 0 && <div class="empty">No Claude Code sessions ran in this project.</div>}
      {available.length > 0 && (
        <p>
          <button
            type="button"
            class="btn"
            onClick={() =>
              setPicked(new Set(picked.size === available.length ? [] : available.map((s) => s.id)))
            }
          >
            {picked.size === available.length ? "Select none" : "Select all"}
          </button>
        </p>
      )}
      {list.map((s) => (
        <label key={s.id} class="item">
          <input
            type="checkbox"
            disabled={s.imported}
            checked={s.imported || picked.has(s.id)}
            onChange={() => toggle(s.id)}
          />
          <span class="main">
            <div class="t">{s.title}</div>
            <div class="s">
              {[
                new Date(s.time).toLocaleDateString(),
                `${s.messages} messages`,
                s.branch,
                s.redactions > 0 ? `${s.redactions} redactions` : "",
                s.images > 0 ? `${s.images} images left out` : "",
                s.imported ? "already imported" : "",
              ]
                .filter(Boolean)
                .join(" · ")}
            </div>
          </span>
        </label>
      ))}
      {chosen.length > 0 && (
        <p class="sub">
          {chosen.length} chosen, with {redactions} redactions and {images} images left out.
        </p>
      )}
      <button type="button" class="btn primary" disabled={busy || chosen.length === 0} onClick={run}>
        {busy ? "Importing" : "Import"}
      </button>
    </div>
  );
}

// focus, when set, puts the cursor in the new-chat composer. Each new value focuses it again.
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
      {!commits.length && !error && <p class="sub">No commits to show.</p>}
      {more && (
        <button type="button" class="btn" disabled={loading} onClick={load}>
          {loading ? "Loading…" : "Load more"}
        </button>
      )}
    </section>
  );
}

export function ProjectView({
  slug,
  state,
  tick,
  focus,
}: {
  slug: string;
  state: AppState | null;
  tick: number;
  focus?: unknown;
}) {
  const [d, setD] = useState<ProjectDetail | null>(null);
  const [hovered, setHovered] = useState<string | null>(null);
  const [slot, setSlot] = useState("auto");
  const [effortChoice, setEffortChoice] = useState({ target: "", value: "" });
  const [running, setRunning] = useState(false);
  const [shownChecks, setShownChecks] = useState(() => checksShown(slug));
  useEffect(() => setShownChecks(checksShown(slug)), [slug]);
  useEffect(() => {
    api<ProjectDetail>(`/api/projects/${slug}`).then(setD).catch(fail);
  }, [slug, tick]);
  // Drop /new from the address without a hashchange, so the next + click is one.
  useEffect(() => {
    if (focus) history.replaceState(null, "", `#/p/${slug}`);
  }, [focus, slug]);
  const roster = state?.roster ?? [];
  // A saved roster may have dropped the picked slot.
  const current = slot === "auto" || roster.some((s) => s.name === slot) ? slot : (roster[0]?.name ?? "");
  const picked = roster.find((s) => s.name === current);
  // A roster edit can change a model without renaming its slot. Reset the draft
  // override and rediscover capabilities in that case as well as on selection.
  const effortQuery = new URLSearchParams({
    project: slug,
    slot: current,
    agent: picked?.agent ?? "",
    model: picked?.model ?? "",
  }).toString();
  const effortTarget = effortQuery;
  const effort = effortChoice.target === effortTarget ? effortChoice.value : "";
  if (!d || d.project.slug !== slug) return null;
  const start = async (text: string, images: Attachment[], context: ContextItem[]) => {
    const c = await post<Chat>("/api/chats", {
      project: slug,
      slot: current,
      text,
      images,
      context,
      effort,
    });
    location.hash = `#/c/${c.id}`;
  };
  const check = async () => {
    setRunning(true);
    try {
      const res = await post<CheckResult>(`/api/projects/${slug}/check`);
      setD((current) => current && { ...current, checks: res });
    } catch (e) {
      fail(e);
    } finally {
      setRunning(false);
    }
  };
  const settings = async (patch: { base?: string; auto_restart?: boolean }) => {
    try {
      await post(`/api/projects/${slug}/settings`, {
        base: d.project.base,
        auto_restart: !!d.project.auto_restart,
        ...patch,
      });
      setD((current) => current && { ...current, project: { ...current.project, ...patch } });
    } catch (e) {
      fail(e);
    }
  };
  const toggleSync = async () => {
    const on = !d.project.sync;
    try {
      await post(`/api/projects/${slug}/sync`, { on });
      setD((current) => current && { ...current, project: { ...current.project, sync: on } });
    } catch (e) {
      fail(e);
    }
  };
  const archive = async () => {
    try {
      await post(`/api/projects/${slug}/archive`, { archived: !d.project.archived });
      location.hash = "#/";
    } catch (e) {
      fail(e);
    }
  };
  const remove = async () => {
    if (!confirm(`Remove ${d.project.name} from exo? The repository and chat logs will not be deleted.`))
      return;
    try {
      await api<unknown>(`/api/projects/${slug}`, "DELETE");
      location.hash = "#/";
    } catch (e) {
      fail(e);
    }
  };
  const fixThese = () => {
    const failures = (d.checks?.steps ?? [])
      .filter((s) => !s.ok)
      .map((s) => `${[s.lang, s.step].filter(Boolean).join(" ")}:\n${s.output ?? ""}`)
      .join("\n\n");
    return start(
      `Fix these exo check failures. Keep behavior the same.\n\n${failures}`,
      [],
      newChatItems,
    ).catch(fail);
  };
  const restart = async (part: "frontend" | "backend") => {
    const busy = state?.chats.filter((c) => c.status === "working" || c.status === "blocked").length ?? 0;
    if (
      part === "backend" &&
      busy > 0 &&
      !confirm(
        `This stops ${busy} running chat(s). They pick up again when you next message them. Restart the backend?`,
      )
    )
      return;
    try {
      await post(`/api/projects/${slug}/restart/${part}`);
    } catch (e) {
      fail(e);
    }
  };
  const status = state?.restart;
  const live = new Map(state?.chats.map((c) => [c.id, c]));
  const open = d.chats.filter((c) => !["merged", "closed", "imported"].includes(c.status));
  const done = d.chats.filter((c) => c.status === "merged" || c.status === "closed");
  const imported = d.chats.filter((c) => c.status === "imported");
  return (
    <div class="page project-page">
      <div class="project-main">
        <div class="row">
          <h1 style={{ flex: 1 }}>{d.project.name}</h1>
          <button
            type="button"
            class={`switch${shownChecks ? " on" : ""}`}
            role="switch"
            aria-checked={shownChecks}
            title="Show this project's checks"
            onClick={() => {
              showChecks(slug, !shownChecks);
              setShownChecks(!shownChecks);
            }}
          >
            <span class="knob" />
            Checks
          </button>
          <button
            type="button"
            class={`switch${d.project.sync ? " on" : ""}`}
            role="switch"
            aria-checked={!!d.project.sync}
            title="Pull the base branch from GitHub and push what merges. Only for private repos you own."
            onClick={() => void toggleSync()}
          >
            <span class="knob" />
            Sync
          </button>
          {d.restart && (
            <>
              <button
                type="button"
                class={`switch${d.project.auto_restart ? " on" : ""}`}
                role="switch"
                aria-checked={!!d.project.auto_restart}
                title="After each merge, restart whatever it changed. The backend waits for running chats to finish."
                onClick={() => void settings({ auto_restart: !d.project.auto_restart })}
              >
                <span class="knob" />
                Restart on merge
              </button>
              <button type="button" class="btn" onClick={() => void restart("frontend")}>
                Restart frontend
              </button>
              {d.restart.backend && (
                <button
                  type="button"
                  class="btn"
                  disabled={status?.running}
                  onClick={() => void restart("backend")}
                >
                  {status?.running ? "Restarting backend" : "Restart backend"}
                </button>
              )}
            </>
          )}
        </div>
        {d.project.sync && d.sync?.error && <div class="notice bad">{d.sync.error}</div>}
        {d.restart && status?.pending && (
          <div class="notice">The backend restarts when {status.waiting} running chat(s) finish.</div>
        )}
        {d.restart && status?.failed && (
          <div class="notice bad">{`The last restart failed, and exo is still running.\n\n${status.log ?? ""}`}</div>
        )}
        <p class="sub">
          {d.project.path === "." ? d.project.repo : `${d.project.repo}/${d.project.path}`} · {d.project.base}
          {d.project.sync && ` · ${syncLabel(d.sync)}`}
          {d.site && (
            <>
              {" · "}
              <a href={d.site} target="_blank" rel="noreferrer">
                Open site
              </a>
            </>
          )}
        </p>
        {shownChecks && (
          <ProjectChecks
            key={`checks.${slug}`}
            project={d.project}
            result={d.checks}
            running={running}
            onRun={check}
            onFix={fixThese}
            onPolicy={async (policy: CheckPolicy) => {
              await post(`/api/projects/${slug}/check-policy`, policy);
              setD(
                (current) =>
                  current && {
                    ...current,
                    checks: undefined,
                    project: { ...current.project, check_policy: policy },
                  },
              );
            }}
          />
        )}
        <Composer
          key={slug}
          draft={`project.${slug}`}
          roster={roster}
          slot={current}
          onSlot={setSlot}
          effortControl={
            current === "auto"
              ? undefined
              : {
                  query: effortQuery,
                  value: effort,
                  onChange: async (value) => setEffortChoice({ target: effortTarget, value }),
                }
          }
          placeholder="Start a chat in this project"
          tray={{ project: slug, defaults: newChatItems }}
          focus={focus}
          onSend={start}
        />
        {open.length > 0 && <h2>Open chats</h2>}
        {open.map((c) => {
          const o = live.get(c.id);
          return <ChatRow key={c.id} chat={o ?? c} dot={o ? chatDot(o) : "idle"} reason={o?.reason} />;
        })}
        <h2>Code</h2>
        {d.loc_error && <div class="notice bad">{d.loc_error}</div>}
        <History
          key={slug}
          slug={slug}
          points={d.loc}
          lanes={d.lanes ?? []}
          hovered={hovered}
          onHover={setHovered}
        />
        {done.length > 0 && <h2>Finished chats</h2>}
        {done.slice(0, 20).map((c) => (
          <ChatRow key={c.id} chat={c} dot="" />
        ))}
        {imported.length > 0 && <h2>Imported chats</h2>}
        {imported.slice(0, 50).map((c) => (
          <ChatRow key={c.id} chat={c} dot="" />
        ))}
        <div class="row">
          <a class="btn" href={`#/p/${slug}/import`}>
            Import Claude Code chats
          </a>
          <button type="button" class="btn" onClick={archive}>
            {d.project.archived ? "Reactivate project" : "Archive project"}
          </button>
          <button type="button" class="btn danger" onClick={remove}>
            Remove project
          </button>
        </div>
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
