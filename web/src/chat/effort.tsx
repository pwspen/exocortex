import { useEffect, useState } from "preact/hooks";
import { api } from "../shared/api";
import { fail } from "../shared/events";
import "./effort.css";

export interface EffortControl {
  // Query identifies a chat, or a project and roster slot before starting one.
  query: string;
  value: string;
  onChange: (value: string) => Promise<void>;
}

const label = (value: string) => (value ? value.charAt(0).toUpperCase() + value.slice(1) : "Unknown");

export function EffortSlider({
  query,
  value,
  onChange,
  disabled,
  onBusy,
}: EffortControl & { disabled: boolean; onBusy: (busy: boolean) => void }) {
  const [catalog, setCatalog] = useState<{
    query: string;
    levels: string[];
    default?: string;
    error?: string;
  } | null>(null);
  const [draft, setDraft] = useState(value);
  const [saving, setSaving] = useState(false);
  useEffect(() => setDraft(value), [value, query]);
  useEffect(() => {
    let active = true;
    api<{ levels: string[]; default: string }>(`/api/effort?${query}`)
      .then(({ levels, default: defaultEffort }) => {
        if (active) setCatalog({ query, levels, default: defaultEffort });
      })
      .catch((e: Error) => {
        if (active) setCatalog({ query, levels: [], error: e.message });
      });
    return () => {
      active = false;
    };
  }, [query]);
  const current = catalog?.query === query ? catalog : null;
  const levels = current?.levels ?? [];
  const effective = draft || current?.default || "";
  const available = levels.length > 0 && (!value || levels.includes(value));
  const title = !current
    ? "Loading effort levels"
    : current.error
      ? `Effort unavailable: ${current.error}`
      : !available
        ? "This model has no supported effort controls"
        : "Reasoning effort for the next turn. Higher levels can take longer and cost more.";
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
          max={Math.max(0, levels.length - 1)}
          step={1}
          value={Math.max(0, levels.indexOf(effective))}
          aria-valuetext={label(effective)}
          disabled={disabled || saving || !available}
          onInput={(e) => setDraft(levels[Number(e.currentTarget.value)] ?? "")}
          onChange={(e) => void save(levels[Number(e.currentTarget.value)] ?? "")}
        />
        <span class="effort-value">{label(effective)}</span>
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
