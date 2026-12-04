import type { Policy, ToolView } from "../shared/api";
import { api } from "../shared/api";

export const policyLabels: Record<Policy, string> = {
  allow: "Runs without asking",
  prompt: "Agent's harness asks",
  approve: "Approved in exo",
  hidden: "Hidden from agents",
};

// ToolPolicies picks how each gateway tool's calls run, from the policies the tool allows.
export function ToolPolicies({
  tools,
  busy,
  run,
}: {
  tools: ToolView[];
  busy: boolean;
  run: (f: () => Promise<unknown>) => Promise<void>;
}) {
  return (
    <>
      {tools.map((t) => (
        <label key={t.name} class="row tool-policy">
          <span>
            <code>{t.name}</code> {t.description}
          </span>
          <select
            class="field"
            value={t.policy}
            disabled={busy}
            onChange={(e) => run(() => api(`/api/tools/${t.name}`, "PUT", { policy: e.currentTarget.value }))}
          >
            {t.policies.map((p) => (
              <option key={p} value={p}>
                {policyLabels[p]}
                {p === t.default ? " (default)" : ""}
              </option>
            ))}
          </select>
        </label>
      ))}
    </>
  );
}
