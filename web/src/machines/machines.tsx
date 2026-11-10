import { useEffect, useState } from "preact/hooks";
import type { Machine, MachineResource, MachinesInfo } from "../shared/api";
import { api } from "../shared/api";
import "./machines.css";

function bytes(n: number) {
  return `${(n / 2 ** 30).toFixed(1)} GiB`;
}
export function resourceText(r: MachineResource | null): string {
  return r && r.total > 0
    ? `${bytes(r.used)} / ${bytes(r.total)} (${Math.round((r.used / r.total) * 100)}%)`
    : "Unavailable";
}
export function machineHealth(m: Machine): string {
  return !m.ready
    ? m.success
      ? "Unreachable · stale readings"
      : "Unreachable"
    : m.errors?.length
      ? "Connected · incomplete readings"
      : "Connected";
}
function timestamp(n: number) {
  return n ? new Date(n).toLocaleString() : "Never";
}
function MachineCard({ m, selected }: { m: Machine; selected: boolean }) {
  return (
    <section class="machine-card">
      <header class="row">
        <h2>{m.name}</h2>
        {selected && <span class="machine-default">Default for new chats</span>}
      </header>
      <p class={m.ready ? "machine-health" : "machine-error"}>{machineHealth(m)}</p>
      <p class="sub">
        Checked {timestamp(m.checked)} · Last connected {timestamp(m.success)}
      </p>
      {m.limits && <p>{m.limits}</p>}
      {m.errors?.map((error) => (
        <pre class="machine-error" key={error}>
          {error}
        </pre>
      ))}
      <dl class="machine-metrics">
        <div>
          <dt>CPU</dt>
          <dd>
            {m.cpu === null ? "Unavailable" : `${m.cpu.toFixed(1)}%`}
            {m.cpus > 0 && ` · ${m.cpus} CPUs`}
          </dd>
        </div>
        <div>
          <dt>Memory used</dt>
          <dd>{resourceText(m.memory)}</dd>
        </div>
        <div>
          <dt>{m.id === "podman" ? "Container storage" : "Root disk"}</dt>
          <dd>{resourceText(m.disk)}</dd>
        </div>
      </dl>
      {m.id === "podman" && (
        <>
          <h3>Containers</h3>
          <p class="sub">
            VM memory includes filesystem cache. Container readings help identify individual consumers.
          </p>
          {m.containers?.length ? (
            <div class="machine-table">
              <table>
                <thead>
                  <tr>
                    <th>Container / chat</th>
                    <th>State</th>
                    <th>CPU</th>
                    <th>Memory</th>
                    <th>Exit details</th>
                  </tr>
                </thead>
                <tbody>
                  {m.containers.map((c) => (
                    <tr key={c.id}>
                      <td>
                        {c.chat ? <a href={`#/c/${c.chat}`}>{c.title}</a> : c.name}
                        <small>{c.chat ? c.name : c.id.slice(0, 12)}</small>
                      </td>
                      <td>{c.status || c.state}</td>
                      <td>{c.cpu || "Unavailable"}</td>
                      <td>{c.memory || "Unavailable"}</td>
                      <td>
                        {c.oom && <strong class="machine-error">Out of memory · </strong>}
                        {c.state === "running"
                          ? "—"
                          : c.exit_code === null
                            ? "Unavailable"
                            : `Exit ${c.exit_code}`}
                        {c.error && <span class="machine-error"> · {c.error}</span>}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          ) : (
            <p class="sub">
              {m.ready && !m.errors?.length ? "No containers." : "Container list unavailable."}
            </p>
          )}
        </>
      )}
    </section>
  );
}
export function MachinesPage() {
  const [info, setInfo] = useState<MachinesInfo | null>(null);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [refresh, setRefresh] = useState(0);
  useEffect(() => {
    let stopped = false;
    let timer: ReturnType<typeof setTimeout>;
    const load = async () => {
      setBusy(true);
      try {
        const result = await api<MachinesInfo>("/api/machines");
        if (!stopped) {
          setInfo(result);
          setError("");
        }
      } catch (e) {
        if (!stopped) setError(String(e));
      } finally {
        if (!stopped) {
          setBusy(false);
          timer = setTimeout(load, 10_000);
        }
      }
    };
    load();
    return () => {
      stopped = true;
      clearTimeout(timer);
    };
  }, [refresh]);
  return (
    <div class="machines-page">
      <header class="row">
        <h1>Machines</h1>
        <button type="button" class="btn" disabled={busy} onClick={() => setRefresh((n) => n + 1)}>
          {busy ? "Checking…" : "Refresh"}
        </button>
        <a href="#/settings/sandbox">Execution settings</a>
      </header>
      <p class="sub">Execution environments · refreshes every 10 seconds</p>
      {error && (
        <p class="machine-error" role="alert">
          Refresh failed; displayed readings are stale. {error}
        </p>
      )}
      {!info && !error && <p>Checking execution environments…</p>}
      {info?.items.map((m) => (
        <MachineCard key={m.id} m={m} selected={m.id === info.default} />
      ))}
    </div>
  );
}
