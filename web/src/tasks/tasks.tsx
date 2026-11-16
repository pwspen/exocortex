import "./tasks.css";
import { useCallback, useEffect, useRef, useState } from "preact/hooks";
import { Markdown } from "../chat/markdown";
import type { AppState, WorkItem } from "../shared/api";
import { api, post } from "../shared/api";
import { fail, reconnectListeners, workListeners } from "../shared/events";

export function visibleWork(items: WorkItem[], showAll = false) {
  return items.filter((w) => showAll || !["done", "dismissed"].includes(w.status ?? w.state));
}
export function taskActions(w: WorkItem) {
  if (["done", "dismissed"].includes(w.state)) return [];
  if (w.chat) return w.can_retry ? ["retry-start"] : [];
  return w.state === "pending" ? ["approve", "edit", "dismiss"] : ["start", "edit", "dismiss"];
}
export function dismissable(items: WorkItem[]) {
  return items.filter((w) => taskActions(w).includes("dismiss"));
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
            <th>Source chat</th>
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
                {w.source_chat ? (
                  <a href={`#/c/${w.source_chat}`}>#{w.source_chat.split("-").at(-1)}</a>
                ) : (
                  "—"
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
      <h1>Work queue</h1>
      <p class="hint">
        Approve an abstract to keep it for later. Start opens a fresh chat with that approval.
      </p>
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
          Show completed and dismissed
        </label>
        <button
          type="button"
          class="btn"
          disabled={dismissing || !open.length}
          onClick={() => void dismissAll()}
        >
          Dismiss all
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
      {shown.length > 0 && <WorkTable items={shown} state={state} reload={reload} />}
      {items !== null && !shown.length && (
        <p>
          No work here. Agents can propose future work from a chat, or you can approve a plan with Save for
          later.
        </p>
      )}
    </div>
  );
}

// Compact approval cards belong beside their source conversation; overview
// resurfaces approved work once that conversation is no longer running.
export function WorkReminders({ sourceChat }: { sourceChat?: string }) {
  const { items, error, reload } = useWork();
  const shown = visibleWork(items ?? []).filter((w) =>
    sourceChat ? w.source_chat === sourceChat && !w.chat : w.remind,
  );
  if (!shown.length && !error) return null;
  return (
    <section
      class="work-items work-reminders"
      aria-label={sourceChat ? "Work from this chat" : "Work to revisit"}
    >
      <h2>{sourceChat ? "Work from this chat" : "Work to revisit"}</h2>
      <a href="#/tasks">Open work queue</a>
      {error && <p role="alert">{error}</p>}
      {shown.map((w) => (
        <article key={w.id}>
          <p class="hint">
            {workStatus(w)}
            {!sourceChat && ` · ${w.project}`}
          </p>
          <WorkDetail item={w} reload={reload} />
          {!sourceChat && (
            <div class="row">
              {w.source_chat && <a href={`#/c/${w.source_chat}`}>Source chat</a>}
              {w.chat && <a href={`#/c/${w.chat}`}>Execution chat</a>}
            </div>
          )}
        </article>
      ))}
    </section>
  );
}
