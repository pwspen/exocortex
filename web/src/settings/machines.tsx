import "./machines.css";
import { useCallback, useEffect, useState } from "preact/hooks";
import type { MachinesView } from "../shared/api";
import { api } from "../shared/api";
import { SettingInput } from "../shared/controls";
import { fail, showToast } from "../shared/events";
import { ToolPolicies } from "./tools";

// MachinesSettings shows what runs where: Home, the runners chats execute on,
// the devices the person uses exo from, and rentals. The default runner for
// new chats is chosen here; a project or a new chat's composer can override it.
export function MachinesSettings() {
  const [info, setInfo] = useState<MachinesView | null>(null);
  const [busy, setBusy] = useState(false);
  const load = useCallback(async () => setInfo(await api<MachinesView>("/api/machines")), []);
  useEffect(() => {
    load().catch(fail);
  }, [load]);
  // A container image builds in the background, so check back until every runner is ready.
  useEffect(() => {
    if (!info || info.runners.every((r) => r.ready)) return;
    const id = setInterval(() => load().catch(() => {}), 5000);
    return () => clearInterval(id);
  }, [info, load]);
  if (!info) return <p class="sub">Loading machines</p>;
  const run = async (f: () => Promise<unknown>, done = "Saved") => {
    setBusy(true);
    try {
      await f();
      await load();
      showToast(done);
    } catch (e) {
      fail(e);
    } finally {
      setBusy(false);
    }
  };
  const moveHome = async (host: string, name: string) => {
    if (!confirm(`Make ${name} Home? Open chats will be shelved and this machine will become a device.`))
      return;
    setBusy(true);
    showToast(`Moving Home to ${name}…`);
    try {
      const { link } = await api<{ link: string }>("/api/home/move", "POST", { host });
      window.location.replace(link);
    } catch (e) {
      fail(e);
      setBusy(false);
    }
  };
  const home = info.home;
  return (
    <>
      <p class="sub">
        Home is this exo: it keeps history, settings, keys and approvals, and is all your browser talks to.
        Runners are where chats execute. Devices are where you are. Rentals are what a chat uses but doesn't
        run on.
      </p>
      <h2>Home</h2>
      <dl class="machine">
        <dt>Machine</dt>
        <dd>
          {home.hostname}, {home.os}/{home.arch}
        </dd>
        <dt>Listening</dt>
        <dd>
          {home.listen}
          {home.public_host ? (
            <>
              , and from your tailnet at <code>https://{home.public_host}</code>
            </>
          ) : (
            <>
              , from this machine only. <a href="#/settings/remote">Remote access</a> opens it to your other
              devices.
            </>
          )}
          {home.serve_warn && <span class="sub warn"> Not reachable on the tailnet: {home.serve_warn}</span>}
        </dd>
        <dt>Service</dt>
        <dd>
          {home.service ? `running as ${home.service}` : "started by hand, so it stops with its terminal"}
        </dd>
        <dt>Data</dt>
        <dd>{home.home}</dd>
        <dt>Pages</dt>
        <dd>{home.pages === 1 ? "1 browser page open" : `${home.pages} browser pages open`}</dd>
      </dl>
      <h2>Runners</h2>
      <p class="sub">
        Where new chats run. A project can pick its own under its settings, and the composer can pick for one
        chat. Open chats keep theirs.
      </p>
      {info.runners.map((r) => (
        <label key={r.id} class="choice">
          <input
            type="radio"
            name="runner"
            checked={r.default}
            disabled={busy}
            onChange={() => run(() => api("/api/sandbox", "PUT", { use: r.id }))}
          />
          <span>
            <strong>{r.name}</strong>
            <span class="sub">{r.detail}</span>
            <span class={r.ready ? "sub" : "sub warn"}>
              {r.status}{" "}
              {r.chats === 1 ? "1 open chat." : r.chats ? `${r.chats} open chats.` : "No open chats."}
              {r.projects?.length ? ` Default for ${r.projects.join(", ")}.` : ""}
            </span>
          </span>
        </label>
      ))}
      <h3>Containers</h3>
      <p class="sub">
        Containers can't use your own Claude sign-in. Run <code>claude setup-token</code> in a terminal and
        paste the token here. exo passes it to each container's Claude Code and redacts it from logs. Codex
        chats need no token: exo refreshes your own <code>codex login</code> here and passes each container
        only short-lived access tokens. pi uses its own private folder and the provider key resolved from your
        host pi login.
      </p>
      <div class="row">
        <SettingInput
          type="password"
          autocomplete="off"
          aria-label="Claude Code token"
          placeholder={info.token_set ? "Token saved" : "Paste a Claude Code token"}
          value=""
          clear
          done="Token saved"
          save={async (token) => {
            await api("/api/sandbox/token", "PUT", { token });
            await load();
          }}
        />
        {info.token_set && (
          <button
            type="button"
            class="btn danger"
            disabled={busy}
            onClick={() => run(() => api("/api/sandbox/token", "PUT", { token: "" }), "Token removed")}
          >
            Remove
          </button>
        )}
      </div>
      <h2>Devices</h2>
      {info.devices.map((d) => (
        <p key={d.name} class="machine-device">
          <strong>{d.name}</strong> <span class="sub">{d.roles.join(" · ")}</span>
        </p>
      ))}
      {info.peers?.map((p) => (
        <p key={p.host} class="machine-device">
          <strong>{p.name}</strong>{" "}
          <span class="sub">
            {p.os} ·{" "}
            {p.online
              ? p.role
                ? `exo installed, ${p.role === "home" ? "Home" : "idle"}${p.note ? ` · ${p.note}` : ""}`
                : "no exo"
              : "offline"}
          </span>
          {p.can_move && (
            <button type="button" class="btn" disabled={busy} onClick={() => moveHome(p.host, p.name)}>
              Make {p.name} Home
            </button>
          )}
        </p>
      ))}
      <p class="sub">
        {info.peers
          ? "Your tailnet is your set of devices. Install exo on any of them with the same command, and it stays idle while this one is Home."
          : "With Tailscale, every machine on your tailnet is a device, and exo on any of them finds this Home."}
      </p>
      <p class="sub">
        Agents in a container can ask to run a script on a device, for what only it can do. You approve each
        one on its card; it then runs with your login shell in the chat's folder.
      </p>
      <ToolPolicies tools={info.tools} busy={busy} run={run} />
      <h2>Rentals</h2>
      {info.rentals.length === 0 && (
        <p class="sub">No GPU rentals. Agents rent through SkyPilot after you approve.</p>
      )}
      {info.rentals.map((p) => (
        <div key={p.id} class="row runpod-pod">
          <span>
            <code>ssh {p.alias}</code> {p.count}× {p.gpu}, {(p.status ?? "starting").toLowerCase()}, $
            {p.rate.toFixed(2)}/h, ends {new Date(p.ends).toLocaleTimeString([], { timeStyle: "short" })}
            {p.chat_title ? `, from ${p.chat_title}${p.chat_open ? "" : " (ended)"}` : ""}
          </span>
          <button
            type="button"
            class="btn danger"
            disabled={busy}
            onClick={() => run(() => api(`/api/runpod/pods/${p.id}/stop`, "POST", {}), "Rental terminated")}
          >
            Terminate
          </button>
        </div>
      ))}
    </>
  );
}
