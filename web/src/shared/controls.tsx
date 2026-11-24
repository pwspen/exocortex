import type { ComponentChildren, InputHTMLAttributes } from "preact";
import { useEffect, useRef, useState } from "preact/hooks";
import { fail, showToast } from "./events";

// Settings controls. Every setting saves itself, so there are no Save buttons:
// a switch, select or choice as it changes, and a text or number box when it
// loses focus or on Enter. Escape puts back the saved value.

// saveSetting runs a save, then says it worked or why it didn't. It returns
// whether it worked.
export async function saveSetting(save: () => Promise<unknown>, done = "Saved"): Promise<boolean> {
  try {
    await save();
    if (done) showToast(done);
    return true;
  } catch (e) {
    fail(e);
    return false;
  }
}

// Switch is an on/off setting: a knob and its label in one button.
export function Switch({
  on,
  label,
  title,
  disabled,
  toggle,
}: {
  on: boolean;
  label: ComponentChildren;
  title?: string;
  disabled?: boolean;
  toggle: (on: boolean) => unknown;
}) {
  return (
    <button
      type="button"
      class={`switch${on ? " on" : ""}`}
      role="switch"
      aria-checked={on}
      title={title}
      disabled={disabled}
      onClick={() => void toggle(!on)}
    >
      <span class="knob" />
      {label}
    </button>
  );
}

// FieldRow is one labeled setting in a .fields list, with optional help under it.
export function FieldRow({
  id,
  label,
  help,
  children,
}: {
  id?: string;
  label: ComponentChildren;
  help?: ComponentChildren;
  children: ComponentChildren;
}) {
  return (
    <div class="fields-field">
      <div class="row">
        <label class="fields-name" htmlFor={id}>
          {label}
        </label>
        {children}
      </div>
      {help && <p class="sub">{help}</p>}
    </div>
  );
}

interface InputProps {
  id?: string;
  class?: string;
  type?: "text" | "number" | "password";
  min?: number;
  max?: number;
  step?: number | string;
  list?: string;
  placeholder?: string;
  autocomplete?: string;
  spellcheck?: boolean;
  "aria-label"?: string;
}

// SettingInput holds what's typed and saves it when committed, if it changed.
// A failed save keeps the text so it can be fixed. clear empties it after a
// save, for keys and tokens that never come back to the page.
export function SettingInput({
  value,
  save,
  clear,
  done,
  ...props
}: InputProps & {
  value: string;
  save: (value: string) => Promise<unknown>;
  clear?: boolean;
  done?: string;
}) {
  const [draft, setDraft] = useState(value);
  const committed = useRef(value);
  useEffect(() => {
    committed.current = value;
    setDraft(value);
  }, [value]);
  const commit = async (next: string) => {
    if (next === committed.current) return;
    committed.current = next;
    if (!(await saveSetting(() => save(next), done))) committed.current = value;
    else if (clear) {
      committed.current = "";
      setDraft("");
    }
  };
  return (
    <input
      {...(props as InputHTMLAttributes<HTMLInputElement>)}
      class={`field ${props.class ?? ""}`}
      value={draft}
      onInput={(e) => setDraft(e.currentTarget.value)}
      onChange={(e) => void commit(e.currentTarget.value)}
      onKeyDown={(e) => {
        if (e.key === "Enter") void commit(e.currentTarget.value);
        if (e.key === "Escape") setDraft(value);
      }}
    />
  );
}

// SettingTextarea is a several-line text setting. It saves when it loses focus
// or on Ctrl or Cmd with Enter, since Enter alone starts a new line.
export function SettingTextarea({
  id,
  value,
  placeholder,
  save,
}: {
  id?: string;
  value: string;
  placeholder?: string;
  save: (value: string) => Promise<unknown>;
}) {
  const [draft, setDraft] = useState(value);
  const committed = useRef(value);
  useEffect(() => {
    committed.current = value;
    setDraft(value);
  }, [value]);
  const commit = async (next: string) => {
    if (next === committed.current) return;
    committed.current = next;
    if (!(await saveSetting(() => save(next)))) committed.current = value;
  };
  return (
    <textarea
      id={id}
      class="field text multiline"
      rows={6}
      placeholder={placeholder}
      value={draft}
      onInput={(e) => setDraft(e.currentTarget.value)}
      onChange={(e) => void commit(e.currentTarget.value)}
      onKeyDown={(e) => {
        if (e.key === "Enter" && (e.metaKey || e.ctrlKey)) void commit(e.currentTarget.value);
        if (e.key === "Escape") setDraft(value);
      }}
    />
  );
}
