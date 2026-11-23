import "./tasks.css";
import { useCallback, useEffect, useRef, useState } from "preact/hooks";
import { Markdown } from "../chat/markdown";
import type { WorkItem } from "../shared/api";
import { api, post } from "../shared/api";
import { fail, reconnectListeners, workListeners } from "../shared/events";
import { ago } from "../shared/format";

export type Lane = NonNullable<WorkItem["lane"]>;

export function laneOf(w: WorkItem): Lane {
  if (w.lane) return w.lane;
  if (["done", "dismissed"].includes(w.state)) return "closed";
  if (w.state === "pending") return "decide";
  return w.chat ? "in_flight" : "ready";
}
export function taskActions(w: WorkItem) {
  const lane = laneOf(w);
  if (lane === "closed" || lane === "in_flight") return [];
  if (lane === "stalled") return [...(w.can_retry ? ["retry-start"] : []), "done", "dismiss"];
  return [w.state === "pending" ? "approve" : "start", "edit", "done", "dismiss"];
}
export function workOrigin(w: WorkItem) {
  return ({ human: "you", chat: "agent", sync: "GitHub sync", guide: "guide" } as Record<string, string>)[
    w.origin ?? "chat"
  ];
}
export function workStatus(w: WorkItem) {
  const status = w.status ?? w.state;
  return (
    (
      {
        pending: "approve?",
        queued: "ready to start",
        active: "started",
        review: "ready for review",
        needs_you: "needs you",
        closed: "closed unmerged",
        done: "done",
        dismissed: "dismissed",
      } as Record<string, string>
    )[status] ?? status.replaceAll("_", " ")
  );
}
const actionLabels: Record<string, string> = {
  approve: "Approve",
  start: "Start",
  "retry-start": "Retry",
  edit: "Edit",
  done: "Already done",
  dismiss: "Dismiss",
};
const primaryActions = ["approve", "start", "retry-start"];

export function useWork() {
  const [items, setItems] = useState<WorkItem[] | null>(null);
  const [error, setError] = useState("");
  const request = useRef(0);
  const reload = useCallback(async () => {
    const seq = ++request.current;
    try {
      const q = await api<{ items: WorkItem[] }>("/api/tasks");
      if (seq !== request.current) return;
      setItems(q.items ?? []);
      setError("");
    } catch (err) {
      if (seq === request.current) setError(err instanceof Error ? err.message : String(err));
    }
  }, []);
  useEffect(() => {
    const refresh = () => void reload();
    refresh();
    workListeners.add(refresh);
    reconnectListeners.add(refresh);
    return () => {
      request.current++;
      workListeners.delete(refresh);
      reconnectListeners.delete(refresh);
    };
  }, [reload]);
  return { items, error, reload };
}

// WorkRow is one line: title, what it needs, where it came from, and its
// actions. The title expands the abstract; Edit opens the form in place.
export function WorkRow({
  item,
  project,
  reload,
}: {
  item: WorkItem;
  project?: string;
  reload: () => Promise<void>;
}) {
  const [open, setOpen] = useState(false);
  const [editing, setEditing] = useState(false);
  const [saving, setSaving] = useState(false);
  const [title, setTitle] = useState(item.title);
  const [abstract, setAbstract] = useState(item.abstract);
  const change = async (action: string) => {
    setSaving(true);
    try {
      const next = await post<WorkItem>("/api/tasks", {
        action,
        id: item.id,
        updated: item.updated,
        title,
        abstract,
      });
      setEditing(false);
      await reload();
      if ((action === "start" || action === "retry-start") && next.chat) location.hash = `/c/${next.chat}`;
    } catch (err) {
      fail(err);
      await reload();
    } finally {
      setSaving(false);
    }
  };
  const act = (action: string) => {
    if (action !== "edit") return void change(action);
    setTitle(item.title);
    setAbstract(item.abstract);
    setEditing(true);
  };
  const lane = laneOf(item);
  return (
    <div class={`line-item work ${lane}`}>
      <div class="line">
        <span class={`dot work ${lane}`} />
        <button
          type="button"
          class="t"
          aria-expanded={open}
          title={item.title}
          onClick={() => setOpen(!open)}
        >
          {item.title}
        </button>
        <span class="meta">
          {workStatus(item)} · from {workOrigin(item)}
          {item.source_chat && (
            <>
              {" "}
              <a href={`#/c/${item.source_chat}`}>chat</a>
            </>
          )}
          {item.chat && item.chat !== item.source_chat && (
            <>
              {" · "}
              <a href={`#/c/${item.chat}`}>execution</a>
            </>
          )}
          {" · "}
          {ago(item.updated)}
        </span>
        {project && <span class="proj">{project}</span>}
        <span class="acts">
          {taskActions(item).map((a) => (
            <button
              type="button"
              class={primaryActions.includes(a) ? "btn sm primary" : "quiet"}
              key={a}
              disabled={saving}
              onClick={() => act(a)}
            >
              {actionLabels[a]}
            </button>
          ))}
        </span>
      </div>
      {editing ? (
        <form
          class="more"
          onSubmit={(e) => {
            e.preventDefault();
            void change("edit");
          }}
        >
          <label>
            Title
            <input value={title} maxLength={300} required onInput={(e) => setTitle(e.currentTarget.value)} />
          </label>
          <label>
            Abstract
            <textarea
              value={abstract}
              maxLength={30000}
              required
              onInput={(e) => setAbstract(e.currentTarget.value)}
            />
          </label>
          <p class="hint">Saving changes requires a new approval before this work can start.</p>
          <div class="row">
            <button type="submit" class="btn primary" disabled={saving}>
              Save changes
            </button>
            <button type="button" class="btn" disabled={saving} onClick={() => setEditing(false)}>
              Cancel
            </button>
          </div>
        </form>
      ) : (
        open && (
          <div class="more">
            <Markdown text={item.abstract} chatId={item.source_chat} />
            {item.images_chat && item.images?.length ? (
              <div class="work-images">
                {item.images.map((name) => (
                  <a
                    key={name}
                    href={`/api/chats/${item.images_chat}/images/${name}`}
                    target="_blank"
                    rel="noreferrer"
                  >
                    <img src={`/api/chats/${item.images_chat}/images/${name}`} alt="Attached context" />
                  </a>
                ))}
              </div>
            ) : null}
            {item.approval && <p class="hint">Approved {new Date(item.approval.at).toLocaleString()}</p>}
            {item.discussion_chat && <a href={`#/c/${item.discussion_chat}`}>Existing discussion</a>}
          </div>
        )
      )}
      {item.note && <p class="note">{item.note}</p>}
    </div>
  );
}

// Work a chat filed that hasn't started yet, beside that conversation.
export function WorkReminders({ sourceChat }: { sourceChat: string }) {
  const { items, error, reload } = useWork();
  const shown = (items ?? []).filter(
    (w) => w.source_chat === sourceChat && !w.chat && laneOf(w) !== "closed",
  );
  if (!shown.length && !error) return null;
  return (
    <section class="work-reminders" aria-label="Work from this chat">
      <h2>Work from this chat</h2>
      {error && <p role="alert">{error}</p>}
      {shown.map((w) => (
        <WorkRow key={w.id} item={w} reload={reload} />
      ))}
    </section>
  );
}
