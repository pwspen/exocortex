import "./tasks.css";
import { useCallback, useEffect, useRef, useState } from "preact/hooks";
import { Markdown } from "../chat/markdown";
import type { AppState, WorkItem } from "../shared/api";
import { api, post } from "../shared/api";
import { fail, reconnectListeners, workListeners } from "../shared/events";

type Lane = NonNullable<WorkItem["lane"]>;

// Lanes in page order, with what each asks of the person. Hidden lanes show
// only on request.
const lanes: { lane: Lane; title: string; hint: string; hidden?: boolean }[] = [
  { lane: "decide", title: "Decide", hint: "Proposed work. Approve, edit or dismiss it." },
  { lane: "ready", title: "Ready", hint: "Approved. Start opens a fresh chat with that approval." },
  { lane: "stalled", title: "Stalled", hint: "Its execution chat ended without merging this scope." },
  { lane: "in_flight", title: "In flight", hint: "Continue these in their execution chats." },
  {
    lane: "stale",
    title: "Stale",
    hint: "Never started, and its source chat ended over two weeks ago.",
    hidden: true,
  },
  { lane: "closed", title: "Done and dismissed", hint: "", hidden: true },
];
export function laneOf(w: WorkItem): Lane {
  if (w.lane) return w.lane;
  if (["done", "dismissed"].includes(w.state)) return "closed";
  if (w.state === "pending") return "decide";
  return w.chat ? "in_flight" : "ready";
}
export function visibleWork(items: WorkItem[], showAll = false) {
  const hidden = lanes.filter((l) => l.hidden).map((l) => l.lane);
  return items.filter((w) => showAll || !hidden.includes(laneOf(w)));
}
export function taskActions(w: WorkItem) {
  const lane = laneOf(w);
  if (lane === "closed" || lane === "in_flight") return [];
  if (lane === "stalled") return [...(w.can_retry ? ["retry-start"] : []), "done", "dismiss"];
  return [w.state === "pending" ? "approve" : "start", "edit", "done", "dismiss"];
}
// Bulk dismissal never touches work that has an execution chat.
export function dismissable(items: WorkItem[]) {
  return items.filter((w) => !w.chat && taskActions(w).includes("dismiss"));
}
export function workOrigin(w: WorkItem) {
  return ({ human: "You", chat: "Agent", sync: "GitHub sync", guide: "Guide" } as Record<string, string>)[
    w.origin ?? "chat"
  ];
}
export function workStatus(w: WorkItem) {
  const status = w.status ?? w.state;
  return (
    (
      {
        pending: "Needs approval",
        queued: "Approved · queued",
        active: "Started",
        review: "Ready for review",
        needs_you: "Needs you",
        closed: "Closed · not merged",
        done: "Done",
        dismissed: "Dismissed",
      } as Record<string, string>
    )[status] ?? status.replaceAll("_", " ")
  );
}
function useWork() {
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

function WorkDetail({ item, reload }: { item: WorkItem; reload: () => Promise<void> }) {
  const [saving, setSaving] = useState(false);
  const [editing, setEditing] = useState(false);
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
  return (
    <div class="work-detail">
      {editing ? (
        <form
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
        <>
          <details open={item.state === "pending"}>
            <summary>{item.title}</summary>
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
          </details>
          {item.note && <p class="hint">{item.note}</p>}
          {item.discussion_chat && (
            <p>
              <a href={`#/c/${item.discussion_chat}`}>Existing discussion</a>
            </p>
          )}
          <div class="row work-actions">
            {taskActions(item).map((action) => (
              <button
                type="button"
                class={`btn${action === "approve" ? " primary" : ""}`}
                key={action}
                disabled={saving}
                onClick={() => {
                  if (action === "edit") {
                    setTitle(item.title);
                    setAbstract(item.abstract);
                    setEditing(true);
                  } else void change(action);
                }}
              >
                {
                  (
                    {
                      approve: "Approve",
                      edit: "Edit",
                      done: "Already done",
                      dismiss: "Dismiss",
                      start: "Start",
                      "retry-start": "Retry preparation",
                    } as Record<string, string>
                  )[action]
                }
              </button>
            ))}
          </div>
        </>
      )}
    </div>
  );
}

export function WorkTable({
  items,
  state,
  reload,
}: {
  items: WorkItem[];
  state: AppState | null;
  reload: () => Promise<void>;
}) {
  return (
    <div class="work-table-scroll">
      <table>
        <thead>
          <tr>
            <th>Project</th>
            <th>Work</th>
            <th>Status</th>
            <th>From</th>
            <th>Execution chat</th>
            <th>Created</th>
          </tr>
        </thead>
        <tbody>
          {items.map((w) => (
            <tr key={w.id}>
              <td>{state?.projects.find((p) => p.slug === w.project)?.name ?? w.project}</td>
              <td>
                <WorkDetail item={w} reload={reload} />
              </td>
              <td>{workStatus(w)}</td>
              <td>
                {workOrigin(w)}
                {w.source_chat && (
                  <>
                    {" · "}
                    <a href={`#/c/${w.source_chat}`}>#{w.source_chat.split("-").at(-1)}</a>
                  </>
                )}
              </td>
              <td>{w.chat ? <a href={`#/c/${w.chat}`}>Open chat</a> : "—"}</td>
              <td>
                <time
                  dateTime={new Date(w.created).toISOString()}
                  title={new Date(w.created).toLocaleString()}
                >
                  {new Date(w.created).toLocaleDateString()}
                </time>
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

export function TasksPage({ state }: { state: AppState | null }) {
  const { items, error, reload } = useWork();
  const [showAll, setShowAll] = useState(false);
  const [project, setProject] = useState("");
  const [dismissing, setDismissing] = useState(false);
  const shown = visibleWork(items ?? [], showAll).filter((w) => !project || w.project === project);
  const open = dismissable(shown);
  const dismissAll = async () => {
    if (!confirm(`Dismiss ${open.length} work item${open.length === 1 ? "" : "s"}?`)) return;
    setDismissing(true);
    try {
      for (const w of open) {
        try {
          await post<WorkItem>("/api/tasks", { action: "dismiss", id: w.id, updated: w.updated });
        } catch (err) {
          fail(err);
        }
      }
    } finally {
      await reload();
      setDismissing(false);
    }
  };
  return (
    <div class="tasks-page work-items">
      <h1>Work</h1>
      <p class="hint">Only what's still in flight or waiting on you. Starting work is always your call.</p>
      <div class="row work-filters">
        <label>
          Project{" "}
          <select value={project} onChange={(e) => setProject(e.currentTarget.value)}>
            <option value="">All projects</option>
            {state?.projects.map((p) => (
              <option value={p.slug} key={p.slug}>
                {p.name}
              </option>
            ))}
          </select>
        </label>
        <label>
          <input type="checkbox" checked={showAll} onChange={(e) => setShowAll(e.currentTarget.checked)} />{" "}
          Show stale, done and dismissed
        </label>
        <button
          type="button"
          class="btn"
          disabled={dismissing || !open.length}
          onClick={() => void dismissAll()}
        >
          Dismiss all unstarted
        </button>
      </div>
      {error && (
        <p role="alert">
          {error}{" "}
          <button type="button" class="btn" onClick={() => void reload()}>
            Retry
          </button>
        </p>
      )}
      {items === null && !error && <p>Loading work…</p>}
      {lanes.map(({ lane, title, hint }) => {
        const rows = shown.filter((w) => laneOf(w) === lane);
        if (!rows.length) return null;
        return (
          <section key={lane} class="work-lane" aria-label={title}>
            <h2>
              {title} <span class="hint">{rows.length}</span>
            </h2>
            {hint && <p class="hint">{hint}</p>}
            <WorkTable items={rows} state={state} reload={reload} />
          </section>
        );
      })}
      {items !== null && !shown.length && (
        <p>
          Nothing waiting. Agents can propose future work from a chat, or you can approve a plan with Save for
          later.
        </p>
      )}
    </div>
  );
}

// workCounts counts the lanes that need the person, for the overview line.
export function workCounts(items: WorkItem[]) {
  const count = (lane: Lane) => items.filter((w) => laneOf(w) === lane).length;
  return [
    { lane: "decide", n: count("decide"), label: "to decide" },
    { lane: "ready", n: count("ready"), label: "ready to start" },
    { lane: "stalled", n: count("stalled"), label: "stalled" },
  ].filter((c) => c.n > 0);
}

// WorkSummary is the overview's one line about work; the list lives on the Work page.
export function WorkSummary() {
  const { items } = useWork();
  const counts = workCounts(items ?? []);
  if (!counts.length) return null;
  return (
    <p class="work-summary">
      <a href="#/tasks">Work</a>: {counts.map((c) => `${c.n} ${c.label}`).join(" · ")}
    </p>
  );
}

// Compact approval cards for work a chat filed that hasn't started yet.
export function WorkReminders({ sourceChat }: { sourceChat: string }) {
  const { items, error, reload } = useWork();
  const shown = (items ?? []).filter(
    (w) => w.source_chat === sourceChat && !w.chat && laneOf(w) !== "closed",
  );
  if (!shown.length && !error) return null;
  return (
    <section class="work-items work-reminders" aria-label="Work from this chat">
      <h2>Work from this chat</h2>
      <a href="#/tasks">Open Work</a>
      {error && <p role="alert">{error}</p>}
      {shown.map((w) => (
        <article key={w.id}>
          <p class="hint">{workStatus(w)}</p>
          <WorkDetail item={w} reload={reload} />
        </article>
      ))}
    </section>
  );
}
