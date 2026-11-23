import "./home.css";
import { useEffect, useState } from "preact/hooks";
import type { AppState, Chat, OpenChat, WorkItem } from "../shared/api";
import { post } from "../shared/api";
import { chatChip, chatName, mergeState } from "../shared/chat";
import { fail, showToast } from "../shared/events";
import { ago, elapsed } from "../shared/format";
import { activeProjects, chatsProject, sidebarOrder } from "../shared/navigation";
import { laneOf, useWork, WorkRow } from "../tasks/tasks";
import { CommandBar, type Target } from "./command";

export const notifyPermission = () =>
  typeof Notification === "undefined" ? "denied" : Notification.permission;

export type SeatRow = { slug: string; name: string; seats: (OpenChat | null)[] };

// seatRows lays open chats out one row per project, each chat at its seat, so
// a chat stays in one place from start to close. Empty seats are null. Every
// active project gets a row, even an empty one, so no row appears or goes.
export function seatRows(state: AppState): SeatRow[] {
  const projects = [
    { slug: chatsProject, name: "Chats" },
    ...activeProjects(state).map((p) => ({ slug: p.slug, name: p.name })),
  ];
  return projects.map(({ slug, name }) => {
    const seats: (OpenChat | null)[] = [];
    const loose: OpenChat[] = [];
    for (const c of state.chats.filter((c) => c.project === slug)) {
      if (c.seat && !seats[c.seat - 1]) seats[c.seat - 1] = c;
      else loose.push(c);
    }
    return { slug, name, seats: [...Array.from(seats, (c) => c ?? null), ...loose] };
  });
}

// stepSeat moves the selection with an arrow key: along a row by seat, or to
// the nearest seat in the next row that has chats.
export function stepSeat(rows: SeatRow[], id: string | undefined, key: string): string | undefined {
  const at = rows.flatMap((r, ri) => r.seats.flatMap((c, si) => (c ? [{ c, ri, si }] : [])));
  const cur = at.find((p) => p.c.id === id);
  if (!cur) return at[0]?.c.id;
  if (key === "ArrowLeft" || key === "ArrowRight") {
    const step = key === "ArrowLeft" ? -1 : 1;
    const row = at.filter((p) => p.ri === cur.ri && (p.si - cur.si) * step > 0);
    row.sort((x, y) => Math.abs(x.si - cur.si) - Math.abs(y.si - cur.si));
    return row[0]?.c.id ?? id;
  }
  const step = key === "ArrowUp" ? -1 : 1;
  for (let ri = cur.ri + step; ri >= 0 && ri < rows.length; ri += step) {
    const row = at.filter((p) => p.ri === ri);
    row.sort((x, y) => Math.abs(x.si - cur.si) - Math.abs(y.si - cur.si) || x.si - y.si);
    if (row[0]) return row[0].c.id;
  }
  return id;
}

// nextNeeding is the next chat after current, in sidebar order, that needs
// the person.
export function nextNeeding(order: OpenChat[], current?: string) {
  const at = order.findIndex((c) => c.id === current);
  return [...order.slice(at + 1), ...order.slice(0, at + 1)].find((c) => c.rank >= 0 && c.id !== current);
}

const laneOrder = ["decide", "stalled", "ready", "stale"];

// queuedWork is work that hasn't started, what needs a decision first. Work
// that is running shows on its chat's tile; closed work is done.
export function queuedWork(items: WorkItem[], archived: Set<string>) {
  return items
    .filter((w) => !archived.has(w.project) && laneOrder.includes(laneOf(w)))
    .sort((a, b) => laneOrder.indexOf(laneOf(a)) - laneOrder.indexOf(laneOf(b)) || a.id.localeCompare(b.id));
}

type Section = "queued" | "running" | "merged";
const hiddenKey = "exo.overview.hidden";
const targetKey = "exo.overview.target";

function stored<T>(key: string, fallback: T): T {
  try {
    return (JSON.parse(localStorage.getItem(key) ?? "") as T) ?? fallback;
  } catch {
    return fallback;
  }
}

function Tile({ chat, selected, onPick }: { chat: OpenChat; selected: boolean; onPick: () => void }) {
  const chip = chatChip(chat);
  const merge = mergeState(chat);
  return (
    <button
      type="button"
      class={`tile tone-${chip.tone || "idle"}${selected ? " on" : ""}${chat.rank >= 0 ? " needs" : ""}`}
      aria-pressed={selected}
      title={chat.title}
      onClick={onPick}
      onDblClick={() => {
        location.hash = `#/c/${chat.id}`;
      }}
    >
      <span class="top">
        <span class="seat">{chat.seat ?? "·"}</span>
        <span class={`state sm ${chip.tone}`}>{chip.label}</span>
        {merge && <span class={`state sm ${merge.tone}`}>{merge.label}</span>}
        <span class="since">{chat.since ? elapsed(chat.since) : ""}</span>
      </span>
      <span class="name">{chatName(chat)}</span>
      <span class="act">{chat.reason && chat.rank >= 0 ? chat.reason : (chat.activity ?? "")}</span>
    </button>
  );
}

function SeatGrid({ rows, target, pick }: { rows: SeatRow[]; target: Target; pick: (t: Target) => void }) {
  return (
    <div class="seat-grid">
      {rows.map((r) => (
        <div class="seat-row" key={r.slug}>
          <a class="row-name" href={r.slug === chatsProject ? "#/chats" : `#/p/${r.slug}`} title={r.name}>
            {r.name}
          </a>
          <div class="seats">
            {r.seats.map((c, i) =>
              c ? (
                <Tile
                  key={c.id}
                  chat={c}
                  selected={"chat" in target && target.chat === c.id}
                  onPick={() => pick({ chat: c.id, project: c.project })}
                />
              ) : (
                <div key={`hole-${i}`} class="tile hole" aria-hidden="true" />
              ),
            )}
            <button
              type="button"
              class={`tile add${!("chat" in target) && target.project === r.slug ? " on" : ""}`}
              title={`New chat in ${r.name}`}
              onClick={() => pick({ project: r.slug })}
            >
              +
            </button>
          </div>
        </div>
      ))}
    </div>
  );
}

function EndedRow({ chat, project }: { chat: Chat; project?: string }) {
  const merged = chat.status === "merged";
  const commits = chat.commits?.length ?? 0;
  return (
    <div class="line-item">
      <div class="line">
        <span class={`state ${merged ? "good" : ""}`}>{merged ? "Merged" : "Closed"}</span>
        <a class="t" href={`#/c/${chat.id}`} title={chat.title}>
          {chatName(chat)}
        </a>
        <span class="proj">{project}</span>
        <span class="meta">
          {[chat.since ? ago(chat.since) : "", commits ? `${commits} commit${commits === 1 ? "" : "s"}` : ""]
            .filter(Boolean)
            .join(" · ")}
        </span>
      </div>
    </div>
  );
}

// Home is the command station: every open chat in a fixed seat, queued and
// merged work beside them, and one command bar for the selected chat. See
// navigation.md.
export function Home({ state }: { state: AppState | null }) {
  const [permission, setPermission] = useState(notifyPermission);
  const [hidden, setHidden] = useState<Section[]>(() => stored(hiddenKey, []));
  const [target, setTarget] = useState<Target>(() => stored(targetKey, { project: chatsProject }));
  const [focus, setFocus] = useState(0);
  const { items, error, reload } = useWork();
  const pick = (t: Target) => {
    setTarget(t);
    localStorage.setItem(targetKey, JSON.stringify(t));
  };
  const rows = state ? seatRows(state) : [];
  const live = "chat" in target ? state?.chats.find((c) => c.id === target.chat) : undefined;
  // A chat that ended leaves the bar on a new chat in its project.
  const shown: Target = "chat" in target && state && !live ? { project: target.project } : target;
  useEffect(() => {
    if (!state) return;
    // Capture runs before the app's own keys, which open pages instead.
    const onKey = (e: KeyboardEvent) => {
      if (e.metaKey || e.ctrlKey || e.altKey) return;
      const typing = /INPUT|TEXTAREA|SELECT/.test((e.target as Element).tagName);
      if (e.key === "Escape" && typing) {
        (e.target as HTMLElement).blur();
        return;
      }
      if (typing) return;
      const id = "chat" in shown ? shown.chat : undefined;
      if (e.key.startsWith("Arrow")) {
        const next = stepSeat(rows, id, e.key);
        const c = state.chats.find((c) => c.id === next);
        if (c) pick({ chat: c.id, project: c.project });
      } else if (e.key === "n") {
        const c = nextNeeding(sidebarOrder(state), id);
        if (c) pick({ chat: c.id, project: c.project });
        else showToast("Nothing else needs you right now.");
      } else if (e.key === "Enter") setFocus((f) => f + 1);
      else if (/^[1-9]$/.test(e.key) && live?.proposal) {
        document.querySelectorAll<HTMLButtonElement>(".command .option")[Number(e.key) - 1]?.click();
      } else return;
      e.preventDefault();
      e.stopPropagation();
    };
    addEventListener("keydown", onKey, true);
    return () => removeEventListener("keydown", onKey, true);
  });
  if (!state) return null;
  if (state.projects.length === 0) {
    return (
      <div class="page">
        <h1>Welcome</h1>
        <p class="sub">Add a repo to start your first chat.</p>
        <a class="btn primary" href="#/add">
          Add project
        </a>
      </div>
    );
  }
  const names = new Map(state.projects.map((p) => [p.slug, p.name]));
  names.set(chatsProject, "Chats");
  const archived = new Set(state.projects.filter((p) => p.archived).map((p) => p.slug));
  const queued = queuedWork(items ?? [], archived);
  const ended = (state.ended ?? []).filter((c) => !archived.has(c.project));
  const needs =
    state.chats.filter((c) => c.rank >= 0).length + queued.filter((w) => laneOf(w) === "decide").length;
  const toggle = (s: Section) => {
    const next = hidden.includes(s) ? hidden.filter((h) => h !== s) : [...hidden, s];
    setHidden(next);
    localStorage.setItem(hiddenKey, JSON.stringify(next));
  };
  const sections: [Section, string, number][] = [
    ["queued", "Queued", queued.length],
    ["running", "Running", state.chats.length],
    ["merged", "Merged", ended.length],
  ];
  return (
    <div class="station">
      <div class="station-head">
        <h1>Overview</h1>
        {sections.map(([s, label, n]) => (
          <button
            type="button"
            key={s}
            class={`btn sm toggle${hidden.includes(s) ? "" : " on"}`}
            aria-pressed={!hidden.includes(s)}
            onClick={() => toggle(s)}
          >
            {label} <span class="n">{n}</span>
          </button>
        ))}
        <span class="sub">
          {needs ? `${needs} need${needs === 1 ? "s" : ""} you · ` : ""}
          <kbd>n</kbd> next · <kbd>←↑↓→</kbd> move · <kbd>Enter</kbd> type
        </span>
        {permission === "default" && (
          <button
            type="button"
            class="btn sm"
            onClick={() => void Notification.requestPermission().then(setPermission)}
          >
            Turn on notifications
          </button>
        )}
      </div>
      <div class="station-body">
        {error && <p role="alert">{error}</p>}
        {!hidden.includes("queued") && (
          <section class="box queued" aria-label="Queued">
            {queued.length ? (
              queued.map((w) => (
                <WorkRow
                  key={w.id}
                  item={w}
                  project={names.get(w.project)}
                  reload={reload}
                  onStarted={(chat) => pick({ chat, project: w.project })}
                />
              ))
            ) : (
              <p class="empty">Nothing queued.</p>
            )}
          </section>
        )}
        {!hidden.includes("running") && (
          <section aria-label="Running">
            <SeatGrid rows={rows} target={shown} pick={pick} />
          </section>
        )}
        {!hidden.includes("merged") && (
          <section class="box merged" aria-label="Merged">
            {ended.length ? (
              ended.map((c) => <EndedRow key={c.id} chat={c} project={names.get(c.project)} />)
            ) : (
              <p class="empty">Nothing merged or closed yet.</p>
            )}
          </section>
        )}
        {archived.size > 0 && (
          <section class="archived" aria-label="Archived projects">
            {state.projects
              .filter((p) => p.archived)
              .map((p) => (
                <span key={p.slug}>
                  <a href={`#/p/${p.slug}`}>{p.name}</a> archived{" "}
                  <button
                    type="button"
                    class="btn sm"
                    onClick={() => post(`/api/projects/${p.slug}/archive`, { archived: false }).catch(fail)}
                  >
                    Reactivate
                  </button>
                </span>
              ))}
          </section>
        )}
      </div>
      <CommandBar state={state} target={shown} chat={live} names={names} pick={pick} focus={focus} />
    </div>
  );
}
