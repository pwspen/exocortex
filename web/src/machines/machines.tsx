import type { ComponentChildren } from "preact";
import { useEffect, useState } from "preact/hooks";
import type { Machine, MachineContainer, MachineResource, MachinesInfo } from "../shared/api";
import { api } from "../shared/api";
import { Gauge } from "../shared/components";
import { ago } from "../shared/format";
import "./machines.css";

export function bytes(n: number): string {
  return n >= 2 ** 30 ? `${(n / 2 ** 30).toFixed(1)} GiB` : `${Math.round(n / 2 ** 20)} MiB`;
}
// resourceText shares one unit between used and total: "3.1 / 16.0 GiB".
export function resourceText(r: MachineResource | null): string {
  if (!r || r.total <= 0) return "—";
  const [used, total] = [bytes(r.used), bytes(r.total)];
  return used.split(" ")[1] === total.split(" ")[1]
    ? `${used.split(" ")[0]} / ${total}`
    : `${used} / ${total}`;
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
const healthDot = (m: Machine) => (!m.ready ? "bad" : m.errors?.length ? "warn" : "good");

// uptime is a whole-minute duration: "12m", "3h 12m", "2d 4h".
export function uptime(ms: number): string {
  const m = Math.floor(ms / 60_000);
  if (m < 1) return "<1m";
  if (m < 60) return `${m}m`;
  if (m < 1440) return `${Math.floor(m / 60)}h ${m % 60}m`;
  return `${Math.floor(m / 1440)}d ${Math.floor(m / 60) % 24}h`;
}

// containerGroups puts the newest running containers first and folds the rest away.
export function containerGroups(cs: MachineContainer[]) {
  const running = cs.filter((c) => c.state === "running").sort((a, b) => b.started - a.started);
  const stopped = cs.filter((c) => c.state !== "running").sort((a, b) => b.exited - a.exited);
  return { running, stopped };
}

function Meter({
  label,
  value,
  used,
  title,
}: {
  label: string;
  value: string;
  used?: number;
  title?: string;
}) {
  return (
    <div class="meter" title={title}>
      <div>
        <span>{label}</span>
        <b>{value}</b>
      </div>
      {used !== undefined && <Gauge used={used} />}
    </div>
  );
}
const share = (r: MachineResource | null) => (r && r.total > 0 ? r.used / r.total : undefined);

function Problems({ m }: { m: Machine }) {
  if (healthDot(m) === "good") return null;
  return (
    <div class={`box-problem ${healthDot(m)}`}>
      {machineHealth(m)}
      {!m.ready && m.success > 0 && ` · last reading ${ago(m.success)}`}
      {m.errors?.length ? (
        <details>
          <summary>
            {m.errors.length} failed check{m.errors.length === 1 ? "" : "s"}
          </summary>
          {m.errors.map((e) => (
            <pre key={e}>{e}</pre>
          ))}
        </details>
      ) : null}
    </div>
  );
}

function Box({
  m,
  chips,
  disk,
  isDefault,
  children,
}: {
  m: Machine;
  chips: string[];
  disk: string;
  isDefault: boolean;
  children?: ComponentChildren;
}) {
  return (
    <section class={`box ${m.ready ? "" : "down"}`}>
      <header>
        <div class="box-name">
          <span class={`dot ${healthDot(m)}`} />
          <h3>{m.name}</h3>
          {isDefault && <span class="chip on">New chats run here</span>}
          {chips.map((c) => (
            <span class="chip" key={c}>
              {c}
            </span>
          ))}
        </div>
        <div class="box-meters">
          <Meter
            label="CPU"
            value={m.cpu === null ? "—" : `${Math.round(m.cpu)}%`}
            used={m.cpu === null ? undefined : m.cpu / 100}
          />
          <Meter
            label="Memory"
            value={resourceText(m.memory)}
            used={share(m.memory)}
            title={m.id === "podman" && !m.native ? "Includes the VM's filesystem cache" : undefined}
          />
          <Meter label={disk} value={resourceText(m.disk)} used={share(m.disk)} />
        </div>
      </header>
      <Problems m={m} />
      {children}
    </section>
  );
}

function Tile({ c, now }: { c: MachineContainer; now: number }) {
  const running = c.state === "running";
  return (
    <div
      class={`tile ${running ? "" : "stopped"} ${c.oom ? "oom" : ""}`}
      title={`${c.name} · ${c.id.slice(0, 12)}`}
    >
      <div class="tile-name">
        <span class={`dot ${running ? "good" : c.oom || (c.exit_code ?? 0) !== 0 ? "bad" : "idle"}`} />
        {c.chat ? <a href={`#/c/${c.chat}`}>{c.title}</a> : <span>{c.name}</span>}
      </div>
      {running ? (
        <>
          <div class="tile-time">{c.started ? `up ${uptime(now - c.started)}` : c.status}</div>
          <Meter
            label="CPU"
            value={c.cpu === null ? "—" : `${c.cpu.toFixed(c.cpu < 10 ? 1 : 0)}%`}
            used={c.cpu === null ? undefined : c.cpu / 100}
          />
          <Meter label="Memory" value={c.memory ? bytes(c.memory.used) : "—"} used={share(c.memory)} />
        </>
      ) : (
        <>
          <div class="tile-time">{c.exited ? `stopped ${ago(c.exited)}` : c.status || c.state}</div>
          <div class="tile-exit">
            {c.oom && <b>Out of memory</b>}
            {c.exit_code !== null && <span>exit {c.exit_code}</span>}
            {c.error && <span>{c.error}</span>}
          </div>
        </>
      )}
    </div>
  );
}

function Containers({ m, now }: { m: Machine; now: number }) {
  if (!m.containers?.length)
    return (
      <p class="sub">{m.ready && !m.errors?.length ? "No containers." : "Container list unavailable."}</p>
    );
  const { running, stopped } = containerGroups(m.containers);
  const oom = stopped.filter((c) => c.oom).length;
  return (
    <>
      {running.length > 0 && (
        <div class="tiles">
          {running.map((c) => (
            <Tile key={c.id} c={c} now={now} />
          ))}
        </div>
      )}
      {stopped.length > 0 && (
        <details class="stopped-list">
          <summary>
            {stopped.length} stopped
            {oom > 0 && <b> · {oom} out of memory</b>}
          </summary>
          <div class="tiles">
            {stopped.map((c) => (
              <Tile key={c.id} c={c} now={now} />
            ))}
          </div>
        </details>
      )}
    </>
  );
}

const vmChips = (m: Machine) =>
  (m.vms ?? []).map(
    (v) =>
      `${(m.vms?.length ?? 0) > 1 ? `${v.name}: ` : ""}${v.cpus} CPUs · ${bytes(v.memory)} · ${bytes(v.disk)} disk${v.running ? "" : " · stopped"}`,
  );

// Machines draws where chats run: the host holds the Podman VM, which holds containers.
// Natively run Podman puts the containers straight inside the host.
export function Machines() {
  const [info, setInfo] = useState<MachinesInfo | null>(null);
  const [error, setError] = useState("");
  useEffect(() => {
    let stopped = false;
    let timer: ReturnType<typeof setTimeout>;
    const load = async () => {
      try {
        const result = await api<MachinesInfo>("/api/machines");
        if (!stopped) {
          setInfo(result);
          setError("");
        }
      } catch (e) {
        if (!stopped) setError(String(e));
      } finally {
        if (!stopped) timer = setTimeout(load, 10_000);
      }
    };
    load();
    return () => {
      stopped = true;
      clearTimeout(timer);
    };
  }, []);
  const host = info?.items.find((m) => m.id === "host");
  const pod = info?.items.find((m) => m.id === "podman");
  const now = Date.now();
  return (
    <section class="machines">
      <div class="row">
        <h2>Machines</h2>
        <a href="#/settings/sandbox">Execution settings</a>
      </div>
      {error && (
        <p class="machine-error" role="alert">
          Refresh failed; readings are stale. {error}
        </p>
      )}
      {!info && !error && <p class="sub">Checking execution environments…</p>}
      {host && (
        <Box m={host} chips={[`${host.cpus} CPUs`]} disk="Disk" isDefault={info?.default === "host"}>
          {pod?.native ? (
            <div class="native">
              <div class="box-name">
                <h4>Podman containers</h4>
                {info?.default === "podman" && <span class="chip on">New chats run here</span>}
              </div>
              <Problems m={pod} />
              <Containers m={pod} now={now} />
            </div>
          ) : (
            pod && (
              <Box m={pod} chips={vmChips(pod)} disk="Storage" isDefault={info?.default === "podman"}>
                <Containers m={pod} now={now} />
              </Box>
            )
          )}
        </Box>
      )}
    </section>
  );
}
