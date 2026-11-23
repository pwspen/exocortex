import { useState } from "preact/hooks";
import { Markdown } from "../chat/markdown";
import type { Chat, WorkItem } from "../shared/api";
import { chatName } from "../shared/chat";
import { ago, compact, untilShort } from "../shared/format";

const firstReviewWindow = 7 * 86_400_000;

function outcome(chat: Chat) {
  if (chat.limited) return "Out of quota";
  if (chat.status === "closed") return "Closed";
  if (chat.status === "blocked") return "Needs an answer";
  if (chat.status === "interrupted") return "Interrupted";
  if (chat.status === "failed" || chat.error) return "Failed";
  if (chat.status !== "idle") return "";
  if (chat.checks && !chat.checks.ok) return "Checks failed";
  if (chat.calls?.some((call) => !call.decision)) return "Awaiting approval";
  if (chat.role === "guide") return "Guide replied";
  if ((chat.commits?.length ?? 0) > (chat.landed ?? 0)) return "Ready to merge";
  if (chat.queue_task && !chat.landed) return "Awaiting review";
  return "";
}

export function projectRecap(chats: Chat[], items: WorkItem[], since: number) {
  const workByID = new Map(items.map((item) => [item.id, item]));
  return chats
    .flatMap((chat) => {
      const commits = (chat.commits ?? [])
        .slice(0, chat.status === "merged" ? undefined : (chat.landed ?? 0))
        .map((commit) => ({
          ...commit,
          landed_at:
            commit.landed_at ??
            chat.approval?.completed ??
            (chat.status === "merged" ? chat.since || chat.updated : commit.time),
        }))
        .filter((commit) => commit.landed_at > since);
      const outcomeAt = chat.updated > since ? chat.updated : 0;
      const status =
        outcomeAt && (chat.active_ms || chat.tokens || chat.error || chat.status === "failed")
          ? outcome(chat)
          : "";
      if (!status && !commits.length) return [];
      const at = Math.max(status ? outcomeAt : 0, ...commits.map((commit) => commit.landed_at));
      const work = chat.queue_task ? workByID.get(chat.queue_task) : undefined;
      return [
        {
          chat,
          commits,
          at,
          label: [commits.length ? `${commits.length} landed` : "", status].filter(Boolean).join(" · "),
          motivation: chat.approval?.scope || work?.abstract || "",
        },
      ];
    })
    .sort((a, b) => b.at - a.at || a.chat.id.localeCompare(b.chat.id));
}

export function ProjectRecap({ slug, chats, items }: { slug: string; chats: Chat[]; items: WorkItem[] }) {
  const key = `exo.overview.reviewed.${slug}`;
  const [since, setSince] = useState(
    () => Number(localStorage.getItem(key)) || Date.now() - firstReviewWindow,
  );
  const rows = projectRecap(chats, items, since);
  const markReviewed = () => {
    const at = rows[0]?.at;
    if (at === undefined) return;
    localStorage.setItem(key, String(at));
    setSince(at);
  };
  return (
    <section class="box recap" aria-labelledby="overview-recap">
      <div class="row">
        <h2 id="overview-recap" tabIndex={-1}>
          Recap <span class="n">{rows.length}</span>
        </h2>
        <button type="button" class="btn sm" disabled={!rows.length} onClick={markReviewed}>
          Mark reviewed
        </button>
      </div>
      {rows.map(({ chat, at, label, commits, motivation }) => (
        <details key={chat.id} class="line-item">
          <summary class="line">
            <span class="state">{label}</span>
            <span class="t" title={chat.title}>
              {chatName(chat)}
            </span>
            <span class="meta">
              {[
                chat.role === "guide" ? "Guide" : chat.role === "worker" ? "Worker" : "",
                chat.active_ms
                  ? `${chat.active_ms < 60_000 ? "<1m" : untilShort(chat.active_ms)} active`
                  : "",
                chat.tokens ? `${compact(chat.tokens)} tokens` : "",
                ago(at),
              ]
                .filter(Boolean)
                .join(" · ")}
            </span>
          </summary>
          {motivation && <Markdown text={motivation} chatId={chat.id} />}
          <ul>
            {commits.map((commit) => (
              <li key={commit.sha}>
                <a href={`#/c/${chat.id}/commit/${commit.sha}`}>{commit.title}</a>
              </li>
            ))}
            <li>
              <a href={`#/c/${chat.id}`}>Open chat</a>
            </li>
          </ul>
        </details>
      ))}
      {!rows.length && <p class="empty">No new activity since your last review.</p>}
    </section>
  );
}
