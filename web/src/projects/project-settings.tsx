import { type Dispatch, type StateUpdater, useState } from "preact/hooks";
import type { StartChat } from "../chat/start";
import { newChatItems } from "../chat/tray";
import type { AppState, CheckPolicy, CheckResult, ProjectDetail, SyncState } from "../shared/api";
import { api, post } from "../shared/api";
import { fail } from "../shared/events";
import { ago } from "../shared/format";
import { homePath } from "../shared/navigation";
import { ProjectChecks } from "./checks";
import { ProjectToolchains } from "./toolchains";

export function syncLabel(s: SyncState | undefined): string {
  if (!s) return "syncing with GitHub";
  if (s.ahead > 0 && s.behind > 0) return "diverged from GitHub";
  if (s.ahead > 0) return `${s.ahead} to push`;
  if (s.behind > 0) return `${s.behind} to pull`;
  return s.synced ? `synced ${ago(s.synced)}` : "not synced yet";
}

export function ProjectSettings({
  d,
  setD,
  state,
  startChat,
}: {
  d: ProjectDetail;
  setD: Dispatch<StateUpdater<ProjectDetail | null>>;
  state: AppState;
  startChat: StartChat;
}) {
  const slug = d.project.slug;
  const [running, setRunning] = useState(false);
  const check = async () => {
    setRunning(true);
    try {
      const res = await post<CheckResult>(`/api/projects/${slug}/check`);
      setD((current) => current && { ...current, checks: res });
    } catch (e) {
      fail(e);
    } finally {
      setRunning(false);
    }
  };
  const settings = async (patch: { base?: string; auto_restart?: boolean }) => {
    try {
      await post(`/api/projects/${slug}/settings`, {
        base: d.project.base,
        auto_restart: !!d.project.auto_restart,
        ...patch,
      });
      setD((current) => current && { ...current, project: { ...current.project, ...patch } });
    } catch (e) {
      fail(e);
    }
  };
  const toggleSync = async () => {
    const on = !d.project.sync;
    try {
      await post(`/api/projects/${slug}/sync`, { on });
      setD((current) => current && { ...current, project: { ...current.project, sync: on } });
    } catch (e) {
      fail(e);
    }
  };
  const archive = async () => {
    try {
      const archived = !d.project.archived;
      await post(`/api/projects/${slug}/archive`, { archived });
      setD((current) => current && { ...current, project: { ...current.project, archived } });
    } catch (e) {
      fail(e);
    }
  };
  const remove = async () => {
    if (!confirm(`Remove ${d.project.name} from exo? The repository and chat logs will not be deleted.`))
      return;
    try {
      await api<unknown>(`/api/projects/${slug}`, "DELETE");
      location.hash = homePath(state, slug);
    } catch (e) {
      fail(e);
    }
  };
  const fixThese = () => {
    const failures = (d.checks?.steps ?? [])
      .filter((s) => !s.ok)
      .map((s) => `${[s.lang, s.step].filter(Boolean).join(" ")}:\n${s.output ?? ""}`)
      .join("\n\n");
    return startChat({
      project: slug,
      slot: "auto",
      text: `Fix these exo check failures. Keep behavior the same.\n\n${failures}`,
      images: [],
      context: newChatItems,
    });
  };
  const restart = async (part: "frontend" | "backend") => {
    const busy = state.chats.filter((c) => c.status === "working" || c.status === "blocked").length;
    if (
      part === "backend" &&
      busy > 0 &&
      !confirm(
        `This stops ${busy} running chat(s). They pick up again when you next message them. Restart the backend?`,
      )
    )
      return;
    try {
      await post(`/api/projects/${slug}/restart/${part}`);
    } catch (e) {
      fail(e);
    }
  };
  const status = state.restart;
  return (
    <div class="page project-settings">
      <p class="sub">
        {d.project.path === "." ? d.project.repo : `${d.project.repo}/${d.project.path}`} · {d.project.base}
        {d.project.sync && ` · ${syncLabel(d.sync)}`}
      </p>
      <div class="row">
        <button
          type="button"
          class={`switch${d.project.sync ? " on" : ""}`}
          role="switch"
          aria-checked={!!d.project.sync}
          title="Pull the base branch from GitHub and push what merges. Only for private repos you own."
          onClick={() => void toggleSync()}
        >
          <span class="knob" />
          Sync
        </button>
        {d.restart && (
          <>
            <button
              type="button"
              class={`switch${d.project.auto_restart ? " on" : ""}`}
              role="switch"
              aria-checked={!!d.project.auto_restart}
              title="After each merge, restart whatever it changed. The backend waits for running chats to finish."
              onClick={() => void settings({ auto_restart: !d.project.auto_restart })}
            >
              <span class="knob" />
              Restart on merge
            </button>
            <button type="button" class="btn" onClick={() => void restart("frontend")}>
              Restart frontend
            </button>
            {d.restart.backend && (
              <button
                type="button"
                class="btn"
                disabled={status?.running}
                onClick={() => void restart("backend")}
              >
                {status?.running ? "Restarting backend" : "Restart backend"}
              </button>
            )}
          </>
        )}
      </div>
      {d.project.sync && d.sync?.error && <div class="notice bad">{d.sync.error}</div>}
      {d.restart && status?.pending && (
        <div class="notice">The backend restarts when {status.waiting} running chat(s) finish.</div>
      )}
      {d.restart && status?.failed && (
        <div class="notice bad">{`The last restart failed, and exo is still running.\n\n${status.log ?? ""}`}</div>
      )}
      <ProjectChecks
        project={d.project}
        result={d.checks}
        running={running}
        onRun={check}
        onFix={fixThese}
        onPolicy={async (policy: CheckPolicy) => {
          await post(`/api/projects/${slug}/check-policy`, policy);
          setD(
            (current) =>
              current && {
                ...current,
                checks: undefined,
                project: { ...current.project, check_policy: policy },
              },
          );
        }}
      />
      <ProjectToolchains project={d.project} />
      <div class="row">
        <button type="button" class="btn" onClick={archive}>
          {d.project.archived ? "Reactivate project" : "Archive project"}
        </button>
        <button type="button" class="btn danger" onClick={remove}>
          Remove project
        </button>
      </div>
    </div>
  );
}
