import "./tasks.css";
import { useEffect, useState } from "preact/hooks";
import type { AppState } from "../shared/api";
import { api, post } from "../shared/api";
import { fail } from "../shared/events";

interface Task {
  id: string;
  project: string;
  text: string;
  state: string;
  auto_merge: boolean;
  dependencies: string[] | null;
  chat?: string;
  note?: string;
}
interface Queue {
  items: Task[] | null;
  paused: boolean;
  target: number;
  average: number;
}
export function taskActions(t: Task): string[] {
  if (t.state === "done" || t.state === "cancelled") return [];
  if (t.chat) return t.state === "paused" ? ["resume", "cancel"] : ["pause", "cancel"];
  return t.state === "ready" ? ["pause", "cancel"] : ["cancel"];
}
export function TasksPage({ state, tick }: { state: AppState | null; tick: number }) {
  const [queue, setQueue] = useState<Queue | null>(null);
  const [saving, setSaving] = useState(false);
  const reload = () => api<Queue>("/api/tasks").then(setQueue).catch(fail);
  useEffect(() => {
    reload();
  }, [tick]);
  const items = queue?.items ?? [];
  const change = async (action: string, id = "", extra = {}) => {
    setSaving(true);
    try {
      await post("/api/tasks", { action, id, ...extra });
      await reload();
    } catch (err) {
      fail(err);
    } finally {
      setSaving(false);
    }
  };
  return (
    <div class="tasks-page">
      <header class="row">
        <h1>Tasks</h1>
        <button
          type="button"
          class="btn"
          disabled={saving || !queue}
          onClick={() => change(queue?.paused ? "resume-scheduler" : "pause-scheduler")}
        >
          {queue?.paused ? "Resume scheduler" : "Pause scheduler"}
        </button>
        <a href="#/settings/scheduler">Scheduler settings</a>
      </header>
      <p>
        {queue?.paused ? "Paused" : "Running"} · Target {queue?.target ?? 1} agents · Achieved{" "}
        {(queue?.average ?? 0).toFixed(2)} while work and quota permit, since restart.
      </p>
      <p>
        Approve work in its chat with Save for later. Queue order is priority; dependencies must be merged
        first. The scheduler resumes the approved conversation when quota permits.
      </p>
      {!state?.projects.length && (
        <p>
          <a href="#/add">Add a project</a> to start capturing tasks.
        </p>
      )}
      <ol class="task-list">
        {items.map((t, i) => (
          <li key={t.id}>
            <div class="row">
              <strong>{t.state.replaceAll("_", " ")}</strong>
              <span>{state?.projects.find((p) => p.slug === t.project)?.name ?? t.project}</span>
              <span>{t.auto_merge ? "Auto-merge" : "Review before merge"}</span>
            </div>
            <p class="task-text">{t.text}</p>
            {!!t.dependencies?.length && (
              <p>
                Depends on:{" "}
                {t.dependencies.map((id) => items.find((d) => d.id === id)?.text ?? id).join("; ")}
              </p>
            )}
            {t.note && <p>{t.note}</p>}
            <div class="row">
              {t.chat && <a href={`#/c/${t.chat}`}>Open chat, commits and checks</a>}
              {taskActions(t).map((action) => (
                <button
                  type="button"
                  class="btn"
                  key={action}
                  disabled={saving}
                  onClick={() => change(action, t.id)}
                >
                  {action}
                </button>
              ))}
              <button
                type="button"
                class="btn"
                aria-label="Move task up"
                disabled={saving || i === 0}
                onClick={() => change("move", t.id, { before: items[i - 1]?.id })}
              >
                ↑
              </button>
              <button
                type="button"
                class="btn"
                aria-label="Move task down"
                disabled={saving || i === items.length - 1}
                onClick={() => change("move", t.id, { before: items[i + 2]?.id ?? "" })}
              >
                ↓
              </button>
            </div>
          </li>
        ))}
      </ol>
      {!items.length && <p>No queued work. Approve a plan in a chat and choose Save for later.</p>}
    </div>
  );
}
