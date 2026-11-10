import { useEffect, useState } from "preact/hooks";
import type { AppState, Chat, Project } from "../shared/api";
import { api, post } from "../shared/api";
import { chatDot } from "../shared/chat";
import { ChatRow } from "../shared/components";
import { fail } from "../shared/events";
import { chatsProject } from "../shared/navigation";
import { Composer } from "./composer";

export function StandaloneChats({ state, focus }: { state: AppState | null; focus?: unknown }) {
  const [slot, setSlot] = useState("auto");
  return (
    <div class="page">
      <h1>Chats</h1>
      <p class="sub">
        Questions and ideas outside a project. Add a conversation to a project when it’s ready.
      </p>
      <Composer
        draft="standalone"
        roster={state?.roster}
        slot={slot}
        onSlot={setSlot}
        placeholder="What’s on your mind?"
        focus={focus}
        onSend={async (text, images) => {
          const c = await post<Chat>("/api/chats", { project: chatsProject, slot, text, images });
          location.hash = `#/c/${c.id}`;
        }}
      />
      {state?.chats
        .filter((c) => c.project === chatsProject)
        .map((c) => (
          <ChatRow key={c.id} chat={c} dot={chatDot(c)} />
        ))}
      <a class="btn" href={`#/search/${chatsProject}`}>
        Search ended chats
      </a>
    </div>
  );
}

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
              const added = await post<Project[]>("/api/projects/new", { name });
              const p = added[0];
              if (!p) throw new Error("No project was created");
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
