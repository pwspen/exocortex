import type { Chat, OpenChat, Project } from "./api";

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
