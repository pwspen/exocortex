// Browser-local dictation shortcut. Store the key plus exact modifiers, not a
// platform-specific display string. No shortcut is enabled until one is recorded.
export interface Hotkey {
  key: string;
  ctrl: boolean;
  alt: boolean;
  shift: boolean;
  meta: boolean;
}

const storageKey = "exo.stt.hotkey";
export function dictationHotkey(): Hotkey | null {
  try {
    const value = JSON.parse(localStorage.getItem(storageKey) ?? "null");
    return value &&
      typeof value.key === "string" &&
      [value.ctrl, value.alt, value.shift, value.meta].every((v) => typeof v === "boolean")
      ? value
      : null;
  } catch {
    return null;
  }
}

export function setDictationHotkey(value: Hotkey | null) {
  if (value) localStorage.setItem(storageKey, JSON.stringify(value));
  else localStorage.removeItem(storageKey);
}

export function recordHotkey(e: KeyboardEvent): Hotkey | null {
  if (e.isComposing || ["Control", "Alt", "Shift", "Meta", "Escape"].includes(e.key)) return null;
  // Require a modifier so normal typing and the app's navigation keys still work.
  if (!e.ctrlKey && !e.altKey && !e.metaKey) return null;
  return { key: e.key.toLowerCase(), ctrl: e.ctrlKey, alt: e.altKey, shift: e.shiftKey, meta: e.metaKey };
}

export function matchesHotkey(e: KeyboardEvent, shortcut: Hotkey | null): boolean {
  return (
    !!shortcut &&
    !e.isComposing &&
    e.key.toLowerCase() === shortcut.key &&
    e.ctrlKey === shortcut.ctrl &&
    e.altKey === shortcut.alt &&
    e.shiftKey === shortcut.shift &&
    e.metaKey === shortcut.meta
  );
}

export function hotkeyLabel(shortcut: Hotkey | null): string {
  if (!shortcut) return "Not set";
  return [
    shortcut.ctrl && "Ctrl",
    shortcut.alt && "Alt",
    shortcut.shift && "Shift",
    shortcut.meta && "Meta / ⌘",
    shortcut.key === " " ? "Space" : shortcut.key.toUpperCase(),
  ]
    .filter(Boolean)
    .join(" + ");
}
