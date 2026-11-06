import { useCallback, useEffect, useState } from "preact/hooks";
import type { AllowlistInfo, ModelInfo, Slot } from "./api";
import { api } from "./api";
import { dictationHotkey, hotkeyLabel, recordHotkey, setDictationHotkey } from "./hotkey";
import { type Backend, backendChoice, downloaded, forgetModel, loadEngine, setBackendChoice } from "./stt";
import { fail, showToast } from "./util";
import "./settings.css";

function ModelsSettings({ onSaved }: { onSaved: () => void }) {
  const [info, setInfo] = useState<ModelInfo | null>(null);
  const [roster, setRoster] = useState<Slot[]>([]);
  const [subagent, setSubagent] = useState("");
  const [saved, setSaved] = useState("");
  const [busy, setBusy] = useState(false);
  const snapshot = JSON.stringify([roster, subagent]);
  useEffect(() => {
    api<ModelInfo>("/api/models")
      .then((m) => {
        setInfo(m);
        setRoster(m.roster);
        setSubagent(m.subagent_model ?? "");
        setSaved(JSON.stringify([m.roster, m.subagent_model ?? ""]));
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
      await api("/api/models", "PUT", { roster, subagent_model: subagent });
      setSaved(snapshot);
      onSaved();
      showToast("Saved");
    } catch (e) {
      fail(e);
    } finally {
      setBusy(false);
    }
  };
  const known = (s: Slot) => (s.agent === "claude" ? info.claude : info.opencode).includes(s.model);
  return (
    <>
      <p class="sub">
        The first slot is the default for new chats. Open chats keep the model they started with.
      </p>
      <datalist id="models-claude">
        {info.claude.map((m) => (
          <option key={m} value={m} />
        ))}
      </datalist>
      <datalist id="models-opencode">
        {info.opencode.map((m) => (
          <option key={m} value={m} />
        ))}
      </datalist>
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
            <option value="claude">Claude Code</option>
            <option value="opencode">OpenCode</option>
          </select>
          <input
            class="field"
            aria-label="Model"
            list={`models-${s.agent}`}
            placeholder={s.agent === "claude" ? "haiku" : "provider/model"}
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
      <button
        type="button"
        class="btn"
        disabled={roster.length >= 5}
        onClick={() => setRoster([...roster, { name: "", agent: "opencode", model: "" }])}
      >
        Add slot
      </button>
      <h2>Subagent model</h2>
      <p class="sub">
        Every subagent in Claude Code chats uses this, including Explore and Plan. Leave it empty to use each
        subagent's own default. Running agents pick it up when they next start.
      </p>
      <input
        class="field"
        style={{ maxWidth: 320 }}
        aria-label="Subagent model"
        list="models-claude"
        placeholder="Default"
        value={subagent}
        onInput={(e) => setSubagent(e.currentTarget.value)}
      />
      <h2>OpenCode</h2>
      <p class="sub">
        {info.opencode_error ??
          `${info.opencode.length} models available. Add providers with opencode auth login, or local models in OpenCode's config.`}
      </p>
      <button type="button" class="btn primary" disabled={busy || snapshot === saved} onClick={save}>
        {busy ? "Saving" : "Save"}
      </button>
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
      <p class="sub">
        Shell commands agents run without asking, one per line. Anything else stops at an approval card.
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
        New chats use this right away. Open Claude Code chats pick it up when their agent next starts, and
        OpenCode on the next message sent while no other OpenCode chat is working.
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

function ChatSettings() {
  const [saved, setSaved] = useState<number | null>(null);
  const [text, setText] = useState("");
  const [busy, setBusy] = useState(false);
  const load = useCallback(async () => {
    const l = await api<{ minutes: number }>("/api/lifetime");
    setSaved(l.minutes);
    setText(String(l.minutes));
  }, []);
  useEffect(() => {
    load().catch(fail);
  }, [load]);
  if (saved === null) return <p class="sub">Loading chat settings</p>;
  const minutes = Number(text);
  const save = async () => {
    setBusy(true);
    try {
      await api("/api/lifetime", "PUT", { minutes });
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
      <p class="sub">
        A chat closes this long after you read the agent's reply without answering. Its branch stays, with any
        uncommitted work committed to it. 0 keeps chats open until you close them.
      </p>
      <div class="row">
        <label class="row">
          Lifetime in minutes
          <input
            class="field"
            style={{ width: 90 }}
            type="number"
            min="0"
            step="1"
            value={text}
            onInput={(e) => setText(e.currentTarget.value)}
          />
        </label>
        <button
          type="button"
          class="btn primary"
          disabled={busy || !Number.isInteger(minutes) || minutes < 0 || minutes === saved}
          onClick={save}
        >
          {busy ? "Saving" : "Save"}
        </button>
      </div>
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
      await loadEngine(setStatus);
      setHave(downloaded());
      showToast("The speech model is ready");
    } catch (e) {
      fail(e);
    } finally {
      setBusy(false);
      setStatus("");
    }
  };
  return (
    <>
      <p class="sub">
        The mic button in the message box dictates hands-free: each pause turns what you said into text in the
        draft. Clicking the mic again stops without sending. The shortcut starts dictation; press it again to
        stop, finish transcription, and send the whole draft with its attachments. Speech is transcribed in
        this browser by NVIDIA Parakeet TDT 0.6B, so audio never leaves the machine. The model downloads from
        Hugging Face once and stays in the browser's storage.
      </p>
      <p>
        <strong>Dictation shortcut:</strong> {hotkeyLabel(shortcut)}
      </p>
      <div class="row">
        <button type="button" class="btn" aria-pressed={recording} onClick={() => setRecording(!recording)}>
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
  );
}

const firstSection = { id: "models", label: "Models", View: ModelsSettings };
const settingsSections = [
  firstSection,
  { id: "approval", label: "Command approval", View: ApprovalSettings },
  { id: "chats", label: "Chats", View: ChatSettings },
  { id: "dictation", label: "Dictation", View: DictationSettings },
];

export function SettingsPage({ section, onSaved }: { section: string; onSaved: () => void }) {
  const current = settingsSections.find((s) => s.id === section) ?? firstSection;
  return (
    <div class="page">
      <h1>Settings</h1>
      <nav class="tabs">
        {settingsSections.map((s) => (
          <a key={s.id} class={s === current ? "on" : ""} href={`#/settings/${s.id}`}>
            {s.label}
          </a>
        ))}
      </nav>
      <current.View onSaved={onSaved} />
    </div>
  );
}
