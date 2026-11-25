import { useState } from "preact/hooks";
import type { AppState, ImportReport, Project } from "../shared/api";
import { api, post } from "../shared/api";
import { fail } from "../shared/events";
import { activeProjects, archivedProjects } from "../shared/navigation";
import { AddProject, ImportDetails } from "./add";
import "./projects.css";

// Reorder carries an active project's position controls; it sets sidebar order and number shortcuts.
type Reorder = {
  index: number;
  count: number;
  onMove: (up: boolean) => void;
  onDragStart: () => void;
  onDragEnd: () => void;
};

// ProjectRow holds a project's registration controls, which live only here.
function ProjectRow({
  project,
  onChanged,
  reorder,
}: {
  project: Project;
  onChanged: () => void;
  reorder?: Reorder;
}) {
  const archive = async () => {
    try {
      await post(`/api/projects/${project.slug}/archive`, { archived: !project.archived });
      onChanged();
    } catch (e) {
      fail(e);
    }
  };
  const remove = async () => {
    if (!confirm(`Remove ${project.name} from exo? The repository and chat logs will not be deleted.`))
      return;
    try {
      await api<unknown>(`/api/projects/${project.slug}`, "DELETE");
      onChanged();
    } catch (e) {
      fail(e);
    }
  };
  const href = `#/p/${project.slug}`;
  return (
    <div class="item project-row">
      {reorder && (
        <>
          <button
            type="button"
            class="project-grip"
            draggable
            title={`Drag to reorder ${project.name}`}
            aria-label={`Reorder ${project.name}; use arrow keys to move`}
            onDragStart={(e) => {
              reorder.onDragStart();
              e.dataTransfer?.setData("text/plain", project.slug);
            }}
            onDragEnd={reorder.onDragEnd}
            onKeyDown={(e) => {
              if (e.key === "ArrowUp" && reorder.index > 0) {
                e.preventDefault();
                reorder.onMove(true);
              }
              if (e.key === "ArrowDown" && reorder.index < reorder.count - 1) {
                e.preventDefault();
                reorder.onMove(false);
              }
            }}
          >
            ⠿
          </button>
          <span class="project-moves">
            <button
              type="button"
              class="btn sm"
              title="Move up"
              aria-label={`Move ${project.name} up`}
              disabled={reorder.index === 0}
              onClick={() => reorder.onMove(true)}
            >
              ↑
            </button>
            <button
              type="button"
              class="btn sm"
              title="Move down"
              aria-label={`Move ${project.name} down`}
              disabled={reorder.index === reorder.count - 1}
              onClick={() => reorder.onMove(false)}
            >
              ↓
            </button>
          </span>
        </>
      )}
      <span class="main">
        <a class="plain t" href={project.archived ? `${href}/settings` : href}>
          {project.name}
        </a>
        <span class="s t">{project.path === "." ? project.repo : `${project.repo}/${project.path}`}</span>
      </span>
      <button type="button" class="btn" onClick={archive}>
        {project.archived ? "Reactivate" : "Archive"}
      </button>
      <button type="button" class="btn danger" onClick={remove}>
        Remove
      </button>
    </div>
  );
}

export function ProjectsPage({ state, onChanged }: { state: AppState | null; onChanged: () => void }) {
  const [report, setReport] = useState<ImportReport | null>(null);
  const [dragging, setDragging] = useState("");
  const [target, setTarget] = useState("");
  const move = (slug: string, before = "") => {
    setDragging("");
    setTarget("");
    post("/api/projects/reorder", { slug, before }).then(onChanged, fail);
  };
  if (report) return <ImportDetails report={report} onDone={onChanged} onBack={() => setReport(null)} />;
  const active = state ? activeProjects(state) : [];
  const archived = state ? archivedProjects(state) : [];
  return (
    <div class="page projects-page">
      <h1>Projects</h1>
      <h2>Active</h2>
      {active.length === 0 && <p class="sub">No active projects.</p>}
      {active.length > 1 && (
        <p class="sub">Drag or move projects to set their sidebar order and number keys.</p>
      )}
      {active.map((p, i) => (
        // biome-ignore lint/a11y/useSemanticElements: a drop target around a row with its own keyboard move controls.
        <div
          key={p.slug}
          role="group"
          aria-label={p.name}
          class={`project-slot ${target === p.slug ? "insert-before" : target === "end" && i === active.length - 1 ? "insert-after" : ""}`}
          onDragOver={(e) => {
            if (!dragging) return;
            e.preventDefault();
            const box = e.currentTarget.getBoundingClientRect();
            setTarget(e.clientY > box.top + box.height / 2 ? (active[i + 1]?.slug ?? "end") : p.slug);
          }}
          onDrop={(e) => {
            e.preventDefault();
            if (dragging && target) move(dragging, target === "end" ? "" : target);
          }}
        >
          <ProjectRow
            project={p}
            onChanged={onChanged}
            reorder={{
              index: i,
              count: active.length,
              onMove: (up) => move(p.slug, up ? active[i - 1]?.slug : active[i + 2]?.slug),
              onDragStart: () => setDragging(p.slug),
              onDragEnd: () => {
                setDragging("");
                setTarget("");
              },
            }}
          />
        </div>
      ))}
      {archived.length > 0 && (
        <>
          <h2>Archived</h2>
          <p class="sub">Hidden from navigation, with queued work and chat expiry paused. Nothing is lost.</p>
          {archived.map((p) => (
            <ProjectRow key={p.slug} project={p} onChanged={onChanged} />
          ))}
        </>
      )}
      <AddProject onAdded={onChanged} onReport={setReport} />
    </div>
  );
}
