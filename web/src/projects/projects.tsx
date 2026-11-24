import { useState } from "preact/hooks";
import type { AppState, ImportReport, Project } from "../shared/api";
import { api, post } from "../shared/api";
import { fail } from "../shared/events";
import { activeProjects, archivedProjects } from "../shared/navigation";
import { AddProject, ImportDetails } from "./add";
import "./projects.css";

// ProjectRow holds a project's registration controls, which live only here.
function ProjectRow({ project, onChanged }: { project: Project; onChanged: () => void }) {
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
  if (report) return <ImportDetails report={report} onDone={onChanged} onBack={() => setReport(null)} />;
  const active = state ? activeProjects(state) : [];
  const archived = state ? archivedProjects(state) : [];
  return (
    <div class="page projects-page">
      <h1>Projects</h1>
      <h2>Active</h2>
      {active.length === 0 && <p class="sub">No active projects.</p>}
      {active.map((p) => (
        <ProjectRow key={p.slug} project={p} onChanged={onChanged} />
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
