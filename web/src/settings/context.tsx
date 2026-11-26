import { useCallback, useEffect, useState } from "preact/hooks";
import type { BriefingCase, BriefingSegment, BriefingView } from "../shared/api";
import { api } from "../shared/api";
import { SettingTextarea } from "../shared/controls";
import { fail } from "../shared/events";
import { sectionValues } from "./fields";
import "./context.css";

// briefingURL reads every case for one project, or for all when slug is empty.
export function briefingURL(project: string): string {
  return project ? `/api/briefing?project=${encodeURIComponent(project)}` : "/api/briefing";
}

// promptsURL is where the page's edits save: the global section, or a
// project's overrides when one is chosen.
export function promptsURL(project: string): string {
  return project ? `/api/projects/${project}/prompts` : "/api/settings/prompts";
}

// caseTokens estimates what a case costs an agent, leaving out what exo
// doesn't control.
export function caseTokens(c: BriefingCase): number {
  return c.segments.reduce((n, s) => n + s.tokens, 0);
}

const placeNames: Record<string, string> = {
  system: "system prompt",
  turn: "in a turn",
  hook: "hook",
  tool: "tool",
  model: "exo's model",
  outside: "harness",
};

// ContextSettings shows everything exo tells agents, case by case, with the
// editable segments as boxes that save at the chosen level and the locked
// ones rendered as the chosen project's agents would get them.
export function ContextSettings() {
  const [project, setProject] = useState("");
  const [view, setView] = useState<BriefingView | null>(null);
  const load = useCallback(async () => setView(await api<BriefingView>(briefingURL(project))), [project]);
  useEffect(() => {
    load().catch(fail);
  }, [load]);
  if (!view) return <p class="sub">Loading context</p>;
  const save = async (key: string, raw: string) => {
    await api(promptsURL(project), "PUT", sectionValues(view.fields, view.values, key, raw));
    await load();
  };
  return (
    <>
      <p class="sub">
        What exo gives agents, in the order it arrives. Boxes are yours to edit: an empty one uses the text
        shown in it. With a project chosen, edits override the global text for that project only, and the
        locked parts render from that project. Edits reach chats that start afterwards.
      </p>
      <div class="row context-level">
        <label class="fields-name" htmlFor="context-project">
          Show it for
        </label>
        <select
          id="context-project"
          class="field"
          value={project}
          onChange={(e) => setProject((e.target as HTMLSelectElement).value)}
        >
          <option value="">All projects</option>
          {view.projects.map((p) => (
            <option key={p.slug} value={p.slug}>
              {p.name}
            </option>
          ))}
        </select>
      </div>
      {view.cases.map((c) => (
        <section key={c.id} class="context-case">
          <h2>
            {c.label}
            <span class="context-tokens">about {caseTokens(c)} tokens</span>
          </h2>
          <p class="sub">{c.help}</p>
          {c.segments.map((s) => (
            <Segment
              key={s.key}
              id={`context-${c.id}-${s.key}`}
              s={s}
              project={project}
              value={String(view.values[s.key] ?? "")}
              save={(raw) => save(s.key, raw)}
            />
          ))}
        </section>
      ))}
    </>
  );
}

function Segment({
  id,
  s,
  project,
  value,
  save,
}: {
  id: string;
  s: BriefingSegment;
  project: string;
  value: string;
  save: (raw: string) => Promise<unknown>;
}) {
  const why = s.lock ?? (s.global && project ? "Set for all projects, so pick All projects to edit it." : "");
  return (
    <div class={`context-segment ${s.where === "outside" ? "outside" : ""}`}>
      <div class="context-head">
        <label class="context-label" htmlFor={s.editable ? id : undefined}>
          {s.label}
        </label>
        <span class="context-place">{placeNames[s.where] ?? s.where}</span>
        {s.tokens > 0 && <span class="context-place">about {s.tokens} tokens</span>}
      </div>
      {s.help && <p class="sub">{s.help}</p>}
      {s.editable ? (
        <SettingTextarea id={id} value={value} placeholder={s.placeholder} save={save} />
      ) : (
        <>
          {s.text && <pre class="context-text">{s.text}</pre>}
          {why && <p class="sub">{why}</p>}
        </>
      )}
    </div>
  );
}
