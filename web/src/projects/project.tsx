import { useEffect, useState } from "preact/hooks";
import type { StartChat } from "../chat/start";
import type { AppState, ProjectDetail } from "../shared/api";
import { api } from "../shared/api";
import { chatsProject, type ProjectTab } from "../shared/navigation";
import { ProjectDispatch } from "./dispatch";
import { ProjectHistory } from "./history";
import { presetRange } from "./history-range";
import { ProjectOverview } from "./overview";
import { ProjectSettings } from "./project-settings";
import "./project.css";

const tabs = [
  ["overview", "Overview"],
  ["history", "History"],
  ["dispatch", "Dispatch"],
  ["settings", "Settings"],
] as const;

export function ProjectView({
  slug,
  tab,
  state,
  tick,
  focus,
  startChat,
}: {
  slug: string;
  tab: ProjectTab;
  state: AppState;
  tick: number;
  focus?: unknown;
  startChat: StartChat;
}) {
  const [d, setD] = useState<ProjectDetail | null>(null);
  const [error, setError] = useState("");
  const history = tab === "history";
  const [range, setRange] = useState(() => presetRange(30));
  const query = history ? new URLSearchParams(range).toString() : "loc=false";
  const [loaded, setLoaded] = useState("");
  useEffect(() => {
    let active = true;
    api<ProjectDetail>(`/api/projects/${slug}?${query}`)
      .then((next) => {
        if (!active) return;
        setError("");
        setLoaded(query);
        setD((previous) => {
          const snapshot = previous?.loc_snapshot;
          // Keep the existing layout when a project refresh has the same immutable tree.
          if (snapshot?.files && snapshot.tree === next.loc_snapshot?.tree) {
            return { ...next, loc_snapshot: snapshot };
          }
          return next;
        });
      })
      .catch((err) => {
        if (active) setError(err instanceof Error ? err.message : String(err));
      });
    return () => {
      active = false;
    };
  }, [slug, tick, query]);
  const project = d?.project ?? state.projects.find((p) => p.slug === slug);
  const standalone = slug === chatsProject;
  if (!project) return error ? <p class="page notice bad">{error}</p> : null;
  const href = `#/p/${slug}`;
  return (
    <div class="project-view">
      <header class="project-header">
        <div class="row">
          <h1>{standalone ? "Chats" : project.name}</h1>
          {d?.site && !standalone && (
            <a class="btn sm" href={d.site} target="_blank" rel="noreferrer">
              Open site
            </a>
          )}
          {standalone && (
            <a class="btn sm" href={`#/search/${slug}`}>
              Search ended chats
            </a>
          )}
        </div>
        {!standalone && (
          <nav class="project-tabs row" aria-label="Project">
            {tabs.map(([id, label]) => (
              <a
                key={id}
                href={id === "overview" ? href : `${href}/${id}`}
                aria-current={tab === id ? "page" : undefined}
              >
                {label}
              </a>
            ))}
          </nav>
        )}
      </header>
      {error && <p class="notice bad">{error}</p>}
      {d && (
        <>
          {tab === "overview" &&
            (project.archived ? (
              <div class="page">
                <p>This project is archived.</p>
                <a href={`${href}/settings`}>Open project settings</a>
              </div>
            ) : (
              <ProjectOverview
                state={state}
                project={project}
                chats={d.chats}
                fresh={focus}
                startChat={startChat}
              />
            ))}
          {tab === "history" && d.loc && (
            <ProjectHistory d={d} tick={tick} range={range} change={setRange} loading={query !== loaded} />
          )}
          {tab === "dispatch" && (
            <div class="page">
              <ProjectDispatch key={slug} slug={slug} target={project.queue_target ?? 1} />
            </div>
          )}
          {tab === "settings" && <ProjectSettings d={d} setD={setD} state={state} startChat={startChat} />}
        </>
      )}
    </div>
  );
}
