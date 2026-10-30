// Shared helpers: API access across machines, DOM, layout, formatting.

export const S = {
  cfg: null, tree: null, index: {}, parent: {}, activity: {}, live: [], machines: [],
  forks: [], view: 'front', sel: '.', root: '.', tau: 86400e3, showInactive: false,
};

// Every call can target a machine; non-local machines go through /m/<name>/.
export function base(machine) {
  return !machine || machine === S.cfg?.machine ? '' : `/m/${encodeURIComponent(machine)}`;
}

export async function api(path, { method = 'GET', body, machine } = {}) {
  const r = await fetch(base(machine) + path, {
    method, headers: body ? { 'content-type': 'application/json' } : {},
    body: body ? JSON.stringify(body) : undefined,
  });
  const text = await r.text();
  let data = null;
  try { data = text ? JSON.parse(text) : null; } catch { data = { error: text }; }
  if (!r.ok) throw new Error(data?.error || data?.message || `${r.status} ${path}`);
  return data;
}

export function h(tag, attrs = {}, ...kids) {
  const e = document.createElement(tag);
  for (const [k, v] of Object.entries(attrs || {})) {
    if (v == null || v === false) continue;
    if (k.startsWith('on')) e.addEventListener(k.slice(2), v);
    else if (k === 'style' && typeof v === 'object') Object.assign(e.style, v);
    else if (k === 'html') e.innerHTML = v;
    else e.setAttribute(k, v === true ? '' : v);
  }
  for (const k of kids.flat(Infinity)) if (k != null && k !== false) e.append(k.nodeType ? k : String(k));
  return e;
}

// Replace an element's children, skipping nulls and flattening arrays like h().
export function fill(el, ...kids) { el.replaceChildren(...h('div', {}, ...kids).childNodes); }

export function toast(msg, err) {
  const d = h('div', { class: err ? 'err' : '' }, msg);
  document.getElementById('toast').append(d);
  setTimeout(() => d.remove(), err ? 7000 : 3500);
}

export function ago(ms, now = Date.now()) {
  if (!ms) return 'never';
  const s = Math.max(0, (now - ms) / 1000);
  if (s < 60) return 'just now';
  if (s < 3600) return `${Math.floor(s / 60)}m ago`;
  if (s < 86400) return `${Math.floor(s / 3600)}h ago`;
  if (s < 86400 * 60) return `${Math.floor(s / 86400)}d ago`;
  return new Date(ms).toLocaleDateString();
}

export const fmtN = (n) => n >= 1e6 ? (n / 1e6).toFixed(1) + 'M' : n >= 1e4 ? Math.round(n / 1e3) + 'k' : n >= 1e3 ? (n / 1e3).toFixed(1) + 'k' : Math.abs(n) >= 100 ? String(Math.round(n)) : String(Math.round(n * 1000) / 1000);

export function css(v) { return getComputedStyle(document.documentElement).getPropertyValue(v).trim(); }

// Categorical slots in fixed order; identity (machine, fork) keeps its slot.
const slotOf = new Map();
export function seriesColor(id) {
  if (!slotOf.has(id)) slotOf.set(id, slotOf.size % 8);
  return css(`--s${slotOf.get(id) + 1}`);
}
export const statusColor = (st) => ({ open: css('--accent'), conflict: css('--warn'), failed: css('--bad'), merged: css('--good'), rejected: css('--faint') }[st] || css('--accent'));
export const statusIcon = (st) => ({ open: '●', conflict: '⚠', failed: '✕', merged: '✓', rejected: '–' }[st] || '●');

export function indexTree(tree) {
  S.tree = tree; S.index = {}; S.parent = {};
  (function walk(n, p) {
    S.index[n.key] = n;
    if (p) S.parent[n.key] = p.key;
    (n.children || []).forEach((c) => walk(c, n));
  })(tree, null);
}

export function pathTo(key) {
  const out = [];
  for (let k = key; k; k = S.parent[k]) out.unshift(k);
  return out;
}

export const nodeDepth = (key) => pathTo(key).length - 1;

// Weight of a node in area layouts: content plus conversation.
export const weight = (n) => 1 + Math.sqrt(n.loc + 1) + 3 * n.chats + 0.5 * n.files;

// Last activity at time T: from the activity index, plus live state at "now".
export function lastAt(key, T, live = true) {
  const ts = S.activity[key];
  let best = 0;
  if (ts && ts.length) {
    let lo = 0, hi = ts.length - 1;
    if (ts[0] <= T) {
      while (lo < hi) { const mid = (lo + hi + 1) >> 1; if (ts[mid] <= T) lo = mid; else hi = mid - 1; }
      best = ts[lo];
    }
  }
  const n = S.index[key];
  if (live && n && T >= Date.now() - 60e3 && n.last <= T) best = Math.max(best, n.last);
  if (live && T >= Date.now() - 60e3 && S.live.some((l) => l.key === key || l.key.startsWith(key === '.' ? '' : key + '/'))) best = T;
  return best;
}

export function firstAt(key) {
  const ts = S.activity[key];
  return ts && ts.length ? ts[0] : 0;
}

// Squarified treemap (Bruls et al.). items: [{w, ...}] -> adds x,y,w,h.
export function squarify(items, x, y, w, h) {
  const total = items.reduce((s, i) => s + i.w, 0);
  if (!total || w <= 0 || h <= 0) return [];
  const scale = (w * h) / total;
  const rest = items.map((i) => ({ ...i, area: i.w * scale })).sort((a, b) => b.area - a.area);
  const out = [];
  let row = [];
  const worst = (r, side) => {
    const s = r.reduce((t, i) => t + i.area, 0);
    let mx = 0, mn = Infinity;
    for (const i of r) { mx = Math.max(mx, i.area); mn = Math.min(mn, i.area); }
    return Math.max((side * side * mx) / (s * s), (s * s) / (side * side * mn));
  };
  const layRow = () => {
    const s = row.reduce((t, i) => t + i.area, 0);
    if (w >= h) {
      const rw = s / h; let yy = y;
      for (const i of row) { const ih = i.area / rw; out.push({ ...i, x, y: yy, w: rw, h: ih }); yy += ih; }
      x += rw; w -= rw;
    } else {
      const rh = s / w; let xx = x;
      for (const i of row) { const iw = i.area / rh; out.push({ ...i, x: xx, y, w: iw, h: rh }); xx += iw; }
      y += rh; h -= rh;
    }
    row = [];
  };
  while (rest.length) {
    const side = Math.min(w, h);
    const next = rest[0];
    if (!row.length || worst([...row, next], side) <= worst(row, side)) { row.push(rest.shift()); }
    else layRow();
  }
  if (row.length) layRow();
  return out;
}

// Children to lay out under a node, honoring the inactive filter. A node with
// forks gets a synthetic "main line" child so its own column stays visible.
export function layoutKids(n) {
  const kids = (n.children || []).filter((c) => S.showInactive || !c.inactive);
  if (kids.some((c) => c.kind === 'fork')) {
    const forks = kids.filter((c) => c.kind === 'fork');
    const self = { ...n, children: [], self: true, name: 'main', parentName: n.name, kind: n.kind };
    self._w = forks.reduce((s, f) => s + weight(f), 0) / forks.length;
    return [self, ...kids];
  }
  return kids;
}

export function rollupDiff(entries) {
  // Per directory path: number of changed files beneath it.
  const counts = {};
  for (const e of entries || []) {
    const parts = e.path.split('/');
    for (let i = 0; i < parts.length; i++) {
      const p = parts.slice(0, i).join('/') || '.';
      counts[p] = (counts[p] || 0) + 1;
    }
  }
  return counts;
}

export function fileToDataURI(file) {
  return new Promise((res, rej) => {
    const r = new FileReader();
    r.onload = () => res(r.result);
    r.onerror = rej;
    r.readAsDataURL(file);
  });
}
