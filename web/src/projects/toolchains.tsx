import { useState } from "preact/hooks";
import type { Project } from "../shared/api";
import { api, post } from "../shared/api";
import { fail, showToast } from "../shared/events";
import { toolchainGroups } from "../shared/toolchains";
import "./toolchains.css";

export function ProjectToolchains({ project }: { project: Project }) {
  const [busy, setBusy] = useState(false);
  const url = `/api/projects/${encodeURIComponent(project.slug)}/toolchains`;
  const save = async (id?: string, enabled?: boolean) => {
    setBusy(true);
    try {
      if (id) {
        await api(`${url}/${encodeURIComponent(id)}`, "PUT", { enabled });
      } else {
        await post(`${url}/apply`);
        showToast("Toolchains updated from global defaults.");
      }
    } catch (error) {
      fail(error);
    } finally {
      setBusy(false);
    }
  };

  return (
    <details class="project-toolchains">
      <summary>Languages &amp; Toolchains</summary>
      {project.check_policy?.disabled?.includes("language") && (
        <p class="sub">Enable the Files check to enforce this list.</p>
      )}
      <fieldset disabled={busy}>
        <legend class="sr-only">Project languages</legend>
        {project.toolchains?.length === 0 && <p class="sub">This project has no language definitions.</p>}
        {project.toolchains?.map((chain) => (
          <div class="project-toolchain" key={chain.id}>
            <label>
              <input
                aria-label={`Enable ${chain.name}`}
                type="checkbox"
                checked={project.language_choices?.[chain.id] ?? false}
                onChange={(e) => void save(chain.id, e.currentTarget.checked)}
              />
              {chain.name}
            </label>
            <details>
              <summary>{chain.extensions.join(" ")}</summary>
              {toolchainGroups(chain.id).map((group) => (
                <dl key={group.label} aria-label={`${chain.name} ${group.label.toLowerCase()}`}>
                  <div class="toolchain-group-name">{group.label}</div>
                  {group.phases.map(([phase, label]) => {
                    const args = chain.commands?.[phase];
                    return (
                      <div key={phase}>
                        <dt>{label}</dt>
                        <dd>
                          {args?.length ? (
                            <code>
                              {args
                                .map((arg) => (!arg || /\s/.test(arg) ? JSON.stringify(arg) : arg))
                                .join(" ")}
                            </code>
                          ) : group.required ? (
                            "Skipped"
                          ) : (
                            "None; failures go to the agent unfixed"
                          )}
                        </dd>
                      </div>
                    );
                  })}
                </dl>
              ))}
            </details>
          </div>
        ))}
        <div class="row">
          <button type="button" class="btn" onClick={() => void save()}>
            Update from global defaults
          </button>
          <a href="#/settings/toolchains">Global settings</a>
        </div>
      </fieldset>
    </details>
  );
}
