import "./services.css";
import type { Service } from "../shared/api";
import { post } from "../shared/api";
import { fail } from "../shared/events";
import { ago } from "../shared/format";

// serviceState is the chip a service row shows and what its tooltip says.
export function serviceState(s: Service): { text: string; title: string } {
  const notes: string[] = [];
  if (s.waiting) notes.push("Stale since a merge; exo restarts it once its idle URL answers OK.");
  else if (s.stale) notes.push("Stale since a merge.");
  if (s.restarts) notes.push(`systemd restarted it ${s.restarts} time(s) after a crash.`);
  if (s.error) notes.push(s.error);
  switch (s.state) {
    case "up":
      notes.unshift(s.warn ?? "Reachable from every device on your tailnet.");
      for (const [name, url] of Object.entries(s.ports ?? {})) notes.push(`${name}: ${url}`);
      return { text: s.stale ? "Up, stale" : "Up", title: notes.join("\n") };
    case "starting":
      notes.unshift("The unit runs; nothing answers on its port yet.");
      return { text: "Starting…", title: notes.join("\n") };
    case "failed":
      return { text: "Failed", title: notes.join("\n") || "The unit failed." };
    case "unavailable":
      return { text: "Unavailable", title: notes.join("\n") };
    default:
      return { text: "Stopped", title: notes.join("\n") };
  }
}

// ServiceRow is one declared service: its state, when it started, and the
// buttons that run it. Open goes to a new tab, since the service is its own
// origin. The log tail folds under the row.
function ServiceRow({ slug, s }: { slug: string; s: Service }) {
  const act = (action: "start" | "restart" | "stop") =>
    void post(`/api/projects/${slug}/services/${s.name}/${action}`).catch(fail);
  const live = s.state === "up" || s.state === "starting";
  const { text, title } = serviceState(s);
  return (
    <div class={`service-row ${s.state}${s.stale ? " stale" : ""}`}>
      <div class="row">
        <span class="name">{s.name}</span>
        <span class="chip" title={title}>
          {text}
        </span>
        {s.since && live && <span class="meta">since {ago(s.since)}</span>}
        <span class="grow" />
        {s.state === "up" && s.url && (
          <a
            class="btn sm"
            href={s.url}
            target="_blank"
            rel="noopener noreferrer"
            title={s.warn ?? `Open ${s.name} in a new tab`}
          >
            Open
          </a>
        )}
        {s.state !== "unavailable" && (
          <button
            type="button"
            class="btn sm"
            title={`Run the ${s.task} task from the merged checkout as a systemd user unit`}
            onClick={() => act(live ? "restart" : "start")}
          >
            {live ? "Restart" : "Start"}
          </button>
        )}
        {live && (
          <button type="button" class="btn sm" title="Stop the unit" onClick={() => act("stop")}>
            Stop
          </button>
        )}
      </div>
      {s.error && <p class="note">{s.error}</p>}
      {s.log && (
        <details class="log">
          <summary>Log</summary>
          <pre>{s.log}</pre>
        </details>
      )}
    </div>
  );
}

// ServicesBox lists the project's declared services on the Overview, when
// exo.json declares any. error is why the declaration was refused.
export function ServicesBox({
  slug,
  services,
  error,
}: {
  slug: string;
  services: Service[];
  error?: string;
}) {
  return (
    <section class="box services" aria-labelledby="overview-services">
      <div class="row">
        <h2 id="overview-services">
          Services <span class="n">{services.length}</span>
        </h2>
      </div>
      {error && <p class="notice bad">{error}</p>}
      {services.map((s) => (
        <ServiceRow key={s.name} slug={slug} s={s} />
      ))}
    </section>
  );
}
