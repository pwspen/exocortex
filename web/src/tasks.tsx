import "./tasks.css";
import { useEffect, useState } from "preact/hooks";
import type { AppState } from "./api";
import { api, post } from "./api";
import { fail } from "./util";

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
  return t.state === "ready" ? ["pause", "cancel"] : ["ready", "cancel"];
}
export function TasksPage({ state, tick }: { state: AppState | null; tick: number }) {
  const [queue, setQueue] = useState<Queue | null>(null);
  const [text, setText] = useState("");
  const [project, setProject] = useState("");
  const [autoMerge, setAutoMerge] = useState(false);
  const [editing, setEditing] = useState("");
  const [dependencies, setDependencies] = useState<string[]>([]);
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
  const clear = () => {
    setEditing("");
    setText("");
    setDependencies([]);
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
        Capture ideas in Inbox. Ready authorizes implementation. Queue order is priority; dependencies must be
        merged first. The scheduler runs only these human-created tasks.
      </p>
      {!state?.projects.length && (
        <p>
          <a href="#/add">Add a project</a> to start capturing tasks.
        </p>
      )}
      <form
        onSubmit={async (e) => {
          e.preventDefault();
          setSaving(true);
          try {
            await post("/api/tasks", {
              action: editing ? "edit" : "add",
              id: editing,
              text,
              project: project || state?.projects[0]?.slug,
              auto_merge: autoMerge,
              dependencies,
            });
            clear();
            await reload();
          } catch (err) {
            fail(err);
          } finally {
            setSaving(false);
          }
        }}
      >
        <label>
          Project{" "}
          <select
            value={project || state?.projects[0]?.slug || ""}
            onChange={(e) => setProject(e.currentTarget.value)}
          >
            {state?.projects.map((p) => (
              <option value={p.slug} key={p.slug}>
                {p.name}
              </option>
            ))}
          </select>
        </label>
        <label>
          {editing ? "Edit task" : "Capture an idea"}
          <textarea
            required
            value={text}
            onInput={(e) => setText(e.currentTarget.value)}
            placeholder="What should exo work on? Include how to know it is done."
          />
        </label>
        {editing && (
          <fieldset>
            <legend>Depends on</legend>
            {items
              .filter((t) => t.id !== editing && t.state !== "cancelled")
              .map((t) => (
                <label key={t.id} class="dependency">
                  <input
                    type="checkbox"
                    checked={dependencies.includes(t.id)}
                    onChange={(e) =>
                      setDependencies(
                        e.currentTarget.checked
                          ? [...dependencies, t.id]
                          : dependencies.filter((id) => id !== t.id),
                      )
                    }
                  />
                  {t.text}
                </label>
              ))}
          </fieldset>
        )}
        <div class="row">
          <label>
            <input
              type="checkbox"
              checked={autoMerge}
              onChange={(e) => setAutoMerge(e.currentTarget.checked)}
            />{" "}
            Auto-merge after checks pass
          </label>
          <button type="submit" class="btn" disabled={saving || !text.trim() || !state?.projects.length}>
            {editing ? "Save task" : "Add to Inbox"}
          </button>
          {editing && (
            <button class="btn" type="button" onClick={clear}>
              Cancel edit
            </button>
          )}
        </div>
      </form>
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
              {!t.chat && !["done", "cancelled"].includes(t.state) && (
                <button
                  type="button"
                  class="btn"
                  disabled={saving}
                  onClick={() => {
                    setEditing(t.id);
                    setText(t.text);
                    setProject(t.project);
                    setAutoMerge(t.auto_merge);
                    setDependencies(t.dependencies ?? []);
                  }}
                >
                  Edit
                </button>
              )}
              {taskActions(t).map((action) => (
                <button
                  type="button"
                  class="btn"
                  key={action}
                  disabled={saving}
                  onClick={() => change(action, t.id)}
                >
                  {action === "ready" ? "Ready — authorize work" : action}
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
      {!items.length && <p>No tasks yet. Capture an idea above.</p>}
    </div>
  );
}
