import { useCallback, useEffect, useState } from "preact/hooks";
import type { Field, SettingsView } from "../shared/api";
import { api } from "../shared/api";
import { FieldRow, SettingInput, SettingTextarea, Switch, saveSetting } from "../shared/controls";
import { fail } from "../shared/events";

function fieldValue(f: Field, raw: string | boolean): unknown {
  if (f.kind === "bool") return raw === true;
  if (f.kind === "number" || f.kind === "decimal") return raw === "" ? Number.NaN : Number(raw);
  return String(raw).trim();
}

// sectionValues is what saving one field sends: the saved section with that
// field's new value. The server checks it against the same descriptors.
export function sectionValues(
  fields: Field[],
  saved: Record<string, unknown>,
  key: string,
  raw: string | boolean,
): Record<string, unknown> {
  return Object.fromEntries(fields.map((f) => [f.key, f.key === key ? fieldValue(f, raw) : saved[f.key]]));
}

// FieldsSection draws a settings section from the server's descriptors and
// saves each field through /api/settings/<id>, or path when given, as it's
// committed. onSaved runs after each save, for a panel that shows what depends
// on it.
export function FieldsSection({ id, path, onSaved }: { id: string; path?: string; onSaved?: () => void }) {
  const url = path ?? `/api/settings/${id}`;
  const [view, setView] = useState<SettingsView | null>(null);
  const load = useCallback(async () => setView(await api<SettingsView>(url)), [url]);
  useEffect(() => {
    load().catch(fail);
  }, [load]);
  if (!view) return <p class="sub">Loading settings</p>;
  const save = async (key: string, raw: string | boolean) => {
    await api(url, "PUT", sectionValues(view.fields, view.values, key, raw));
    await load();
    onSaved?.();
  };
  return (
    <div class="fields">
      {view.help && <p class="sub">{view.help}</p>}
      {view.fields.map((f) =>
        f.kind === "bool" ? (
          <div key={f.key} class="fields-field">
            <Switch
              on={view.values[f.key] === true}
              label={f.label}
              toggle={(on) => saveSetting(() => save(f.key, on))}
            />
            {f.help && <p class="sub">{f.help}</p>}
          </div>
        ) : (
          <FieldRow key={f.key} id={`${id}-${f.key}`} label={f.label} help={f.help}>
            <FieldInput id={`${id}-${f.key}`} f={f} value={String(view.values[f.key] ?? "")} save={save} />
          </FieldRow>
        ),
      )}
    </div>
  );
}

function FieldInput({
  id,
  f,
  value,
  save,
}: {
  id: string;
  f: Field;
  value: string;
  save: (key: string, raw: string) => Promise<void>;
}) {
  const number = f.kind === "number" || f.kind === "decimal";
  const list = `${id}-suggest`;
  if (f.kind === "multiline") {
    return (
      <SettingTextarea id={id} placeholder={f.placeholder} value={value} save={(raw) => save(f.key, raw)} />
    );
  }
  return (
    <>
      <SettingInput
        id={id}
        class={number ? "number" : "text"}
        type={number ? "number" : "text"}
        min={number ? f.min : undefined}
        max={(number && f.max) || undefined}
        step={f.kind === "decimal" ? "any" : number ? 1 : undefined}
        list={f.suggest ? list : undefined}
        placeholder={f.placeholder}
        value={value}
        save={(raw) => save(f.key, raw)}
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
