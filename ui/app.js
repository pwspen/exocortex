import { marked } from 'marked';
import DOMPurify from 'dompurify';
import { S, api, base, h, fill, toast, ago, fmtN, css, seriesColor, statusColor, statusIcon, indexTree, pathTo, weight, squarify, layoutKids, lastAt, rollupDiff, fileToDataURI } from './lib.js';
import { mountFront } from './front.js';

const md = (s) => DOMPurify.sanitize(marked.parse(s || ''));
const $ = (id) => document.getElementById(id);
const viewEl = $('view'), panel = $('panel');
const VIEWS = [['front', 'Front'], ['blocks', 'Blocks'], ['changes', 'Changes'], ['forks', 'Forks'], ['metrics', 'Metrics']];
let current = null; // mounted view {update, dispose}

// ---------- data ----------

async function loadTree() {
  indexTree(await api('/api/tree'));
  if (!S.index[S.sel]) S.sel = '.';
  if (!S.index[S.root]) S.root = '.';
}
async function loadActivity() { S.activity = await api('/api/activity'); }
async function loadLive() {
  const all = await Promise.all(S.machines.filter((m) => m.ok).map((m) => api('/api/state', { machine: m.name }).then((s) => s.live).catch(() => [])));
  const before = S.live.map((l) => l.session).sort().join();
  S.live = all.flat();
  return before !== S.live.map((l) => l.session).sort().join();
}
async function refresh(all) {
  try {
    if (all) { S.machines = await api('/api/machines'); await loadActivity(); }
    await loadTree();
    await loadLive();
    renderChrome();
    current?.update();
  } catch (e) { console.error(e); }
}

// ---------- chrome ----------

function renderChrome() {
  const crumbs = $('crumbs');
  crumbs.replaceChildren(...pathTo(S.sel).flatMap((k, i) => [i ? h('span', { class: 'faint' }, '/') : null,
    h('button', { onclick: () => select(k), title: 'Switch node (⌘K)' }, S.index[k]?.name || k)]).filter(Boolean));
  crumbs.append(h('button', { class: 'ghost', onclick: switcher, title: 'Switch node' }, h('kbd', {}, '⌘K')));
  $('tabs').replaceChildren(...VIEWS.map(([id, label], i) => h('button', { class: S.view === id ? 'on' : '', onclick: () => setView(id), title: `${label} (${i + 1})` }, label)));
  $('machines').replaceChildren(...S.machines.map((m) => {
    const n = S.live.filter((l) => l.machine === m.name).length;
    return h('span', { class: 'chip', title: m.ok ? `${n} agents running` : 'unreachable' },
      h('span', { class: 'dot' + (n ? ' live-dot' : ''), style: { background: m.ok ? seriesColor('m:' + m.name) : 'var(--faint)' } }), m.name, n ? ` · ${n}` : '');
  }));
}

function setView(id) {
  S.view = id;
  try { localStorage.setItem('exo.view', id); } catch {}
  current?.dispose?.();
  viewEl.replaceChildren();
  current = ({ front: frontView, blocks: blocksView, changes: changesView, forks: forksView, metrics: metricsView })[id]();
  current.update();
  renderChrome();
}

function select(key, open = true) {
  if (!S.index[key]) return;
  S.sel = key;
  renderChrome();
  current?.update();
  if (open) openNode(key);
}

function drill(key) {
  S.root = key; select(key);
}

// ---------- views ----------

function frontView() {
  const f = mountFront(viewEl, { select, drill });
  const bar = h('div', { class: 'toolbar', style: { left: 'auto' } },
    S.root !== '.' ? h('button', { onclick: () => { S.root = S.parent[S.root] || '.'; f.update(); bar.remove(); } }, '↑ Up a level') : null);
  viewEl.append(bar);
  return f;
}

function blocksView() {
  const host = h('div', { style: { position: 'absolute', inset: '52px 12px 12px' } });
  let mode = 'recency', changes = null;
  const modeSel = h('select', { onchange: async () => { mode = modeSel.value; if (mode === 'changes' && !changes) await loadChanges(); draw(); } },
    [['recency', 'Color: recency'], ['loc', 'Color: lines of code'], ['changes', 'Color: uncommitted changes']].map(([v, l]) => h('option', { value: v }, l)));
  const lv = h('input', { type: 'number', min: 1, max: 8, value: S.cfg.levels, style: { width: '56px' }, title: 'Levels shown', oninput: () => { S.cfg.levels = +lv.value || 1; draw(); } });
  const inact = h('label', { class: 'toggle' }, h('input', { type: 'checkbox', checked: S.showInactive, onchange: (e) => { S.showInactive = e.target.checked; draw(); } }), 'Show inactive');
  const bar = h('div', { class: 'toolbar' },
    S.root !== '.' ? h('button', { onclick: () => { S.root = S.parent[S.root] || '.'; draw(); } }, '↑ Up') : null,
    modeSel, h('span', { class: 'muted' }, 'Levels'), lv, inact,
    h('span', { class: 'faint hide-sm' }, 'Click: select · double-click: zoom in · drag onto another block: move'));
  viewEl.append(bar, host);
  async function loadChanges() {
    const d = await api('/api/diff?a=HEAD&b=@');
    changes = rollupDiff(d.entries);
  }
  const tip = $('tip');
  let dragKey = null;
  function draw() {
    host.replaceChildren();
    const root = S.index[S.root] || S.tree;
    const W = host.clientWidth, H = host.clientHeight;
    const maxLoc = Math.max(1, ...Object.values(S.index).map((n) => n.loc));
    const accent = css('--accent');
    const lay = (n, x, y, w, hh, depth) => {
      const kids = depth < S.cfg.levels && !n.self ? layoutKids(n) : [];
      if (depth > 0) {
        const r = lastAt(n.key, Date.now());
        const heat = mode === 'loc' ? Math.log(1 + n.loc) / Math.log(1 + maxLoc) : mode === 'recency' ? (r ? Math.exp(-(Date.now() - r) / S.tau) : 0) : 0;
        const live = S.live.filter((l) => l.key === n.key || (!n.self && l.key.startsWith(n.key + '/')));
        const ch = mode === 'changes' && changes && !n.ws && !n.self ? changes[n.path || '.'] || 0 : 0;
        const d = h('div', {
          class: 'blk' + (n.key === S.sel && !n.self ? ' sel' : '') + (n.kind === 'fork' ? ' fork' : ''),
          style: {
            left: x + 'px', top: y + 'px', width: Math.max(0, w) + 'px', height: Math.max(0, hh) + 'px',
            background: `color-mix(in srgb, ${accent} ${Math.round(heat * 55)}%, var(--panel))`,
            borderColor: n.kind === 'fork' ? statusColor(n.status) : ch ? 'var(--warn)' : '',
            opacity: n.inactive ? 0.45 : 1,
          },
          draggable: !n.self && !n.ws && n.path ? 'true' : null,
        }, w > 36 && hh > 16 ? h('div', { class: 'lbl' },
          live.length ? h('span', { class: 'dot live-dot', style: { background: seriesColor('m:' + live[0].machine) } }) : null,
          n.kind === 'fork' ? h('span', { style: { color: statusColor(n.status) } }, statusIcon(n.status)) : null,
          n.self ? 'main line' : n.name, ch ? h('span', { class: 'badge' }, ch) : null) : null);
        d.onclick = (e) => { e.stopPropagation(); select(n.key); };
        d.ondblclick = (e) => { e.stopPropagation(); if (!n.self && (n.children || []).length) { S.root = n.key; draw(); } };
        d.onmousemove = (e) => {
          e.stopPropagation();
          fill(tip, h('b', {}, n.key), h('div', { class: 'muted' }, n.readme || ''), h('div', {}, `${fmtN(n.loc)} loc · ${n.chats} chats · ${ago(r)}`),
            live.map((l) => h('div', {}, `● ${l.machine}: ${l.title || 'working'}`)));
          Object.assign(tip.style, { display: 'block', left: e.clientX + 14 + 'px', top: e.clientY + 14 + 'px' });
        };
        d.onmouseleave = () => { tip.style.display = 'none'; };
        d.ondragstart = (e) => { e.stopPropagation(); dragKey = n.key; e.dataTransfer.effectAllowed = 'move'; };
        d.ondragover = (e) => { if (dragKey && dragKey !== n.key && !n.ws && !n.self) { e.preventDefault(); e.stopPropagation(); d.classList.add('drop'); } };
        d.ondragleave = () => d.classList.remove('drop');
        d.ondrop = async (e) => {
          e.preventDefault(); e.stopPropagation(); d.classList.remove('drop');
          const from = dragKey; dragKey = null;
          if (!confirm(`Move ${from} into ${n.key}? (git mv; node ids are preserved)`)) return;
          try { const r = await api('/api/move', { method: 'POST', body: { key: from, into: n.key } }); toast(`Moved to ${r.key}`); await refresh(); } catch (err) { toast(err.message, true); }
        };
        host.append(d);
      }
      if (!kids.length) return;
      const pad = depth ? 3 : 0, top = depth ? 18 : 0;
      for (const r of squarify(kids.map((c) => ({ w: c._w || weight(c), node: c })), x + pad, y + top, w - 2 * pad, hh - top - pad)) {
        if (r.w > 3 && r.h > 3) lay(r.node, r.x, r.y, r.w, r.h, depth + 1);
      }
    };
    lay(root, 0, 0, W, H, 0);
  }
  const ro = new ResizeObserver(draw);
  ro.observe(host);
  return { update: draw, dispose: () => { ro.disconnect(); tip.style.display = 'none'; } };
}

// Tree diff between any two sides: REV[:path], @ = working tree, @fork.
function changesView() {
  const n = S.index[S.sel];
  const scoped = n && n.path ? `:${n.path}` : '';
  const ws = n?.ws ? '@' + n.ws : '@';
  S.diff ||= { a: 'HEAD' + scoped, b: ws + scoped };
  const refs = h('datalist', { id: 'refs' });
  api('/api/refs').then((rs) => refs.replaceChildren(...rs.map((r) => h('option', { value: r })))).catch(() => {});
  const A = h('input', { value: S.diff.a, list: 'refs', style: { width: '210px' }, class: 'mono', 'aria-label': 'Side A' });
  const B = h('input', { value: S.diff.b, list: 'refs', style: { width: '210px' }, class: 'mono', 'aria-label': 'Side B' });
  const go = () => { S.diff = { a: A.value.trim(), b: B.value.trim() }; load(); };
  A.onkeydown = B.onkeydown = (e) => { if (e.key === 'Enter') go(); };
  const bar = h('div', { class: 'toolbar' }, refs, A, h('span', { class: 'muted' }, '→'), B, h('button', { class: 'primary', onclick: go }, 'Compare'),
    h('button', { onclick: () => { A.value = 'HEAD' + scoped; B.value = ws + scoped; go(); }, title: 'Uncommitted changes in the selected node' }, 'Uncommitted'),
    h('button', { onclick: () => { [A.value, B.value] = [B.value, A.value]; go(); } }, '⇄'));
  const treeEl = h('div', { class: 'card', style: { overflow: 'auto', padding: '8px 4px' } });
  const fileEl = h('div', { class: 'card', style: { overflow: 'auto', minHeight: '200px' } }, h('div', { class: 'empty' }, 'Pick a file to see its diff'));
  const pane = h('div', { class: 'pane' }, h('div', { class: 'diffgrid' }, treeEl, fileEl));
  viewEl.append(bar, pane);
  let data = null, open = new Set(['']), selPath = null;

  async function load() {
    treeEl.replaceChildren(h('div', { class: 'empty' }, 'Comparing…'));
    try { data = await api(`/api/diff?a=${encodeURIComponent(S.diff.a)}&b=${encodeURIComponent(S.diff.b)}`); }
    catch (e) { treeEl.replaceChildren(h('div', { class: 'empty' }, e.message)); return; }
    open = new Set(['']);
    // Auto-expand when small, so a typical change set is visible at a glance.
    if ((data.entries || []).length <= 40) for (const e of data.entries) e.path.split('/').slice(0, -1).forEach((_, i, a) => open.add(a.slice(0, i + 1).join('/')));
    draw();
  }
  function draw() {
    const entries = data?.entries || [];
    if (!entries.length) { treeEl.replaceChildren(h('div', { class: 'empty' }, 'No differences')); return; }
    const root = { name: '', path: '', dirs: {}, files: [], add: 0, del: 0, st: {} };
    for (const e of entries) {
      const parts = e.path.split('/');
      let d = root;
      const bump = (x) => { x.add += e.add; x.del += e.del; x.st[e.status] = (x.st[e.status] || 0) + 1; };
      bump(d);
      parts.slice(0, -1).forEach((p, i) => {
        d = d.dirs[p] ||= { name: p, path: parts.slice(0, i + 1).join('/'), dirs: {}, files: [], add: 0, del: 0, st: {} };
        bump(d);
      });
      d.files.push(e);
    }
    const max = Math.max(1, root.add + root.del);
    const bar = (a, d) => h('span', { class: 'bar' }, h('span', { style: { width: (64 * a) / max + 'px', background: 'var(--add)' } }), h('span', { style: { width: (64 * d) / max + 'px', background: 'var(--del)' } }));
    const rows = [h('div', { class: 'muted', style: { padding: '2px 8px 8px', fontSize: '12px' } },
      `${entries.length} files · `, h('span', { style: { color: 'var(--add)' } }, `+${root.add}`), ' ', h('span', { style: { color: 'var(--del)' } }, `−${root.del}`),
      ' · ', Object.entries(root.st).map(([k, v]) => `${v} ${({ A: 'added', M: 'modified', D: 'deleted', R: 'moved' })[k] || k}`).join(', '))];
    const walk = (d, depth) => {
      for (const sub of Object.values(d.dirs).sort((a, b) => a.name.localeCompare(b.name))) {
        const isOpen = open.has(sub.path);
        rows.push(h('div', { class: 'drow', style: { paddingLeft: 8 + depth * 14 + 'px' }, onclick: () => { isOpen ? open.delete(sub.path) : open.add(sub.path); draw(); } },
          h('span', { class: 'faint', style: { width: '10px' } }, isOpen ? '▾' : '▸'), h('b', {}, sub.name + '/'),
          h('span', { class: 'faint mono' }, Object.entries(sub.st).map(([k, v]) => `${v}${k}`).join(' ')), bar(sub.add, sub.del)));
        if (isOpen) walk(sub, depth + 1);
      }
      for (const f of d.files.sort((a, b) => a.path.localeCompare(b.path))) {
        rows.push(h('div', { class: 'drow' + (selPath === f.path ? ' on' : ''), style: { paddingLeft: 22 + depth * 14 + 'px' }, onclick: () => showFile(f) },
          h('span', { class: 'st ' + f.status }, f.status), f.path.split('/').pop(),
          f.old ? h('span', { class: 'faint mono' }, ` ← ${f.old}`) : null,
          h('span', { class: 'mono', style: { color: 'var(--add)', marginLeft: '6px' } }, f.add ? `+${f.add}` : ''),
          h('span', { class: 'mono', style: { color: 'var(--del)' } }, f.del ? `−${f.del}` : ''), bar(f.add, f.del)));
      }
    };
    walk(root, 0);
    treeEl.replaceChildren(...rows);
  }
  async function showFile(f) {
    selPath = f.path; draw();
    try {
      const r = await api(`/api/filediff?ta=${data.ta}&tb=${data.tb}&path=${encodeURIComponent(f.path)}&old=${encodeURIComponent(f.old || '')}`);
      const pre = h('pre', { class: 'diff' });
      for (const l of r.diff.split('\n')) pre.append(h('span', { class: /^(\+\+\+|---|@@|diff |index )/.test(l) ? 'h' : l.startsWith('+') ? 'a' : l.startsWith('-') ? 'd' : '' }, l + '\n'));
      fileEl.replaceChildren(h('div', { class: 'ph' }, h('span', { class: 'st ' + f.status }, f.status), h('span', { class: 't mono' }, f.path)), pre);
    } catch (e) { fileEl.replaceChildren(h('div', { class: 'empty' }, e.message)); }
  }
  load();
  return { update() {}, dispose() {} };
}

function forksView() {
  const pane = h('div', { class: 'pane' });
  let all = false;
  const toggle = h('label', { class: 'toggle' }, h('input', { type: 'checkbox', onchange: (e) => { all = e.target.checked; draw(); } }), 'All nodes');
  const bar = h('div', { class: 'toolbar' }, h('button', { class: 'primary', onclick: () => newFork(S.sel) }, '⑂ Fork selected node'), toggle);
  const hint = h('div', { class: 'faint', style: { fontSize: '12px', marginBottom: '10px' } }, 'Variants: pick one, the rest are rejected. Features: all merge up. Each fork merges into its parent, one level at a time.');
  viewEl.append(bar, pane);
  async function draw() {
    try { S.forks = await api('/api/forks'); } catch (e) { pane.replaceChildren(h('div', { class: 'empty' }, e.message)); return; }
    const n = S.index[S.sel];
    const nodePath = n?.path || '';
    const shown = S.forks.filter((f) => all || !nodePath || f.node === nodePath || f.node.startsWith(nodePath + '/') || (n?.ws && f.name.startsWith(n.ws)));
    if (!shown.length) {
      pane.replaceChildren(h('div', { class: 'empty' }, `No forks of ${n?.key || 'this node'} yet. Fork from a chat by highlighting text, or with the button above.`));
      return;
    }
    const byParent = {};
    for (const f of shown) (byParent[f.name.includes('.') ? f.name.slice(0, f.name.lastIndexOf('.')) : ''] ||= []).push(f);
    const names = new Set(shown.map((f) => f.name));
    const roots = shown.filter((f) => !f.name.includes('.') || !names.has(f.name.slice(0, f.name.lastIndexOf('.'))));
    const card = (f) => {
      const live = S.live.filter((l) => l.key.startsWith('@' + f.name + ':'));
      const kids = byParent[f.name] || [];
      const variants = kids.filter((k) => k.kind === 'variant' && k.status === 'open');
      const busy = h('span');
      const act = (label, fn, cls) => h('button', { class: cls || '', onclick: async () => { busy.textContent = '…'; try { await fn(); } catch (e) { toast(e.message, true); } busy.textContent = ''; await refresh(); draw(); } }, label);
      const open = f.status === 'open' || f.status === 'conflict' || f.status === 'failed';
      return h('div', { class: 'fk card' },
        h('h4', {}, h('span', { style: { color: statusColor(f.status) } }, statusIcon(f.status)), '⑂ ', f.name,
          h('span', { class: 'chip' }, f.kind), h('span', { class: 'chip', style: { color: statusColor(f.status), borderColor: statusColor(f.status) } }, f.status),
          live.map((l) => h('span', { class: 'chip' }, h('span', { class: 'dot live-dot', style: { background: seriesColor('m:' + l.machine) } }), `${l.machine} working`)),
          h('span', { class: 'faint', style: { fontWeight: 400, fontSize: '12px' } }, ago(f.created))),
        f.note ? h('div', { class: 'muted', style: { marginTop: '4px', fontSize: '13px' } }, f.note) : null,
        h('div', { class: 'row' },
          h('span', { class: 'chip' }, `${f.ahead} ahead`), h('span', { class: 'chip' }, `${f.behind} behind parent`),
          h('span', { class: 'chip' }, `${(f.touched || []).length} files touched`),
          Object.entries(f.metrics || {}).map(([k, v]) => h('span', { class: 'chip', style: { color: 'var(--text)' } }, `${k} ${fmtN(v)}`)),
          f.merged_into ? h('span', { class: 'chip' }, `→ ${f.merged_into} @ ${f.merged_commit.slice(0, 8)}`) : null,
          f.reason ? h('span', { class: 'chip' }, f.reason) : null),
        Object.entries(f.overlaps || {}).map(([o, files]) => h('div', { class: 'row', style: { color: 'var(--warn)' } }, `⚠ also touched by ${o}: ${files.slice(0, 4).join(', ')}${files.length > 4 ? '…' : ''}`)),
        (f.commits || []).length ? h('details', {}, h('summary', { class: 'muted', style: { fontSize: '12px', marginTop: '6px' } }, `${f.commits.length} commits`), h('pre', {}, f.commits.join('\n'))) : null,
        f.check_log ? h('details', { open: f.status !== 'merged' }, h('summary', { style: { fontSize: '12px', marginTop: '6px', color: statusColor(f.status) } }, 'Merge log'), h('pre', {}, f.check_log)) : null,
        h('div', { class: 'row' },
          f.exists ? act('Chat here', async () => { select(`@${f.name}:${f.node || '.'}`, false); newChat(`@${f.name}:${f.node || '.'}`); }) : null,
          f.exists && f.base_sha ? act('Diff vs base', async () => { S.diff = { a: f.base_sha + (f.node ? ':' + f.node : ''), b: '@' + f.name + (f.node ? ':' + f.node : '') }; setView('changes'); }) : null,
          f.exists ? act('Fork this', async () => newFork(`@${f.name}:${f.node || '.'}`)) : null,
          open && f.exists ? act(`Merge into ${f.name.includes('.') ? f.name.slice(0, f.name.lastIndexOf('.')) : 'base'}`, async () => {
            const r = await api('/api/forks/merge', { method: 'POST', body: { name: f.name } });
            r.error ? toast(`${f.name}: ${r.error}`, true) : toast(`Merged ${f.name}`);
          }, 'primary') : null,
          open ? act('Reject', async () => { const why = prompt('Why is this variant losing? (kept with the fork)'); if (why != null) await api('/api/forks/reject', { method: 'POST', body: { name: f.name, reason: why } }); }) : null,
          f.exists && !open ? act('Remove worktree', async () => { if (confirm(`Delete worktree and branch exo/${f.name}?`)) await api('/api/forks/drop', { method: 'POST', body: { name: f.name } }); }) : null,
          busy),
        variants.length >= 2 ? h('div', { class: 'row' }, h('button', { onclick: (e) => nway(f, variants, e.target.closest('.fk')) }, `Compare ${variants.length} variants side by side`)) : null,
        kids.length ? h('div', { class: 'kids' }, kids.map(card)) : null);
    };
    const topVariants = roots.filter((f) => f.kind === 'variant' && f.status === 'open');
    pane.replaceChildren(...[hint,
      topVariants.length >= 2 ? h('div', { style: { marginBottom: '10px' } }, h('button', { onclick: (e) => nway(null, topVariants, pane) }, `Compare ${topVariants.length} top-level variants side by side`)) : null,
      ...roots.map(card)].filter(Boolean));
  }
  async function nway(parent, variants, into) {
    const baseSha = variants[0].base_sha, p = variants[0].node;
    const sides = variants.map((v) => '@' + v.name + (p ? ':' + p : ''));
    const res = await api('/api/nway', { method: 'POST', body: { base: baseSha + (p ? ':' + p : ''), sides } });
    const files = [...new Set(Object.values(res).flat().map((e) => e.path))].sort();
    const groups = {}; // per file: blob -> letter, so identical results line up
    const tbl = h('table', { class: 'nway' },
      h('tr', {}, h('th', {}, 'file'), variants.map((v) => h('th', {}, v.name))),
      h('tr', {}, h('td', { class: 'muted' }, 'metrics'), variants.map((v) => h('td', { class: 'cell' }, Object.entries(v.metrics || {}).map(([k, x]) => `${k}=${fmtN(x)}`).join(' ') || '—'))),
      files.map((fp) => h('tr', {}, h('td', { class: 'mono' }, fp), sides.map((s) => {
        const e = res[s].find((x) => x.path === fp);
        if (!e) return h('td', { class: 'faint' }, 'unchanged');
        const g = (groups[fp] ||= {});
        if (!(e.blob in g)) g[e.blob] = Object.keys(g).length;
        const letter = String.fromCharCode(65 + g[e.blob]);
        return h('td', { class: 'cell' }, h('span', { class: 'grp', style: { background: seriesColor('grp' + g[e.blob]) }, title: 'Same letter = identical content' }, letter),
          h('span', { class: 'st ' + e.status }, e.status), ` +${e.add} −${e.del}`);
      }))));
    into.append(h('div', { class: 'card', style: { marginTop: '10px', padding: '10px', overflow: 'auto' } },
      h('div', { class: 'muted', style: { fontSize: '12px', marginBottom: '6px' } }, 'Every variant against the shared base. Same letter in a row = the variants produced identical files.'), tbl));
  }
  draw();
  let seen = S.sel;
  return { update() { if (S.sel !== seen) { seen = S.sel; draw(); } }, dispose() {} };
}

function metricsView() {
  const pane = h('div', { class: 'pane' });
  const bar = h('div', { class: 'toolbar' });
  viewEl.append(bar, pane);
  async function draw() {
    const n = S.index[S.sel];
    const name = h('input', { placeholder: 'metric name', style: { width: '130px' } });
    const val = h('input', { placeholder: 'value', type: 'number', step: 'any', style: { width: '90px' } });
    bar.replaceChildren(h('b', {}, n?.key || '.'), name, val,
      h('button', { onclick: async () => { try { await api('/api/metric', { method: 'POST', body: { key: S.sel, name: name.value.trim(), value: +val.value } }); toast('Recorded'); draw(); } catch (e) { toast(e.message, true); } } }, 'Record'),
      h('button', { onclick: async () => { const r = await api('/api/measure', { method: 'POST', body: { key: S.sel } }); toast(Object.keys(r || {}).length ? Object.entries(r).map(([k, v]) => `${k}=${v}`).join(' ') : 'No metric.* commands in node.toml'); draw(); } }, 'Run measure'),
      h('span', { class: 'faint hide-sm' }, 'Agents record with: exo metric <name> <value>'));
    let s;
    try { s = await api('/api/series?key=' + encodeURIComponent(S.sel)); } catch (e) { pane.replaceChildren(h('div', { class: 'empty' }, e.message)); return; }
    const charts = h('div', { class: 'charts' });
    const locSeries = Object.entries(s.loc || {}).filter(([, pts]) => pts && pts.length).map(([label, pts]) => ({ label, pts: pts.map(([t, v]) => [t * 1000, v]) }));
    if (locSeries.length) charts.append(lineChart('Lines of code', locSeries, 'Committed history; forks start from their parent'));
    for (const [mname, byWS] of Object.entries(s.metrics || {}).sort()) {
      charts.append(lineChart(mname, Object.entries(byWS).map(([label, ms]) => ({ label, pts: ms.map((m) => [m.t, m.value, m]) })), null));
    }
    pane.replaceChildren(charts.children.length ? charts : h('div', { class: 'empty' }, 'No history yet. Commit something, or record a metric.'));
  }
  draw();
  let seen = S.sel;
  return { update() { if (S.sel !== seen) { seen = S.sel; draw(); } }, dispose() {} };
}

// Line chart: one axis, thin lines, legend for 2+ series, crosshair tooltip.
function lineChart(title, series, sub) {
  const card = h('div', { class: 'card chart' }, h('h3', {}, title), sub ? h('div', { class: 'faint', style: { fontSize: '11px' } }, sub) : null);
  if (series.length > 1) card.append(h('div', { class: 'legend' }, series.map((s) => h('span', {}, h('span', { class: 'dot', style: { background: seriesColor('ws:' + s.label) } }), s.label))));
  for (const s of series) s.pts.sort((a, b) => a[0] - b[0]); // commit order is not time order
  const W = 360, H = 170, L = 44, R = 12, T = 8, B = 22;
  const all = series.flatMap((s) => s.pts);
  let [x0, x1] = [Math.min(...all.map((p) => p[0])), Math.max(...all.map((p) => p[0]))];
  if (x0 === x1) { x0 -= 3600e3; x1 += 3600e3; }
  let [y0, y1] = [Math.min(...all.map((p) => p[1])), Math.max(...all.map((p) => p[1]))];
  if (y0 > 0 && y0 / Math.max(1e-9, y1) < 0.6) y0 = 0;
  if (y0 === y1) { y0 -= Math.abs(y0) * 0.1 || 1; y1 += Math.abs(y1) * 0.1 || 1; }
  const X = (t) => L + ((t - x0) / (x1 - x0)) * (W - L - R), Y = (v) => T + (1 - (v - y0) / (y1 - y0)) * (H - T - B);
  const ns = 'http://www.w3.org/2000/svg';
  const el = (tag, a) => { const e = document.createElementNS(ns, tag); for (const k in a) e.setAttribute(k, a[k]); return e; };
  const svg = el('svg', { viewBox: `0 0 ${W} ${H}`, width: '100%', role: 'img', 'aria-label': title });
  for (let i = 0; i <= 3; i++) {
    const v = y0 + ((y1 - y0) * i) / 3;
    svg.append(el('line', { x1: L, x2: W - R, y1: Y(v), y2: Y(v), stroke: 'var(--line)', 'stroke-width': 1 }));
    const tx = el('text', { x: L - 6, y: Y(v) + 3, 'text-anchor': 'end' }); tx.textContent = fmtN(v); svg.append(tx);
  }
  for (const t of [x0, (x0 + x1) / 2, x1]) {
    const tx = el('text', { x: X(t), y: H - 6, 'text-anchor': t === x0 ? 'start' : t === x1 ? 'end' : 'middle' });
    tx.textContent = new Date(t).toLocaleDateString([], { month: 'short', day: 'numeric' }) + (x1 - x0 < 3 * 86400e3 ? ' ' + new Date(t).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' }) : '');
    svg.append(tx);
  }
  for (const s of series) {
    const c = seriesColor('ws:' + s.label);
    if (s.pts.length > 1) svg.append(el('polyline', { points: s.pts.map((p) => `${X(p[0])},${Y(p[1])}`).join(' '), fill: 'none', stroke: c, 'stroke-width': 2, 'stroke-linejoin': 'round' }));
    if (s.pts.length <= 40) for (const p of s.pts) svg.append(el('circle', { cx: X(p[0]), cy: Y(p[1]), r: 4, fill: c, stroke: 'var(--panel)', 'stroke-width': 2 }));
  }
  const cross = el('line', { y1: T, y2: H - B, stroke: 'var(--faint)', 'stroke-width': 1, visibility: 'hidden' });
  svg.append(cross);
  const tip = $('tip');
  svg.onmousemove = (e) => {
    const rc = svg.getBoundingClientRect();
    const t = x0 + ((((e.clientX - rc.left) / rc.width) * W - L) / (W - L - R)) * (x1 - x0);
    cross.setAttribute('x1', X(t)); cross.setAttribute('x2', X(t)); cross.setAttribute('visibility', 'visible');
    const rows = series.map((s) => {
      const p = s.pts.reduce((best, q) => (q[0] <= t && (!best || q[0] > best[0]) ? q : best), null);
      return p ? h('div', {}, h('span', { class: 'dot', style: { background: seriesColor('ws:' + s.label) } }), ` ${s.label}: `, h('b', {}, fmtN(p[1])), p[2]?.note ? h('span', { class: 'muted' }, ` · ${p[2].note}`) : null, p[2]?.commit ? h('span', { class: 'faint mono' }, ` ${p[2].commit}`) : null) : null;
    });
    fill(tip, h('div', { class: 'muted' }, new Date(t).toLocaleString()), ...rows);
    Object.assign(tip.style, { display: 'block', left: e.clientX + 14 + 'px', top: e.clientY + 14 + 'px' });
  };
  svg.onmouseleave = () => { cross.setAttribute('visibility', 'hidden'); tip.style.display = 'none'; };
  card.append(svg);
  return card;
}

// ---------- panel: node ----------

let panelToken = 0;
async function openNode(key) {
  const tok = ++panelToken;
  const n = S.index[key];
  if (!n) return;
  panel.classList.add('open');
  const chatsEl = h('div', { class: 'clist' }, h('div', { class: 'faint' }, 'Loading chats…'));
  const readme = h('div', { class: 'md' });
  panel.replaceChildren(
    h('div', { class: 'ph' }, h('span', { class: 't' }, n.kind === 'fork' ? `⑂ ${n.ws}` : (n.path || n.name)),
      h('button', { class: 'primary', onclick: () => newChat(key) }, 'New chat'),
      h('button', { class: 'ghost', onclick: closePanel, title: 'Close (Esc)' }, '✕')),
    h('div', { class: 'pb' },
      n.kind === 'fork' ? h('div', { class: 'muted', style: { fontSize: '12px' } }, `Fork of ${n.path || '.'} · ${n.status}`) : null,
      h('div', { class: 'stats' },
        h('div', {}, h('b', {}, fmtN(n.loc)), h('span', {}, 'lines')), h('div', {}, h('b', {}, n.files), h('span', {}, 'files')),
        h('div', {}, h('b', {}, n.chats), h('span', {}, `chats · ${n.chats7d} wk`)), h('div', {}, h('b', { style: { fontSize: '13px' } }, ago(n.last)), h('span', {}, 'last touch'))),
      h('div', { class: 'crow', style: { marginBottom: '12px' } },
        h('button', { onclick: () => newFork(key) }, '⑂ Fork'),
        h('button', { onclick: () => { S.diff = null; setView('changes'); } }, 'Changes'),
        h('button', { onclick: () => setView('metrics') }, 'Metrics'),
        h('button', { onclick: () => newNodePrompt(key) }, '+ Child node'),
        n.children?.length ? h('button', { onclick: () => drill(key) }, 'Zoom in') : null),
      h('h4', { style: { margin: '6px 0' } }, 'Chats'), chatsEl,
      h('h4', { style: { margin: '16px 0 6px' } }, 'README'), readme));
  api(`/api/file?key=${encodeURIComponent(key)}&name=README.md`).then((r) => { if (tok === panelToken) readme.innerHTML = md(r.text); }).catch(() => { readme.append(h('span', { class: 'faint' }, 'No README.md — every node with files should have one.')); });
  // Chats from every reachable machine, merged by session id and nested by fork parent.
  const lists = await Promise.all(S.machines.filter((m) => m.ok).map((m) => api(`/api/chats?key=${encodeURIComponent(key)}`, { machine: m.name }).catch(() => [])));
  if (tok !== panelToken) return;
  const byId = {};
  for (const c of lists.flat().filter(Boolean)) byId[c.session] = { ...byId[c.session], ...c };
  const chats = Object.values(byId).sort((a, b) => (b.updated || b.created) - (a.updated || a.created));
  if (!chats.length) { chatsEl.replaceChildren(h('div', { class: 'faint' }, 'No chats here yet. Press n.')); return; }
  const kids = {};
  for (const c of chats) if (c.parent && byId[c.parent]) (kids[c.parent] ||= []).push(c);
  const row = (c, depth) => [h('div', { class: 'c', style: { paddingLeft: 8 + depth * 16 + 'px' }, onclick: () => openChat(c) },
    depth ? h('span', { class: 'faint' }, '⑂') : null,
    c.live ? h('span', { class: 'dot live-dot', style: { background: seriesColor('m:' + c.machine) } }) : null,
    h('span', { class: 'ti' }, c.title || c.session),
    h('span', { class: 'chip' }, c.machine), h('span', { class: 'faint', style: { fontSize: '11px' } }, ago(c.updated || c.created))),
  ...(kids[c.session] || []).map((k) => row(k, depth + 1))];
  chatsEl.replaceChildren(...chats.filter((c) => !c.parent || !byId[c.parent]).flatMap((c) => row(c, 0)));
}

function closePanel() { panel.classList.remove('open'); panelToken++; closeStream?.(); }

function newNodePrompt(key) {
  const name = prompt('New child node name (folder):');
  if (!name) return;
  const desc = prompt('One line: what is it?') || '';
  api('/api/node', { method: 'POST', body: { key, name, description: desc } }).then(async (r) => { toast(`Created ${r.key}`); await refresh(); select(r.key); }).catch((e) => toast(e.message, true));
}

async function newFork(key) {
  const leaf = prompt('Fork name (lowercase, dashes):');
  if (!leaf) return;
  const kind = confirm('Is this a VARIANT (alternative to siblings; pick one later)?\nOK = variant, Cancel = feature (all merge up)') ? 'variant' : 'feature';
  const note = prompt('What is this fork for? (optional)') || '';
  try {
    const f = await api('/api/forks', { method: 'POST', body: { key, leaf, kind, note } });
    toast(`Forked ${f.name}`); await refresh(); if (S.view === 'forks') setView('forks');
  } catch (e) { toast(e.message, true); }
}

// ---------- panel: chat ----------

let closeStream = null;
function rosterPills(get, set) {
  const wrap = h('span', { class: 'roster', role: 'radiogroup', 'aria-label': 'Model roster position' });
  const draw = () => wrap.replaceChildren(...S.cfg.roster.map((r, i) => h('button', { class: get() === i + 1 ? 'on' : '', title: `${r.provider}/${r.model}`, onclick: (e) => { e.preventDefault(); set(i + 1); draw(); } }, `${i + 1} ${r.name}`)));
  draw();
  return wrap;
}

function attachments() {
  const files = [];
  const thumbs = h('div', { class: 'thumbs' });
  const draw = () => thumbs.replaceChildren(...files.map((f, i) => h('div', {}, f.uri.startsWith('data:image') ? h('img', { src: f.uri, alt: f.name }) : h('span', { class: 'chip' }, f.name), h('button', { onclick: () => { files.splice(i, 1); draw(); } }, '×'))));
  const add = async (list) => { for (const f of list) files.push({ uri: await fileToDataURI(f), name: f.name || 'pasted.png' }); draw(); };
  const input = h('input', { type: 'file', multiple: true, accept: 'image/*,.pdf,.txt,.md', style: { display: 'none' }, onchange: (e) => add(e.target.files) });
  const btn = h('button', { class: 'ghost', title: 'Attach images (or paste / drop)', onclick: (e) => { e.preventDefault(); input.click(); } }, '📎');
  const hook = (ta) => {
    ta.addEventListener('paste', (e) => { const imgs = [...e.clipboardData.files]; if (imgs.length) { e.preventDefault(); add(imgs); } });
    ta.addEventListener('drop', (e) => { if (e.dataTransfer.files.length) { e.preventDefault(); add(e.dataTransfer.files); } });
  };
  return { files, thumbs, input, btn, hook, clear: () => { files.length = 0; draw(); } };
}

async function openChat(c) {
  closeStream?.();
  const tok = ++panelToken;
  const machine = c.machine;
  const mp = base(machine);
  panel.classList.add('open');
  const msgsEl = h('div', { class: 'msgs' });
  const asksEl = h('div');
  const status = h('span', { class: 'muted', style: { fontSize: '12px' } });
  let pos = 0;
  const ta = h('textarea', { placeholder: 'Message… (Enter to send, Shift+Enter for newline)', rows: 2 });
  const att = attachments(); att.hook(ta);
  const sendBtn = h('button', { class: 'primary' }, 'Send');
  const stopBtn = h('button', { style: { display: 'none' }, onclick: () => api(`/oc/session/${c.session}/interrupt`, { method: 'POST', body: {}, machine }).catch((e) => toast(e.message, true)) }, 'Stop');
  let liveSession = true, msgs = [];
  panel.replaceChildren(
    h('div', { class: 'ph' }, h('button', { class: 'ghost', onclick: () => openNode(S.sel), title: 'Back to node' }, '←'),
      h('span', { class: 't', title: c.session }, c.title || c.session), h('span', { class: 'chip' }, machine),
      h('button', { class: 'ghost', onclick: closePanel }, '✕')),
    msgsEl, asksEl,
    h('div', { class: 'composer' }, att.thumbs, ta, att.input,
      h('div', { class: 'crow' }, rosterPills(() => pos, (p) => { pos = p; }), att.btn, status, h('span', { style: { flex: 1 } }), stopBtn, sendBtn)));
  const send = async () => {
    const text = ta.value.trim();
    if (!text && !att.files.length) return;
    sendBtn.disabled = true;
    try {
      await api('/api/chat/prompt', { method: 'POST', body: { session: c.session, text, files: att.files, pos }, machine });
      ta.value = ''; att.clear(); pos = 0; schedule();
    } catch (e) { toast(e.message, true); }
    sendBtn.disabled = false;
  };
  sendBtn.onclick = send;
  ta.onkeydown = (e) => { if (e.key === 'Enter' && !e.shiftKey) { e.preventDefault(); send(); } };

  const render = () => {
    const atBottom = msgsEl.scrollHeight - msgsEl.scrollTop - msgsEl.clientHeight < 60;
    msgsEl.replaceChildren(...msgs.map(renderMsg).filter(Boolean));
    if (!msgs.length) msgsEl.append(h('div', { class: 'empty' }, 'Waiting for the first message…'));
    if (atBottom) msgsEl.scrollTop = msgsEl.scrollHeight;
  };
  const load = async () => {
    try {
      const r = await api(`/oc/session/${c.session}/message?limit=200`, { machine });
      msgs = (r.data || []).slice().sort((a, b) => a.time.created - b.time.created);
    } catch {
      // OpenCode no longer has it (or the machine is offline): show the exported log, read-only.
      liveSession = false;
      if (c.file) msgs = (await api(`/api/chat/log?key=${encodeURIComponent(S.sel)}&file=${encodeURIComponent(c.file)}`)).filter((m) => m.kind !== 'header').map((m) => ({ ...m, time: { created: m.time }, content: m.type === 'assistant' ? [{ type: 'text', text: m.text }] : undefined, model: m.model ? { providerID: m.model.split('/')[0], id: m.model.split('/').slice(1).join('/') } : null }));
      status.textContent = 'read-only (exported log)';
    }
    if (tok !== panelToken) return;
    if (liveSession) loadAsks(c.session, machine, asksEl, schedule);
    const running = S.live.some((l) => l.session === c.session);
    stopBtn.style.display = running ? '' : 'none';
    if (liveSession) status.textContent = running ? 'working…' : '';
    render();
  };
  let timer = null;
  const schedule = () => { clearTimeout(timer); timer = setTimeout(load, 250); };
  await load();
  msgsEl.scrollTop = msgsEl.scrollHeight;
  if (liveSession) {
    const es = new EventSource(`${mp}/oc/event`);
    es.onmessage = (ev) => {
      try {
        const d = JSON.parse(ev.data);
        if (d.data?.sessionID !== c.session) return;
        if (d.type?.startsWith('session.execution.')) refresh().then(schedule);
        else schedule();
      } catch {}
    };
    closeStream = () => { es.close(); clearTimeout(timer); closeStream = null; };
  }
  // Highlight any text in a message to fork the conversation from that point.
  msgsEl.addEventListener('mouseup', () => setTimeout(() => {
    const sel = getSelection();
    const text = sel?.toString().trim();
    if (!text || !liveSession) return;
    const anchor = sel.anchorNode?.parentElement?.closest('[data-mid]');
    if (!anchor) return;
    forkPopover(sel.getRangeAt(0).getBoundingClientRect(), { session: c.session, message: anchor.dataset.mid, quote: text, machine });
  }, 10));
}

// Questions (OpenCode forms) and permission requests the agent is blocked on.
async function loadAsks(session, machine, el, after) {
  const [forms, perms] = await Promise.all([
    api(`/oc/session/${session}/form`, { machine }).then((r) => r.data || []).catch(() => []),
    api(`/oc/session/${session}/permission`, { machine }).then((r) => r.data || []).catch(() => []),
  ]);
  const cards = [];
  for (const f of forms) {
    const answer = {};
    const submit = async () => {
      try { await api(`/oc/session/${session}/form/${f.id}/reply`, { method: 'POST', machine, body: { answer } }); after(); }
      catch (e) { toast(e.message, true); }
    };
    const fields = f.fields || [];
    cards.push(h('div', { class: 'ask' }, h('b', {}, '❓ ', f.title || 'The agent is asking'),
      fields.map((fd) => {
        const custom = fd.custom || !(fd.options || []).length ? h('input', { placeholder: 'Your answer…', style: { width: '100%', marginTop: '6px' },
          onkeydown: (e) => { if (e.key === 'Enter') { answer[fd.key] = e.target.value; if (fields.length === 1) submit(); } },
          oninput: (e) => { answer[fd.key] = e.target.value; } }) : null;
        return h('div', { style: { marginTop: '8px' } }, h('div', {}, fd.title || ''), fd.description ? h('div', { class: 'muted', style: { fontSize: '12px' } }, fd.description) : null,
          (fd.options || []).map((o) => h('button', { class: 'opt', title: o.description || '', onclick: () => { answer[fd.key] = o.value; if (fields.length === 1) submit(); else toast(`${fd.title}: ${o.label}`); } },
            h('div', {}, o.label), o.description ? h('div', { class: 'faint', style: { fontSize: '11px' } }, o.description) : null)),
          custom);
      }),
      fields.length > 1 || fields.some((fd) => fd.custom) ? h('div', { class: 'crow', style: { marginTop: '8px' } }, h('button', { class: 'primary', onclick: submit }, 'Answer')) : null));
  }
  for (const p of perms) {
    const reply = (decision) => api(`/oc/session/${session}/permission/${p.id}/reply`, { method: 'POST', machine, body: { decision } }).then(after).catch((e) => toast(e.message, true));
    cards.push(h('div', { class: 'ask' }, h('b', {}, '🔐 Allow ', p.action, '?'),
      p.message ? h('div', { class: 'muted' }, p.message) : null,
      h('pre', { class: 'mono', style: { whiteSpace: 'pre-wrap', margin: '6px 0' } }, (p.resources || []).join('\n')),
      h('div', { class: 'crow' }, h('button', { class: 'primary', onclick: () => reply('once') }, 'Allow once'), h('button', { onclick: () => reply('always') }, 'Always'), h('button', { onclick: () => reply('reject') }, 'Reject'))));
  }
  el.replaceChildren(...cards);
}

function renderMsg(m) {
  const t = m.time?.created;
  if (m.type === 'user') {
    return h('div', { class: 'm user', 'data-mid': m.id },
      h('div', { class: 'meta' }, h('span', {}, 'you'), h('span', {}, t ? new Date(t).toLocaleString() : '')),
      h('div', { class: 'body' }, m.text || '', (m.files || []).map((f) => f.data && f.mime?.startsWith('image/') ? h('img', { src: `data:${f.mime};base64,${f.data}`, alt: f.name || 'image' }) : h('span', { class: 'chip' }, f.name || 'file'))));
  }
  if (m.type === 'assistant') {
    const model = m.model ? `${m.model.providerID}/${m.model.id}` : '';
    return h('div', { class: 'm assistant', 'data-mid': m.id },
      h('div', { class: 'meta' }, h('span', { class: 'mono' }, model), h('span', {}, t ? new Date(t).toLocaleString() : ''), m.cost ? h('span', {}, `$${m.cost.toFixed(4)}`) : null),
      (m.content || []).map((c) => {
        if (c.type === 'text') return h('div', { class: 'md', html: md(c.text) });
        if (c.type === 'reasoning') return h('details', {}, h('summary', {}, 'thinking'), h('pre', {}, c.text));
        if (c.type === 'tool') {
          const st = c.state || {};
          return h('details', {}, h('summary', {}, `⚙ ${c.name} · ${st.status || ''}`),
            h('pre', {}, JSON.stringify(st.input ?? st, null, 1)?.slice(0, 4000), st.output ? '\n─\n' + String(typeof st.output === 'string' ? st.output : JSON.stringify(st.output)).slice(0, 4000) : ''));
        }
        return null;
      }),
      m.tools ? h('div', { class: 'faint', style: { fontSize: '12px' } }, '⚙ ' + m.tools.join(', ')) : null);
  }
  if (m.type === 'location-switched') return h('div', { class: 'm note' }, `— moved to ${m.location?.directory?.split('/.exo/wt/')[1] ? 'fork ' + m.location.directory.split('/.exo/wt/')[1] : m.location?.directory} —`);
  return null;
}

let popEl = null;
function forkPopover(rect, ctx) {
  popEl?.remove();
  let pos = 0, isolate = false, kind = 'variant';
  const ta = h('textarea', { rows: 3, placeholder: 'Fork from here… (Enter to send)', style: { width: '100%' } });
  const att = attachments(); att.hook(ta);
  const name = h('input', { placeholder: 'fork name (optional)', style: { flex: 1, minWidth: 0 } });
  const kindSel = h('select', { onchange: () => { kind = kindSel.value; } }, h('option', { value: 'variant' }, 'variant'), h('option', { value: 'feature' }, 'feature'));
  const isoRow = h('div', { class: 'crow', style: { display: 'none' } }, name, kindSel);
  const go = async () => {
    if (!ta.value.trim()) return;
    popEl.style.opacity = 0.6;
    try {
      const r = await api('/api/chat/fork', { method: 'POST', machine: ctx.machine, body: { session: ctx.session, message: ctx.message, quote: ctx.quote, text: ta.value.trim(), files: att.files, pos, isolate, kind, name: name.value.trim() } });
      popEl.remove(); popEl = null;
      toast(r.fork ? `Forked chat + code into ${r.fork.name}` : 'Forked chat');
      await refresh();
      openChat({ session: r.session.id, title: r.session.title, machine: ctx.machine });
    } catch (e) { toast(e.message, true); popEl.style.opacity = 1; }
  };
  ta.onkeydown = (e) => { if (e.key === 'Enter' && !e.shiftKey) { e.preventDefault(); go(); } if (e.key === 'Escape') { popEl.remove(); popEl = null; } };
  popEl = h('div', { class: 'forkpop card' },
    h('blockquote', {}, ctx.quote), att.thumbs, ta, att.input,
    h('div', { class: 'crow' }, rosterPills(() => pos, (p) => { pos = p; }), att.btn),
    h('label', { class: 'toggle', title: 'Also give the fork its own git branch + worktree so agents never collide' },
      h('input', { type: 'checkbox', onchange: (e) => { isolate = e.target.checked; isoRow.style.display = isolate ? '' : 'none'; } }), 'Isolate code (git worktree)'),
    isoRow,
    h('div', { class: 'crow' }, h('span', { style: { flex: 1 } }), h('button', { class: 'ghost', onclick: () => { popEl.remove(); popEl = null; } }, 'Cancel'), h('button', { class: 'primary', onclick: go }, '⑂ Fork')));
  document.body.append(popEl);
  const top = Math.min(innerHeight - popEl.offsetHeight - 10, rect.bottom + 8);
  Object.assign(popEl.style, { top: Math.max(10, top) + 'px', left: Math.max(10, Math.min(innerWidth - 350, rect.left)) + 'px' });
  ta.focus();
}
document.addEventListener('mousedown', (e) => { if (popEl && !popEl.contains(e.target)) { popEl.remove(); popEl = null; } });

// ---------- modals ----------

function modal(content) {
  const bg = h('div', { class: 'modal-bg', onclick: (e) => { if (e.target === bg) bg.remove(); } }, content);
  document.body.append(bg);
  const close = () => bg.remove();
  bg.addEventListener('keydown', (e) => { if (e.key === 'Escape') { e.stopPropagation(); close(); } });
  return close;
}

function pref(k, def) { try { const v = localStorage.getItem('exo.' + k); return v == null ? def : JSON.parse(v); } catch { return def; } }
function setPref(k, v) { try { localStorage.setItem('exo.' + k, JSON.stringify(v)); } catch {} }

async function newChat(key = S.sel) {
  let pos = 0, ephemeral = pref('ephemeral', false), autosort = pref('autosort', false);
  let machine = S.cfg.machine;
  const nodeLbl = h('b', { class: 'mono' }, key);
  const ta = h('textarea', { placeholder: 'What do you want to think about or build?' });
  const att = attachments(); att.hook(ta);
  const ideas = h('div', { class: 'ideas' });
  const msel = S.machines.length > 1 ? h('select', { title: 'Run on machine', onchange: (e) => { machine = e.target.value; } }, S.machines.filter((m) => m.ok).map((m) => h('option', { value: m.name, selected: m.name === machine }, `on ${m.name}`))) : null;
  const sendBtn = h('button', { class: 'primary' }, 'Start');
  const card = h('div', { class: 'modal card' },
    h('div', { class: 'crow' }, h('span', {}, 'New chat in'), nodeLbl, h('button', { class: 'ghost', onclick: () => switcher((k) => { key = k; nodeLbl.textContent = k; }) }, 'change')),
    ta, att.thumbs, att.input,
    h('div', { class: 'crow' }, rosterPills(() => pos, (p) => { pos = p; }), att.btn,
      h('label', { class: 'toggle', title: 'Not saved into the tree' }, h('input', { type: 'checkbox', checked: ephemeral, onchange: (e) => { ephemeral = e.target.checked; setPref('ephemeral', ephemeral); } }), 'Ephemeral'),
      h('label', { class: 'toggle', title: 'Cheapest model files it under the best node at or below this one' }, h('input', { type: 'checkbox', checked: autosort, onchange: (e) => { autosort = e.target.checked; setPref('autosort', autosort); } }), 'Autosort'),
      msel, h('span', { style: { flex: 1 } }), sendBtn),
    ideas);
  const close = modal(card);
  ta.focus();
  api('/api/ideas?key=' + encodeURIComponent(key)).then((list) => {
    if (list?.length) ideas.replaceChildren(h('div', { class: 'faint', style: { fontSize: '12px', marginTop: '4px' } }, 'Ideas (from IDEAS.md)'), ...list.map((i) => h('button', { onclick: () => { ta.value = i; ta.focus(); } }, i)));
  }).catch(() => {});
  const go = async () => {
    const text = ta.value.trim();
    if (!text) return;
    sendBtn.disabled = true;
    try {
      if (autosort) {
        sendBtn.textContent = 'Sorting…';
        const r = await api('/api/classify', { method: 'POST', body: { key, text } });
        if (r.key !== key) toast(`Filed under ${r.key} — ${r.reason}`);
        key = r.key;
      }
      sendBtn.textContent = 'Starting…';
      const s = await api('/api/chat', { method: 'POST', machine, body: { key, pos, text, files: att.files, ephemeral } });
      close();
      S.sel = key; renderChrome();
      openChat({ session: s.id, title: s.title || text.slice(0, 60), machine });
      setTimeout(() => refresh(), 800);
    } catch (e) { toast(e.message, true); sendBtn.disabled = false; sendBtn.textContent = 'Start'; }
  };
  sendBtn.onclick = go;
  ta.onkeydown = (e) => { if (e.key === 'Enter' && !e.shiftKey) { e.preventDefault(); go(); } };
}

function switcher(onPick) {
  const input = h('input', { placeholder: 'Jump to node…', 'aria-label': 'Search nodes' });
  const opts = h('div', { class: 'opts' });
  let hits = [], i = 0;
  const all = Object.values(S.index).filter((n) => !n.self);
  const score = (n, q) => {
    const s = n.key.toLowerCase(); let j = 0, gaps = 0;
    for (const ch of q) { const k = s.indexOf(ch, j); if (k < 0) return -1; gaps += k - j; j = k + 1; }
    return 1000 - gaps * 3 - s.length - (n.inactive ? 500 : 0);
  };
  const draw = () => {
    const q = input.value.toLowerCase().trim();
    hits = all.map((n) => [n, q ? score(n, q) : 0]).filter(([, s]) => s >= 0)
      .sort((a, b) => b[1] - a[1] || (b[0].last || 0) - (a[0].last || 0)).slice(0, 40).map(([n]) => n);
    i = Math.min(i, Math.max(0, hits.length - 1));
    opts.replaceChildren(...hits.map((n, k) => h('div', { class: 'o' + (k === i ? ' on' : ''), onclick: () => pick(n) },
      h('span', { class: 'mono' }, n.key), h('span', { class: 'muted', style: { flex: 1, overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' } }, n.readme || ''), h('span', { class: 'faint', style: { fontSize: '11px' } }, ago(n.last)))));
  };
  const close = modal(h('div', { class: 'modal card sw' }, input, opts));
  const pick = (n) => { close(); onPick ? onPick(n.key) : select(n.key); };
  input.oninput = () => { i = 0; draw(); };
  input.onkeydown = (e) => {
    if (e.key === 'ArrowDown') { i = Math.min(hits.length - 1, i + 1); draw(); e.preventDefault(); }
    if (e.key === 'ArrowUp') { i = Math.max(0, i - 1); draw(); e.preventDefault(); }
    if (e.key === 'Enter' && hits[i]) pick(hits[i]);
  };
  draw(); input.focus();
}

// ---------- keys & boot ----------

document.addEventListener('keydown', (e) => {
  const typing = /INPUT|TEXTAREA|SELECT/.test(document.activeElement?.tagName) || document.querySelector('.modal-bg');
  if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'k') { e.preventDefault(); if (!document.querySelector('.modal-bg')) switcher(); return; }
  if (e.key === 'Escape' && !document.querySelector('.modal-bg') && !popEl) { closePanel(); return; }
  if (typing || e.metaKey || e.ctrlKey || e.altKey) return;
  if (e.key === 'n') { e.preventDefault(); newChat(); }
  else if (e.key === '/') { e.preventDefault(); switcher(); }
  else if (/^[1-5]$/.test(e.key)) setView(VIEWS[+e.key - 1][0]);
});
$('newchat').onclick = () => newChat();

(async function boot() {
  try {
    S.cfg = await api('/api/config');
    S.machines = await api('/api/machines');
    await Promise.all([loadTree(), loadActivity()]);
    await loadLive();
  } catch (e) {
    viewEl.append(h('div', { class: 'empty' }, `Can't reach exo: ${e.message}`));
    return;
  }
  let v = 'front';
  try { v = localStorage.getItem('exo.view') || 'front'; } catch {}
  setView(VIEWS.some(([id]) => id === v) ? v : 'front');
  setInterval(async () => { if (await loadLive().catch(() => false)) { renderChrome(); current?.update(); } }, 3000);
  setInterval(() => refresh(false), 15000);
  setInterval(() => refresh(true), 60000);
})();
