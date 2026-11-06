import { useEffect, useState } from "preact/hooks";
import { api } from "./api";
import { fail } from "./util";
import "./effort.css";

export interface EffortControl {
  // Query identifies a chat, or a project and roster slot before starting one.
  query: string;
  value: string;
  onChange: (value: string) => Promise<void>;
}

const label = (value: string) => (value ? value.charAt(0).toUpperCase() + value.slice(1) : "Default");

export function EffortSlider({
  query,
  value,
  onChange,
  disabled,
  onBusy,
}: EffortControl & { disabled: boolean; onBusy: (busy: boolean) => void }) {
  const [catalog, setCatalog] = useState<{ query: string; levels: string[]; error?: string } | null>(null);
  const [draft, setDraft] = useState(value);
  const [saving, setSaving] = useState(false);
  useEffect(() => setDraft(value), [value, query]);
  useEffect(() => {
    let active = true;
    api<{ levels: string[] }>(`/api/effort?${query}`)
      .then(({ levels }) => {
        if (active) setCatalog({ query, levels });
      })
      .catch((e: Error) => {
        if (active) setCatalog({ query, levels: [], error: e.message });
      });
    return () => {
      active = false;
    };
  }, [query]);
  const current = catalog?.query === query ? catalog : null;
  const levels = ["", ...(current?.levels ?? [])];
  const available = levels.length > 1 && levels.includes(value);
  const title = !current
    ? "Loading effort levels"
    : current.error
      ? `Effort unavailable: ${current.error}`
      : !available
        ? "This model has no supported effort controls"
        : "Reasoning effort for the next turn. Default keeps the agent's settings. Higher levels can take longer and cost more.";
  const save = async (next: string) => {
    if (disabled || saving || next === value) return;
    setSaving(true);
    onBusy(true);
    try {
      await onChange(next);
    } catch (e) {
      setDraft(value);
      fail(e);
    } finally {
      setSaving(false);
      onBusy(false);
    }
  };
  return (
    <div class="effort" title={title}>
      <label>
        <span>Effort</span>
        <input
          type="range"
          min={0}
          max={Math.max(1, levels.length - 1)}
          step={1}
          value={Math.max(0, levels.indexOf(draft))}
          aria-valuetext={label(draft)}
          disabled={disabled || saving || !available}
          onInput={(e) => setDraft(levels[Number(e.currentTarget.value)] ?? "")}
          onChange={(e) => void save(levels[Number(e.currentTarget.value)] ?? "")}
        />
        <span class="effort-value">{label(draft)}</span>
      </label>
      {(!available || !current) && <span class="sub">{current ? "Unavailable" : "Loading…"}</span>}
      {value && !available && (
        <button type="button" class="pill" disabled={disabled || saving} onClick={() => void save("")}>
          Reset
        </button>
      )}
    </div>
  );
}
