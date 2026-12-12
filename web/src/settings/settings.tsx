import { Fragment } from "preact";
import { useCallback, useEffect, useState } from "preact/hooks";
import type {
  ModelInfo,
  ModelRoles,
  RunPodSettings as RunPodSettingsInfo,
  Slot,
  ToolView,
} from "../shared/api";
import { api } from "../shared/api";
import { SettingInput } from "../shared/controls";
import { fail, showToast } from "../shared/events";
import {
  filledIcons,
  IconChoice,
  outlineIcons,
  SlotIcon,
  slotColors,
  slotIcons,
  strokeIcons,
} from "../shared/slots";
import { CodewordSettings } from "./codeword";
import { ContextSettings } from "./context";
import { FieldsSection } from "./fields";
import { DecideTry, FlowPage, TextTry, VoiceTry } from "./flows";
import { MachinesSettings } from "./machines";
import { MCPServerSettings } from "./mcp-servers";
import { PreviewSettings } from "./preview";
import { RemoteSettings } from "./remote";
import { ToolchainSettings } from "./toolchains";
import { ToolPolicies } from "./tools";
import "./settings.css";

// wear gives slot i an icon or color. Icons are unique, so a slot already
// wearing that icon takes i's old one; colors may be shared.
export function wear(roster: Slot[], i: number, key: "icon" | "color", value: string): Slot[] {
  const old = roster[i]?.[key];
  return roster.map((s, j) =>
    j === i ? { ...s, [key]: value } : key === "icon" && s.icon === value ? { ...s, icon: old } : s,
  );
}

export function unused(roster: Slot[], key: "icon" | "color"): string | undefined {
  return (key === "icon" ? slotIcons : slotColors).find((v) => !roster.some((s) => s[key] === v));
}

// SlotLook is a slot's icon as a button that opens its shape and color choices.
// Filled shapes sit above their outline twins.
function SlotLook({
  slot,
  i,
  onChange,
}: {
  slot: Slot;
  i: number;
  onChange: (key: "icon" | "color", value: string) => void;
}) {
  const icon = slot.icon ?? "circle";
  const label = `Icon for ${slot.name || "this slot"}`;
  return (
    <details
      class="slot-look"
      onFocusOut={(e) => {
        if (!e.currentTarget.contains(e.relatedTarget as Node | null)) e.currentTarget.open = false;
      }}
    >
      <summary class="btn sm" title={label} aria-label={label}>
        <SlotIcon icon={icon} color={slot.color} label={label} />
      </summary>
      <div class="slot-look-pop" tabIndex={-1}>
        <IconChoice
          class="shapes"
          name={`slot-icon-${i}`}
          label="Shape"
          options={[...filledIcons, ...outlineIcons, ...strokeIcons].map((v) => ({
            value: v,
            icon: v,
            color: slot.color,
            label: v.replace("-", " "),
          }))}
          value={icon}
          onChange={(v) => onChange("icon", v)}
        />
        <IconChoice
          class="colors"
          name={`slot-color-${i}`}
          label="Color"
          options={slotColors.map((c) => ({ value: c, icon, color: c, label: c }))}
          value={slot.color ?? ""}
          onChange={(v) => onChange("color", v)}
        />
      </div>
    </details>
  );
}

function RoleSlots({
  label,
  roster,
  order,
  onChange,
}: {
  label: string;
  roster: Slot[];
  order: string[];
  onChange: (order: string[]) => void;
}) {
  const available = roster.filter((slot) => slot.name.trim() && !order.includes(slot.name));
  return (
    <div>
      <h3>{label}</h3>
      {order.length === 0 && <p class="sub">Auto</p>}
      {order.map((name, i) => (
        <div class="row" key={name}>
          <span>{name}</span>
          <button
            type="button"
            class="btn sm"
            aria-label={`Move ${name} up for ${label}`}
            disabled={i === 0}
            onClick={() => {
              const previous = order[i - 1];
              if (previous !== undefined) {
                onChange([...order.slice(0, i - 1), name, previous, ...order.slice(i + 1)]);
              }
            }}
          >
            ↑
          </button>
          <button
            type="button"
            class="btn sm"
            aria-label={`Remove ${name} from ${label}`}
            onClick={() => onChange(order.filter((slot) => slot !== name))}
          >
            Remove
          </button>
        </div>
      ))}
      {available.length > 0 && (
        <select
          class="field"
          aria-label={`Add a ${label.toLowerCase()} slot`}
          value=""
          onChange={(e) => onChange([...order, e.currentTarget.value])}
        >
          <option value="" disabled>
            Add slot
          </option>
          {available.map((slot) => (
            <option key={slot.name} value={slot.name}>
              {slot.name}
            </option>
          ))}
        </select>
      )}
    </div>
  );
}

function ModelsSettings({ onSaved }: { onSaved: () => void }) {
  const [info, setInfo] = useState<ModelInfo | null>(null);
  const [roster, setRoster] = useState<Slot[]>([]);
  const [roles, setRoles] = useState<ModelRoles>({});
  const [saved, setSaved] = useState("");
  const [error, setError] = useState("");
  useEffect(() => {
    api<ModelInfo>("/api/models")
      .then((m) => {
        setInfo(m);
        setRoster(m.roster);
        setRoles(m.roles ?? {});
        setSaved(JSON.stringify({ roster: m.roster, roles: m.roles ?? {} }));
      })
      .catch(fail);
  }, []);
  if (!info) return <p class="sub">Loading models</p>;
  // update shows a change; commit also saves it, once every slot has a name.
  const update = (nextRoster: Slot[], nextRoles: ModelRoles, commit = true) => {
    setRoster(nextRoster);
    setRoles(nextRoles);
    if (commit) void save(nextRoster, nextRoles);
  };
  const save = async (nextRoster: Slot[], nextRoles: ModelRoles) => {
    const snapshot = JSON.stringify({ roster: nextRoster, roles: nextRoles });
    if (snapshot === saved || nextRoster.some((s) => !s.name.trim())) return;
    const trim = (names?: string[]) => names?.map((name) => name.trim());
    try {
      await api("/api/models", "PUT", {
        roster: nextRoster,
        roles: { guide: trim(nextRoles.guide), worker: trim(nextRoles.worker) },
      });
      setSaved(snapshot);
      setError("");
      onSaved();
      showToast("Saved");
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    }
  };
  const edit = (i: number, patch: Partial<Slot>, commit = true) => {
    const newName = patch.name;
    const previous = roster[i]?.name;
    const rename = (names?: string[]) => names?.map((name) => (name === previous ? newName : name) ?? name);
    update(
      roster.map((s, j) => (j === i ? { ...s, ...patch } : s)),
      newName === undefined ? roles : { guide: rename(roles.guide), worker: rename(roles.worker) },
      commit,
    );
  };
  const remove = (i: number) => {
    const removed = roster[i]?.name;
    const keep = (names?: string[]) => names?.filter((name) => name !== removed);
    update(
      roster.filter((_, j) => j !== i),
      { guide: keep(roles.guide), worker: keep(roles.worker) },
    );
  };
  const move = (i: number, by: number) => {
    const next = [...roster];
    const [slot] = next.splice(i, 1);
    if (slot) next.splice(i + by, 0, slot);
    update(next, roles);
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
          <SlotLook slot={s} i={i} onChange={(key, v) => update(wear(roster, i, key, v), roles)} />
          <input
            class="field"
            aria-label="Slot name"
            placeholder="Name"
            maxLength={24}
            value={s.name}
            onInput={(e) => edit(i, { name: e.currentTarget.value }, false)}
            onChange={(e) => edit(i, { name: e.currentTarget.value })}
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
            onInput={(e) => edit(i, { model: e.currentTarget.value }, false)}
            onChange={(e) => edit(i, { model: e.currentTarget.value })}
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
            <button type="button" class="btn danger" disabled={roster.length <= 2} onClick={() => remove(i)}>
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
          onClick={() =>
            update(
              [
                ...roster,
                {
                  name: "",
                  agent: info.agents[0]?.id ?? "",
                  model: "",
                  icon: unused(roster, "icon"),
                  color: unused(roster, "color"),
                },
              ],
              roles,
            )
          }
        >
          Add slot
        </button>
      </div>
      {roster.some((s) => !s.name.trim()) && <p class="sub">Name the new slot to save the roster.</p>}
      {error && <p class="notice bad">Not saved: {error}</p>}
      <h2>Roles</h2>
      <p class="sub">Each role tries its slots in order. An empty list uses Auto.</p>
      <RoleSlots
        label="Guide"
        roster={roster}
        order={roles.guide ?? []}
        onChange={(guide) => update(roster, { ...roles, guide })}
      />
      <RoleSlots
        label="Worker"
        roster={roster}
        order={roles.worker ?? []}
        onChange={(worker) => update(roster, { ...roles, worker })}
      />
      <h2>Guide tools</h2>
      <p class="sub">
        How a project guide's approval of queued work runs. Approved work starts like work you approve.
      </p>
      <GuideTools />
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

// GuideTools picks the policy of each gateway tool offered to project guides.
function GuideTools() {
  const [tools, setTools] = useState<ToolView[] | null>(null);
  const [busy, setBusy] = useState(false);
  const load = useCallback(async () => setTools(await api<ToolView[]>("/api/tools/guide")), []);
  useEffect(() => {
    load().catch(fail);
  }, [load]);
  if (!tools) return <p class="sub">Loading guide tools</p>;
  const run = async (f: () => Promise<unknown>) => {
    setBusy(true);
    try {
      await f();
      await load();
    } catch (e) {
      fail(e);
    } finally {
      setBusy(false);
    }
  };
  return <ToolPolicies tools={tools} busy={busy} run={run} />;
}

// RunPodSettings holds the key, the limits on renting and how each gateway tool
// runs. The key is never sent back to the page; rentals show under Machines.
function RunPodSettings() {
  const [info, setInfo] = useState<RunPodSettingsInfo | null>(null);
  const [busy, setBusy] = useState(false);
  const load = useCallback(async () => {
    const s = await api<RunPodSettingsInfo>("/api/runpod");
    setInfo(s);
  }, []);
  useEffect(() => {
    load().catch(fail);
  }, [load]);
  if (!info) return <p class="sub">Loading SkyPilot settings</p>;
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
      <p class="sub">
        SkyPilot launches RunPod clusters after you approve the rental in exo. Connect by SSH when a cluster
        is up. The RunPod API key stays on this machine.
      </p>
      <div class="row">
        <SettingInput
          type="password"
          autocomplete="off"
          aria-label="RunPod API key"
          placeholder={info.key_hint ? `Saved key ending ${info.key_hint}` : "Paste a RunPod API key"}
          value=""
          clear
          done="Key checked and saved"
          save={async (key) => {
            await api("/api/runpod/key", "PUT", { key });
            await load();
          }}
        />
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
      <h2>Limits</h2>
      <FieldsSection id="runpod" />
      <h2>Tools</h2>
      <p class="sub">
        New chats get changes right away. Open Claude Code chats keep their rules until their agent next
        starts.
      </p>
      <ToolPolicies tools={info.tools} busy={busy} run={run} />
      <p class="sub">
        Running rentals are listed under <a href="#/settings/machines">Machines</a>.
      </p>
    </>
  );
}

function DecisionSettings() {
  return (
    <>
      <FlowPage
        id="decide"
        Try={DecideTry}
        intro="A decision model reads some context and picks one of a fixed set of answers, with a probability for each. It decides which agent requests run without asking you. Local and Hosted connect to a System One API. Roster chat models report their own confidence estimates."
      />
      <h2>Approving requests</h2>
      <FieldsSection id="approval" />
      <h2>Second opinion</h2>
      <FieldsSection id="second_opinion" />
    </>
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

function VoiceSettings() {
  return (
    <FlowPage
      id="voice"
      Try={VoiceTry}
      intro="Voice navigation reads what you said to a Siri Shortcut when the fixed vocabulary doesn't match: which chat you meant, whether it was a message, a switch or a new chat, or a question about what's open. A cheap roster model does. Exact commands like stop, allow and numbers never reach it."
    />
  );
}

// Sections are grouped: Models holds each of exo's model flows, agents first.
const firstSection = { id: "models", group: "Models", label: "Agents", View: ModelsSettings };
const settingsSections = [
  firstSection,
  { id: "decisions", group: "Models", label: "Decisions", View: DecisionSettings },
  { id: "tasks", group: "Models", label: "Small tasks", View: SmallTaskSettings },
  { id: "voice", group: "Models", label: "Voice navigation", View: VoiceSettings },
  {
    id: "chats",
    group: "Rules",
    label: "Chats",
    View: () => (
      <>
        <FieldsSection id="chats" />
        <CodewordSettings />
        <PreviewSettings />
      </>
    ),
  },
  { id: "context", group: "Rules", label: "Context", View: ContextSettings },
  { id: "search", group: "Rules", label: "Search", View: () => <FieldsSection id="search" /> },
  { id: "limits", group: "Rules", label: "Limits", View: () => <FieldsSection id="limits" /> },
  { id: "toolchains", group: "Rules", label: "Languages & Toolchains", View: ToolchainSettings },
  { id: "machines", group: "Rules", label: "Machines", View: MachinesSettings },
  { id: "remote", group: "Rules", label: "Remote access", View: RemoteSettings },
  { id: "mcp", group: "Services", label: "MCP servers", View: MCPServerSettings },
  { id: "runpod", group: "Services", label: "SkyPilot", View: RunPodSettings },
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
