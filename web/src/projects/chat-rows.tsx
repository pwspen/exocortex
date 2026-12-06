import "./chat-rows.css";
import type { ComponentChildren } from "preact";
import type { Chat } from "../shared/api";
import { chatName } from "../shared/chat";
import { ago, clock, compact, tokenSplit } from "../shared/format";
import { ChatSlotIcon } from "../shared/slots";

// A bucket is why an ended chat is in the past: its work landed, it left
// commits behind, it never committed, it was the guide, or it was imported.
export type Bucket = "merged" | "abandoned" | "talk" | "guide" | "imported";
export const buckets: [Bucket, string, string][] = [
  ["merged", "Merged", "Ended with every commit landed"],
  ["abandoned", "Work left", "Closed with commits that never landed"],
  ["talk", "No commits", "Closed without committing anything"],
  ["guide", "Guide", "The project's guide chats"],
  ["imported", "Imported", "Read-only history from the importer"],
];
const perBucket = 30;
// The first review covers a week, like the recap it replaces.
const firstReviewWindow = 7 * 86_400_000;

export function bucketOf(c: Chat): Bucket | undefined {
  if (c.status === "imported") return "imported";
  if (c.status !== "merged" && c.status !== "closed") return undefined;
  if (c.role === "guide") return "guide";
  const total = c.commits?.length ?? 0;
  if (c.status === "merged" || (total > 0 && (c.landed ?? 0) >= total)) return "merged";
  return total > 0 ? "abandoned" : "talk";
}

export const endedAt = (c: Chat) => c.since || c.updated || 0;

export function bucketCounts(chats: Chat[]): Record<Bucket, number> {
  const counts: Record<Bucket, number> = { merged: 0, abandoned: 0, talk: 0, guide: 0, imported: 0 };
  for (const c of chats) {
    const b = bucketOf(c);
    if (b) counts[b]++;
  }
  return counts;
}

// reviewedKey holds, per project and browser, when the person last marked
// the ended pane reviewed: the one preference the Overview keeps.
export const reviewedKey = (slug: string) => `exo.overview.reviewed.${slug}`;
export const reviewedSince = (slug: string) =>
  Number(localStorage.getItem(reviewedKey(slug))) || Date.now() - firstReviewWindow;

// endedRows lists the ended chats in one bucket, or all of them, whose name
// has the query, newest first, keeping the latest 30 of each bucket. A row
// is fresh when its chat ended after the last review.
export function endedRows(
  chats: Chat[],
  show: Bucket | "",
  query = "",
  since = 0,
): { chat: Chat; bucket: Bucket; fresh: boolean }[] {
  const q = query.trim().toLowerCase();
  const rows = chats.flatMap((chat) => {
    const bucket = bucketOf(chat);
    if (!bucket || (show && bucket !== show)) return [];
    if (q && !`${chat.title} ${chat.short ?? ""}`.toLowerCase().includes(q)) return [];
    return [{ chat, bucket, fresh: endedAt(chat) > since }];
  });
  rows.sort((a, b) => endedAt(b.chat) - endedAt(a.chat) || a.chat.id.localeCompare(b.chat.id));
  const seen: Partial<Record<Bucket, number>> = {};
  return rows.filter((r) => {
    const n = (seen[r.bucket] ?? 0) + 1;
    seen[r.bucket] = n;
    return n <= perBucket;
  });
}

export const bucketChip = (bucket: Bucket): { label: string; tone: string } =>
  bucket === "merged"
    ? { label: "Merged", tone: "good" }
    : bucket === "abandoned"
      ? { label: "Work left", tone: "warn" }
      : { label: bucket === "imported" ? "Imported" : "Closed", tone: "" };

// rowCells reads a chat's counts out as text: tokens, working time and lines
// over commits, each "" when there is nothing to say.
export function rowCells(chat: Chat, working: number) {
  const commits = chat.commits ?? [];
  const adds = commits.reduce((n, c) => n + c.adds, 0);
  const dels = commits.reduce((n, c) => n + c.dels, 0);
  return {
    tokens: chat.tokens ? compact(chat.tokens) : "",
    working: working > 0 ? clock(working) : "",
    lines: commits.length ? `+${adds} −${dels}` : "",
    commits: commits.length ? `${commits.length} commit${commits.length === 1 ? "" : "s"}` : "",
  };
}

export interface RowProps {
  chat: Chat;
  chips: { label: string; tone: string }[];
  tone?: string;
  note?: string;
  // when is the time the right column counts from, ended or started.
  when: number;
  working?: number;
  seat?: number | string;
  selected?: boolean;
  needs?: boolean;
  // fresh marks a chat that ended since the person last marked the pane reviewed.
  fresh?: boolean;
  onPick: () => void;
  shortcut?: string;
  strips?: ComponentChildren;
  actions?: ComponentChildren;
}

// ChatRow is one chat on one line: icon, name, state, then counts in aligned
// columns and any action at the end. It folds to two lines when narrow. The
// row is a button that picks the chat; nothing in it navigates.
export function ChatRow(p: RowProps) {
  const cells = rowCells(p.chat, p.working ?? 0);
  const inner = (
    <>
      <ChatSlotIcon name={p.chat.slot} />
      {p.seat !== undefined && <span class="seat">{p.seat}</span>}
      <span class="main">
        <span class="name">
          {p.fresh && <i class="dot fresh" title="Ended since your last review" />}
          {chatName(p.chat)}
        </span>
        {p.note && <span class="note">{p.note}</span>}
      </span>
      <span class="chips">
        {p.chips.map((c) => (
          <span key={c.label} class={`state sm ${c.tone}`}>
            {c.label}
          </span>
        ))}
      </span>
      <span class="cells">
        <span class="cell tokens" title={tokenSplit(p.chat.counts) || undefined}>
          {cells.tokens}
        </span>
        <span class="cell time">{cells.working}</span>
        <span class="cell lines" title={cells.commits || undefined}>
          {cells.lines}
        </span>
        {p.strips && <span class="strips">{p.strips}</span>}
        <span class="cell when" title={new Date(p.when).toLocaleString()}>
          {ago(p.when)}
        </span>
      </span>
    </>
  );
  const cls = `chat-row tone-${p.tone || "idle"}${p.selected ? " on" : ""}${p.needs ? " needs" : ""}`;
  return (
    <div class={cls}>
      <button
        type="button"
        class="pick"
        data-pick={p.chat.id}
        aria-pressed={p.selected}
        aria-keyshortcuts={p.shortcut}
        title={p.chat.title}
        onClick={p.onPick}
      >
        {inner}
      </button>
      {p.actions && <span class="acts">{p.actions}</span>}
    </div>
  );
}
