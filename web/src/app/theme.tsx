import { useState } from "preact/hooks";

// The theme button cycles System, Light and Dark. The choice is kept per browser
// and forced through data-theme on <html>, which index.html also sets before the
// first paint so a reload doesn't flash the other theme.
export type Theme = "system" | "light" | "dark";

const themeKey = "exo.theme";
const order: Theme[] = ["system", "light", "dark"];
const icons: Record<Theme, string> = { system: "◐", light: "☀", dark: "☾" };

export function nextTheme(theme: Theme): Theme {
  return order[(order.indexOf(theme) + 1) % order.length] ?? "system";
}

function storedTheme(): Theme {
  const t = localStorage.getItem(themeKey);
  return t === "light" || t === "dark" ? t : "system";
}

export function ThemeButton() {
  const [theme, setTheme] = useState(storedTheme);
  const cycle = () => {
    const next = nextTheme(theme);
    if (next === "system") {
      localStorage.removeItem(themeKey);
      delete document.documentElement.dataset.theme;
    } else {
      localStorage.setItem(themeKey, next);
      document.documentElement.dataset.theme = next;
    }
    setTheme(next);
  };
  const label = `Theme: ${theme}. Switch to ${nextTheme(theme)}.`;
  return (
    <button type="button" class="nav-theme" title={label} aria-label={label} onClick={cycle}>
      {icons[theme]}
    </button>
  );
}
