import type {
  AgentInfo,
  AppState,
  Chat,
  ChatEvent,
  Meter,
  OpenChat,
  Project,
  RunPodMeter,
  TokenCounts,
} from "./api";

export type Route =
  | { view: "tasks" }
  | { view: "sessions"; slug: string }
  | { view: "overview" }
  | { view: "add" }
  | { view: "usage" }
  | { view: "settings"; section: string }
  // fresh means the page was opened to start a chat, so its composer takes focus.
  | { view: "project"; slug: string; fresh?: boolean }
  | { view: "search"; slug?: string }
  // at is a message's time to scroll to, from a search result.
  | { view: "chat"; ids: string[]; at?: number };

export function parseRoute(): Route {
  const [, kind, id, sub] = location.hash.split("/");
  if (kind === "tasks") return { view: "tasks" };
  if (kind === "p" && id && sub === "import") return { view: "sessions", slug: id };
  if (kind === "p" && id) return { view: "project", slug: id, fresh: sub === "new" };
  if (kind === "c" && id)
    return { view: "chat", ids: id.split(",").filter(Boolean), at: Number(sub) || undefined };
  if (kind === "search") return { view: "search", slug: id || undefined };
  if (kind === "add") return { view: "add" };
  if (kind === "usage") return { view: "usage" };
  if (kind === "settings") return { view: "settings", section: id ?? "" };
  return { view: "overview" };
}

export const shownChats = (r: Route) => (r.view === "chat" ? r.ids : []);

// Shift-click opens a chat beside the ones already showing, up to four, or
// closes it if it's already one of them.
export function splitClick(id: string) {
  return (e: MouseEvent) => {
    if (!e.shiftKey) return;
    e.preventDefault();
    const ids = shownChats(parseRoute());
    const next = ids.includes(id) ? ids.filter((x) => x !== id) : [...ids, id].slice(-4);
    location.hash = next.length > 0 ? `#/c/${next.join(",")}` : "#/";
  };
}

let toastTo: (msg: string) => void = () => {};
export const showToast = (msg: string) => toastTo(msg);
export const onToast = (f: (msg: string) => void) => {
  toastTo = f;
};
export const fail = (e: unknown) => showToast(e instanceof Error ? e.message : String(e));

// Each open chat pane listens for its own events. One shared state value would
// drop updates when several chats report before a render.
export const chatListeners = new Set<(e: ChatEvent) => void>();

export function ago(ms: number): string {
  const s = (Date.now() - ms) / 1000;
  if (s < 60) return "just now";
  if (s < 3600) return `${Math.floor(s / 60)}m ago`;
  if (s < 86400) return `${Math.floor(s / 3600)}h ago`;
  return `${Math.floor(s / 86400)}d ago`;
}

export function elapsed(ms: number): string {
  const s = (Date.now() - ms) / 1000;
  if (s < 60) return "under a minute";
  if (s < 3600) return `${Math.floor(s / 60)}m`;
  if (s < 86400) return `${Math.floor(s / 3600)}h`;
  return `${Math.floor(s / 86400)}d`;
}

// untilShort is a duration rounded to the nearest whole m, h or d, never mixed:
// 2h31m is 3h, 2h29m is 2h.
export function untilShort(ms: number): string {
  const m = Math.round(ms / 60_000);
  if (m < 60) return `${Math.max(m, 1)}m`;
  const h = Math.round(ms / 3_600_000);
  if (h < 24) return `${h}h`;
  return `${Math.round(ms / 86_400_000)}d`;
}

export const money = (n: number) => (n > 0 && n < 0.01 ? `$${n.toFixed(4)}` : `$${n.toFixed(2)}`);

// runpodBar is RunPod's column of the top bar: today's spending against the
// daily cap, what the pods burn, and the one thing most worth a look.
export function runpodBar(m: RunPodMeter): { spent: string; pods: string; warn: string } {
  const pods = m.pods === 0 ? "No pods" : `${m.pods} pod${m.pods === 1 ? "" : "s"} · ${money(m.burn)}/h`;
  let warn = "";
  if (m.error) warn = "Can't reach RunPod";
  else if (m.orphans > 0) warn = `${m.orphans} from ended chats`;
  else if (m.today >= m.cap) warn = "Over the daily cap";
  return { spent: `${money(m.today)} of ${money(m.cap)}`, pods, warn };
}

export function compact(n: number): string {
  if (n >= 1e6) return `${(n / 1e6).toFixed(1)}M`;
  if (n >= 1e3) return `${(n / 1e3).toFixed(1)}K`;
  return String(n);
}

// tokenSplit reads out the four token kinds, or "" when there are none.
// agentTokens is a line per agent that used tokens in the meter's period.
export function agentTokens(meter: Meter, agents: AgentInfo[]): string[] {
  return agents.flatMap((a) => {
    const split = tokenSplit(meter.tokens[a.id]);
    return split ? [`${a.name}: ${split}`] : [];
  });
}

export function tokenSplit(t?: TokenCounts): string {
  if (!t || t.input + t.output + t.cache_read + t.cache_write === 0) return "";
  const parts: [string, number][] = [
    ["in", t.input],
    ["out", t.output],
    ["cache read", t.cache_read],
    ["cache write", t.cache_write],
  ];
  return parts.map(([label, n]) => `${label} ${compact(n)}`).join(" · ");
}

export function statusText(c: Chat): string {
  if (c.status === "idle") return c.checks && !c.checks.ok ? "checks failed" : "ready";
  return c.status;
}

export const chatName = (c: Chat) => c.short || c.title;

// The dot's color is the chat's state: orange needs an answer, red is broken,
// green finished unseen, pulsing blue working, an outline idle.
export function chatDot(c: OpenChat): string {
  if (c.rank === 0) return "r0";
  if (c.status === "working") return "working";
  return c.rank > 0 ? `r${c.rank}` : "idle";
}

export const projectDot = (p: Project) => (p.top >= 0 ? `r${p.top}` : p.working > 0 ? "working" : "");

// sidebarOrder is every open chat as the sidebar lists them: by project, then
// in the order they started.
export const activeProjects = (state: AppState) => state.projects.filter((p) => !p.archived);

export const sidebarOrder = (state: AppState) =>
  activeProjects(state).flatMap((p) => state.chats.filter((c) => c.project === p.slug));

export const waiting = (state: AppState | null) => state?.chats.filter((c) => c.rank >= 0).length ?? 0;

const quotaNames: Record<string, string> = { five_hour: "5h", seven_day: "7d" };
export function quotaName(name: string): string {
  const minutes = /^(\d+)m$/.exec(name);
  if (minutes && Number(minutes[1]) > 0) {
    const n = Number(minutes[1]);
    if (n % 1440 === 0) return `${n / 1440}d`;
    if (n % 60 === 0) return `${n / 60}h`;
  }
  return quotaNames[name] ?? name.replaceAll("_", " ");
}

export function Gauge({ used }: { used: number }) {
  const level = used >= 1 ? "bad" : used >= 0.8 ? "warn" : "";
  return (
    <span class={`gauge ${level}`}>
      <i style={{ width: `${Math.min(used, 1) * 100}%` }} />
    </span>
  );
}

export function ChatRow({ chat, dot, reason }: { chat: Chat; dot: string; reason?: string }) {
  return (
    <a class="item" href={`#/c/${chat.id}`} title={chat.title} onClick={splitClick(chat.id)}>
      <span class={`dot ${dot}`} />
      <span class="main">
        <div class="t">{chatName(chat)}</div>
        <div class="s">{[reason ?? statusText(chat), ago(chat.updated)].join(" · ")}</div>
      </span>
    </a>
  );
}

export function editWidth(count: number): number {
  return count > 0 ? Math.max(2, 64 * Math.sqrt(Math.min(count, 1000) / 1000)) : 0;
}

export function EditBars({ adds, dels }: { adds: number; dels: number }) {
  const label = `${adds} additions, ${dels} deletions`;
  return (
    <span class="edit-bars" role="img" aria-label={label} data-tooltip={label}>
      {[adds, dels].map((count, i) => (
        <span key={i} class="edit-track" aria-hidden="true">
          <span class={i === 0 ? "edit-add" : "edit-del"} style={{ width: `${editWidth(count)}px` }} />
          {count > 1000 && <small>1k+</small>}
        </span>
      ))}
    </span>
  );
}

export function taskOnlyEvent(event: object): boolean {
  return "tasks" in event && Object.keys(event).length === 1;
}
