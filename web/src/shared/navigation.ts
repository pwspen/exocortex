import type { AppState } from "./api";

export const chatsProject = "_chats";

export type ProjectTab = "overview" | "history" | "settings";

export type Route =
  | { view: "chats"; fresh?: boolean }
  | { view: "landing" }
  | { view: "add" }
  | { view: "usage" }
  | { view: "settings"; section: string }
  // fresh means the page was opened to start a chat, so its composer takes focus.
  | { view: "project"; slug: string; tab: ProjectTab; fresh?: boolean }
  | { view: "search"; slug?: string }
  | { view: "starting"; id: string }
  // at is a message's time to scroll to, from a search result.
  | { view: "chat"; ids: string[]; at?: number; commit?: string };

export function parseRoute(): Route {
  const [, kind, id, sub, target] = location.hash.split("/");
  if (kind === "chats" || (kind === "p" && id === chatsProject))
    return { view: "chats", fresh: id === "new" || sub === "new" };
  if (kind === "p" && id) {
    const tab = sub === "history" || sub === "settings" ? sub : "overview";
    return { view: "project", slug: id, tab, fresh: sub === "new" };
  }
  if (kind === "starting" && id) return { view: "starting", id };
  if (kind === "c" && id) {
    const ids = id.split(",").filter(Boolean);
    if (sub === "commit" && /^(?:[0-9a-f]{40}|[0-9a-f]{64})$/.test(target ?? ""))
      return { view: "chat", ids, commit: target };
    return { view: "chat", ids, at: Number(sub) || undefined };
  }
  if (kind === "search") return { view: "search", slug: id || undefined };
  if (kind === "add") return { view: "add" };
  if (kind === "usage") return { view: "usage" };
  if (kind === "settings") return { view: "settings", section: id ?? "" };
  return { view: "landing" };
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

export const activeProjects = (state: AppState) =>
  state.projects.filter((p) => !p.archived && p.slug !== chatsProject);

// Old Overview links and the bare URL open the first available workspace.
export function homePath(state: AppState, excluded?: string) {
  const project = activeProjects(state).find((p) => p.slug !== excluded);
  if (project) return `#/p/${project.slug}`;
  return state.projects.some((p) => p.slug === chatsProject) ? "#/chats" : "#/add";
}

// sidebarOrder is every open chat as the sidebar lists them: by project, then
// in the order they started.
export const sidebarOrder = (state: AppState) =>
  [...state.projects.filter((p) => p.slug === chatsProject), ...activeProjects(state)].flatMap((p) =>
    state.chats.filter((c) => c.project === p.slug),
  );

export const waiting = (state: AppState | null) => state?.chats.filter((c) => c.rank >= 0).length ?? 0;
