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

const storageKey = "exo.effort.position";

export function effortPosition(): number | null {
  try {
    const raw = localStorage.getItem(storageKey);
    const value = raw === null ? NaN : Number(raw);
    return Number.isFinite(value) && value >= 0 && value <= 1 ? value : null;
  } catch {
    return null;
  }
}

export function preferredEffort(levels: string[], fallback = "", position = effortPosition()): string {
  if (!levels.length) return "";
  if (position === null && levels.includes(fallback)) return fallback;
  return levels[Math.round((position ?? 0.5) * (levels.length - 1))] ?? "";
}

function rememberEffort(levels: string[], value: string) {
  const index = levels.indexOf(value);
  if (index < 0) return;
  try {
    localStorage.setItem(storageKey, String(levels.length === 1 ? 0.5 : index / (levels.length - 1)));
  } catch {
    // Effort still works when browser storage is unavailable.
  }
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
    onBusy(true);
    api<{ levels: string[]; default: string }>(`/api/effort?${query}`)
      .then(async ({ levels, default: defaultEffort }) => {
        if (!active) return;
        if (!disabled && !value && levels.length) {
          await onChange(preferredEffort(levels, defaultEffort));
        }
        if (active) setCatalog({ query, levels, default: defaultEffort });
      })
      .catch((e: Error) => {
        if (active) setCatalog({ query, levels: [], error: e.message });
      })
      .finally(() => {
        if (active) onBusy(false);
      });
    return () => {
      onBusy(false);
      active = false;
    };
  }, [query, disabled]);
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
      rememberEffort(levels, next);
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
