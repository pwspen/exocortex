import type { JSX } from "preact";
import type { Slot } from "./api";

// Each roster slot wears one shape and one color, so a model is recognizable
// without its name. Each filled shape has an outline twin for related models.
const outline = {
  fill: "none",
  stroke: "currentColor",
  "stroke-width": 1.8,
  "stroke-linejoin": "round",
} as const;
type Paint = Partial<typeof outline>;
const filled = {
  circle: (p: Paint) => <circle cx="8" cy="8" r="6" {...p} />,
  triangle: (p: Paint) => <path d="M8 1.8 14.6 13.6H1.4z" {...p} />,
  square: (p: Paint) => <rect x="2.3" y="2.3" width="11.4" height="11.4" rx="1.2" {...p} />,
  diamond: (p: Paint) => <path d="M8 1.5 14.5 8 8 14.5 1.5 8z" {...p} />,
  hexagon: (p: Paint) => <path d="M8 1.3 13.8 4.65v6.7L8 14.7l-5.8-3.35v-6.7z" {...p} />,
  star: (p: Paint) => (
    <path d="m8 1 2.1 4.4 4.8.6-3.5 3.3.9 4.8L8 11.8l-4.3 2.3.9-4.8L1.1 6l4.8-.6z" {...p} />
  ),
};
export const filledIcons = Object.keys(filled) as (keyof typeof filled)[];
export const outlineIcons = filledIcons.map((f) => `${f}-outline`);
export const strokeIcons = ["x", "slash", "plus"];
// The server's order, so both fill a missing icon with the same one.
export const slotIcons = [
  "circle",
  "triangle",
  "square",
  "x",
  "slash",
  "diamond",
  "hexagon",
  "star",
  "plus",
  ...outlineIcons,
];
// slotColors name the palette's --lang-1 to --lang-8 tokens, in that order.
export const slotColors = ["teal", "violet", "gold", "green", "orange", "pink", "brown", "slate"];
export function colorVar(color: string | undefined): string | undefined {
  const i = slotColors.indexOf(color ?? "");
  return i < 0 ? undefined : `var(--lang-${i + 1})`;
}

// Strokes are thick so they read as clearly as the filled shapes.
const stroke = {
  fill: "none",
  stroke: "currentColor",
  "stroke-width": 3,
  "stroke-linecap": "round",
} as const;

const shapes: Record<string, JSX.Element> = {
  ...Object.fromEntries(filledIcons.map((f) => [f, filled[f]({})])),
  ...Object.fromEntries(filledIcons.map((f) => [`${f}-outline`, filled[f](outline)])),
  x: <path d="M3 3 13 13M13 3 3 13" {...stroke} />,
  slash: <path d="M12.5 2.5 3.5 13.5" {...stroke} />,
  plus: <path d="M8 2.5v11M2.5 8h11" {...stroke} />,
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

export function SlotIcon({ icon, color, label }: { icon: string; color?: string; label: string }) {
  return (
    <svg
      class={`slot-icon ${icon}`}
      style={{ color: colorVar(color) }}
      viewBox="0 0 16 16"
      role="img"
      aria-label={label}
    >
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
  const icon = <SlotIcon icon={slot.icon} color={slot.color} label={slot.name} />;
  if (!named) return icon;
  return (
    <span class="slot-mark">
      {icon}
      {slot.name}
    </span>
  );
}

// ChatSlotIcon shows the slot a chat runs on, or a plain mark once the roster
// no longer has that slot.
export function ChatSlotIcon({ name }: { name: string }) {
  const slot = roster.find((s) => s.name === name);
  return (
    <SlotIcon
      icon={slot?.icon ?? "default"}
      color={slot?.color}
      label={slot ? `Runs on ${slot.name}` : `Runs on ${name || "a model"}, no longer in the roster`}
    />
  );
}

// RunningSlots marks each working chat with its slot's icon, and shows nothing
// while none is working.
export function RunningSlots({ chats }: { chats: { id: string; slot: string; status: string }[] }) {
  const running = chats.filter((c) => c.status === "working");
  if (running.length === 0) return null;
  return (
    <span class="nav-running">
      running:
      {running.map((c) => (
        <ChatSlotIcon key={c.id} name={c.slot} />
      ))}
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

export const autoSlot: Slot = {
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
  class: extra = "",
}: {
  name: string;
  label: string;
  options: { value: string; icon: string; color?: string; label: string }[];
  value: string;
  onChange: (value: string) => void;
  class?: string;
}) {
  return (
    <fieldset class={`icon-choice ${extra}`}>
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
          <SlotIcon icon={o.icon} color={o.color} label={o.label} />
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
    color: s.color,
    label: s.name === "auto" ? "Auto" : s.name,
  }));
  return (
    <div class="slot-picker">
      <IconChoice name={name} label="Model" options={options} value={value} onChange={onChange} />
      <span class="slot-name">{value === "auto" ? "Auto" : value}</span>
    </div>
  );
}
