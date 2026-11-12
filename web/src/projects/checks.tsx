import { useEffect, useState } from "preact/hooks";
import type { CheckPolicy, CheckResult, Project } from "../shared/api";
import { Checks } from "../shared/components";
import { fail } from "../shared/events";
import "./checks.css";

const checkOptions = [
  ["format", "Formatting", "Run formatters, including automatic formatting after turns."],
  ["lint", "Linting", "Run the language’s linter."],
  ["types", "Type checking", "Build or type-check supported languages."],
  ["language", "Supported files", "Require a toolchain or an exemption for text files."],
  ["readme", "Folder READMEs", "Require a nonempty README.md in folders holding files."],
  ["readme_length", "README length", "Enforce the README line limit."],
  ["dependencies", "Dependency age", "Require dependencies to be at least a week old."],
] as const;

export function toggleCheck(policy: CheckPolicy, name: string, enabled: boolean): CheckPolicy {
  const disabled = new Set(policy.disabled ?? []);
  if (enabled) disabled.delete(name);
  else disabled.add(name);
  return { ...policy, disabled: [...disabled] };
}

export function ProjectChecks({
  project,
  branches,
  defaultLimit,
  result,
  running,
  onRun,
  onFix,
  onSettings,
  onPolicy,
}: {
  project: Project;
  branches: string[];
  defaultLimit: number;
  result?: CheckResult;
  running: boolean;
  onRun: () => Promise<void>;
  onFix: () => Promise<void>;
  onSettings: (patch: { base?: string; grace?: boolean }) => Promise<void>;
  onPolicy: (policy: CheckPolicy) => Promise<void>;
}) {
  const policy = project.check_policy ?? {};
  const [saving, setSaving] = useState(false);
  const [limit, setLimit] = useState(String(policy.readme_max_lines || ""));
  useEffect(() => setLimit(String(policy.readme_max_lines || "")), [project.slug, policy.readme_max_lines]);
  const save = async (next: CheckPolicy) => {
    setSaving(true);
    try {
      await onPolicy(next);
    } catch (error) {
      fail(error);
      setLimit(String(policy.readme_max_lines || ""));
    } finally {
      setSaving(false);
    }
  };
  const busy = saving || running;
  return (
    <section class="project-checks" aria-label="Checks & requirements">
      <div class="row">
        <h2>Checks & requirements</h2>
        <span class="spacer" />
        <span class="sub" role="status">
          {saving ? "Saving…" : ""}
        </span>
        <button type="button" class="btn" disabled={busy} onClick={onRun}>
          {running ? "Running…" : "Run checks"}
        </button>
      </div>
      <p class="sub">Applies to this project’s chats, commits and merges. Changes save automatically.</p>
      <fieldset disabled={busy}>
        <legend class="sr-only">Enabled checks</legend>
        <div class="check-options">
          {checkOptions.map(([name, label, help]) => {
            const enabled = !policy.disabled?.includes(name);
            return (
              <label key={name} title={help}>
                <input
                  type="checkbox"
                  checked={enabled}
                  onChange={(e) => void save(toggleCheck(policy, name, e.currentTarget.checked))}
                />
                {label}
                {!enabled && <span class="sub">Skipped</span>}
              </label>
            );
          })}
        </div>
        <div class="check-settings">
          <label class="row">
            README line limit
            <input
              class="field line-limit"
              type="number"
              min="1"
              max="10000"
              step="1"
              aria-label="README line limit"
              placeholder={defaultLimit > 0 ? String(defaultLimit) : "No limit"}
              value={limit}
              disabled={policy.disabled?.includes("readme_length")}
              onInput={(e) => setLimit(e.currentTarget.value)}
              onKeyDown={(e) => {
                if (e.key === "Enter") e.currentTarget.blur();
              }}
              onBlur={(e) => {
                if (!e.currentTarget.reportValidity()) return;
                const value = Number(limit);
                if (value !== (policy.readme_max_lines ?? 0))
                  void save({ ...policy, readme_max_lines: value });
              }}
            />
            <span class="sub">Blank uses the repo default; leave the field to save.</span>
          </label>
          <label class="row">
            Base branch
            <select
              class="field base-branch"
              value={project.base}
              onChange={(e) => void onSettings({ base: e.currentTarget.value })}
            >
              {branches.map((b) => (
                <option key={b} value={b}>
                  {b}
                </option>
              ))}
            </select>
          </label>
          <label class="row grace-period">
            <input
              type="checkbox"
              checked={!!project.grace}
              onChange={(e) => void onSettings({ grace: e.currentTarget.checked })}
            />
            <span>Grace period: failed checks warn but don’t block</span>
          </label>
        </div>
      </fieldset>
      {result ? (
        <details class="check-results" open={!result.ok}>
          <summary>Last run: {result.ok ? "passed" : "failed"}</summary>
          {!result.ok && (
            <button type="button" class="btn primary" disabled={busy} onClick={onFix}>
              Fix these
            </button>
          )}
          <Checks result={result} />
        </details>
      ) : (
        <div class="sub">Run checks on {project.base} to see the result.</div>
      )}
    </section>
  );
}
