import type { AppState } from "./api";

export const chatsProject = "_chats";

export type Route =
  | { view: "tasks" }
  | { view: "chats"; fresh?: boolean }
  | { view: "sessions"; slug: string }
  | { view: "overview" }
  | { view: "add" }
  | { view: "usage" }
  | { view: "settings"; section: string }
  // fresh means the page was opened to start a chat, so its composer takes focus.
  | { view: "project"; slug: string; fresh?: boolean }
  | { view: "search"; slug?: string }
  | { view: "starting"; id: string }
  // at is a message's time to scroll to, from a search result.
  | { view: "chat"; ids: string[]; at?: number };

export function parseRoute(): Route {
  const [, kind, id, sub] = location.hash.split("/");
  if (kind === "chats" || (kind === "p" && id === chatsProject))
    return { view: "chats", fresh: id === "new" || sub === "new" };
  if (kind === "tasks") return { view: "tasks" };
  if (kind === "p" && id && sub === "import") return { view: "sessions", slug: id };
  if (kind === "p" && id) return { view: "project", slug: id, fresh: sub === "new" };
  if (kind === "starting" && id) return { view: "starting", id };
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

// sidebarOrder is every open chat as the sidebar lists them: by project, then
// in the order they started.
export const activeProjects = (state: AppState) =>
  state.projects.filter((p) => !p.archived && p.slug !== chatsProject);

export const sidebarOrder = (state: AppState) =>
  [...state.projects.filter((p) => p.slug === chatsProject), ...activeProjects(state)].flatMap((p) =>
    state.chats.filter((c) => c.project === p.slug),
  );

export const waiting = (state: AppState | null) => state?.chats.filter((c) => c.rank >= 0).length ?? 0;
