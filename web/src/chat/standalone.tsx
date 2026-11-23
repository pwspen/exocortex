import { useEffect, useState } from "preact/hooks";
import type { AppState, Chat, Project } from "../shared/api";
import { api, post } from "../shared/api";
import { fail } from "../shared/events";
import { chatsProject } from "../shared/navigation";

export function ProjectHandoff({ chat }: { chat: Chat }) {
  const [projects, setProjects] = useState<Project[]>([]);
  const [target, setTarget] = useState("");
  const [name, setName] = useState("");
  const [busy, setBusy] = useState(false);
  useEffect(() => {
    api<AppState>("/api/state")
      .then((s) => setProjects(s.projects.filter((p) => p.slug !== chatsProject && !p.archived)))
      .catch(fail);
  }, []);
  return (
    <details>
      <summary>Add to project…</summary>
      <p class="sub">
        Starts a linked chat with this conversation as context. Files and attachments stay here.
      </p>
      <select
        class="field"
        aria-label="Destination project"
        value={target}
        onChange={(e) => setTarget(e.currentTarget.value)}
      >
        <option value="">Choose a project</option>
        {projects.map((p) => (
          <option key={p.slug} value={p.slug}>
            {p.name}
          </option>
        ))}
        <option value="new">Create project…</option>
      </select>
      {target === "new" && (
        <input
          class="field"
          aria-label="New project name"
          placeholder="my-project"
          value={name}
          onInput={(e) => setName(e.currentTarget.value)}
        />
      )}
      <button
        type="button"
        class="btn"
        disabled={
          busy ||
          !target ||
          (target === "new" && !name.trim()) ||
          chat.status === "working" ||
          chat.status === "blocked"
        }
        onClick={async () => {
          setBusy(true);
          try {
            let slug = target;
            if (slug === "new") {
              const p = await post<Project>("/api/projects/new", { name });
              slug = p.slug;
              setProjects((ps) => [...ps, p]);
              setTarget(slug);
            }
            const next = await post<Chat>(`/api/chats/${chat.id}/handoff`, { project: slug });
            location.hash = `#/c/${next.id}`;
          } catch (e) {
            fail(e);
          } finally {
            setBusy(false);
          }
        }}
      >
        {busy ? "Adding…" : "Continue in project"}
      </button>
    </details>
  );
}
