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

// chatChip names the chat's state in words, in the colors chatDot uses.
export function chatChip(c: OpenChat): { label: string; tone: string } {
  if (c.rank === 0) return { label: "Needs answer", tone: "warn" };
  if (c.rank === 1) return { label: "Failed", tone: "bad" };
  if (c.rank === 2) return { label: "Checks failed", tone: "bad" };
  if (c.rank === 3) return { label: "Finished", tone: "good" };
  if (c.status === "working") return { label: "Running", tone: "working" };
  return { label: "Idle", tone: "" };
}

// mergeState sums up how much of a chat's work is on the base: nothing without
// commits, merged once all of them have landed, else how many haven't.
export function mergeState(c: Chat): { label: string; tone: string; pending: number } | undefined {
  const total = c.commits?.length ?? 0;
  if (!total) return undefined;
  const pending = Math.max(total - (c.landed ?? 0), 0);
  return pending
    ? { label: `${pending} unmerged`, tone: "warn", pending }
    : { label: "✓ merged", tone: "good", pending };
}

export const projectDot = (p: Project) => (p.top >= 0 ? `r${p.top}` : p.working > 0 ? "working" : "");
