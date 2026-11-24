import type { JSX } from "preact";
import type { Slot } from "./api";

// Each roster slot wears one of these, so a model is recognizable without its name.
export const slotIcons = ["circle", "triangle", "square", "x", "slash"] as const;

// x and slash are thick strokes so they read as clearly as the filled shapes.
const stroke = {
  fill: "none",
  stroke: "currentColor",
  "stroke-width": 3,
  "stroke-linecap": "round",
} as const;

const shapes: Record<string, JSX.Element> = {
  circle: <circle cx="8" cy="8" r="6" />,
  triangle: <path d="M8 1.8 14.6 13.6H1.4z" />,
  square: <rect x="2.3" y="2.3" width="11.4" height="11.4" rx="1.2" />,
  x: <path d="M3 3 13 13M13 3 3 13" {...stroke} />,
  slash: <path d="M12.5 2.5 3.5 13.5" {...stroke} />,
  // default follows the Worker role: a dashed ring.
  default: (
    <circle
      cx="8"
      cy="8"
      r="5.6"
      fill="none"
      stroke="currentColor"
      stroke-width="1.6"
      stroke-dasharray="2.6 2"
    />
  ),
  // auto lets exo pick by quota: a half-filled ring.
  auto: (
    <>
      <circle cx="8" cy="8" r="5.6" fill="none" stroke="currentColor" stroke-width="1.6" />
      <path d="M8 2.4a5.6 5.6 0 0 0 0 11.2z" />
    </>
  ),
};

export function SlotIcon({ icon, label }: { icon: string; label: string }) {
  return (
    <svg class={`slot-icon ${icon}`} viewBox="0 0 16 16" role="img" aria-label={label}>
      <title>{label}</title>
      {shapes[icon] ?? shapes.circle}
    </svg>
  );
}

// The roster is set with each app state, like commit blocks, so any view can
// show a chat's slot as its icon without passing the roster down.
let roster: Slot[] = [];
export function setRosterIcons(next: Slot[]) {
  roster = next;
}
export function rosterSlots(): Slot[] {
  return roster;
}

// SlotMark shows a slot's icon, with its name too when named, or just the name
// once no roster slot has that name.
export function SlotMark({ name, named }: { name: string; named?: boolean }) {
  const slot = roster.find((s) => s.name === name);
  if (!slot?.icon) return <span>{name}</span>;
  const icon = <SlotIcon icon={slot.icon} label={slot.name} />;
  if (!named) return icon;
  return (
    <span class="slot-mark">
      {icon}
      {slot.name}
    </span>
  );
}

// stepSlot moves through names from current, wrapping at either end.
export function stepSlot(names: string[], current: string, delta: number): string {
  if (names.length === 0) return current;
  const i = names.indexOf(current);
  const from = i < 0 ? (delta > 0 ? -1 : 0) : i;
  return names[(from + delta + names.length) % names.length] ?? current;
}

export const autoSlot = {
  name: "auto",
  agent: "Auto",
  model: "Most short-term quota remaining",
  icon: "auto",
};

// IconChoice is a row of icons backed by native radios, so arrows move the
// choice while it has focus.
export function IconChoice({
  name,
  label,
  options,
  value,
  onChange,
}: {
  name: string;
  label: string;
  options: { value: string; icon: string; label: string }[];
  value: string;
  onChange: (value: string) => void;
}) {
  return (
    <fieldset class="icon-choice">
      <legend class="sr-only">{label}</legend>
      {options.map((o) => (
        <label key={o.value} class={o.value === value ? "on" : ""}>
          <input
            class="sr-only"
            type="radio"
            name={name}
            value={o.value}
            checked={o.value === value}
            onChange={() => onChange(o.value)}
          />
          <SlotIcon icon={o.icon} label={o.label} />
        </label>
      ))}
    </fieldset>
  );
}

// SlotPicker chooses a new chat's slot. Only the chosen slot's name is written out.
export function SlotPicker({
  name,
  roster: slots,
  value,
  onChange,
}: {
  name: string;
  roster: Slot[];
  value: string;
  onChange: (name: string) => void;
}) {
  const options = [autoSlot, ...slots].map((s) => ({
    value: s.name,
    icon: s.icon ?? "circle",
    label: s.name === "auto" ? "Auto" : s.name,
  }));
  return (
    <div class="slot-picker">
      <IconChoice name={name} label="Model" options={options} value={value} onChange={onChange} />
      <span class="slot-name">{value === "auto" ? "Auto" : value}</span>
    </div>
  );
}
