import { useEffect, useRef, useState } from "preact/hooks";
import type {
  AppState,
  Attachment,
  Chat,
  CheckResult,
  ContextItem,
  LOCPoint,
  ProjectDetail,
  SessionInfo,
} from "./api";
import { api, post } from "./api";
import { Composer } from "./composer";
import { newChatItems } from "./tray";
import { ChatRow, chatDot, fail, showToast } from "./util";
import "./project.css";

function LOCChart({ points }: { points: LOCPoint[] }) {
  const [hover, setHover] = useState<number | null>(null);
  const box = useRef<HTMLDivElement>(null);
  const W = 800;
  const H = 170;
  const L = 44;
  const B = 22;
  const last = points[points.length - 1];
  if (!last) return null;
  const maxY = Math.max(...points.map((p) => p.total), 1);
  const ticks = [0, maxY / 2, maxY].map((v) => Math.round(v));
  const x = (i: number) => L + (i / Math.max(points.length - 1, 1)) * (W - L - 10);
  const y = (v: number) => H - B - (v / maxY) * (H - B - 10);
  const path = points.map((p, i) => `${i ? "L" : "M"}${x(i).toFixed(1)} ${y(p.total).toFixed(1)}`).join("");
  const shown = hover === null ? null : (points[hover] ?? null);
  const shownX = hover === null ? 0 : x(hover);
  const move = (e: MouseEvent) => {
    const r = box.current?.getBoundingClientRect();
    if (!r) return;
    const offset = ((e.clientX - r.left) / r.width) * W - L;
    const i = Math.round((offset / (W - L - 10)) * (points.length - 1));
    setHover(Math.max(0, Math.min(points.length - 1, i)));
  };
  const langs = Object.entries(last.by_lang).sort((a, b) => b[1] - a[1]);
  return (
    <div>
      <div class="row">
        <span class="stat">{last.total.toLocaleString()}</span>
        <span class="sub" style={{ margin: 0 }}>
          lines of code
          {langs.length > 0 ? `: ${langs.map(([l, n]) => `${l} ${n.toLocaleString()}`).join(", ")}` : ""}
        </span>
      </div>
      {points.length > 1 && (
        // biome-ignore lint/a11y/noStaticElementInteractions: hover only; the table of values is in the stat above
        <div ref={box} class="chart" onMouseMove={move} onMouseLeave={() => setHover(null)}>
          <svg
            viewBox={`0 0 ${W} ${H}`}
            preserveAspectRatio="none"
            role="img"
            aria-label="Lines of code per commit"
          >
            {ticks.map((t) => (
              <g key={t}>
                <line
                  class="grid"
                  x1={L}
                  x2={W - 10}
                  y1={y(t)}
                  y2={y(t)}
                  vector-effect="non-scaling-stroke"
                />
                <text class="axis" x={L - 6} y={y(t) + 4} text-anchor="end">
                  {t.toLocaleString()}
                </text>
              </g>
            ))}
            <path class="line" d={path} vector-effect="non-scaling-stroke" />
            {shown && (
              <>
                <line
                  class="cross"
                  x1={shownX}
                  x2={shownX}
                  y1={10}
                  y2={H - B}
                  vector-effect="non-scaling-stroke"
                />
                <circle class="mark" cx={shownX} cy={y(shown.total)} r={4} />
              </>
            )}
          </svg>
          {shown && (
            <div class="tip" style={{ left: `min(${(shownX / W) * 100}%, calc(100% - 170px))` }}>
              {shown.total.toLocaleString()} lines · {shown.commit.slice(0, 7)} ·{" "}
              {new Date(shown.time).toLocaleDateString()}
            </div>
          )}
        </div>
      )}
    </div>
  );
}

export function Checks({ result }: { result: CheckResult }) {
  return (
    <div>
      {result.steps.map((s) => (
        <div key={`${s.lang}-${s.step}`} class={`check ${s.ok ? "" : "bad"}`} style={{ display: "block" }}>
          <b>
            {s.ok ? "✓" : "✕"} {[s.lang, s.step].filter(Boolean).join(" ")}
          </b>
          {s.output && <pre>{s.output}</pre>}
        </div>
      ))}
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
        Chosen chats become permanent history on this repo's exo/logs branch. Secrets are redacted on a
        best-effort basis, so only import what you're comfortable keeping in git. Images are left out.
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

export function ProjectView({ slug, state, tick }: { slug: string; state: AppState | null; tick: number }) {
  const [d, setD] = useState<ProjectDetail | null>(null);
  const [slot, setSlot] = useState("");
  const [effortChoice, setEffortChoice] = useState({ target: "", value: "" });
  const [running, setRunning] = useState(false);
  useEffect(() => {
    api<ProjectDetail>(`/api/projects/${slug}`).then(setD).catch(fail);
  }, [slug, tick]);
  const roster = state?.roster ?? [];
  // A saved roster may have dropped the picked slot.
  const current = roster.some((s) => s.name === slot) ? slot : (roster[0]?.name ?? "");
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
  const start = async (text: string, images: Attachment[], context: ContextItem[], plans = false) => {
    const c = await post<Chat>("/api/chats", {
      project: slug,
      slot: current,
      text,
      images,
      context,
      effort,
      plans,
    });
    location.hash = `#/c/${c.id}`;
  };
  const check = async () => {
    setRunning(true);
    try {
      const res = await post<CheckResult>(`/api/projects/${slug}/check`);
      setD({ ...d, checks: res });
    } catch (e) {
      fail(e);
    } finally {
      setRunning(false);
    }
  };
  const settings = async (patch: { base?: string; grace?: boolean; auto_restart?: boolean }) => {
    try {
      await post(`/api/projects/${slug}/settings`, {
        base: d.project.base,
        grace: !!d.project.grace,
        auto_restart: !!d.project.auto_restart,
        ...patch,
      });
      setD({ ...d, project: { ...d.project, ...patch } });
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
    <div class="page">
      <div class="row">
        <h1 style={{ flex: 1 }}>{d.project.name}</h1>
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
      {d.restart && status?.pending && (
        <div class="notice">The backend restarts when {status.waiting} running chat(s) finish.</div>
      )}
      {d.restart && status?.failed && (
        <div class="notice bad">{`The last restart failed, and exo is still running.\n\n${status.log ?? ""}`}</div>
      )}
      <p class="sub">
        {d.project.path === "." ? d.project.repo : `${d.project.repo}/${d.project.path}`} · {d.project.base}
        {d.site && (
          <>
            {" · "}
            <a href={d.site} target="_blank" rel="noreferrer">
              Open site
            </a>
          </>
        )}
      </p>
      <Composer
        key={slug}
        draft={`project.${slug}`}
        roster={roster}
        slot={current}
        onSlot={setSlot}
        effortControl={{
          query: effortQuery,
          value: effort,
          onChange: async (value) => setEffortChoice({ target: effortTarget, value }),
        }}
        placeholder="Start a chat in this project"
        tray={{ project: slug, defaults: newChatItems }}
        plansToggle
        onSend={start}
      />
      {open.length > 0 && <h2>Open chats</h2>}
      {open.map((c) => {
        const o = live.get(c.id);
        return <ChatRow key={c.id} chat={o ?? c} dot={o ? chatDot(o) : "idle"} reason={o?.reason} />;
      })}
      <h2>Code</h2>
      {d.loc_error && <div class="notice bad">{d.loc_error}</div>}
      <LOCChart points={d.loc} />
      <h2 class="row">
        Checks
        <span class="spacer" />
        <button type="button" class="btn" disabled={running} onClick={check}>
          {running ? "Running" : "Run checks"}
        </button>
      </h2>
      <div class="row" style={{ marginBottom: 8 }}>
        <label class="row">
          Base branch
          <select
            class="field"
            style={{ width: "auto" }}
            value={d.project.base}
            onChange={(e) => settings({ base: e.currentTarget.value })}
          >
            {d.branches.map((b) => (
              <option key={b} value={b}>
                {b}
              </option>
            ))}
          </select>
        </label>
        <label class="row">
          <input
            type="checkbox"
            checked={!!d.project.grace}
            onChange={(e) => settings({ grace: e.currentTarget.checked })}
          />
          Grace period: failed checks warn but don't block
        </label>
      </div>
      {d.checks && !d.checks.ok && (
        <button type="button" class="btn primary" style={{ marginBottom: 8 }} onClick={fixThese}>
          Fix these
        </button>
      )}
      {d.checks ? (
        <Checks result={d.checks} />
      ) : (
        <div class="sub">Run them on {d.project.base} to see the result.</div>
      )}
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
        <button type="button" class="btn danger" onClick={remove}>
          Remove project
        </button>
      </div>
    </div>
  );
}
