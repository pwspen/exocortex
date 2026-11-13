import { Fragment } from "preact";
import { useCallback, useEffect, useState } from "preact/hooks";
import type {
  AllowlistInfo,
  ModelInfo,
  Policy,
  RunPodConfig,
  RunPodSettings as RunPodSettingsInfo,
  SandboxSettings as SandboxSettingsInfo,
  Slot,
  ToolView,
} from "../shared/api";
import { api } from "../shared/api";
import { fail, showToast } from "../shared/events";
import { dictationHotkey, hotkeyLabel, recordHotkey, setDictationHotkey } from "../speech/hotkey";
import {
  type Backend,
  backendChoice,
  downloaded,
  forgetModel,
  loadParakeetEngine,
  setBackendChoice,
} from "../speech/stt";
import { FieldsSection } from "./fields";
import { DecideTry, FlowPage, SpeechTry, TextTry } from "./flows";
import "./settings.css";

function ModelsSettings({ onSaved }: { onSaved: () => void }) {
  const [info, setInfo] = useState<ModelInfo | null>(null);
  const [roster, setRoster] = useState<Slot[]>([]);
  const [saved, setSaved] = useState("");
  const [busy, setBusy] = useState(false);
  const snapshot = JSON.stringify(roster);
  useEffect(() => {
    api<ModelInfo>("/api/models")
      .then((m) => {
        setInfo(m);
        setRoster(m.roster);
        setSaved(JSON.stringify(m.roster));
      })
      .catch(fail);
  }, []);
  if (!info) return <p class="sub">Loading models</p>;
  const edit = (i: number, patch: Partial<Slot>) =>
    setRoster(roster.map((s, j) => (j === i ? { ...s, ...patch } : s)));
  const move = (i: number, by: number) => {
    const next = [...roster];
    const [slot] = next.splice(i, 1);
    if (slot) next.splice(i + by, 0, slot);
    setRoster(next);
  };
  const save = async () => {
    setBusy(true);
    try {
      await api("/api/models", "PUT", { roster });
      setSaved(snapshot);
      onSaved();
      showToast("Saved");
    } catch (e) {
      fail(e);
    } finally {
      setBusy(false);
    }
  };
  const agentOf = (s: Slot) => info.agents.find((a) => a.id === s.agent);
  const known = (s: Slot) => agentOf(s)?.models?.includes(s.model) ?? false;
  return (
    <>
      <p class="sub">
        The first slot is the default for new chats. Open chats keep the model they started with.
      </p>
      {info.agents.map((a) => (
        <datalist key={a.id} id={`models-${a.id}`}>
          {(a.models ?? []).map((m) => (
            <option key={m} value={m} />
          ))}
        </datalist>
      ))}
      {roster.map((s, i) => (
        <div class="slot" key={i}>
          <input
            class="field"
            aria-label="Slot name"
            placeholder="Name"
            maxLength={24}
            value={s.name}
            onInput={(e) => edit(i, { name: e.currentTarget.value })}
          />
          <select
            class="field"
            aria-label="Agent"
            value={s.agent}
            onChange={(e) => edit(i, { agent: e.currentTarget.value })}
          >
            {info.agents.map((a) => (
              <option key={a.id} value={a.id}>
                {a.name}
              </option>
            ))}
          </select>
          <input
            class="field"
            aria-label="Model"
            list={`models-${s.agent}`}
            placeholder={agentOf(s)?.hint}
            value={s.model}
            onInput={(e) => edit(i, { model: e.currentTarget.value })}
          />
          <div class="row slot-actions">
            <button
              type="button"
              class="btn"
              aria-label="Move up"
              disabled={i === 0}
              onClick={() => move(i, -1)}
            >
              ↑
            </button>
            <button
              type="button"
              class="btn"
              aria-label="Move down"
              disabled={i === roster.length - 1}
              onClick={() => move(i, 1)}
            >
              ↓
            </button>
            <button
              type="button"
              class="btn danger"
              disabled={roster.length <= 2}
              onClick={() => setRoster(roster.filter((_, j) => j !== i))}
            >
              Remove
            </button>
          </div>
          <div class="slot-note">
            {[i === 0 ? "Default" : "", s.model && !known(s) ? "Not in the known model list" : ""]
              .filter(Boolean)
              .join(" · ")}
          </div>
        </div>
      ))}
      <div class="row">
        <button
          type="button"
          class="btn"
          disabled={roster.length >= 5}
          onClick={() => setRoster([...roster, { name: "", agent: info.agents[0]?.id ?? "", model: "" }])}
        >
          Add slot
        </button>
        <button type="button" class="btn primary" disabled={busy || snapshot === saved} onClick={save}>
          {busy ? "Saving" : "Save"}
        </button>
      </div>
      {info.agents.map((a) => (
        <Fragment key={a.id}>
          <h2>{a.name}</h2>
          <p class="sub">{a.error ?? `${a.models?.length ?? 0} models suggested. ${a.help}`}</p>
          {a.settings && <FieldsSection id={`agent-${a.id}`} />}
        </Fragment>
      ))}
    </>
  );
}

function ApprovalSettings() {
  const [info, setInfo] = useState<AllowlistInfo | null>(null);
  const [text, setText] = useState("");
  const [busy, setBusy] = useState(false);
  const load = useCallback(async () => {
    const l = await api<AllowlistInfo>("/api/allowlist");
    setInfo(l);
    setText(l.bash.join("\n"));
  }, []);
  useEffect(() => {
    load().catch(fail);
  }, [load]);
  if (!info) return <p class="sub">Loading the allowlist</p>;
  const save = async () => {
    setBusy(true);
    try {
      await api("/api/allowlist", "PUT", { bash: text.split("\n") });
      await load();
      showToast("Saved");
    } catch (e) {
      fail(e);
    } finally {
      setBusy(false);
    }
  };
  return (
    <>
      <FieldsSection id="approval" />
      <p class="sub">
        Shell commands agents run without asking when the approval classifier is on, one per line. Anything
        else stops at an approval card.
      </p>
      <p class="sub">
        Each line is a prefix, so <code>git</code> would also allow <code>git push</code>. List subcommands
        where the bare command can do harm.
      </p>
      <textarea
        class="field allowlist"
        aria-label="Allowed commands"
        rows={Math.max(12, text.split("\n").length + 1)}
        spellcheck={false}
        value={text}
        onInput={(e) => setText(e.currentTarget.value)}
      />
      <p class="sub">
        New chats use this right away. Open Claude Code chats pick it up when their agent next starts; pi
        checks the current list on every tool call.
      </p>
      <div class="row">
        <button
          type="button"
          class="btn primary"
          disabled={busy || text === info.bash.join("\n")}
          onClick={save}
        >
          {busy ? "Saving" : "Save"}
        </button>
        <button type="button" class="btn" onClick={() => setText(info.defaults.join("\n"))}>
          Use defaults
        </button>
      </div>
    </>
  );
}

// SandboxSettings picks where new Claude Code and Codex chats run. A chat keeps the
// sandbox it started in.
function SandboxSettings() {
  const [info, setInfo] = useState<SandboxSettingsInfo | null>(null);
  const [token, setToken] = useState("");
  const [busy, setBusy] = useState(false);
  const load = useCallback(async () => setInfo(await api<SandboxSettingsInfo>("/api/sandbox")), []);
  useEffect(() => {
    load().catch(fail);
  }, [load]);
  // The image builds in the background, so check back until it's ready.
  useEffect(() => {
    if (!info || info.ready || info.use === "host") return;
    const id = setInterval(() => load().catch(() => {}), 5000);
    return () => clearInterval(id);
  }, [info, load]);
  if (!info) return <p class="sub">Loading sandbox settings</p>;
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
  return (
    <>
      <p class="sub">Where new Claude Code, Codex and pi chats run. Open chats keep theirs.</p>
      {info.catalog.map((s) => (
        <label key={s.id} class="choice">
          <input
            type="radio"
            name="sandbox"
            checked={info.use === s.id}
            disabled={busy}
            onChange={() => run(() => api("/api/sandbox", "PUT", { use: s.id }))}
          />
          <span>
            <strong>{s.name}</strong>
            <span class="sub">{s.detail}</span>
          </span>
        </label>
      ))}
      {info.use !== "host" && (
        <>
          <p class={info.ready ? "sub" : "sub warn"}>{info.status}</p>
          <p class="sub">
            Containers can't use your own Claude sign-in. Run <code>claude setup-token</code> in a terminal
            and paste the token here. exo passes it to each container's Claude Code and redacts it from logs.
            Codex chats need no token: exo refreshes your own <code>codex login</code> here and passes each
            container only short-lived access tokens. pi uses its own private folder and the provider key
            resolved from your host pi login.
          </p>
          <div class="row">
            <input
              class="field"
              type="password"
              autocomplete="off"
              placeholder={info.token_set ? "Token saved" : "Claude Code token"}
              value={token}
              onInput={(e) => setToken(e.currentTarget.value)}
            />
            <button
              type="button"
              class="btn primary"
              disabled={busy || token.trim() === ""}
              onClick={() =>
                run(async () => {
                  await api("/api/sandbox/token", "PUT", { token });
                  setToken("");
                })
              }
            >
              Save token
            </button>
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
          <h2>Commands on this machine</h2>
          <p class="sub">
            Agents in a container can ask to run a script here, for what only this machine can do. You approve
            each one on its card; it then runs with your login shell in the chat's folder.
          </p>
          <ToolPolicies tools={info.tools} busy={busy} run={run} />
        </>
      )}
    </>
  );
}

const policyLabels: Record<Policy, string> = {
  allow: "Runs without asking",
  prompt: "Agent's harness asks",
  approve: "Approved in exo",
  hidden: "Hidden from agents",
};

// ToolPolicies picks how each gateway tool's calls run, from the policies the tool allows.
function ToolPolicies({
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

// RunPodSettings holds the key, the limits on renting, how each gateway tool
// runs, and the pods exo has rented. The key is never sent back to the page.
function RunPodSettings() {
  const [info, setInfo] = useState<RunPodSettingsInfo | null>(null);
  const [key, setKey] = useState("");
  const [draft, setDraft] = useState({ hours: "", cap: "", image: "", disk: "", maxDisk: "", ready: "" });
  const [busy, setBusy] = useState(false);
  const load = useCallback(async () => {
    const s = await api<RunPodSettingsInfo>("/api/runpod");
    setInfo(s);
    setDraft({
      hours: String(s.config.max_hours),
      cap: String(s.config.daily_cap),
      image: s.config.image,
      disk: String(s.config.disk_gb),
      maxDisk: String(s.config.max_disk_gb),
      ready: String(s.config.ready_minutes),
    });
  }, []);
  useEffect(() => {
    load().catch(fail);
  }, [load]);
  if (!info) return <p class="sub">Loading RunPod settings</p>;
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
  const config: RunPodConfig = {
    max_hours: Number(draft.hours),
    daily_cap: Number(draft.cap),
    image: draft.image.trim(),
    disk_gb: Number(draft.disk),
    max_disk_gb: Number(draft.maxDisk),
    ready_minutes: Number(draft.ready),
  };
  const changed = (Object.keys(config) as (keyof RunPodConfig)[]).some((k) => config[k] !== info.config[k]);
  const disksOK =
    Number.isInteger(config.disk_gb) &&
    Number.isInteger(config.max_disk_gb) &&
    config.disk_gb >= 1 &&
    config.max_disk_gb >= config.disk_gb;
  const readyOK = Number.isInteger(config.ready_minutes) && config.ready_minutes >= 1;
  return (
    <>
      <p class="sub">
        Agents can list GPUs, rent a pod once you approve it, reach it over ssh and stop it. exo keeps the key
        and makes every RunPod call itself, so agents never see it.
      </p>
      <div class="row">
        <input
          class="field"
          type="password"
          autocomplete="off"
          placeholder={info.key_hint ? `Saved key ending ${info.key_hint}` : "RunPod API key"}
          value={key}
          onInput={(e) => setKey(e.currentTarget.value)}
        />
        <button
          type="button"
          class="btn primary"
          disabled={busy || key.trim() === ""}
          onClick={() =>
            run(async () => {
              await api("/api/runpod/key", "PUT", { key });
              setKey("");
            }, "Key checked and saved")
          }
        >
          Save key
        </button>
        {info.key_hint && (
          <button
            type="button"
            class="btn danger"
            disabled={busy}
            onClick={() => run(() => api("/api/runpod/key", "PUT", { key: "" }), "Key removed")}
          >
            Remove
          </button>
        )}
      </div>
      <p class="sub">
        Pods get exo's own ssh key, and the alias for each is in <code>~/.exo/ssh/config</code>, which exo
        adds to <code>~/.ssh/config</code> the first time it rents one.
      </p>
      <h2>Limits</h2>
      <div class="row runpod-limits">
        <label class="row">
          Longest rental, hours
          <input
            class="field"
            type="number"
            min="0"
            step="0.5"
            value={draft.hours}
            onInput={(e) => setDraft({ ...draft, hours: e.currentTarget.value })}
          />
        </label>
        <label class="row">
          Daily cap, $
          <input
            class="field"
            type="number"
            min="0"
            step="1"
            value={draft.cap}
            onInput={(e) => setDraft({ ...draft, cap: e.currentTarget.value })}
          />
        </label>
      </div>
      <div class="row runpod-limits">
        <label class="row">
          Default disk, GB
          <input
            class="field"
            type="number"
            min="1"
            step="1"
            value={draft.disk}
            onInput={(e) => setDraft({ ...draft, disk: e.currentTarget.value })}
          />
        </label>
        <label class="row">
          Largest disk, GB
          <input
            class="field"
            type="number"
            min="1"
            step="1"
            value={draft.maxDisk}
            onInput={(e) => setDraft({ ...draft, maxDisk: e.currentTarget.value })}
          />
        </label>
        <label class="row">
          Boot wait, minutes
          <input
            class="field"
            type="number"
            min="1"
            step="1"
            value={draft.ready}
            onInput={(e) => setDraft({ ...draft, ready: e.currentTarget.value })}
          />
        </label>
      </div>
      <label class="row">
        Default image
        <input
          class="field runpod-image"
          value={draft.image}
          onInput={(e) => setDraft({ ...draft, image: e.currentTarget.value })}
        />
      </label>
      <p class="sub">
        exo terminates a pod when its hours are up, and refuses a rental if today's spending plus the most it
        could cost would pass the cap. Agents get the default disk unless they ask for more, up to the
        largest. ssh waits the boot wait for a new pod before giving up.
      </p>
      <div class="row">
        <button
          type="button"
          class="btn primary"
          disabled={
            busy ||
            !changed ||
            !(config.max_hours > 0) ||
            !(config.daily_cap > 0) ||
            !config.image ||
            !disksOK ||
            !readyOK
          }
          onClick={() => run(() => api("/api/runpod/config", "PUT", config))}
        >
          {busy ? "Saving" : "Save limits"}
        </button>
      </div>
      <h2>Tools</h2>
      <p class="sub">
        New chats get changes right away. Open Claude Code chats keep their rules until their agent next
        starts.
      </p>
      <ToolPolicies tools={info.tools} busy={busy} run={run} />
      <h2>Pods</h2>
      {info.pods.length === 0 && <p class="sub">exo has no pods rented.</p>}
      {info.pods.map((p) => (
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
            onClick={() => run(() => api(`/api/runpod/pods/${p.id}/stop`, "POST", {}), "Pod stopped")}
          >
            Stop
          </button>
        </div>
      ))}
    </>
  );
}

const backendLabels: Record<Backend, string> = {
  auto: "Auto: WebGPU if the GPU does fp16, else wasm",
  webgpu: "WebGPU, fp16 encoder (1.2 GB download)",
  wasm: "Wasm on the CPU, int8 (650 MB download)",
};

// DictationSettings is per browser, so it saves to localStorage, not exo.
function DictationSettings() {
  const [shortcut, setShortcut] = useState(dictationHotkey);
  const [recording, setRecording] = useState(false);
  const [backend, setBackend] = useState(backendChoice);
  const [have, setHave] = useState(downloaded);
  const [status, setStatus] = useState("");
  const [busy, setBusy] = useState(false);
  useEffect(() => {
    if (!recording) return;
    const onKey = (e: KeyboardEvent) => {
      e.preventDefault();
      e.stopImmediatePropagation();
      if (e.repeat) return;
      if (e.key === "Escape") {
        setRecording(false);
        return;
      }
      const value = recordHotkey(e);
      if (!value) return;
      setDictationHotkey(value);
      setShortcut(value);
      setRecording(false);
    };
    addEventListener("keydown", onKey, true);
    return () => removeEventListener("keydown", onKey, true);
  }, [recording]);
  const choose = (b: Backend) => {
    setBackendChoice(b);
    setBackend(b);
  };
  const download = async () => {
    setBusy(true);
    try {
      await loadParakeetEngine(setStatus);
      setHave(downloaded());
      showToast("The speech model is ready");
    } catch (e) {
      fail(e);
    } finally {
      setBusy(false);
      setStatus("");
    }
  };
  const intro = (
    <>
      The mic button in the message box dictates hands-free: each pause turns what you said into text in the
      draft. Clicking the mic again stops without sending. The shortcut starts dictation; press it again to
      stop, finish transcription, and send the whole draft with its attachments. Parakeet transcribes in this
      browser, so audio never leaves the machine; a cloud provider gets each clip through exo.
    </>
  );
  return (
    <FlowPage id="speech" intro={intro} Try={SpeechTry}>
      {() => (
        <>
          <h2>Shortcut</h2>
          <p>
            <strong>Dictation shortcut:</strong> {hotkeyLabel(shortcut)}
          </p>
          <div class="row">
            <button
              type="button"
              class="btn"
              aria-pressed={recording}
              onClick={() => setRecording(!recording)}
            >
              {recording ? "Cancel recording" : "Record shortcut"}
            </button>
            <button
              type="button"
              class="btn"
              disabled={!shortcut || recording}
              onClick={() => {
                setDictationHotkey(null);
                setShortcut(null);
              }}
            >
              Clear shortcut
            </button>
          </div>
          <p class="sub" role="status">
            {recording
              ? "Press a key with Ctrl, Alt / Option, or Meta / Command. Escape cancels."
              : "Saved automatically for this browser. Works while exo is focused, using the last-focused message box in split view. Avoid shortcuts reserved by your browser or operating system."}
          </p>
          <h2>Parakeet</h2>
          <p class="sub">
            NVIDIA Parakeet TDT 0.6B downloads from Hugging Face once and stays in this browser's storage.
            These settings belong to the browser, not exo.
          </p>
          {(Object.keys(backendLabels) as Backend[]).map((b) => (
            <p key={b}>
              <label class="row">
                <input type="radio" name="stt-backend" checked={backend === b} onChange={() => choose(b)} />
                {backendLabels[b]}
              </label>
            </p>
          ))}
          <p class="sub">
            {status ||
              (have ? `Downloaded for ${have === "webgpu" ? "WebGPU" : "wasm"}.` : "Not downloaded yet.")}
          </p>
          <div class="row">
            <button type="button" class="btn primary" disabled={busy} onClick={download}>
              {busy ? "Loading" : have ? "Load now" : "Download now"}
            </button>
            <button
              type="button"
              class="btn"
              disabled={busy || !have}
              onClick={() => {
                forgetModel();
                setHave("");
              }}
            >
              Delete the model
            </button>
          </div>
        </>
      )}
    </FlowPage>
  );
}

function DecisionSettings() {
  return (
    <FlowPage
      id="decide"
      Try={DecideTry}
      intro="A decision model reads some context and picks one of a fixed set of answers, with a probability for each. Nothing in exo asks it yet; the command classifier and whether to offer plans will. Jev and Kev are trained for this and calibrated; a chat model is asked for its own estimate."
    />
  );
}

function SmallTaskSettings() {
  return (
    <FlowPage
      id="text"
      Try={TextTry}
      intro="Small tasks are short bits of writing with no tools, such as naming a chat from its first message."
    />
  );
}

// Sections are grouped: Models holds each of exo's model flows, agents first.
const firstSection = { id: "models", group: "Models", label: "Agents", View: ModelsSettings };
const settingsSections = [
  firstSection,
  { id: "dictation", group: "Models", label: "Dictation", View: DictationSettings },
  { id: "decisions", group: "Models", label: "Decisions", View: DecisionSettings },
  { id: "tasks", group: "Models", label: "Small tasks", View: SmallTaskSettings },
  { id: "approval", group: "Rules", label: "Command approval", View: ApprovalSettings },
  { id: "scheduler", group: "Rules", label: "Task scheduler", View: () => <FieldsSection id="scheduler" /> },
  { id: "chats", group: "Rules", label: "Chats", View: () => <FieldsSection id="chats" /> },
  { id: "search", group: "Rules", label: "Search", View: () => <FieldsSection id="search" /> },
  { id: "limits", group: "Rules", label: "Limits", View: () => <FieldsSection id="limits" /> },
  { id: "sandbox", group: "Rules", label: "Sandbox", View: SandboxSettings },
  { id: "runpod", group: "Services", label: "RunPod", View: RunPodSettings },
];
const groups = [...new Set(settingsSections.map((s) => s.group))];

export function SettingsPage({ section, onSaved }: { section: string; onSaved: () => void }) {
  const current = settingsSections.find((s) => s.id === section) ?? firstSection;
  return (
    <div class="page">
      <h1>Settings</h1>
      <nav class="tabs">
        {groups.map((g) => (
          <div key={g} class="tab-group">
            <span class="tab-group-name">{g}</span>
            {settingsSections
              .filter((s) => s.group === g)
              .map((s) => (
                <a key={s.id} class={s === current ? "on" : ""} href={`#/settings/${s.id}`}>
                  {s.label}
                </a>
              ))}
          </div>
        ))}
      </nav>
      <current.View onSaved={onSaved} />
    </div>
  );
}
