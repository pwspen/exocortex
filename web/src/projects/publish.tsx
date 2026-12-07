import { useState } from "preact/hooks";
import type { Project } from "../shared/api";
import { post } from "../shared/api";
import { Switch } from "../shared/controls";
import { fail } from "../shared/events";

// ProjectPublish creates a GitHub repo of yours for a repo with no origin and
// turns sync on. Public repos need the Commits author email, like Push.
export function ProjectPublish({ project, onPublished }: { project: Project; onPublished: () => void }) {
  const [name, setName] = useState(() => project.repo.split("/").pop() ?? "");
  const [isPublic, setPublic] = useState(false);
  const [busy, setBusy] = useState(false);
  const publish = async () => {
    setBusy(true);
    try {
      await post(`/api/projects/${project.slug}/publish`, { name, public: isPublic });
      onPublished();
    } catch (e) {
      fail(e);
    } finally {
      setBusy(false);
    }
  };
  return (
    <>
      <form
        class="row"
        onSubmit={(e) => {
          e.preventDefault();
          void publish();
        }}
      >
        <input
          class="field"
          style={{ flex: 1 }}
          placeholder="repo name"
          value={name}
          onInput={(e) => setName(e.currentTarget.value)}
        />
        <button class="btn" disabled={busy || !name.trim()} type="submit">
          {busy ? "Publishing" : "Publish to GitHub"}
        </button>
      </form>
      <p>
        <Switch
          on={isPublic}
          label="Public"
          title="Off, the repo is private. Public needs an author email under Commits, and every commit must be by it."
          toggle={setPublic}
        />
      </p>
    </>
  );
}
