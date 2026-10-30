// The Time Front: the hierarchy as a terraced city. Each level of folders is
// a plinth stacked on its parent; leaves are towers whose height is recency,
// so the glass "now" plane overhead is touched only by what is being worked
// on right now. Agents running anywhere fire beams through the plane, colored
// by machine. Scrub time to watch the front move and the city grow.

import * as THREE from 'three';
import { OrbitControls } from 'three/addons/controls/OrbitControls.js';
import { CSS2DRenderer, CSS2DObject } from 'three/addons/renderers/CSS2DRenderer.js';
import { EffectComposer } from 'three/addons/postprocessing/EffectComposer.js';
import { RenderPass } from 'three/addons/postprocessing/RenderPass.js';
import { UnrealBloomPass } from 'three/addons/postprocessing/UnrealBloomPass.js';
import { OutputPass } from 'three/addons/postprocessing/OutputPass.js';
import { S, h, fill, css, lastAt, firstAt, squarify, layoutKids, weight, seriesColor, statusColor, ago, fmtN } from './lib.js';

const W = 100, PL = 1.1, TAUS = [['1h', 3600e3], ['6h', 6 * 3600e3], ['1d', 86400e3], ['1w', 7 * 86400e3], ['1mo', 30 * 86400e3]];

export function mountFront(el, hooks) {
  const wrap = h('div', { id: 'front' });
  el.append(wrap);
  const levels = () => S.cfg?.levels || 4;
  const NOWY = () => PL * levels() + 30;

  const renderer = new THREE.WebGLRenderer({ antialias: true });
  renderer.setPixelRatio(Math.min(2, devicePixelRatio));
  renderer.shadowMap.enabled = true;
  renderer.shadowMap.type = THREE.PCFSoftShadowMap;
  renderer.toneMapping = THREE.ACESFilmicToneMapping;
  wrap.append(renderer.domElement);
  const labels = new CSS2DRenderer();
  Object.assign(labels.domElement.style, { position: 'absolute', inset: '0', pointerEvents: 'none' });
  wrap.append(labels.domElement);

  const bg = new THREE.Color(css('--bg'));
  const dark = bg.getHSL({}).l < 0.5;
  const scene = new THREE.Scene();
  scene.background = bg;
  scene.fog = new THREE.Fog(bg, 160, 340);
  const camera = new THREE.PerspectiveCamera(38, 1, 0.5, 1000);
  camera.position.set(96, 58, 118);
  const controls = new OrbitControls(camera, renderer.domElement);
  controls.target.set(0, 14, 0);
  controls.enableDamping = true;
  controls.maxPolarAngle = Math.PI * 0.47;
  controls.minDistance = 25; controls.maxDistance = 320;

  scene.add(new THREE.HemisphereLight(dark ? 0x8899bb : 0xffffff, dark ? 0x0b0d10 : 0xb8b4aa, dark ? 1.1 : 1.6));
  const sun = new THREE.DirectionalLight(0xffffff, dark ? 1.4 : 1.8);
  sun.position.set(-60, 120, 40);
  sun.castShadow = true;
  sun.shadow.mapSize.set(2048, 2048);
  Object.assign(sun.shadow.camera, { left: -80, right: 80, top: 80, bottom: -80, far: 400 });
  scene.add(sun);

  const ground = new THREE.Mesh(new THREE.PlaneGeometry(900, 900), new THREE.MeshStandardMaterial({ color: bg.clone().offsetHSL(0, 0, dark ? 0.015 : -0.03), roughness: 1 }));
  ground.rotation.x = -Math.PI / 2; ground.receiveShadow = true;
  scene.add(ground);

  // The "now" plane: faint glass grid at the height a just-touched tower reaches.
  const nowGroup = new THREE.Group();
  const grid = new THREE.GridHelper(W * 1.15, 23, css('--accent'), css('--accent'));
  grid.material.transparent = true; grid.material.opacity = dark ? 0.14 : 0.22;
  const glass = new THREE.Mesh(new THREE.PlaneGeometry(W * 1.15, W * 1.15), new THREE.MeshBasicMaterial({ color: css('--accent'), transparent: true, opacity: 0.025, side: THREE.DoubleSide, depthWrite: false }));
  glass.rotation.x = -Math.PI / 2;
  nowGroup.add(grid, glass);
  const nowLabel = new CSS2DObject(h('div', { class: 'flabel top' }, 'now'));
  nowLabel.position.set(-W * 0.58, 0, -W * 0.58);
  nowGroup.add(nowLabel);
  scene.add(nowGroup);

  const composer = new EffectComposer(renderer);
  composer.addPass(new RenderPass(scene, camera));
  const bloom = new UnrealBloomPass(new THREE.Vector2(256, 256), dark ? 0.7 : 0.35, 0.5, 0.82);
  composer.addPass(bloom);
  composer.addPass(new OutputPass());

  const box = new THREE.BoxGeometry(1, 1, 1).translate(0, 0.5, 0);
  const beamGeo = new THREE.CylinderGeometry(0.45, 0.45, 1, 12, 1, true).translate(0, 0.5, 0);
  const ringGeo = new THREE.RingGeometry(0.8, 1, 48);
  const city = new THREE.Group();
  scene.add(city);
  let items = new Map(); // key -> item
  let pickables = [];
  let sig = '';

  // --- overlay UI ---
  const tip = document.getElementById('tip');
  const legend = h('div', { class: 'legend3d card' });
  const range = h('input', { type: 'range', min: 0, max: 1000, value: 1000, 'aria-label': 'Scrub time' });
  const when = h('span', { class: 'mono', style: { minWidth: '150px' } }, 'now');
  const playBtn = h('button', { title: 'Replay history' }, '▶');
  const liveBtn = h('button', { class: 'primary', title: 'Follow now' }, 'Live');
  const tauSel = h('select', { title: 'How fast towers sink: recency half-life' }, TAUS.map(([l, v]) => h('option', { value: v, selected: v === S.tau }, `τ ${l}`)));
  const scrub = h('div', { class: 'scrub card' }, playBtn, liveBtn, range, when, tauSel);
  wrap.append(legend, scrub);
  let follow = true, T = Date.now(), tmin = Date.now() - 7 * 86400e3, playing = null;
  const setT = (t, fromRange) => {
    T = t;
    if (!fromRange) range.value = Math.round(((T - tmin) / Math.max(1, Date.now() - tmin)) * 1000);
    when.textContent = follow ? 'now' : new Date(T).toLocaleString([], { month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit' });
    liveBtn.className = follow ? 'primary' : '';
    retarget();
  };
  range.oninput = () => { follow = false; playing = null; setT(tmin + (range.value / 1000) * (Date.now() - tmin), true); };
  liveBtn.onclick = () => { follow = true; playing = null; setT(Date.now()); };
  playBtn.onclick = () => { follow = false; playing = { start: performance.now(), from: tmin }; };
  tauSel.onchange = () => { S.tau = +tauSel.value; retarget(); };

  function renderLegend() {
    const machines = S.machines.map((m) => h('div', {}, h('span', { class: 'dot', style: { background: seriesColor('m:' + m.name) } }), m.name, m.ok ? '' : h('span', { class: 'faint' }, ' (offline)')));
    legend.replaceChildren(
      h('div', {}, h('b', { style: { color: 'var(--text)' } }, 'Time front')),
      h('div', {}, 'Tower height = how recently touched'),
      h('div', {}, 'Touching the grid = active now'),
      h('div', {}, h('span', { class: 'dot', style: { background: statusColor('open'), borderRadius: '2px' } }), 'Forks (wireframe, by status)'),
      h('div', { class: 'faint' }, 'Beams = agents working, by machine:'),
      ...machines,
    );
  }

  // --- build geometry from the tree ---
  function drawRoot() { return S.index[S.root] || S.tree; }

  function build() {
    for (const it of items.values()) { it.label?.removeFromParent(); it.tag?.removeFromParent(); }
    city.clear();
    items = new Map(); pickables = [];
    const root = drawRoot();
    if (!root) return;
    const lay = (n, rect, depth, drawKey) => {
      const kids = depth < levels() && !n.self ? layoutKids(n) : [];
      if (depth > 0) addItem(n, rect, depth, kids.length > 0, drawKey);
      if (!kids.length) return;
      const pad = Math.min(rect.w, rect.h) * 0.05 + (depth === 0 ? 0 : 0.35);
      const rects = squarify(kids.map((c) => ({ w: c._w || weight(c), node: c })), rect.x + pad, rect.y + pad + (depth ? 0.6 : 0), rect.w - 2 * pad, rect.h - 2 * pad - (depth ? 0.6 : 0));
      for (const r of rects) lay(r.node, r, depth + 1, r.node.self ? r.node.key + '#main' : r.node.key);
    };
    lay(root, { x: -W / 2, y: -W / 2, w: W, h: W }, 0, root.key);
    nowGroup.position.y = NOWY();
    retarget(true);
    renderLegend();
  }

  function addItem(n, r, depth, isPlinth, drawKey) {
    const gap = Math.min(0.5, Math.min(r.w, r.h) * 0.08);
    const it = { key: n.key, drawKey, node: n, depth, plinth: isPlinth, cur: 0.001, target: 0.001, r: 0, vis: 1, curVis: 0 };
    const fork = n.kind === 'fork';
    const mat = new THREE.MeshStandardMaterial({ roughness: 0.62, metalness: 0.08, transparent: fork, opacity: fork ? 0.82 : 1 });
    const mesh = new THREE.Mesh(box, mat);
    mesh.castShadow = true; mesh.receiveShadow = true;
    mesh.userData.item = it;
    if (isPlinth) {
      mesh.position.set(r.x + r.w / 2, (depth - 1) * PL, r.y + r.h / 2);
      mesh.scale.set(Math.max(0.1, r.w - gap), PL, Math.max(0.1, r.h - gap));
      it.baseY = (depth - 1) * PL;
    } else {
      // Slender square towers read as a skyline; area stays on the plinths.
      const side = Math.max(0.7, Math.min(6, Math.min(r.w, r.h) * 0.42));
      mesh.position.set(r.x + r.w / 2, (depth - 1) * PL, r.y + r.h / 2);
      mesh.scale.set(side, 0.001, side);
      it.baseY = (depth - 1) * PL;
      it.footprint = side;
      // A leaf still gets a low pad so its area is visible under the tower.
      const pad = new THREE.Mesh(box, new THREE.MeshStandardMaterial({ color: css('--raise'), roughness: 0.9 }));
      pad.position.set(r.x + r.w / 2, (depth - 1) * PL, r.y + r.h / 2);
      pad.scale.set(Math.max(0.1, r.w - gap), 0.25, Math.max(0.1, r.h - gap));
      pad.receiveShadow = true;
      city.add(pad);
    }
    if (fork) {
      const edges = new THREE.LineSegments(new THREE.EdgesGeometry(box), new THREE.LineBasicMaterial({ color: statusColor(n.status), transparent: true, opacity: 0.9 }));
      mesh.add(edges);
    }
    it.mesh = mesh;
    city.add(mesh);
    pickables.push(mesh);
    if (depth === 1) {
      it.label = new CSS2DObject(h('div', { class: 'flabel top' }, n.name));
      it.label.position.set(r.x + 1.2, depth * PL + 0.3, r.y + 1.2);
      it.label.center.set(0, 1);
      city.add(it.label);
    }
    items.set(drawKey, it);
  }

  // Map a (possibly deep) live node key to the drawn item that contains it.
  function drawnFor(key) {
    for (let k = key; k; k = S.parent[k]) {
      if (items.has(k + '#main')) return items.get(k + '#main');
      if (items.has(k)) return items.get(k);
    }
    return null;
  }

  const beams = new Map(); // session -> {beam, ring, color, it}
  function retarget(force) {
    const now = Date.now();
    const recent = [];
    for (const it of items.values()) {
      const last = lastAt(it.key, T, follow);
      const first = firstAt(it.key);
      it.vis = first && first > T ? 0 : 1;
      it.r = last ? Math.exp(-Math.max(0, T - last) / S.tau) : 0;
      it.last = last;
      if (!it.plinth) {
        const top = NOWY() - it.baseY;
        it.target = Math.max(0.35, top * it.r);
        recent.push(it);
      }
      const n = it.node;
      const c = new THREE.Color();
      if (n.kind === 'fork') c.set(statusColor(n.status));
      else if (it.plinth) c.set(css('--raise')).lerp(new THREE.Color(css('--line')), Math.min(1, it.depth / 4));
      else c.set(dark ? '#2a3240' : '#c9cfd8').lerp(new THREE.Color(css('--accent')), Math.pow(it.r, 0.6));
      it.mesh.material.color = c;
      it.mesh.material.emissive = new THREE.Color(css('--accent')).multiplyScalar(it.plinth ? it.r * 0.12 : Math.pow(it.r, 2) * (dark ? 0.55 : 0.25));
      if (n.inactive) { it.mesh.material.transparent = true; it.mesh.material.opacity = 0.35; }
    }
    // Labels on the most recent towers, and on every live one.
    recent.sort((a, b) => b.r - a.r);
    const liveKeys = new Set(follow ? S.live.map((l) => drawnFor(l.key)?.drawKey).filter(Boolean) : []);
    const show = new Set([...recent.slice(0, 6).filter((i) => i.r > 0.02).map((i) => i.drawKey), ...liveKeys]);
    for (const it of recent) {
      if (show.has(it.drawKey) && !it.tag) {
        it.tag = new CSS2DObject(h('div', { class: 'flabel' }, it.node.self ? it.node.parentName + ' · main' : it.node.name));
        it.tag.center.set(0.5, 1.2);
        it.tag.position.set(0, 1, 0);
        it.mesh.add(it.tag);
      } else if (!show.has(it.drawKey) && it.tag) { it.tag.removeFromParent(); it.tag = null; }
      if (it.tag) {
        const l = S.live.find((l) => drawnFor(l.key)?.drawKey === it.drawKey);
        it.tag.element.classList.toggle('live', !!l);
        it.tag.element.style.color = l ? seriesColor('m:' + l.machine) : '';
      }
    }
    // Beams for agents working now.
    const want = new Set();
    if (follow) for (const l of S.live) {
      const it = drawnFor(l.key);
      if (!it) continue;
      want.add(l.session);
      if (!beams.has(l.session)) {
        const color = new THREE.Color(seriesColor('m:' + l.machine));
        const beam = new THREE.Mesh(beamGeo, new THREE.MeshBasicMaterial({ color, transparent: true, opacity: 0.5, blending: THREE.AdditiveBlending, depthWrite: false }));
        const ring = new THREE.Mesh(ringGeo, new THREE.MeshBasicMaterial({ color, transparent: true, opacity: 0.8, side: THREE.DoubleSide, blending: THREE.AdditiveBlending, depthWrite: false }));
        ring.rotation.x = -Math.PI / 2;
        scene.add(beam, ring);
        beams.set(l.session, { beam, ring, it, color, t0: performance.now() * Math.random() });
      }
      beams.get(l.session).it = it;
    }
    for (const [s, b] of beams) if (!want.has(s)) { scene.remove(b.beam, b.ring); beams.delete(s); }
  }

  // --- interaction ---
  const ray = new THREE.Raycaster(), ptr = new THREE.Vector2();
  let hovered = null, downAt = null;
  const pick = (ev) => {
    const rc = renderer.domElement.getBoundingClientRect();
    ptr.set(((ev.clientX - rc.left) / rc.width) * 2 - 1, -((ev.clientY - rc.top) / rc.height) * 2 + 1);
    ray.setFromCamera(ptr, camera);
    return ray.intersectObjects(pickables, false)[0]?.object.userData.item || null;
  };
  renderer.domElement.addEventListener('pointermove', (ev) => {
    const it = pick(ev);
    if (hovered && hovered !== it) hovered.mesh.material.emissiveIntensity = 1;
    hovered = it;
    if (!it) { tip.style.display = 'none'; renderer.domElement.style.cursor = ''; return; }
    it.mesh.material.emissiveIntensity = 2.2;
    renderer.domElement.style.cursor = 'pointer';
    const n = it.node;
    const lives = S.live.filter((l) => l.key === n.key || l.key.startsWith(n.key + '/'));
    fill(tip, 
      h('b', {}, n.kind === 'fork' ? `fork ${n.ws}` : it.node.self ? `${n.path || n.name} · main line` : (n.path || n.name)),
      h('div', { class: 'muted' }, n.readme || ''),
      h('div', {}, `last touched ${ago(it.last, T)}`, follow ? '' : ' (at scrub time)'),
      h('div', { class: 'muted' }, `${fmtN(n.loc)} loc · ${n.files} files · ${n.chats} chats (${n.chats7d} this week)`),
      n.kind === 'fork' ? h('div', {}, `status: ${n.status}`) : null,
      lives.map((l) => h('div', {}, h('span', { class: 'dot live-dot', style: { background: seriesColor('m:' + l.machine) } }), ` ${l.machine}: ${l.title || 'working'} · ${l.model}`)),
    );
    Object.assign(tip.style, { display: 'block', left: ev.clientX + 14 + 'px', top: ev.clientY + 14 + 'px' });
  });
  renderer.domElement.addEventListener('pointerleave', () => { tip.style.display = 'none'; });
  renderer.domElement.addEventListener('pointerdown', (ev) => { downAt = [ev.clientX, ev.clientY]; });
  renderer.domElement.addEventListener('pointerup', (ev) => {
    if (!downAt || Math.hypot(ev.clientX - downAt[0], ev.clientY - downAt[1]) > 4) return;
    const it = pick(ev);
    if (it) hooks.select(it.key);
  });
  renderer.domElement.addEventListener('dblclick', (ev) => { const it = pick(ev); if (it && !it.node.self) hooks.drill(it.key); });

  // --- loop ---
  const ro = new ResizeObserver(() => {
    const w = wrap.clientWidth, hh = wrap.clientHeight;
    renderer.setSize(w, hh); labels.setSize(w, hh); composer.setSize(w, hh);
    camera.aspect = w / Math.max(1, hh); camera.updateProjectionMatrix();
  });
  ro.observe(wrap);
  let raf, lastTick = 0, prevT = performance.now();
  const loop = (t) => {
    raf = requestAnimationFrame(loop);
    const ease = 1 - Math.exp(-6 * Math.min(1, (t - prevT) / 1000)); // frame-rate independent
    prevT = t;
    if (playing) {
      const k = Math.min(1, (t - playing.start) / 14000);
      setT(playing.from + (Date.now() - playing.from) * k);
      if (k >= 1) { playing = null; follow = true; setT(Date.now()); }
    } else if (follow && t - lastTick > 1000) { lastTick = t; setT(Date.now()); }
    for (const it of items.values()) {
      it.curVis += (it.vis - it.curVis) * Math.min(1, ease * 1.5);
      it.mesh.visible = it.curVis > 0.02;
      if (it.plinth) { it.mesh.scale.y = PL * it.curVis; continue; }
      it.cur += (it.target * it.curVis - it.cur) * ease;
      it.mesh.scale.y = Math.max(0.001, it.cur);
    }
    const now = performance.now();
    for (const b of beams.values()) {
      const top = b.it.baseY + b.it.mesh.scale.y;
      b.beam.position.set(b.it.mesh.position.x, top, b.it.mesh.position.z);
      b.beam.scale.set(1, 60, 1);
      b.beam.material.opacity = 0.6 + 0.3 * Math.sin((now + b.t0) / 300);
      const k = ((now + b.t0) % 2200) / 2200;
      b.ring.position.set(b.it.mesh.position.x, NOWY() + 0.05, b.it.mesh.position.z);
      const s = 1 + k * Math.max(6, b.it.footprint * 1.5);
      b.ring.scale.set(s, s, s);
      b.ring.material.opacity = 0.9 * (1 - k);
      b.it.mesh.material.emissive.set(b.color).multiplyScalar(0.9 + 0.5 * Math.sin(now / 250));
    }
    controls.update();
    composer.render();
    labels.render(scene, camera);
  };
  raf = requestAnimationFrame(loop);

  return {
    update() {
      const ts = Object.values(S.activity).map((a) => a[0]).filter(Boolean);
      tmin = ts.length ? Math.min(...ts) : Date.now() - 7 * 86400e3;
      const s = JSON.stringify([S.root, S.showInactive, levels(), Object.keys(S.index).length, Object.values(S.index).map((n) => n.loc + n.chats).join()]);
      if (s !== sig) { sig = s; build(); } else retarget();
      if (follow) setT(Date.now());
    },
    dispose() {
      cancelAnimationFrame(raf); ro.disconnect(); controls.dispose(); renderer.dispose(); composer.dispose?.();
      tip.style.display = 'none'; wrap.remove();
    },
  };
}
