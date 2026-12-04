// Layout of the code map over time. Each frame starts from the previous
// frame's positions and relaxes only as far as the new sizes force it, so a
// bubble moves when its neighbours change and stays put otherwise.
import { packEnclose, packSiblings } from "d3-hierarchy";
import type { CodeFrame } from "../shared/api";

export interface Circle {
  x: number;
  y: number;
  r: number;
  folder: boolean;
}
// A layout maps each path to its absolute circle; "" is the root folder.
export type Layout = Map<string, Circle>;

// pad is the gap between siblings and to the enclosing folder, in sqrt(lines).
const pad = 0.6;
const steps = 60;
const golden = Math.PI * (3 - Math.sqrt(5));

// expandFrames turns each frame's changes into its full lines by file.
export function expandFrames(frames: CodeFrame[]): Record<string, number>[] {
  let current: Record<string, number> = {};
  return frames.map((frame) => {
    current = { ...current };
    for (const [path, lines] of Object.entries(frame.files)) {
      if (lines > 0) current[path] = lines;
      else delete current[path];
    }
    return current;
  });
}

export const parentOf = (path: string) => path.slice(0, Math.max(0, path.lastIndexOf("/")));
export const depthOf = (path: string) => (path ? path.split("/").length : 0);

interface Child {
  path: string;
  r: number;
  x: number;
  y: number;
  anchor?: { x: number; y: number };
}

// relax keeps each anchored child near where it was, slides new ones in from
// the edge, and ends with every overlap resolved. Heavier circles move less.
function relax(kids: Child[], reach: number) {
  kids.forEach((kid, i) => {
    if (kid.anchor) return;
    const angle = i * golden;
    kid.x = Math.cos(angle) * (reach + kid.r);
    kid.y = Math.sin(angle) * (reach + kid.r);
  });
  for (let step = 0; step < steps; step++) {
    const hold = Math.max(0, 1 - step / (steps * 0.8));
    for (const kid of kids) {
      if (kid.anchor) {
        kid.x += (kid.anchor.x - kid.x) * 0.3 * hold;
        kid.y += (kid.anchor.y - kid.y) * 0.3 * hold;
      } else {
        kid.x -= kid.x * 0.1 * hold;
        kid.y -= kid.y * 0.1 * hold;
      }
    }
    for (let i = 0; i < kids.length; i++) {
      const a = kids[i] as Child;
      for (let j = i + 1; j < kids.length; j++) {
        const b = kids[j] as Child;
        let dx = b.x - a.x;
        let dy = b.y - a.y;
        let d = Math.hypot(dx, dy);
        const min = a.r + b.r + pad;
        if (d >= min) continue;
        if (d < 1e-6) {
          dx = Math.cos(j * golden);
          dy = Math.sin(j * golden);
          d = 1;
        }
        const push = (min - d) / d;
        const wa = (b.r * b.r) / (a.r * a.r + b.r * b.r);
        a.x -= dx * push * wa;
        a.y -= dy * push * wa;
        b.x += dx * push * (1 - wa);
        b.y += dy * push * (1 - wa);
      }
    }
  }
}

// layoutFrames lays out every frame, each continuing from the one before.
export function layoutFrames(frames: Record<string, number>[]): Layout[] {
  // Positions relative to the parent's centre, kept across frames as anchors.
  const local = new Map<string, { x: number; y: number }>();
  const reach = new Map<string, number>();
  const cache = new Map<string, { key: string; kids: Child[]; r: number }>();
  return frames.map((files) => {
    const children = new Map<string, Set<string>>([["", new Set()]]);
    for (const path of Object.keys(files)) {
      for (let child = path; child !== ""; child = parentOf(child)) {
        const parent = parentOf(child);
        const set = children.get(parent);
        if (set) set.add(child);
        else children.set(parent, new Set([child]));
      }
    }
    const folders = [...children.keys()].sort((a, b) => depthOf(b) - depthOf(a));
    const radius = new Map<string, number>();
    const placed = new Map<string, Child[]>();
    for (const folder of folders) {
      const paths = [...(children.get(folder) ?? [])].sort();
      const kids: Child[] = paths.map((path) => ({
        path,
        r: children.has(path) ? (radius.get(path) ?? 0) + pad : Math.sqrt(files[path] ?? 0),
        x: 0,
        y: 0,
        anchor: local.get(path),
      }));
      const key = kids.map((kid) => `${kid.path}:${kid.r.toFixed(3)}`).join("|");
      const same = cache.get(folder);
      if (same && same.key === key) {
        placed.set(folder, same.kids);
        radius.set(folder, same.r);
        continue;
      }
      if (kids.some((kid) => kid.anchor)) {
        for (const kid of kids) {
          if (kid.anchor) {
            kid.x = kid.anchor.x;
            kid.y = kid.anchor.y;
          }
        }
        relax(kids, reach.get(folder) ?? 0);
      } else {
        const packed = packSiblings(kids.map((kid) => ({ r: kid.r + pad / 2 })));
        kids.forEach((kid, i) => {
          kid.x = packed[i]?.x ?? 0;
          kid.y = packed[i]?.y ?? 0;
        });
      }
      const around = packEnclose(kids);
      for (const kid of kids) {
        kid.x -= around.x;
        kid.y -= around.y;
        local.set(kid.path, { x: kid.x, y: kid.y });
      }
      const r = around.r + pad;
      placed.set(folder, kids);
      radius.set(folder, r);
      reach.set(folder, around.r);
      cache.set(folder, { key, kids, r });
    }
    const layout: Layout = new Map([["", { x: 0, y: 0, r: radius.get("") ?? 0, folder: true }]]);
    for (const folder of folders.reverse()) {
      const at = layout.get(folder);
      if (!at) continue;
      for (const kid of placed.get(folder) ?? []) {
        const folderKid = children.has(kid.path);
        layout.set(kid.path, {
          x: at.x + kid.x,
          y: at.y + kid.y,
          r: folderKid ? kid.r - pad : kid.r,
          folder: folderKid,
        });
      }
    }
    return layout;
  });
}

export interface Tweened extends Circle {
  path: string;
}

// tweenLayout blends two frames, drawing parents before their children.
// A circle present on one side only grows from or shrinks to nothing in place.
export function tweenLayout(a: Layout, b: Layout, t: number): Tweened[] {
  const out: Tweened[] = [];
  for (const path of new Set([...a.keys(), ...b.keys()])) {
    const from = a.get(path);
    const to = b.get(path);
    if (from && to) {
      out.push({
        path,
        x: from.x + (to.x - from.x) * t,
        y: from.y + (to.y - from.y) * t,
        r: from.r + (to.r - from.r) * t,
        folder: to.folder,
      });
    } else if (from) {
      out.push({ path, ...from, r: from.r * (1 - t) });
    } else if (to) {
      out.push({ path, ...to, r: to.r * t });
    }
  }
  return out.sort((p, q) => depthOf(p.path) - depthOf(q.path) || p.path.localeCompare(q.path));
}

// frameAt picks the two frames around a fractional position and the blend between them.
export function frameAt(layouts: Layout[], pos: number): { a: Layout; b: Layout; t: number; index: number } {
  const last = Math.max(0, layouts.length - 1);
  const clamped = Math.min(Math.max(pos, 0), last);
  const index = Math.min(Math.floor(clamped), last);
  const empty: Layout = new Map();
  return {
    a: layouts[index] ?? empty,
    b: layouts[Math.min(index + 1, last)] ?? empty,
    t: clamped - index,
    index,
  };
}
