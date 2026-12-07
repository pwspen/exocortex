import { type Dispatch, type StateUpdater, useState } from "preact/hooks";
import type { StartChat } from "../chat/start";
import { newChatItems } from "../chat/tray";
import { FieldsSection } from "../settings/fields";
import type { AppState, CheckPolicy, CheckResult, ProjectDetail, SyncState } from "../shared/api";
import { post } from "../shared/api";
import { Switch, saveSetting } from "../shared/controls";
import { fail } from "../shared/events";
import { ago } from "../shared/format";
import { runnerList } from "../shared/runners";
import { ProjectChecks } from "./checks";
import { ProjectDispatch } from "./dispatch";
import { ProjectPublish } from "./publish";
import { ProjectToolchains } from "./toolchains";

export function syncLabel(s: SyncState | undefined): string {
  if (!s) return "syncing with GitHub";
  if (s.ahead > 0 && s.behind > 0) return "diverged from GitHub";
  if (s.ahead > 0) return s.public ? `${s.ahead} not on GitHub yet` : `${s.ahead} to push`;
  if (s.behind > 0) return `${s.behind} to pull`;
  return s.synced ? `synced ${ago(s.synced)}` : "not synced yet";
}

// canPush is a public repo with merged commits GitHub doesn't have, which
// sync leaves for the person to send.
export function canPush(s: SyncState | undefined): s is SyncState {
  return !!s?.public && s.ahead > 0 && s.behind === 0;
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
  const [pushing, setPushing] = useState(false);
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
  const settings = async (patch: {
    base?: string;
    auto_restart?: boolean;
    merge_turns?: boolean;
    auto_close?: boolean;
  }) => {
    await post(`/api/projects/${slug}/settings`, {
      base: d.project.base,
      auto_restart: !!d.project.auto_restart,
      merge_turns: !!d.project.merge_turns,
      auto_close: !!d.project.auto_close,
      ...patch,
    });
    setD((current) => current && { ...current, project: { ...current.project, ...patch } });
  };
  const toggleSync = async (on: boolean) => {
    await post(`/api/projects/${slug}/sync`, { on });
    setD((current) => current && { ...current, project: { ...current.project, sync: on } });
  };
  const push = async () => {
    setPushing(true);
    try {
      const sync = await post<SyncState>(`/api/projects/${slug}/push`);
      setD((current) => current && { ...current, sync });
    } catch (e) {
      fail(e);
    } finally {
      setPushing(false);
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
      {d.project.sync && canPush(d.sync) && (
        <div class="row">
          <button type="button" class="btn" disabled={pushing} onClick={() => void push()}>
            {pushing ? "Pushing" : `Push ${d.sync.ahead} to GitHub`}
          </button>
        </div>
      )}
      {d.no_origin && (
        <ProjectPublish
          project={d.project}
          onPublished={() =>
            setD(
              (current) =>
                current && { ...current, project: { ...current.project, sync: true }, no_origin: false },
            )
          }
        />
      )}
      <div class="fields">
        <Switch
          on={!!d.project.sync}
          label="Sync with GitHub"
          title="Pull the base branch from GitHub and push what merges. Only for repos you own; public ones push when you press Push."
          toggle={(on) => saveSetting(() => toggleSync(on))}
        />
        <Switch
          on={!!d.project.merge_turns}
          label="Merge every turn"
          title={`Land each turn that ends clean with new commits on ${d.project.base} right away. Off, a chat's work lands when you close it.`}
          toggle={(merge_turns) => saveSetting(() => settings({ merge_turns }))}
        />
        {d.project.merge_turns && (
          <Switch
            on={!!d.project.auto_close}
            label="Close chats once merged"
            title="When a turn's merge lands everything and nothing waits on you, close the chat. Reopen it to follow up."
            toggle={(auto_close) => saveSetting(() => settings({ auto_close }))}
          />
        )}
        {d.restart && (
          <Switch
            on={!!d.project.auto_restart}
            label="Restart on merge"
            title="After each merge, restart whatever it changed. The backend waits for running chats to finish."
            toggle={(auto_restart) => saveSetting(() => settings({ auto_restart }))}
          />
        )}
      </div>
      <label class="row project-runner">
        <span>Run new chats</span>
        <select
          class="field"
          value={d.project.runner ?? ""}
          onChange={(e) =>
            saveSetting(async () => {
              const runner = e.currentTarget.value;
              await post(`/api/projects/${slug}/runner`, { runner });
              setD((current) => current && { ...current, project: { ...current.project, runner } });
            })
          }
        >
          <option value="">Where Settings → Machines says</option>
          {runnerList().map((r) => (
            <option key={r.id} value={r.id}>
              {r.id === "host" ? "On this machine" : `In a ${r.short}`}
            </option>
          ))}
        </select>
      </label>
      {d.restart && (
        <div class="row">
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
        </div>
      )}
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
      <h2>Commits</h2>
      <FieldsSection id={`${slug}-commits`} path={`/api/projects/${slug}/commit-rules`} />
      <ProjectToolchains project={d.project} />
      <h2>Container chats</h2>
      <FieldsSection id={`${slug}-container`} path={`/api/projects/${slug}/container`} />
      <h2>Goal</h2>
      <FieldsSection id={`${slug}-goal`} path={`/api/projects/${slug}/goal`} />
      <h2>Context</h2>
      <p class="sub">
        Overrides of what exo tells agents, for this project only. <a href="#/settings/context">Context</a> in
        Settings shows where each one enters a chat.
      </p>
      <FieldsSection id={`${slug}-prompts`} path={`/api/projects/${slug}/prompts`} />
      {!d.project.archived && (
        <ProjectDispatch
          slug={slug}
          target={d.project.queue_target ?? 1}
          onTarget={(queue_target) =>
            setD((current) => current && { ...current, project: { ...current.project, queue_target } })
          }
        />
      )}
    </div>
  );
}
