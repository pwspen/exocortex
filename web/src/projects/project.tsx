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

// syncLabel summarizes GitHub sync for the project's subtitle. Errors show
// separately, as a notice.
export function syncLabel(s: SyncState | undefined): string {
  if (!s) return "syncing with GitHub";
  if (s.ahead > 0 && s.behind > 0) return "diverged from GitHub";
  if (s.ahead > 0) return `${s.ahead} to push`;
  if (s.behind > 0) return `${s.behind} to pull`;
  return s.synced ? `synced ${ago(s.synced)}` : "not synced yet";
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
export function CommitRow({ commit: c }: { commit: Commit }) {
  return (
    <details class="history-commit">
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

function CommitHistory({ slug, base, tick }: { slug: string; base: string; tick: number }) {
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
        <CommitRow key={c.sha} commit={c} />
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
      <CommitHistory key={`${slug}:${d.project.base}`} slug={slug} base={d.project.base} tick={tick} />
    </div>
  );
}
