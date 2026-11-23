import { useState } from "preact/hooks";

// The theme button opens a popover to pick a preset or set any color token.
// A theme is a scheme, forced through data-theme on <html>, plus color overrides
// set inline on <html>, which beat base.css's light-dark() defaults. The choice is
// kept per browser, and index.html applies it before the first paint.
export type Scheme = "system" | "light" | "dark";
export type Theme = { scheme: Scheme; colors: Record<string, string> };

export const colorVars = [
  ..."bg panel raised line text muted faint accent accent-text good warn bad working code add del shadow".split(
    " ",
  ),
  ...[1, 2, 3, 4, 5, 6, 7, 8, "other"].map((n) => `lang-${n}`),
].map((n) => `--${n}`);

export const builtinPresets: Record<string, Theme> = {
  System: { scheme: "system", colors: {} },
  Light: { scheme: "light", colors: {} },
  Dark: { scheme: "dark", colors: {} },
  Nord: {
    scheme: "dark",
    colors: {
      "--bg": "#2e3440",
      "--panel": "#3b4252",
      "--raised": "#434c5e",
      "--line": "#4c566a",
      "--code": "#3b4252",
    },
  },
  "Claude Code": {
    scheme: "light",
    colors: {
      "--bg": "#faf9f5",
      "--panel": "#f0eee6",
      "--raised": "#ffffff",
      "--line": "#e3dfd3",
      "--text": "#141413",
      "--muted": "#73726c",
      "--faint": "#a3a097",
      "--accent": "#c96442",
      "--accent-text": "#ffffff",
      "--good": "#2c7a39",
      "--warn": "#966c1e",
      "--bad": "#ab2b3f",
      "--working": "#d97757",
      "--code": "#f0eee6",
      "--add": "#e3f1e1",
      "--del": "#f8e1e0",
    },
  },
};

// presetName names the preset a theme matches, or "" for a custom one.
export function presetName(theme: Theme, presets: Record<string, Theme>): string {
  const key = JSON.stringify(theme);
  return Object.keys(presets).find((n) => JSON.stringify(presets[n]) === key) ?? "";
}

// hex turns a computed rgb() color into the #rrggbb a color input takes.
export function hex(rgb: string): string {
  const parts = (rgb.match(/[\d.]+/g) ?? []).slice(0, 3);
  return `#${parts.map((n) => Math.round(+n).toString(16).padStart(2, "0")).join("")}`;
}

const read = <T,>(key: string, fallback: T): T => {
  try {
    return JSON.parse(localStorage.getItem(key) ?? "") as T;
  } catch {
    return fallback;
  }
};

function storedTheme(): Theme {
  const s = localStorage.getItem("exo.theme");
  return { scheme: s === "light" || s === "dark" ? s : "system", colors: read("exo.colors", {}) };
}

function apply(theme: Theme) {
  const root = document.documentElement;
  if (theme.scheme === "system") delete root.dataset.theme;
  else root.dataset.theme = theme.scheme;
  for (const v of colorVars) root.style.removeProperty(v);
  for (const [k, v] of Object.entries(theme.colors)) root.style.setProperty(k, v);
  localStorage.setItem("exo.theme", theme.scheme);
  localStorage.setItem("exo.colors", JSON.stringify(theme.colors));
}

// current reads a token's resolved color through a probe element.
function current(name: string): string {
  const probe = document.createElement("span");
  probe.style.color = `var(${name})`;
  document.body.append(probe);
  const color = getComputedStyle(probe).color;
  probe.remove();
  return hex(color);
}

export function ThemeButton() {
  const [theme, setTheme] = useState(storedTheme);
  const [open, setOpen] = useState(false);
  const [saved, setSaved] = useState(() => read<Record<string, Theme>>("exo.presets", {}));
  const presets = { ...builtinPresets, ...saved };
  const name = presetName(theme, presets);
  const set = (next: Theme) => {
    apply(next);
    setTheme(next);
  };
  const save = (next: Record<string, Theme>) => {
    localStorage.setItem("exo.presets", JSON.stringify(next));
    setSaved(next);
  };
  const saveAs = () => {
    const n = prompt("Preset name", name)?.trim();
    if (n && !builtinPresets[n]) save({ ...saved, [n]: theme });
  };
  const { [name]: _, ...rest } = saved;
  return (
    <details class="theme-menu" onToggle={(e) => setOpen(e.currentTarget.open)}>
      <summary class="nav-theme" title="Theme" aria-label="Theme">
        ◐
      </summary>
      {open ? (
        <div class="theme-pop">
          <select
            class="field"
            value={name}
            onChange={(e) => set(presets[e.currentTarget.value] ?? theme)}
            aria-label="Theme preset"
          >
            {name ? null : <option value="">Custom</option>}
            {Object.keys(presets).map((n) => (
              <option key={n}>{n}</option>
            ))}
          </select>
          <div class="theme-colors">
            {colorVars.map((v) => (
              <label key={v}>
                <input
                  type="color"
                  value={theme.colors[v] ?? current(v)}
                  onInput={(e) => set({ ...theme, colors: { ...theme.colors, [v]: e.currentTarget.value } })}
                />
                {v.slice(2)}
              </label>
            ))}
          </div>
          <div class="theme-acts">
            <button type="button" class="btn sm" onClick={() => set({ ...theme, colors: {} })}>
              Reset
            </button>
            <button type="button" class="btn sm" onClick={saveAs}>
              Save as…
            </button>
            {saved[name] ? (
              <button type="button" class="btn sm danger" onClick={() => save(rest)}>
                Delete
              </button>
            ) : null}
          </div>
        </div>
      ) : null}
    </details>
  );
}
