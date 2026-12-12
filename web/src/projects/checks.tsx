import { useState } from "preact/hooks";
import type { CheckPolicy, CheckResult, Project } from "../shared/api";
import { Checks } from "../shared/components";
import { fail } from "../shared/events";
import "./checks.css";

const checkOptions = [
  ["format", "Format", "Run formatters, including automatic formatting after turns."],
  ["lint", "Lint", "Run the language’s linter."],
  ["types", "Types", "Build or type-check supported languages."],
  [
    "tests",
    "Tests",
    "Run the tests where test files exist; passing runs record coverage for the History tab.",
  ],
  ["language", "Files", "Require an enabled language or an exemption for changed text files."],
  ["readme", "READMEs", "Require a nonempty README.md in folders holding files."],
  ["readme_length", "README length", "Enforce the README line limit."],
  [
    "commands",
    "Commands",
    "Report standard mise.toml tasks the project lacks, such as preview, and env keys exo sets. Never blocks.",
  ],
  [
    "tools",
    "Tools",
    "Report languages the mise.toml tools table doesn't declare, tools exo doesn't know and versions that aren't exact or are under a week old. Never blocks.",
  ],
  ["dependencies", "Deps", "Require dependencies to be at least a week old."],
  ["commit_size", "Commit size", "Limit the lines one commit adds or deletes, set under Settings → Limits."],
  ["commit_message", "Messages", "Hold commit titles and descriptions to the rules under Commits."],
  ["commit_author", "Author", "Reject commits by anyone but the author set under Commits."],
  ["secrets", "Secrets", "Block commits that add a recognisable key or one of this machine’s secret values."],
] as const;

export function toggleCheck(policy: CheckPolicy, name: string, enabled: boolean): CheckPolicy {
  const disabled = new Set(policy.disabled ?? []);
  if (enabled) disabled.delete(name);
  else disabled.add(name);
  return { ...policy, disabled: [...disabled] };
}

export function ProjectChecks({
  project,
  result,
  running,
  onRun,
  onFix,
  onPolicy,
}: {
  project: Project;
  result?: CheckResult;
  running: boolean;
  onRun: () => Promise<void>;
  onFix: () => Promise<void>;
  onPolicy: (policy: CheckPolicy) => Promise<void>;
}) {
  const policy = project.check_policy ?? {};
  const [saving, setSaving] = useState(false);
  const [open, setOpen] = useState(false);
  const save = async (next: CheckPolicy) => {
    setSaving(true);
    try {
      await onPolicy(next);
    } catch (error) {
      fail(error);
    } finally {
      setSaving(false);
    }
  };
  const busy = saving || running;
  const failed = result && !result.ok;
  return (
    <section class="project-checks" aria-label="Checks">
      <div class="checks-strip">
        <fieldset disabled={busy}>
          <legend class="sr-only">Enabled checks</legend>
          {checkOptions.map(([name, label, help]) => {
            const enabled = !policy.disabled?.includes(name);
            return (
              <label key={name} title={help} class={enabled ? "" : "off"}>
                <input
                  type="checkbox"
                  checked={enabled}
                  onChange={(e) => void save(toggleCheck(policy, name, e.currentTarget.checked))}
                />
                {label}
              </label>
            );
          })}
        </fieldset>
        <span class="spacer" />
        {failed ? (
          <button type="button" class="check-status bad" aria-expanded={open} onClick={() => setOpen(!open)}>
            Failed {open ? "▴" : "▾"}
          </button>
        ) : (
          <span class={`check-status${result ? " ok" : ""}`}>{result ? "Passed" : "Not run"}</span>
        )}
        {failed && (
          <button type="button" class="btn small" disabled={busy} onClick={onFix}>
            Fix these
          </button>
        )}
        <button type="button" class="btn small" disabled={busy} onClick={onRun}>
          {running ? "Running…" : "Run checks"}
        </button>
      </div>
      {failed && open && (
        <div class="check-results">
          <Checks result={result} />
        </div>
      )}
    </section>
  );
}
