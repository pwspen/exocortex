import "./fields.css";
import { useCallback, useEffect, useState } from "preact/hooks";
import type { Field, SettingsView } from "../shared/api";
import { api } from "../shared/api";
import { fail, showToast } from "../shared/events";

export type Draft = Record<string, string | boolean>;

// fieldDraft is what the inputs hold: text for numbers, as typed.
export function fieldDraft(fields: Field[], values: Record<string, unknown>): Draft {
  return Object.fromEntries(
    fields.map((f) => {
      const v = values[f.key];
      return [f.key, f.kind === "bool" ? v === true : String(v ?? "")];
    }),
  );
}

function fieldValue(f: Field, raw: string | boolean | undefined): unknown {
  if (f.kind === "bool") return raw === true;
  if (f.kind === "number" || f.kind === "decimal") return Number(raw);
  return String(raw ?? "").trim();
}

function fieldValid(f: Field, v: unknown): boolean {
  if (f.kind !== "number" && f.kind !== "decimal") return true;
  const n = v as number;
  return (
    Number.isFinite(n) &&
    (f.kind === "decimal" || Number.isInteger(n)) &&
    n >= f.min &&
    (!f.max || n <= f.max)
  );
}

// draftValues is what Save sends, whether every field can be saved, and
// whether anything differs from the saved values.
export function draftValues(fields: Field[], saved: Record<string, unknown>, draft: Draft) {
  const values = Object.fromEntries(fields.map((f) => [f.key, fieldValue(f, draft[f.key])]));
  return {
    values,
    valid: fields.every((f) => fieldValid(f, values[f.key])),
    changed: fields.some((f) => values[f.key] !== fieldValue(f, fieldDraft([f], saved)[f.key])),
  };
}

function Input({
  id,
  f,
  value,
  set,
}: {
  id: string;
  f: Field;
  value: string | boolean;
  set: (v: string | boolean) => void;
}) {
  if (f.kind === "bool") {
    return (
      <input
        id={id}
        type="checkbox"
        checked={value === true}
        onChange={(e) => set(e.currentTarget.checked)}
      />
    );
  }
  if (f.kind === "choice") {
    return (
      <select id={id} class="field" value={String(value)} onChange={(e) => set(e.currentTarget.value)}>
        {(f.choices ?? []).map((o) => (
          <option key={o.value} value={o.value}>
            {o.label}
          </option>
        ))}
      </select>
    );
  }
  if (f.kind === "number" || f.kind === "decimal") {
    return (
      <input
        id={id}
        class="field number"
        type="number"
        min={f.min}
        max={f.max || undefined}
        step={f.kind === "decimal" ? "any" : 1}
        value={String(value)}
        onInput={(e) => set(e.currentTarget.value)}
      />
    );
  }
  const list = `${id}-suggest`;
  return (
    <>
      <input
        id={id}
        class="field text"
        type="text"
        list={f.suggest ? list : undefined}
        placeholder={f.placeholder}
        value={String(value)}
        onInput={(e) => set(e.currentTarget.value)}
      />
      {f.suggest && (
        <datalist id={list}>
          {f.suggest.map((s) => (
            <option key={s} value={s} />
          ))}
        </datalist>
      )}
    </>
  );
}

// FieldsSection draws a settings section from the server's descriptors and
// saves through /api/settings/<id>, which checks against the same ones.
export function FieldsSection({ id }: { id: string }) {
  const [view, setView] = useState<SettingsView | null>(null);
  const [draft, setDraft] = useState<Draft>({});
  const [busy, setBusy] = useState(false);
  const load = useCallback(async () => {
    const v = await api<SettingsView>(`/api/settings/${id}`);
    setView(v);
    setDraft(fieldDraft(v.fields, v.values));
  }, [id]);
  useEffect(() => {
    load().catch(fail);
  }, [load]);
  if (!view) return <p class="sub">Loading settings</p>;
  const { values, valid, changed } = draftValues(view.fields, view.values, draft);
  const save = async () => {
    setBusy(true);
    try {
      await api(`/api/settings/${id}`, "PUT", values);
      await load();
      showToast("Saved");
    } catch (e) {
      fail(e);
    } finally {
      setBusy(false);
    }
  };
  return (
    <div class="fields">
      {view.help && <p class="sub">{view.help}</p>}
      {view.fields.map((f) => (
        <div key={f.key} class="fields-field">
          <div class="row">
            <label class="fields-name" htmlFor={`${id}-${f.key}`}>
              {f.label}
            </label>
            <Input
              id={`${id}-${f.key}`}
              f={f}
              value={draft[f.key] ?? ""}
              set={(v) => setDraft({ ...draft, [f.key]: v })}
            />
          </div>
          {f.help && <p class="sub">{f.help}</p>}
        </div>
      ))}
      <button type="button" class="btn primary" disabled={busy || !valid || !changed} onClick={save}>
        {busy ? "Saving" : "Save"}
      </button>
    </div>
  );
}
