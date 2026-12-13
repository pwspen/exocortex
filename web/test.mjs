// Focused component-logic tests without adding a DOM or browser dependency.
// Hooks supply state snapshots; JSX stays as Preact vnodes for inspection.
import assert from "node:assert/strict";
import test from "node:test";
import { build } from "esbuild";

const hooks = `
  let values = [];
  let effects = null;
  export function captureEffects() { effects = []; }
  export function mountEffects() {
    const pending = effects;
    effects = null;
    const cleanup = pending.map(fn => fn()).filter(Boolean);
    return () => cleanup.forEach(fn => fn());
  }
  export function snapshot(next) { values = [...next]; }
  export function useState(initial) {
    return [values.length ? values.shift() : typeof initial === "function" ? initial() : initial, () => {}];
  }
  export const useRef = current => ({ current });
  export const useEffect = fn => effects?.push(fn);
  export const useLayoutEffect = fn => effects?.push(fn);
  export const useCallback = fn => fn;
  export const useMemo = fn => fn();
`;
const { outputFiles } = await build({
  stdin: {
     contents: `export { Composer, canSend, restoreDraft } from "./src/chat/composer";
      export { ChatView, Message, ProposalCard, workflowActions, canMerge, mergeLabel, closeLabel, chatReplyable, chatShortcut, quoteText, runState, sentAt, userWho, toolSummary, autoLabel, StageReview } from "./src/chat/chat";
      export { ChatPane } from "./src/chat/pane";
      export { markdownHTML, imageSource } from "./src/chat/markdown";
      export { plotData } from "./src/chat/plot";
      export { EffortSlider, preferredEffort, effortPosition } from "./src/chat/effort";
      export { applyChatEvent, atBottom, heldOnUpdate } from "./src/chat/sync";
      export { activityBuckets } from "./src/projects/activity-plot";
      export { frictionReviewPrompt } from "./src/projects/friction";
      export { presetRange } from "./src/projects/history-range";
      export { historyRows, CommitRow, langLines, langCount, historyPositions, historyNearest } from "./src/projects/history";
      export { syncLabel, canPush } from "./src/projects/project-settings";
      export { briefingURL, promptsURL, caseTokens } from "./src/settings/context";
      export { packCode, foldCoverage, coverageColor } from "./src/projects/code-map";
      export { expandFrames, layoutFrames, tweenLayout, frameAt } from "./src/projects/code-layout";
      export { activeProjects, archivedProjects, parseRoute, homePath } from "./src/shared/navigation";
      export { presetName, hex, builtinPresets } from "./src/app/theme";
      export { taskOnlyEvent } from "./src/shared/events";
      export { codeword, setCodeword, withoutCodeword } from "./src/shared/codeword";
      export { previewAutoOpen, setPreviewAutoOpen, previewEvent, previewCameUp } from "./src/shared/preview";
      export { previewStatus, PreviewControls } from "./src/chat/preview";
      export { ProjectChecks, toggleCheck } from "./src/projects/checks";
      export { ServicesBox, serviceState } from "./src/projects/services";
      export { EditBars, editFills, Checks, CommitLine } from "./src/shared/components";
      export { mergeState } from "./src/shared/chat";
      export { runpodBar, untilShort, quotaName, agentTokens } from "./src/shared/format";
      export { sectionValues } from "./src/settings/fields";
      export { taskActions, workStatus, approvedBy, WorkRow, nextPin, pinnable, taskNotePlaceholder } from "./src/tasks/tasks";
      export { CommandBar, replyPlaceholder } from "./src/projects/command";
      export { ProjectOverview, projectSeats, stepSeat, queuedWork, closable, mergeable, rowNote, blockGroups, lineGroups, activeMs, commitLines } from "./src/projects/overview";
      export { ChatRow, bucketOf, bucketCounts, endedRows, rowCells, reviewedSince } from "./src/projects/chat-rows";
      export { stepSlot, SlotMark, RunningSlots, setRosterIcons, SlotPicker, IconChoice } from "./src/shared/slots";
      export { wear, unused } from "./src/settings/settings";
      export { toServer, toServerDraft } from "./src/settings/mcp-servers";
      export { snapshot, captureEffects, mountEffects } from "preact/hooks";`,
    resolveDir: import.meta.dirname,
  },
  bundle: true,
  write: false,
  platform: "node",
  format: "esm",
  loader: { ".css": "empty" },
  plugins: [{
    name: "component-snapshots",
    setup(b) {
      b.onResolve({ filter: /^preact\/hooks$/ }, () => ({ path: "hooks", namespace: "snapshot" }));
      b.onLoad({ filter: /.*/, namespace: "snapshot" }, () => ({ contents: hooks }));
    },
  }],
});
const { activityBuckets, frictionReviewPrompt, presetRange, ProjectChecks, toggleCheck, Checks, CommitLine, mergeState, mergeLabel, applyChatEvent, activeProjects, archivedProjects, historyRows, taskOnlyEvent, EditBars, editFills, CommitRow, Composer, canSend, ChatView, Message, ChatPane, toolSummary, autoLabel, StageReview, ProposalCard, workflowActions, canMerge, closeLabel, chatReplyable, chatShortcut, quoteText, runState, atBottom, heldOnUpdate, sentAt, userWho, EffortSlider, preferredEffort, effortPosition, historyPositions, historyNearest, langLines, langCount, syncLabel, canPush, runpodBar, untilShort, quotaName, parseRoute, homePath, agentTokens, sectionValues, snapshot, captureEffects, mountEffects, codeword, setCodeword, withoutCodeword,
  taskActions, workStatus, approvedBy, WorkRow, nextPin, pinnable, taskNotePlaceholder, CommandBar, replyPlaceholder, ProjectOverview, projectSeats, stepSeat, queuedWork, ChatRow, bucketOf, bucketCounts, endedRows, rowCells, reviewedSince, closable, mergeable, rowNote, blockGroups, lineGroups, activeMs, commitLines, markdownHTML, imageSource, plotData, packCode, foldCoverage, coverageColor, expandFrames, layoutFrames, tweenLayout, frameAt, restoreDraft, presetName, hex, builtinPresets,
  stepSlot, SlotMark, RunningSlots, setRosterIcons, SlotPicker, IconChoice, wear, unused, toServer, toServerDraft, briefingURL, promptsURL, caseTokens,
  previewAutoOpen, setPreviewAutoOpen, previewEvent, previewCameUp, previewStatus, PreviewControls, ServicesBox, serviceState } = await import(
  `data:text/javascript;base64,${Buffer.from(outputFiles[0].text).toString("base64")}`
);
test("theme names the matching preset and converts computed colors", () => {
  const presets = { ...builtinPresets, Mine: { scheme: "light", colors: { "--bg": "#000000" } } };
  assert.equal(presetName({ scheme: "dark", colors: {} }, presets), "Dark");
  assert.equal(presetName({ scheme: "light", colors: { "--bg": "#000000" } }, presets), "Mine");
  assert.equal(presetName({ scheme: "light", colors: { "--bg": "#111111" } }, presets), "");
  assert.equal(hex("rgb(61, 111, 217)"), "#3d6fd9");
  assert.equal(hex("rgba(0, 0, 0, 0.5)"), "#000000");
});
test("code pack sums folders and preserves file area across depths", () => {
  const root = packCode({ "main.go": 25, "web/app.ts": 100, "web/shared/api.ts": 49 });
  assert.equal(root.value, 174);
  const nodes = new Map(root.descendants().map(node => [node.data.path, node]));
  assert.equal(nodes.get("web").value, 149);
  assert.equal(nodes.get("web/shared").value, 49);
  assert.equal(nodes.get("web/shared/api.ts").parent, nodes.get("web/shared"));
  for (const node of root.leaves()) {
    assert.equal(node.r ** 2, node.value);
    assert.ok(Math.hypot(node.x - node.parent.x, node.y - node.parent.y) + node.r <= node.parent.r + 1e-9);
  }
  assert.equal(packCode({}).value, 0);
});
test("coverage folds into every folder and colours by share covered", () => {
  const folded = foldCoverage({ "main.go": { covered: 1, total: 4 }, "web/app.ts": { covered: 3, total: 4 }, "web/shared/api.ts": { covered: 0, total: 2 } });
  assert.deepEqual(folded.get(""), { covered: 4, total: 10 });
  assert.deepEqual(folded.get("web"), { covered: 3, total: 6 });
  assert.deepEqual(folded.get("web/shared"), { covered: 0, total: 2 });
  assert.equal(folded.get("web/app.ts").covered, 3);
  assert.match(coverageColor({ covered: 3, total: 4 }), /--good\) 75%/);
  assert.match(coverageColor({ covered: 0, total: 0 }), /--good\) 0%/);
});
const overlaps = layout => {
  const byParent = new Map();
  for (const [path, c] of layout) {
    const parent = path.slice(0, Math.max(0, path.lastIndexOf("/")));
    if (path) (byParent.get(parent) ?? byParent.set(parent, []).get(parent)).push(c);
  }
  let worst = 0;
  for (const kids of byParent.values()) {
    for (let i = 0; i < kids.length; i++) {
      for (let j = i + 1; j < kids.length; j++) {
        worst = Math.max(worst, kids[i].r + kids[j].r - Math.hypot(kids[i].x - kids[j].x, kids[i].y - kids[j].y));
      }
    }
  }
  return worst;
};
test("code frames expand deltas and lay out with little movement", () => {
  const frames = [
    { commit: "a", n: 1, time: 1, files: { "main.go": 100, "web/app.ts": 64, "web/api.ts": 49, "web/shared/x.ts": 25 } },
    { commit: "b", n: 2, time: 2, files: { "web/api.ts": 81 } },
    { commit: "c", n: 3, time: 3, files: { "web/shared/x.ts": 0, "web/new.ts": 36 } },
  ];
  const maps = expandFrames(frames);
  assert.deepEqual(maps[1], { "main.go": 100, "web/app.ts": 64, "web/api.ts": 81, "web/shared/x.ts": 25 });
  assert.deepEqual(maps[2], { "main.go": 100, "web/app.ts": 64, "web/api.ts": 81, "web/new.ts": 36 });
  const layouts = layoutFrames(maps);
  assert.equal(layouts.length, 3);
  for (const layout of layouts) {
    assert.ok(overlaps(layout) < 1e-6, `siblings overlap by ${overlaps(layout)}`);
    for (const [path, c] of layout) {
      if (!path) continue;
      const parent = layout.get(path.slice(0, Math.max(0, path.lastIndexOf("/"))));
      assert.ok(Math.hypot(c.x - parent.x, c.y - parent.y) + c.r <= parent.r + 1e-6, `${path} escapes its folder`);
      if (!c.folder) assert.equal(c.r ** 2, maps[layouts.indexOf(layout)][path]);
    }
  }
  // The file that didn't change keeps its place inside its folder while a sibling grows.
  const rel = (layout, path) => {
    const c = layout.get(path);
    const p = layout.get("web");
    return [c.x - p.x, c.y - p.y];
  };
  const [ax, ay] = rel(layouts[0], "web/app.ts");
  const [bx, by] = rel(layouts[1], "web/app.ts");
  // Its neighbour grew by 2, so it has to give way by about that much and no more.
  assert.ok(Math.hypot(ax - bx, ay - by) < 3, "an unchanged sibling should barely move");
  assert.ok(!layouts[2].has("web/shared"), "an emptied folder disappears");
  assert.ok(layouts[2].has("web/new.ts"));
  const mid = tweenLayout(layouts[1], layouts[2], 0.5);
  assert.equal(mid.find(c => c.path === "web/new.ts").r, 3);
  assert.equal(mid.find(c => c.path === "web/shared/x.ts").r, 2.5);
  assert.deepEqual(mid.map(c => c.path.split("/").length * (c.path ? 1 : 0)).slice(0, 2), [0, 1]);
  assert.deepEqual(frameAt(layouts, 7), { a: layouts[2], b: layouts[2], t: 0, index: 2 });
  assert.equal(frameAt(layouts, 1.25).t, 0.25);
  assert.deepEqual(layoutFrames([]), []);
});
const storage = new Map();
globalThis.localStorage = {
  getItem: key => storage.get(key) ?? null,
  setItem: (key, value) => storage.set(key, value),
  removeItem: key => storage.delete(key),
};

// Hook state by name. The mock's useState hands out snapshot values in call
// order, so each component's order lives here and nowhere else.
const composerState = ({ items = [], text = "", images = [], drag = false, busy = false, effortBusy = false } = {}) =>
  [items, text, images, drag, busy, effortBusy];
const chatState = ({ chat, msgs = [], tab = "chat", diff = "", busy = "", picks = [], held = null }) =>
  [tab, chat, msgs, held, diff, busy, picks];
const paneState = ({ chat, msgs = [], held = null }) => [chat, msgs, held];
const projectChecksState = ({ saving = false, open = false } = {}) => [saving, open];
const effortState = ({ catalog = null, draft = "", saving = false } = {}) => [catalog, draft, saving];
const workRowState = ({ expanded = false, editing = false, saving = false } = {}) => [expanded, editing, saving];

test("Markdown renders inline and display TeX without consuming prices or code", () => {
  for (const source of ["The energy is $E=mc^2$.", String.raw`The energy is \(E=mc^2\).`, "$$x^2$$", String.raw`\[x^2\]`]) {
    const html = markdownHTML(source);
    assert.match(html, /class="katex"/);
    assert.match(html, /<math /); // Keep the accessible MathML representation.
  }
  assert.match(markdownHTML("Before\n\n$$\n\\frac{1}{2}\n$$\n\nAfter"), /class="math-display"/);
  for (const source of ["Costs $5 and $10 per month.", "Pay $5, $10, or $20.", String.raw`Escaped \$x\$ stays text.`]) {
    const html = markdownHTML(source);
    assert.doesNotMatch(html, /class="katex"/);
    assert.doesNotMatch(html, /math-source/);
  }
  const code = markdownHTML("`$x$` and `\\(x\\)`\n\n```tex\n$$x^2$$\n\\[x\\]\n```\n");
  assert.doesNotMatch(code, /class="katex"/);
  assert.match(code, /<code>\$x\$<\/code>/);
  assert.match(code, /<pre><code class="language-tex">\$\$x\^2\$\$/);
  assert.doesNotMatch(markdownHTML("An HTML <code>$x$</code> example."), /class="katex"/);
});

test("Markdown keeps partial and invalid math readable as a message streams", () => {
  for (const source of [String.raw`\(\frac{1}{`, "$$\n\\frac{1}{", String.raw`\[x^2`, String.raw`$\frac{1}{`, String.raw`$\unknownCommand{x}$`]) {
    const html = markdownHTML(source);
    assert.match(html, /class="math-source"/);
    assert.doesNotMatch(html, /class="katex"/);
    assert.ok(html.includes(source));
  }
  for (const source of ["$x", "$x^", "$x^{2"]) {
    assert.match(markdownHTML(source), /\$x/);
  }
  const finished = markdownHTML("$x^{2}$");
  assert.match(finished, /class="katex"/);
  assert.doesNotMatch(finished, /math-source/);
  assert.doesNotMatch(markdownHTML(String.raw`$\href{javascript:alert(1)}{x}$`), /href="javascript:/);
  assert.match(markdownHTML(String.raw`\(\unknown{<img src=x onerror="bad">}\)`), /&lt;img/);
  // Each formula has its own macros; a prior message cannot define commands for the next.
  markdownHTML(String.raw`$\gdef\secret{42}$`);
  assert.match(markdownHTML(String.raw`$\secret$`), /math-source/);
});

test("Markdown tables scroll, citation fallbacks expose references, and image paths stay escaped", () => {
  const html = markdownHTML("| Type | Description |\n| :--- | ---: |\n| **Chirplets** | Localized waves |\n");
  assert.match(html, /class="markdown-table" tabindex="0" role="region" aria-label="Table"/);
  assert.match(html, /<strong>Chirplets<\/strong>/);
  assert.match(html, /align="right"/);
  const cited = markdownHTML("Evidence. \uE200cite\uE202turn1search0\uE202turn2view0\uE201");
  assert.match(cited, /title="turn1search0, turn2view0"/);
  assert.match(cited, /\[source unavailable\]/);
  assert.doesNotMatch(cited, /[\uE200\uE201\uE202]/);
  assert.match(markdownHTML("Evidence. \uE200cite\uE202turn1"), /source unavailable/);
  assert.match(markdownHTML("`\uE200cite\uE202turn1\uE201`"), /<code>\uE200cite/);
  assert.equal(imageSource("chat", "plot.png"), "/api/chats/chat/local-image?path=plot.png");
  assert.equal(imageSource("chat", "/api/chats/chat/images/plot.png"), "/api/chats/chat/images/plot.png");
  assert.match(markdownHTML('![A "plot"](plot.png)', "chat"), /alt="A &quot;plot&quot;/);
  assert.match(markdownHTML("![plot](plot.png)", "chat"), /src="\/api\/chats\/chat\/local-image\?path=plot.png"/);
});

test("plot specs render as slots and align series onto one x", () => {
  const slot = markdownHTML('![Loss <1>](/api/chats/chat/images/a.plot.json)', "chat");
  assert.match(slot, /class="md-plot" data-plot="\/api\/chats\/chat\/images\/a.plot.json" data-caption="Loss &lt;1&gt;"/);
  assert.doesNotMatch(slot, /<img/);
  assert.match(markdownHTML("![p](out/a.plot.json)", "chat"), /data-plot="\/api\/chats\/chat\/local-image\?path=out%2Fa.plot.json"/);
  const shared = { x: { values: [1, 2, 3] }, y: {}, series: [{ name: "a", y: [1, null, 3] }, { name: "b", y: [4, 5] }] };
  assert.deepEqual(plotData(shared, false, false), [[1, 2, 3], [1, null, 3], [4, 5, null]]);
  const own = { x: {}, y: {}, series: [{ name: "a", x: [2, 0], y: [20, 0] }, { name: "b", x: [1, 2], y: [-1, 2] }] };
  assert.deepEqual(plotData(own, false, false), [[0, 1, 2], [0, null, 20], [null, -1, 2]]);
  assert.deepEqual(plotData(own, true, true), [[1, 2], [null, 20], [null, 2]]);
  assert.deepEqual(plotData({ x: {}, y: {}, series: [{ name: "a", y: [5, 6] }] }, false, false), [[0, 1], [5, 6]]);
});

test("work actions keep approval explicit and never redispatch a linked chat", () => {
  assert.deepEqual(taskActions({ state: "pending" }), ["approve", "edit", "dismiss"]);
  assert.deepEqual(taskActions({ state: "queued" }), ["start", "edit", "dismiss"]);
  assert.deepEqual(taskActions({ state: "queued", lane: "stale" }), ["start", "edit", "dismiss"]);
  assert.deepEqual(taskActions({ state: "active", chat: "c" }), []);
  assert.deepEqual(taskActions({ state: "active", chat: "c", lane: "starting" }), []);
  assert.deepEqual(taskActions({ state: "active", chat: "c", lane: "in_flight" }), []);
  assert.deepEqual(taskActions({ state: "active", chat: "c", lane: "stalled" }), ["dismiss"]);
  assert.deepEqual(taskActions({ state: "active", chat: "c", lane: "stalled", can_retry: true }), ["retry-start", "dismiss"]);
  assert.deepEqual(taskActions({ state: "dismissed" }), []);
  assert.equal(workStatus({state:"pending"}),"approve?");
  // Only a guide's approval names its approver; the person's say nothing extra.
  assert.equal(approvedBy({state:"queued",approval:{id:"a",source:"guide",by:"g",scope:"x",at:1}}),"guide");
  assert.equal(approvedBy({state:"queued",approval:{id:"a",source:"queue",scope:"x",at:1}}),"");
  snapshot([]);
  const row = WorkRow({item:{id:"w",title:"Return to x",project:"p",source_chat:"source",chat:"execution",state:"active",lane:"stalled",updated:Date.now()},project:"P",reload:async()=>{}});
  // Stalled work that can't be retried opens its chat as the one primary action.
  assert.deepEqual(nodes(row,n=>n.type==="a").map(n=>n.props.href),["#/c/source","#/c/execution","#/c/execution"]);
  assert.deepEqual(nodes(row,n=>n.props?.class==="btn sm primary").map(n=>n.props.children),["Open chat"]);
  assert.deepEqual(nodes(row,n=>n.type==="button"&&n.props.onClick&&n.props.class!=="t").map(n=>n.props.children),["Dismiss"]);
  assert.deepEqual(nodes(row,n=>n.props?.class==="state bad").map(n=>n.props.children),["Stalled"]);
  snapshot([]);
  const ready = WorkRow({item:{id:"r",title:"Go",project:"p",state:"queued",lane:"ready",updated:Date.now()},reload:async()=>{}});
  assert.deepEqual(nodes(ready,n=>n.props?.class==="btn sm primary").map(n=>n.props.children),["Start"]);
  // Every action is its own button; nothing hides in a menu.
  assert.deepEqual(nodes(ready,n=>n.type==="details"),[]);
  assert.deepEqual(nodes(ready,n=>n.props?.class==="btn sm").map(n=>n.props.children),["Edit","Dismiss"]);
  // A selectable row is brief: no actions, links or abstract of its own, since
  // the Overview's pane and command bar carry them.
  snapshot(workRowState());
  const picked = WorkRow({item:{id:"r",title:"Go",project:"p",source_chat:"s",state:"queued",lane:"ready",abstract:"",updated:Date.now()},reload:async()=>{},selected:true,onSelect:()=>{}});
  assert.match(nodes(picked,n=>n.type==="div"&&n.props?.class)[0].props.class,/ on$/);
  assert.equal(nodes(picked,n=>n.props?.class==="more").length,0);
  assert.deepEqual(nodes(picked,n=>n.type==="a"||n.props?.class?.startsWith("btn")),[]);
  assert.equal(nodes(picked,n=>n.props?.class==="t")[0].props["aria-pressed"],true);
  assert.equal(taskNotePlaceholder({id:"r",title:"Go",state:"queued",lane:"ready"}),"Note to send with Start of ‘Go’ (optional)");
  assert.equal(taskNotePlaceholder({id:"d",title:"Fix it",state:"pending",lane:"decide"}),"Note to send with Approve of ‘Fix it’ (optional)");
  assert.equal(taskNotePlaceholder({id:"s",title:"Go",state:"active",chat:"c",lane:"stalled",can_retry:true}),"");
  snapshot([]);
  const starting = WorkRow({item:{id:"r",title:"Go",project:"p",state:"active",lane:"starting",chat:"reserved",updated:Date.now()},reload:async()=>{}});
  assert.deepEqual(nodes(starting,n=>n.props?.class==="state working").map(n=>n.props.children),["Starting"]);
  assert.deepEqual(nodes(starting,n=>n.type==="a" || n.props?.class==="btn sm primary"),[]);
});

test("a running row offers Close once its idle chat merged everything, and Merge & close while commits wait", () => {
  const commits = [{ sha: "a" }, { sha: "b" }];
  const merged = { status: "idle", commits, landed: 2 };
  assert.equal(closable(merged), true);
  assert.equal(closable({ ...merged, landed: 1 }), false);
  assert.equal(closable({ status: "idle" }), false);
  assert.equal(closable({ ...merged, status: "working" }), false);
  assert.equal(closable({ ...merged, role: "guide" }), false);
  assert.equal(closable({ ...merged, proposal: { options: [] } }), false);
  assert.equal(closable({ ...merged, asks: [{}] }), false);
  const pending = { status: "idle", project: "exo", commits, landed: 1 };
  assert.equal(mergeable(pending), true);
  assert.equal(mergeable({ ...pending, landed: 2 }), false);
  assert.equal(mergeable({ ...pending, status: "working" }), false);
  assert.equal(mergeable({ ...pending, proposal: { options: [] } }), false);
  assert.equal(mergeable({ ...pending, asks: [{}] }), false);
  assert.equal(closeLabel(pending, ""), "Merge & close");
  assert.equal(closeLabel({ ...pending, landed: 0 }), "Merge 2 & close ⌥W");
  assert.equal(closeLabel({ ...pending, landed: 2 }), "Close ⌥W");
  assert.equal(closeLabel({ ...pending, role: "guide" }), "Close ⌥W");
  for (const status of ["idle", "closed", "merged"]) assert.equal(chatReplyable({ status }), true, status);
  assert.equal(chatReplyable({ status: "imported" }), false);
  assert.equal(rowNote({ rank: 0, reason: "Waiting on your approval", activity: "Read x" }), "Waiting on your approval");
  assert.equal(rowNote({ rank: -1, reason: "", activity: "Editing chat.go" }), "");
});

test("project Overview scopes fixed seats and queued work", () => {
  const chat = (id, project, seat, rank = -1) => ({ id, project, seat, rank, status: "idle" });
  const chats = [
    chat("b1", "b", 1, 0),
    chat("a3", "a", 3, 2),
    chat("a1", "a", 1, 0),
    chat("s", "_chats", 1, 3),
    { ...chat("g", "a", undefined), role: "guide" },
  ];
  const seats = projectSeats(chats, "a");
  assert.deepEqual(seats.map((c) => c?.id ?? null), ["a1", null, "a3"]);
  assert.deepEqual(projectSeats(chats, "_chats").map((c) => c.id), ["s"]);
  assert.equal(stepSeat(seats, "a1", 1), "a3");
  assert.equal(stepSeat(seats, "a3", 1), "a3");
  assert.equal(stepSeat(seats, "a3", -1), "a1");
  assert.equal(stepSeat(seats, undefined, 1), "a1");
  const work = (id, lane, project = "a") => ({ id, lane, state: "queued", updated: 1, project });
  const q = queuedWork(
    [work("r", "ready"), work("d", "decide"), work("f", "in_flight"), work("start", "starting"), work("x", "closed"), work("st", "stalled"), work("old", "stale"), work("hid", "decide", "z")],
    "a",
  );
  assert.deepEqual(q.map((w) => w.id), ["d", "start", "st", "r", "old"]);
});

test("project Overview opens on a new chat with the composer focused", () => {
  localStorage.setItem("exo.overview.target.a", "a1");
  const a1 = { id: "a1", project: "a", seat: 1, rank: -1, status: "idle" };
  snapshot([]);
  const tree = ProjectOverview({
    state: { chats: [a1], roster: [] },
    project: { slug: "a", name: "A" },
    chats: [],
    launches: { list: [], start: async () => undefined, dismiss: () => {}, restore: () => false },
  });
  const bar = nodes(tree, n => n.props && "startChat" in n.props && "focus" in n.props)[0];
  assert.equal(bar.props.chat, undefined);
  assert.ok(bar.props.focus);
  assert.deepEqual(nodes(tree, n => n.props && "onPick" in n.props && "chat" in n.props).map(n => n.props.selected), [false]);
  localStorage.removeItem("exo.overview.target.a");
});

test("project Overview starts chats in the background and holds a row for each", async () => {
  const request = (project, text) => ({ project, slot: "auto", text, images: [], context: [] });
  const started = [];
  const launches = {
    list: [
      { key: "1", time: 1, request: request("a", "First") },
      { key: "2", time: 2, request: request("a", "Second"), error: "no worktree" },
      { key: "3", time: 3, request: request("b", "Elsewhere") },
    ],
    start: async (r) => {
      started.push(r);
      return undefined;
    },
    dismiss: () => {},
    restore: () => true,
  };
  snapshot([]);
  const tree = ProjectOverview({ state: { chats: [], roster: [] }, project: { slug: "a", name: "A" }, chats: [], launches });
  assert.deepEqual(nodes(tree, n => n.props?.launch).map(n => n.props.launch.key), ["1", "2"]);
  const bar = nodes(tree, n => n.props && "startChat" in n.props && "focus" in n.props)[0];
  globalThis.location = { hash: "#/p/a" };
  await bar.props.startChat(request("a", "Third"));
  assert.deepEqual(started.map(r => r.text), ["Third"]);
  assert.equal(location.hash, "#/p/a");
});

test("ended chats fall into buckets by why they ended, and the pane filters them", () => {
  const commits = [{ sha: "a", adds: 10, dels: 2 }, { sha: "b", adds: 5, dels: 0 }];
  assert.equal(bucketOf({ status: "merged" }), "merged");
  assert.equal(bucketOf({ status: "closed", commits, landed: 2 }), "merged");
  assert.equal(bucketOf({ status: "closed", commits, landed: 1 }), "abandoned");
  assert.equal(bucketOf({ status: "closed" }), "talk");
  assert.equal(bucketOf({ status: "closed", role: "guide", commits }), "guide");
  assert.equal(bucketOf({ status: "imported" }), "imported");
  assert.equal(bucketOf({ status: "idle" }), undefined);
  const closed = Array.from({ length: 35 }, (_, since) => ({ id: String(since), title: `Chat ${since}`, status: "closed", since, updated: since }));
  const all = [...closed, { id: "m", title: "Landed it", status: "merged", updated: 100 }, { id: "import", title: "Old", status: "imported" }, { id: "new", title: "Chat 1", status: "working" }];
  assert.deepEqual(bucketCounts(all), { merged: 1, abandoned: 0, talk: 35, guide: 0, imported: 1 });
  const rows = endedRows(all, "", "", 20);
  assert.equal(rows.length, 32);
  assert.deepEqual([rows[0].chat.id, rows[0].bucket, rows[1].chat.id, rows[30].chat.id], ["m", "merged", "34", "5"]);
  // Fresh rows ended after the last review; the imported chat has no end time.
  assert.deepEqual(rows.filter((r) => r.fresh).map((r) => r.chat.id).slice(-2), ["22", "21"]);
  assert.equal(rows.at(-1).fresh, false);
  assert.deepEqual(endedRows(all, "merged").map((r) => r.chat.id), ["m"]);
  assert.deepEqual(endedRows(all, "", "chat 1").map((r) => r.chat.id), ["19", "18", "17", "16", "15", "14", "13", "12", "11", "10", "1"]);
  localStorage.setItem("exo.overview.reviewed.p", "1234");
  assert.equal(reviewedSince("p"), 1234);
  localStorage.removeItem("exo.overview.reviewed.p");
  assert.ok(Date.now() - reviewedSince("p") >= 7 * 86_400_000);
  assert.deepEqual(rowCells({ tokens: 12_500, commits }, 65_000), { tokens: "12.5K", working: "1m 05s", lines: "+15 −2", commits: "2 commits" });
  assert.deepEqual(rowCells({}, 0), { tokens: "", working: "", lines: "", commits: "" });
});

test("the command bar carries a picked task's actions, and replies reopen an ended chat", async () => {
  const acted = [];
  const target = (item) => ({ item, act: async (action, note) => acted.push([action, note]) });
  snapshot(["auto", "", { target: "", value: "" }]);
  const ready = CommandBar({ project: { slug: "p", name: "P" }, roster: [], task: target({ id: "r", title: "Go", state: "queued", lane: "ready", updated: 1 }), picks: [], setPicks: () => {}, startChat: () => {} });
  const composer = nodes(ready, (n) => n.props && "actions" in n.props)[0];
  assert.deepEqual(composer.props.actions.map((a) => a.label), ["Start", "Edit", "Dismiss"]);
  assert.equal(composer.props.picked, 1);
  await composer.props.onSend("note", [], [], undefined);
  await composer.props.onSend("", [], [], "dismiss");
  assert.deepEqual(acted, [["start", "note"], ["dismiss", ""]]);
  // Stalled work nobody can retry has no primary, so Enter alone does nothing.
  snapshot(["auto", "", { target: "", value: "" }]);
  const stalled = CommandBar({ project: { slug: "p", name: "P" }, roster: [], task: target({ id: "s", title: "Go", state: "active", chat: "c", lane: "stalled", updated: 1 }), picks: [], setPicks: () => {}, startChat: () => {} });
  const stuck = nodes(stalled, (n) => n.props && "actions" in n.props)[0];
  assert.deepEqual(stuck.props.actions.map((a) => a.value), ["dismiss"]);
  assert.equal(stuck.props.picked, 0);
  await assert.rejects(stuck.props.onSend("", [], [], undefined));
  assert.equal(replyPlaceholder({ status: "closed", title: "Old one" }, 0), "Reply to reopen Old one");
  assert.equal(replyPlaceholder({ status: "idle", title: "Live one" }, 0), "Reply to Live one");
  assert.equal(replyPlaceholder({ status: "working", title: "x" }, 0), "The agent is working");
  snapshot(["auto", "", { target: "", value: "" }]);
  const imported = CommandBar({ project: { slug: "p", name: "P" }, roster: [], chat: { id: "i", status: "imported", title: "x" }, picks: [], setPicks: () => {}, startChat: () => {} });
  assert.deepEqual(nodes(imported, (n) => n.props && "onSend" in n.props), []);
});

test("a chat row is a picking button for ended and running chats alike, never a link", () => {
  const chat = { id: "c1", title: "Fix the thing", slot: "auto", tokens: 2_000, commits: [{ sha: "a", adds: 3, dels: 1 }], since: 5 };
  const ended = ChatRow({ chat, chips: [{ label: "Merged", tone: "good" }], when: 5, onPick: () => {} });
  assert.deepEqual(nodes(ended, (n) => n.type === "a"), []);
  assert.equal(nodes(ended, (n) => n.type === "button")[0].props["data-pick"], "c1");
  assert.deepEqual(nodes(ended, (n) => n.props?.class?.startsWith("cell ")).map((n) => n.props.children).slice(0, 3), ["2.0K", "", "+3 −1"]);
  const row = ChatRow({ chat, chips: [{ label: "Running", tone: "working" }], when: 5, onPick: () => {}, selected: true, shortcut: "Shift+2", seat: 2 });
  const button = nodes(row, (n) => n.type === "button")[0];
  assert.equal(button.props["data-pick"], "c1");
  assert.equal(button.props["aria-pressed"], true);
  assert.equal(button.props["aria-keyshortcuts"], "Shift+2");
  assert.ok(row.props.class.includes(" on"));
});

test("project Overview lists ended, queued and running in one column, running last", () => {
  const a1 = { id: "a1", project: "a", seat: 1, rank: -1, status: "idle", title: "One", slot: "auto", created: 1 };
  snapshot([]);
  const tree = ProjectOverview({
    state: { chats: [a1], roster: [] },
    project: { slug: "a", name: "A" },
    chats: [{ id: "old", project: "a", title: "Done", slot: "auto", status: "merged", updated: 1 }],
    launches: { list: [{ key: "1", time: 1, request: { project: "a", slot: "auto", text: "Soon", images: [], context: [] } }], start: async () => undefined, dismiss: () => {}, restore: () => false },
  });
  assert.equal(nodes(tree, (n) => n.props?.class === "seats chat-rows").length, 1);
  assert.deepEqual(nodes(tree, (n) => n.props && "ranges" in n.props && "chat" in n.props).map((n) => n.props.chat.id), ["a1"]);
  assert.equal(nodes(tree, (n) => n.props?.launch).length, 1);
  // Ended and Queued are boxes with a toggling heading; Running follows them as a plain section.
  const order = nodes(tree, (n) => n.props && ("toggle" in n.props || n.props["aria-labelledby"]));
  assert.deepEqual(order.map((n) => n.props["aria-labelledby"] ?? n.props.id ?? "ended"), ["ended", "overview-queued", "overview-running"]);
  assert.deepEqual(order.slice(0, 2).map((n) => n.props.open), [false, false]);
});

test("project Overview lists declared services first, with buttons by state", () => {
  snapshot([]);
  const services = [
    { name: "dashboard", task: "serve", state: "up", url: "https://home.ts.net:7802/", since: 1, stale: true },
    { name: "bridge", task: "bridge", state: "stopped", error: "the main checkout is on \"other\", not main" },
    { name: "arm", task: "arm", state: "starting", waiting: true },
  ];
  const tree = ProjectOverview({
    state: { chats: [], roster: [] },
    project: { slug: "a", name: "A" },
    chats: [],
    launches: { list: [], start: async () => undefined, dismiss: () => {}, restore: () => false },
    services,
  });
  const order = nodes(tree, (n) => n.props && ("toggle" in n.props || n.props["aria-labelledby"] || n.type === ServicesBox));
  assert.equal(order[0].type, ServicesBox);
  const box = ServicesBox({ slug: "a", services });
  // Rows are components in the box's tree; render each to read its markup.
  const rows = nodes(box, (n) => typeof n.type === "function" && n.props?.s).map((n) => n.type(n.props));
  assert.deepEqual(rows.map((r) => r.props.class), ["service-row up stale", "service-row stopped", "service-row starting"]);
  const labels = (row) => nodes(row, (n) => n.type === "button" || n.type === "a").map((n) => n.props.children);
  assert.deepEqual(labels(rows[0]), ["Open", "Restart", "Stop"]);
  assert.deepEqual(labels(rows[1]), ["Start"]);
  assert.deepEqual(labels(rows[2]), ["Restart", "Stop"]);
  assert.equal(nodes(rows[1], (n) => n.props?.class === "note")[0].props.children, services[1].error);
  assert.equal(serviceState(services[0]).text, "Up, stale");
  assert.match(serviceState(services[2]).title, /idle URL/);
  assert.deepEqual(serviceState({ name: "x", task: "x", state: "unavailable", error: "no systemd" }), { text: "Unavailable", title: "no systemd" });
  // Without a declaration the Overview has no Services box.
  const plain = ProjectOverview({
    state: { chats: [], roster: [] },
    project: { slug: "a", name: "A" },
    chats: [],
    launches: { list: [], start: async () => undefined, dismiss: () => {}, restore: () => false },
  });
  assert.equal(nodes(plain, (n) => n.type === ServicesBox).length, 0);
});

test("project tabs, fresh composers, and default workspace have distinct routes", () => {
  const at = (hash) => {
    globalThis.location = { hash };
    return parseRoute();
  };
  try {
    assert.deepEqual(at("#/"), { view: "landing" });
    assert.deepEqual(at("#/projects"), { view: "projects" });
    assert.deepEqual(at("#/add"), { view: "projects" });
    assert.deepEqual(at("#/p/exo"), { view: "project", slug: "exo", tab: "overview", fresh: false });
    assert.deepEqual(at("#/p/exo/new"), { view: "project", slug: "exo", tab: "overview", fresh: true });
    assert.deepEqual(at("#/p/exo/history"), { view: "project", slug: "exo", tab: "history", fresh: false });
    assert.deepEqual(at("#/p/exo/settings"), { view: "project", slug: "exo", tab: "settings", fresh: false });
    assert.deepEqual(at("#/p/_chats/new"), { view: "chats", fresh: true });
    const sha = "a".repeat(40);
    assert.deepEqual(at(`#/c/worker/commit/${sha}`), { view: "chat", ids: ["worker"], commit: sha });
  } finally {
    delete globalThis.location;
  }
  const state = { projects: [{ slug: "_chats" }, { slug: "archived", archived: true }, { slug: "exo" }] };
  assert.equal(homePath(state), "#/p/exo");
  assert.equal(homePath(state, "exo"), "#/chats");
  assert.equal(homePath({ projects: [] }), "#/projects");
});

function nodes(node, predicate) {
  if (!node || typeof node !== "object") return [];
  if (Array.isArray(node)) return node.flatMap(child => nodes(child, predicate));
  return [...(predicate(node) ? [node] : []), ...nodes(node.props?.children, predicate)];
}

test("search routes keep the project, and a result opens its chat at the message", () => {
  const at = (hash) => {
    globalThis.location = { hash };
    return parseRoute();
  };
  try {
    assert.deepEqual(at("#/search"), { view: "search", slug: undefined });
    assert.deepEqual(at("#/search/exo"), { view: "search", slug: "exo" });
    assert.deepEqual(at("#/c/abc/1794025234243"), { view: "chat", ids: ["abc"], at: 1794025234243 });
    assert.deepEqual(at("#/c/abc,def"), { view: "chat", ids: ["abc", "def"], at: undefined });
  } finally {
    delete globalThis.location;
  }
});

test("the RunPod bar shows spending, burn, and what most needs a look", () => {
  const meter = { spent: 3.5, cap: 20, burn: 0.69, pods: 1, orphans: 0 };
  assert.deepEqual(runpodBar(meter), { spent: "$3.50 of $20.00", pods: "1 rental · $0.69/h", warn: "" });
  assert.equal(runpodBar({ ...meter, pods: 0, burn: 0 }).pods, "No rentals");
  assert.equal(runpodBar({ ...meter, orphans: 1 }).warn, "1 from ended chats");
  assert.equal(runpodBar({ ...meter, spent: 25 }).warn, "At the 24-hour cap");
  assert.equal(runpodBar({ ...meter, orphans: 1, error: "RunPod: 401" }).warn, "GPU rental status unavailable");
});

test("the meter names each agent that used tokens, whatever agents there are", () => {
  const used = { input: 1000, output: 20, cache_read: 0, cache_write: 0 };
  const none = { input: 0, output: 0, cache_read: 0, cache_write: 0 };
  const meter = { spent: 0, limit: 1, period: "day", quota: [], tokens: { codex: used, claude: none } };
  const agents = [
    { id: "claude", name: "Claude Code", hint: "", help: "" },
    { id: "codex", name: "Codex", hint: "", help: "" },
  ];
  assert.deepEqual(agentTokens(meter, agents), ["Codex: in 1.0K · out 20 · cache read 0 · cache write 0"]);
});

test("the Context page reads and saves at the chosen level and sums only exo's tokens", () => {
  assert.equal(briefingURL(""), "/api/briefing");
  assert.equal(briefingURL("my repo"), "/api/briefing?project=my%20repo");
  assert.equal(promptsURL(""), "/api/settings/prompts");
  assert.equal(promptsURL("p"), "/api/projects/p/prompts");
  const c = { id: "worker_system", label: "", help: "", segments: [
    { key: "harness", where: "outside", editable: false, text: "", tokens: 0 },
    { key: "agent_history", where: "system", editable: true, text: "x".repeat(40), tokens: 10 },
    { key: "check_policy", where: "system", editable: false, text: "y".repeat(8), tokens: 2 },
  ] };
  assert.equal(caseTokens(c), 12);
});

test("saving one settings field sends the saved section with its typed value", () => {
  const fields = [
    { key: "n", label: "N", kind: "number", min: 1, max: 5 },
    { key: "t", label: "T", kind: "text", min: 0 },
    { key: "b", label: "B", kind: "bool", min: 0 },
  ];
  const saved = { n: 2, t: "x", b: false };
  assert.deepEqual(sectionValues(fields, saved, "n", "4"), { n: 4, t: "x", b: false });
  assert.deepEqual(sectionValues(fields, saved, "t", " y "), { n: 2, t: "y", b: false });
  assert.deepEqual(sectionValues(fields, saved, "b", true), { n: 2, t: "x", b: true });
  assert.ok(Number.isNaN(sectionValues(fields, saved, "n", "").n));
});

test("untilShort rounds to one whole m, h or d", () => {
  const m = 60_000, h = 60 * m, d = 24 * h;
  assert.equal(untilShort(30_000), "1m");
  assert.equal(untilShort(-5_000), "1m");
  assert.equal(untilShort(42 * m), "42m");
  assert.equal(untilShort(59.6 * m), "1h");
  assert.equal(untilShort(2 * h + 29 * m), "2h");
  assert.equal(untilShort(2 * h + 31 * m), "3h");
  assert.equal(untilShort(23.6 * h), "1d");
  assert.equal(untilShort(6.4 * d), "6d");
});

test("blockGroups fills a block per power of ten, grouped where commas go", () => {
  assert.deepEqual(blockGroups(0, 3, 9), [[0, 0, 0], [0, 0, 0]]);
  assert.deepEqual(blockGroups(500, 3, 9), [[0.15, 0, 0], [0, 0, 0]]);
  assert.deepEqual(blockGroups(100_000, 3, 9), [[1, 1, 0], [0, 0, 0]]);
  assert.deepEqual(blockGroups(10_000_000, 3, 9), [[1, 1, 1], [1, 0, 0]]);
  assert.deepEqual(blockGroups(5e9, 3, 9), [[1, 1, 1], [1, 1, 1]]);
  // 10s to 10,000s breaks at 1,000s.
  assert.deepEqual(blockGroups(100, 1, 4), [[1, 0], [0]]);
  assert.deepEqual(blockGroups(20_000, 1, 4), [[1, 1], [1]]);
  assert.deepEqual(blockGroups(1e7, 4, 8), [[1, 1], [1, 0]]);
});

test("commitLines sums a chat's added and deleted lines", () => {
  assert.deepEqual(commitLines(undefined), { adds: 0, dels: 0 });
  assert.deepEqual(commitLines([{ adds: 400, dels: 7 }, { adds: 12, dels: 30 }]), { adds: 412, dels: 37 });
  // From 1 line, the row breaks at 1,000.
  assert.deepEqual(blockGroups(1_000, 0, 4), [[1, 1, 1], [0]]);
});

test("lineGroups colors the changed lines' filled length by the share added", () => {
  // 100 lines fill two blocks: 75 added color the first and half the second.
  assert.deepEqual(lineGroups(75, 25, 0, 4), [[[1, 0], [0.5, 0.5], [0, 0]], [[0, 0]]]);
  assert.deepEqual(lineGroups(1_000, 0, 0, 4), [[[1, 0], [1, 0], [1, 0]], [[0, 0]]]);
  assert.deepEqual(lineGroups(0, 10, 0, 4), [[[0, 1], [0, 0], [0, 0]], [[0, 0]]]);
  assert.deepEqual(lineGroups(0, 0, 0, 4), [[[0, 0], [0, 0], [0, 0]], [[0, 0]]]);
});

test("activeMs adds the running turn to the time already worked", () => {
  assert.equal(activeMs({ status: "idle", active_ms: 60_000, since: 1_000 }, 90_000), 60_000);
  assert.equal(activeMs({ status: "working", active_ms: 60_000, since: 30_000 }, 90_000), 120_000);
  assert.equal(activeMs({ status: "working", since: 100_000 }, 90_000), 0);
});

test("scrolled-up chats hold what's on screen until the person returns to the bottom", () => {
  assert.equal(atBottom({ scrollHeight: 1000, scrollTop: 600, clientHeight: 400 }), true);
  assert.equal(atBottom({ scrollHeight: 1000, scrollTop: 590, clientHeight: 400 }), false);
  const shown = [{ role: "user", text: "go", time: 1 }];
  assert.equal(heldOnUpdate(true, null, shown), null);
  assert.equal(heldOnUpdate(true, shown, shown), null);
  assert.equal(heldOnUpdate(false, null, shown), shown);
  const older = [];
  assert.equal(heldOnUpdate(false, older, shown), older);
  const chat = { id: "c", title: "Test", project: "exo", slot: "test", status: "working", cost: 0 };
  const live = [...shown, { role: "assistant", text: "new", time: 2 }];
  snapshot(chatState({ chat, msgs: live, held: shown }));
  const tree = ChatView({ id: "c" });
  assert.equal(nodes(tree, n => n.props?.m).length, 1);
  assert.equal(nodes(tree, n => n.props?.class === "btn new-output").length, 1);
});

test("the Overview pane shows both sides of the chat and folds each reply's tools into one line", () => {
  const tools = [
    { name: "Read", input: "a.go", start: 1000, end: 3000 },
    { name: "Bash", input: "go test", start: 2000, end: 42500, error: true },
  ];
  assert.equal(toolSummary(tools, 0), "2 tools · 42s · 1 failed");
  assert.equal(toolSummary([{ name: "Read" }], 0), "1 tool");
  const chat = { id: "c", title: "Test", project: "exo", slot: "test", status: "idle", cost: 0 };
  const msgs = [{ role: "user", text: "go", time: 1 }, { role: "assistant", text: "done", time: 2, tools }];
  snapshot(paneState({ chat, msgs }));
  const pane = ChatPane({ id: "c", picks: [], setPicks() {} });
  const shown = nodes(pane, n => n.type === Message);
  assert.deepEqual(shown.map(n => [n.props.m.role, n.props.fold]), [["user", true], ["assistant", true]]);
  assert.equal(nodes(pane, n => n.props?.class === "pane-asks").length, 0);
  snapshot([]);
  const reply = Message(shown[1].props);
  const fold = nodes(reply, n => n.props?.class === "tool tools");
  assert.equal(fold.length, 1);
  assert.equal(nodes(fold[0], n => n.type === "details").length, 3);
  snapshot(paneState({ chat: { ...chat, checks: { ok: false, steps: [] }, error: "boom" }, msgs }));
  const asking = ChatPane({ id: "c", picks: [], setPicks() {} });
  assert.equal(asking.props.class, "chat-pane asking");
  assert.equal(nodes(asking, n => n.props?.class === "notice").length, 1);
});

test("autoLabel says why exo sent a message", () => {
  assert.equal(autoLabel({ role: "user", text: "", time: 0, auto: true, why: "calls" }), "exo sent the command results to the agent");
  assert.equal(autoLabel({ role: "user", text: "", time: 0, auto: true, why: "checks" }), "exo sent the failed checks back to the agent");
  assert.equal(autoLabel({ role: "user", text: "", time: 0, auto: true }), "exo sent this to the agent");
});

test("chat events apply in seq order, and a missed one asks for a refetch", () => {
  const chat = { id: "c", status: "working" };
  const tool = { name: "Bash", input: "ls" };
  const cur = { chat, seq: 4, msgs: [{ role: "user", text: "go", time: 1 }, { role: "assistant", text: "Hel", time: 2, tools: [tool] }] };
  const grown = applyChatEvent(cur, {
    id: "c", seq: 5, count: 2,
    msgs: [{ index: 1, append: "lo", tools: [{ at: 0, ...tool, output: "a.go", end: 9 }, { at: 1, name: "Read" }] }],
  });
  assert.equal(grown.seq, 5);
  assert.equal(grown.chat, chat);
  assert.equal(grown.msgs[0], cur.msgs[0]);
  assert.deepEqual(grown.msgs[1], { role: "assistant", text: "Hello", time: 2, tools: [{ ...tool, output: "a.go", end: 9 }, { name: "Read" }] });
  assert.equal(cur.msgs[1].text, "Hel");

  assert.equal(applyChatEvent(grown, { id: "c", seq: 5, count: 2 }), grown);
  assert.equal(applyChatEvent(grown, { id: "c", seq: 7, count: 2 }), null);
  assert.equal(applyChatEvent(grown, { id: "c", seq: 6, count: 2, msgs: [{ index: 3, msg: { role: "user", text: "x", time: 3 } }] }), null);
  assert.equal(applyChatEvent(grown, { id: "c", seq: 6, count: 3, msgs: [{ index: 2, append: "x" }] }), null);

  const done = { ...chat, status: "idle" };
  const ended = applyChatEvent(grown, { id: "c", seq: 6, count: 2, chat: done });
  assert.equal(ended.chat, done);
  assert.equal(ended.msgs, grown.msgs);

  const next = applyChatEvent(ended, { id: "c", seq: 7, count: 3, msgs: [{ index: 2, msg: { role: "user", text: "more", time: 3 } }] });
  assert.deepEqual(next.msgs.map((m) => m.text), ["go", "Hello", "more"]);
  const back = applyChatEvent(next, { id: "c", seq: 8, count: 2, msgs: [{ index: 1, msg: { role: "assistant", text: "Hello", time: 2 } }] });
  assert.deepEqual(back.msgs.map((m) => m.text), ["go", "Hello"]);
  const thinking = applyChatEvent(back, { id: "c", seq: 9, count: 2, phase: { kind: "thinking" } });
  assert.deepEqual(thinking.chat.phase, { kind: "thinking" });
  assert.equal(thinking.msgs, back.msgs);
  const resent = applyChatEvent(thinking, { id: "c", seq: 10, count: 2, chat: done });
  assert.deepEqual(resent.chat.phase, { kind: "thinking" });
  assert.equal(applyChatEvent(resent, { id: "c", seq: 11, count: 2, phase: { kind: "" } }).chat.phase, undefined);
});

test("a message's time shows the date only when it isn't today", () => {
  const sent = new Date(2026, 10, 7, 14, 32).getTime();
  assert.doesNotMatch(sentAt(sent, new Date(2026, 10, 7, 20, 0).getTime()), /Nov/);
  assert.match(sentAt(sent, new Date(2026, 10, 9, 9, 0).getTime()), /Nov/);
});

test("a message the codeword sent says so", () => {
  const m = { role: "user", text: "hi", time: new Date(2026, 10, 7, 14, 32).getTime() };
  const now = new Date(2026, 10, 7, 20, 0).getTime();
  assert.doesNotMatch(userWho(m, now), /codeword/);
  assert.match(userWho({ ...m, codeword: true }, now), /· via codeword$/);
  assert.match(userWho({ ...m, voice: true }, now), /· by voice$/);
});

test("chat actions stay in the side column in both conversation and Changes views", () => {
  const chat = { id: "c", title: "Test", project: "exo", slot: "test", status: "idle", cost: 0 };
  for (const tab of ["chat", "changes"]) {
    snapshot(chatState({ chat, tab }));
    const tree = ChatView({ id: "c", onClose() {} });
    const side = nodes(tree, n => n.props?.class === "chat-side")[0];
    const title = nodes(side, n => n.props?.class === "row chat-title")[0];
    const actions = nodes(side, n => n.props?.["aria-label"] === "Chat actions")[0];
    assert.ok(actions);
    assert.equal(nodes(title, n => n.type === "button").length, 1);
    const labels = nodes(actions, n => n.type === "button").map(n =>
      [n.props.children].flat().filter(child => typeof child === "string").join(""));
    assert.deepEqual(labels, [tab === "chat" ? "Changes ⌥D" : "Chat ⌥D", "Merge ⌥M", "Close ⌥W"]);
    const footer = nodes(tree, n => n.props?.class === "chat-foot")[0];
    assert.equal(nodes(footer, n => n.type === Composer).length, tab === "chat" ? 1 : 0);
  }
});

test("Merge requires commits and keeps its existing restrictions", () => {
  const chat = { id: "c", title: "Test", project: "exo", slot: "test", status: "idle", cost: 0 };
  const commits = [{ sha: "abc1234", title: "x", adds: 1, dels: 0 }];
  for (const [changes, enabled] of [
    [{}, false], [{ commits: [] }, false], [{ commits }, true], [{ commits, landed: 1 }, false],
    ...["working", "blocked", "closed", "merged", "imported"].map(status => [{ commits, status }, false]),
    [{ commits, project: "_chats" }, false],
  ]) {
    const current = { ...chat, ...changes };
    assert.equal(canMerge(current), enabled);
    for (const tab of ["chat", "changes"]) {
      snapshot(chatState({ chat: current, tab }));
      const tree = ChatView({ id: "c" });
      const merge = nodes(tree, n => n.type === "button" && n.props.children === "Merge ⌥M")[0];
      if (merge) assert.equal(merge.props.disabled, !enabled);
    }
  }
});

test("merge state marks landed commits and sums them up per chat", () => {
  const commits = ["a", "b", "c"].map(sha => ({ sha, title: sha, adds: 1, dels: 0 }));
  assert.equal(mergeState({}), undefined);
  assert.deepEqual(mergeState({ commits, landed: 1 }), { label: "2 unmerged", tone: "warn", pending: 2 });
  assert.deepEqual(mergeState({ commits, landed: 3 }), { label: "✓ merged", tone: "good", pending: 0 });
  assert.deepEqual([0, 1, 2, undefined].map(mergeLabel), ["✓ Merged", "Merge ⌥M", "Merge 2 ⌥M", "Merge ⌥M"]);
  const line = landed => CommitLine({ commit: commits[0], landed });
  assert.equal(line(true).props.class, "commit landed");
  assert.equal(line(false).props.class, "commit");
  assert.match(line(false).props.title, /not merged$/);
  const chat = { id: "c", title: "Test", project: "exo", slot: "test", status: "idle", cost: 0, commits, landed: 3 };
  snapshot(chatState({ chat }));
  const merged = nodes(ChatView({ id: "c" }), n => n.type === "button" && n.props.children === "✓ Merged")[0];
  assert.equal(merged.props.class, "btn merged");
  assert.equal(merged.props.disabled, true);
});

test("an open proposal sits in its own column beside the messages, never in the footer", () => {
  const proposal = { plan: true, options: [{ label: "A", value: "a", description: "long plan" }] };
  const chat = { id: "c", title: "Test", project: "exo", slot: "test", status: "idle", cost: 0, proposal,
    commits: [{ sha: "abc1234", title: "x", adds: 1, dels: 0 }] };
  const card = n => n.props?.proposal === proposal;
  snapshot(chatState({ chat, picks: [0] }));
  let tree = ChatView({ id: "c" });
  const main = nodes(tree, n => n.props?.class === "chat-main proposing")[0];
  const column = nodes(main, n => n.props?.class === "plans")[0];
  assert.deepEqual(nodes(column, card)[0].props.picks, [0]);
  assert.equal(nodes(nodes(tree, n => n.props?.class === "chat-foot")[0], card).length, 0);
  for (const state of [{ chat: { ...chat, status: "working" } }, { chat, tab: "changes" }]) {
    snapshot(chatState(state));
    tree = ChatView({ id: "c" });
    assert.equal(nodes(tree, card).length, 0);
    assert.equal(nodes(tree, n => n.props?.class === "chat-main").length, 1);
  }
});

test("composer offers Auto", () => {
  snapshot(composerState());
  const tree = Composer({ draft: "test", placeholder: "Reply", roster: [], slot: "auto", onSend: async () => {} });
  const picker = nodes(tree, n => n.type === SlotPicker)[0];
  const choice = nodes(SlotPicker(picker.props), n => n.type === IconChoice)[0];
  assert.deepEqual(choice.props.options[0], { value: "auto", icon: "auto", color: undefined, label: "Auto" });
  assert.equal(choice.props.value, "auto");
});

test("effort slider uses model levels and maps steps to the native effort", async () => {
  const changes = [];
  snapshot(effortState({ catalog: { query: "chat=c", levels: ["low", "high"] }, draft: "low" }));
  const tree = EffortSlider({
    query: "chat=c", value: "low", disabled: false, onBusy() {},
    onChange: async value => { changes.push(value); },
  });
  const input = nodes(tree, n => n.type === "input")[0];
  assert.equal(input.props.max, 1);
  assert.equal(input.props.value, 0);
  assert.equal(input.props["aria-valuetext"], "Low");
  assert.equal(input.props.disabled, false);
  input.props.onChange({ currentTarget: { value: "1" } });
  await Promise.resolve();
  assert.deepEqual(changes, ["high"]);
  input.props.onChange({ currentTarget: { value: "0" } });
  await Promise.resolve();
  assert.deepEqual(changes, ["high"]);
});

test("unset effort shows the discovered level or Unknown without a default step", () => {
  for (const [defaultEffort, label, position] of [["high", "High", 1], ["", "Unknown", 0]]) {
    snapshot(effortState({ catalog: { query: "chat=c", levels: ["low", "high"], default: defaultEffort } }));
    const tree = EffortSlider({ query: "chat=c", value: "", disabled: false, onBusy() {}, onChange: async () => {} });
    const input = nodes(tree, n => n.type === "input")[0];
    assert.equal(input.props["aria-valuetext"], label);
    assert.equal(input.props.value, position);
    assert.equal(input.props.max, 1);
    assert.equal(input.props.disabled, false);
  }
});

test("effort positions persist and map linearly across model level counts", async () => {
  storage.delete("exo.effort.position");
  assert.equal(preferredEffort(["low", "medium", "high"], "low"), "low");
  assert.equal(preferredEffort(["low", "medium", "high"]), "medium");
  assert.equal(preferredEffort([]), "");
  assert.equal(preferredEffort(["only"], "", 1), "only");
  assert.equal(preferredEffort(["a", "b", "c"], "", 0.75), "c");
  snapshot(effortState({ catalog: { query: "chat=c", levels: ["a", "b", "c", "d", "e"] }, draft: "a" }));
  const tree = EffortSlider({ query: "chat=c", value: "a", disabled: false, onBusy() {}, onChange: async () => {} });
  await nodes(tree, n => n.type === "input")[0].props.onChange({ currentTarget: { value: "2" } });
  await Promise.resolve();
  assert.equal(effortPosition(), 0.5);
  assert.equal(preferredEffort(["low", "medium", "high"], "high"), "medium");
  storage.set("exo.effort.position", "broken");
  assert.equal(effortPosition(), null);
  storage.delete("exo.effort.position");
});

test("new-chat initialization submits the remembered effort before releasing busy", async () => {
  const previousFetch = globalThis.fetch;
  storage.set("exo.effort.position", "1");
  globalThis.fetch = async () => ({ ok: true, json: async () => ({ levels: ["low", "high"], default: "low" }) });
  const events = [];
  try {
    captureEffects();
    snapshot(effortState());
    EffortSlider({ query: "project=p", value: "", disabled: false,
      onBusy: value => events.push(value), onChange: async value => events.push(value) });
    const cleanup = mountEffects();
    for (let i = 0; i < 10; i++) await Promise.resolve();
    assert.deepEqual(events, [true, "high", false]);
    cleanup();
  } finally {
    globalThis.fetch = previousFetch;
    storage.delete("exo.effort.position");
  }
});

// pressEnter presses Enter in a composer's box and reports whether it sent.
async function pressEnter(state) {
  let sent = false;
  snapshot(composerState(state));
  const tree = Composer({ draft: "test", placeholder: "Reply", onSend: async () => { sent = true; } });
  nodes(tree, n => n.type === "textarea")[0].props.onKeyDown(keyEvent({ key: "Enter", ctrlKey: false }));
  await Promise.resolve();
  return sent;
}

test("Enter sends", async () => {
  assert.equal(await pressEnter({ text: "hello" }), true);
});

test("the codeword matches across case, spacing and punctuation, and leaves the rest", () => {
  const c = { on: true, prefix: "computer", phrase: "send message" };
  assert.equal(withoutCodeword("Fix the bug. Computer, send message.", c), "Fix the bug.");
  assert.equal(withoutCodeword("fix it computersendmessage", c), "fix it");
  assert.equal(withoutCodeword("first COMPUTER  send-message then more", c), "first then more");
  assert.equal(withoutCodeword("computer send message", c), "");
  assert.equal(withoutCodeword("computer, please send message", c), null);
  assert.equal(withoutCodeword("computer send messag", c), null);
  assert.equal(withoutCodeword("computer send message", { ...c, on: false }), null);
  assert.equal(withoutCodeword("anything", { ...c, prefix: " ", phrase: "!" }), null);
});

test("the codeword is a browser preference with defaults", () => {
  assert.deepEqual(codeword(), { on: true, prefix: "computer", phrase: "send message" });
  setCodeword({ on: false, prefix: "exo", phrase: "go" });
  assert.deepEqual(codeword(), { on: false, prefix: "exo", phrase: "go" });
  storage.set("exo.codeword", "broken json");
  assert.equal(codeword().prefix, "computer");
  setCodeword(null);
  assert.equal(codeword().on, true);
});

test("a preview's header line follows its state", () => {
  assert.equal(previewStatus(undefined).text, "");
  assert.equal(previewStatus({ running: true, up: false }).text, "Preview starting…");
  const up = previewStatus({ running: true, up: true, url: "https://home:4000/", warn: "Reachable only on Home's machine: no public host" });
  assert.equal(up.text, "Preview up");
  assert.match(up.title, /only on Home/);
  const ports = previewStatus({ running: true, up: true, url: "https://home:4000/", ports: { GRPC_PORT: "https://home:4001/" } });
  assert.match(ports.title, /tailnet\nGRPC_PORT: https:\/\/home:4001\//);
  const shown = { running: true, up: true, url: "https://home:4000/", address: "https://home:7801/", shows: "2612-c1" };
  assert.match(previewStatus(shown, "2612-c1").title, /address https:\/\/home:7801\/ shows this chat$/);
  assert.match(previewStatus(shown, "2612-c2").title, /shows chat #c1$/);
  assert.equal(previewStatus({ running: false, up: false, error: "Stopped." }).text, "Preview stopped");
  const failed = previewStatus({ running: false, up: false, error: "The preview command exited: exit status 2\nmake: *** error" });
  assert.equal(failed.text, "Preview: The preview command exited: exit status 2");
  assert.match(failed.title, /make/);
});

test("preview controls link to a live server and offer start, restart and stop", () => {
  const labels = (chat, open = true) =>
    nodes(PreviewControls({ chat, open }), n => n.type === "a" || n.type === "button").map(n => n.props.children);
  assert.deepEqual(labels({ id: "c1" }), ["Start preview"]);
  assert.deepEqual(labels({ id: "c1" }, false), []);
  assert.deepEqual(labels({ id: "c1", preview: { running: true, up: false } }), ["Restart preview", "Stop preview"]);
  const live = { id: "c1", preview: { running: true, up: true, url: "https://home:4000/" } };
  assert.deepEqual(labels(live), ["Open preview", "Restart preview", "Stop preview"]);
  const link = nodes(PreviewControls({ chat: live, open: true }), n => n.type === "a")[0];
  assert.equal(link.props.href, "https://home:4000/");
  assert.equal(link.props.target, "_blank");
  assert.deepEqual(labels({ id: "c1", preview: { running: true, up: true, url: "https://home:4000/" } }, false), ["Open preview"]);
  // The project's address links while it shows this chat, else offers to.
  const addressed = (shows) => ({ id: "c1", preview: { running: true, up: true, url: "https://home:4000/", address: "https://home:7801/", shows } });
  assert.deepEqual(labels(addressed("c1"), false), ["Open preview", "Project address"]);
  assert.equal(nodes(PreviewControls({ chat: addressed("c1"), open: false }), n => n.type === "a")[1].props.href, "https://home:7801/");
  assert.deepEqual(labels(addressed("x-c2"), false), ["Open preview", "Show at project address"]);
  assert.match(nodes(PreviewControls({ chat: addressed("x-c2"), open: false }), n => n.type === "button")[0].props.title, /shows chat #c2 now/);
});

test("opening preview tabs is a device preference that falls back to a toast", () => {
  const ev = { preview: { chat: "c1", project: "p", url: "https://home:4000/" } };
  assert.equal(previewEvent(ev), true);
  assert.equal(previewEvent({ tasks: true }), false);
  assert.equal(previewEvent({ preview: {}, seq: 1 }), false);
  const opened = [];
  const opener = (url, name) => { opened.push([url, name]); return {}; };
  assert.equal(previewAutoOpen(), false);
  previewCameUp(ev, opener);
  assert.deepEqual(opened, []);
  setPreviewAutoOpen(true);
  assert.equal(previewAutoOpen(), true);
  previewCameUp(ev, opener);
  assert.deepEqual(opened, [["https://home:4000/", "exo-preview-c1"]]);
  previewCameUp(ev, () => null);
  assert.deepEqual(opened.length, 1);
  setPreviewAutoOpen(false);
  assert.equal(previewAutoOpen(), false);
});

// typeInto types into a composer's box and reports what it sent.
async function typeInto(value, state = {}) {
  const sent = [];
  snapshot(composerState(state));
  const tree = Composer({ draft: "codeword", placeholder: "Reply", status: state.status,
    onSend: async (...args) => { sent.push(args); } });
  nodes(tree, n => n.type === "textarea")[0].props.onInput({ currentTarget: { value } });
  await Promise.resolve();
  return sent;
}

test("typing the codeword sends the draft without it, through the usual checks", async () => {
  const image = { mime: "image/png", data: "test" };
  assert.deepEqual(await typeInto("ship it computer send message", { images: [image] }), [["ship it", [image], [], undefined, true]]);
  assert.deepEqual(await typeInto("ship it computer send"), []);
  assert.deepEqual(await typeInto("computer send message", { status: "working" }), []);
  assert.deepEqual(await typeInto("computer send message"), []);
  setCodeword({ on: false, prefix: "computer", phrase: "send message" });
  assert.deepEqual(await typeInto("ship it computer send message"), []);
  setCodeword(null);
  storage.delete("exo.draft.codeword");
});

// dictationBox renders a composer whose box records blur and focus calls.
function dictationBox(sent) {
  snapshot(composerState());
  const tree = Composer({ draft: "dictation", placeholder: "Reply",
    onSend: async text => { sent.push(text); } });
  const box = nodes(tree, n => n.type === "textarea")[0];
  const textarea = { value: "", calls: [], blur() { this.calls.push("blur"); }, focus() { this.calls.push("focus"); } };
  box.ref.current = textarea;
  return { box, textarea, event: { currentTarget: textarea } };
}

test("the send codeword sends mid-composition and drops what dictation commits after", async () => {
  for (const [inputAfterEnd, finalText] of [
    [false, "Interim. Computer, send message. Interim."],
    [true, "Interim. Computer, send message. Interim."],
    [true, "Final without the codeword."],
  ]) {
    const sent = [];
    const { box, textarea, event } = dictationBox(sent);
    box.props.onCompositionStart(event);
    textarea.value = "Interim. Computer, send message.";
    box.props.onInput({ ...event, isComposing: true });
    assert.deepEqual(sent, ["Interim."]);
    assert.equal(textarea.value, "");
    assert.deepEqual(textarea.calls, ["blur", "focus"]);

    if (!inputAfterEnd) {
      textarea.value = finalText;
      box.props.onInput({ ...event, isComposing: true });
    }
    box.props.onCompositionEnd(event);
    if (inputAfterEnd) {
      textarea.value = finalText;
      box.props.onInput({ ...event, isComposing: false });
    }
    await new Promise(resolve => setTimeout(resolve, 0));
    assert.deepEqual(sent, ["Interim."]);
    assert.equal(textarea.value, "");

    // Typing after the grace period is kept.
    await new Promise(resolve => setTimeout(resolve, 300));
    textarea.value = "next";
    box.props.onInput({ ...event, isComposing: false });
    assert.equal(textarea.value, "next");
  }
  storage.delete("exo.draft.dictation");
});

test("the send codeword still sends from committed text, and Enter is left to composition", async () => {
  for (const inputAfterEnd of [false, true]) {
    const sent = [];
    const { box, textarea, event } = dictationBox(sent);
    box.props.onCompositionStart(event);
    textarea.value = "Interim";
    box.props.onInput({ ...event, isComposing: true });
    box.props.onKeyDown(keyEvent({ key: "Enter", isComposing: true, preventDefault: assert.fail }));
    assert.deepEqual(sent, []);
    textarea.value = "Final. Computer, send message.";
    if (!inputAfterEnd) box.props.onInput({ ...event, isComposing: false });
    box.props.onCompositionEnd(event);
    if (inputAfterEnd) box.props.onInput({ ...event, isComposing: false });
    await new Promise(resolve => setTimeout(resolve, 0));
    assert.deepEqual(sent, ["Final."]);
    assert.equal(textarea.value, "");
  }
});

test("Enter clears the draft at once, sends once, and a failed send restores it", async () => {
  let finish;
  const sent = [];
  snapshot(composerState({ text: "hello" }));
  const tree = Composer({ draft: "once", placeholder: "Reply",
    onSend: (text) => { sent.push(text); return new Promise((_, reject) => { finish = reject; }); } });
  const box = nodes(tree, n => n.type === "textarea")[0];
  const textarea = { value: "hello" };
  box.ref.current = textarea;
  localStorage.setItem("exo.draft.once", "hello");
  box.props.onKeyDown(keyEvent({ key: "Enter", ctrlKey: false }));
  assert.equal(textarea.value, "");
  assert.equal(localStorage.getItem("exo.draft.once"), null);
  box.props.onKeyDown(keyEvent({ key: "Enter", ctrlKey: false }));
  assert.deepEqual(sent, ["hello"]);
  finish(new Error("offline"));
  await new Promise(resolve => setImmediate(resolve));
  assert.equal(localStorage.getItem("exo.draft.once"), "hello");
  box.props.onKeyDown(keyEvent({ key: "Enter", ctrlKey: false }));
  assert.deepEqual(sent, ["hello", "hello"]);
  localStorage.removeItem("exo.draft.once");
});

test("a draft sends only with content, no live turn, and nothing saving", () => {
  const draft = { text: "hello", images: [], picked: 0, saving: false };
  assert.equal(canSend(draft), true);
  assert.equal(canSend({ ...draft, text: "  " }), false);
  assert.equal(canSend({ ...draft, text: "", images: [{ mime: "image/png", data: "x" }] }), true);
  assert.equal(canSend({ ...draft, text: "", picked: 1 }), true);
  assert.equal(canSend({ ...draft, status: "working" }), false);
  assert.equal(canSend({ ...draft, saving: true }), false);
});

test("restoring a failed start preserves an empty context and protects a newer draft", () => {
  const draft = "project.restore-start";
  const key = `exo.draft.${draft}`;
  const contextKey = `exo.ctx.${draft}`;
  const message = { text: "First message", images: [], context: [] };
  try {
    localStorage.setItem(key, "Newer message");
    assert.equal(restoreDraft(draft, message), false);
    assert.equal(localStorage.getItem(key), "Newer message");
    assert.equal(localStorage.getItem(contextKey), null);

    localStorage.removeItem(key);
    assert.equal(restoreDraft(draft, message), true);
    assert.equal(localStorage.getItem(key), "First message");
    assert.equal(localStorage.getItem(contextKey), "[]");
  } finally {
    localStorage.removeItem(key);
    localStorage.removeItem(contextKey);
  }
});

test("LOC lines: languages reaching 2% of the peak, largest now first, the rest as Other", () => {
  const pt = (by_lang) => ({ commit: "", time: 0, total: Object.values(by_lang).reduce((a, b) => a + b, 0), by_lang });
  const pts = [pt({ Go: 100 }), pt({ Go: 900, TypeScript: 1000, CSS: 10, Shell: 5 })];
  const lines = langLines(pts);
  assert.deepEqual(lines, ["TypeScript", "Go", "Other"]);
  assert.equal(langCount(pts[1], "Other", lines), 15);
  assert.deepEqual(langLines([pt({ Go: 5 }), pt({ Go: 9 })]), []);
});

test("sync label: divergence first, then what's left to move, then when it last matched", () => {
  assert.equal(syncLabel(undefined), "syncing with GitHub");
  assert.equal(syncLabel({ ahead: 2, behind: 3 }), "diverged from GitHub");
  assert.equal(syncLabel({ ahead: 2, behind: 0 }), "2 to push");
  assert.equal(syncLabel({ ahead: 0, behind: 3 }), "3 to pull");
  assert.equal(syncLabel({ ahead: 0, behind: 0, synced: Date.now() }), "synced just now");
  assert.equal(syncLabel({ ahead: 0, behind: 0, error: "offline" }), "not synced yet");
  assert.equal(syncLabel({ ahead: 2, behind: 0, public: true }), "2 not on GitHub yet");
  assert.ok(canPush({ ahead: 2, behind: 0, public: true }));
  assert.ok(!canPush({ ahead: 2, behind: 0 }), "private repos push on their own");
  assert.ok(!canPush({ ahead: 2, behind: 1, public: true }), "a diverged base reconciles first");
  assert.ok(!canPush(undefined));
});

test("the run bar names running tools first, then what the model is producing", () => {
  const chat = { id: "c", status: "working", since: 1 };
  const user = { role: "user", text: "go", time: 100 };
  const tool = (name, input, end) => ({ name, input, start: 110, end });
  const reply = (tools, text = "") => ({ role: "assistant", text, tools });
  assert.deepEqual(runState(chat, [user], 500), { doing: "Working", details: [], blocked: false, start: 100 });
  const live = [reply([], "Old turn"), user,
    reply([tool("Read", "a.go", 120), tool("Bash", "make\n&& test")], "Investigating.\n\nChecking tests"),
    reply([{ ...tool("Bash", "go test"), description: "Run authentication tests" }])];
  const state = runState({ ...chat, phase: { kind: "writing" } }, live, 2110);
  assert.equal(state.doing, "Running 2 tools");
  assert.deepEqual(state.details, [
    { label: "Bash make", elapsed: "2s" },
    { label: "Run authentication tests", elapsed: "2s" },
  ]);
  assert.equal(runState(chat, [user, reply([tool("mcp__exo__search", "q")])], 500).doing, "Running search");
  const done = [user, reply([tool("Read", "a.go", 120)], "Commentary is in the messages already")];
  assert.equal(runState(chat, done, 500).doing, "Working");
  for (const [phase, doing] of [
    [{ kind: "waiting" }, "Waiting for the model"],
    [{ kind: "thinking" }, "Thinking"],
    [{ kind: "writing" }, "Writing reply"],
    [{ kind: "calling", tool: "Edit" }, "Preparing Edit call"],
    [{ kind: "calling" }, "Preparing a tool call"],
  ])
    assert.equal(runState({ ...chat, phase }, done, 500).doing, doing);
  assert.deepEqual(runState({ ...chat, status: "blocked", phase: { kind: "thinking" } }, live, 500), {
    doing: "Waiting on you", details: [], blocked: true, start: 100,
  });
  assert.equal(runState(chat, [], 500).start, 1);
});

test("unsupported, loading, failed, and live effort controls are disabled", () => {
  for (const [catalog, disabled] of [
    [{ query: "chat=c", levels: [] }, false],
    [null, false],
    [{ query: "other", levels: ["high"] }, false],
    [{ query: "chat=c", levels: [], error: "offline" }, false],
    [{ query: "chat=c", levels: ["high"] }, true],
  ]) {
    snapshot(effortState({ catalog }));
    const tree = EffortSlider({ query: "chat=c", value: "", disabled, onBusy() {}, onChange: async () => {} });
    assert.equal(nodes(tree, n => n.type === "input")[0].props.disabled, true);
  }
});

function keyEvent(overrides = {}) {
  return { key: "d", ctrlKey: true, altKey: false, shiftKey: false, metaKey: false,
    isComposing: false, repeat: false, preventDefault() {}, stopImmediatePropagation() {}, ...overrides };
}

test("quota durations match across agents", () => {
  for (const [name, expected] of [["300m", "5h"], ["10080m", "7d"], ["five_hour", "5h"], ["seven_day", "7d"], ["90m", "90m"], ["120m", "2h"], ["other_limit", "other limit"]]) {
    assert.equal(quotaName(name), expected);
  }
});

test("chat action shortcuts work while typing and reject repeats and extra modifiers", () => {
  for (const [code, action] of Object.entries({KeyM: "merge", KeyW: "close", KeyR: "reopen", KeyD: "diff", KeyQ: "quote"})) {
    const event = {altKey: true, code};
    assert.equal(chatShortcut(event), action);
    for (const flag of ["repeat", "metaKey", "ctrlKey", "shiftKey", "isComposing"]) assert.equal(chatShortcut({...event, [flag]: true}), undefined);
    assert.equal(chatShortcut({...event, altKey: false}), undefined);
  }
});

test("quoting a selection appends a blockquote to the draft and leaves an empty selection alone", () => {
  assert.equal(quoteText("one\n\ntwo  \r\n", ""), "> one\n>\n> two\n\n");
  assert.equal(quoteText("  reply  ", "note \n"), "note\n\n> reply\n\n");
  assert.equal(quoteText(" \n ", "keep"), "keep");
});

test("a stage's summary gets its own line on the request card", () => {
  const review = {stage: "second", threshold: 0.8, outcome: "deferred", safety: 0.5};
  const lines = r => nodes(StageReview({review: r}), n => n.type === "p");
  assert.equal(lines(review).length, 1);
  const withSummary = lines({...review, summary: "Deletes the build folder."});
  assert.equal(withSummary.length, 2);
  assert.equal(withSummary[1].props.children, "Deletes the build folder.");
});

test("proposal click focuses reply and Enter submits without toggling", () => {
  const selections = [], replies = [];
  const proposal = {multi: true, options: [{value: "a", label: "A"}, {value: "b", label: "B"}]};
  const tree = ProposalCard({proposal, picks: [0], setPicks: p => selections.push(p), reply: s => replies.push(s)});
  const buttons = nodes(tree, n => n.type === "button");
  buttons[1].props.onClick();
  assert.deepEqual(selections, [[0, 1]]);
  assert.deepEqual(replies, [false]);
  buttons[0].props.onClick();
  assert.deepEqual(selections[1], []);
  let prevented = 0;
  buttons[0].props.onKeyDown({key: "Enter", preventDefault: () => prevented++});
  assert.equal(prevented, 1);
  assert.equal(replies.at(-1), true);
  assert.equal(selections.length, 2);
  buttons[0].props.onKeyDown({key: " ", preventDefault: () => prevented++});
  buttons[0].props.onKeyDown({key: "Enter", repeat: true, preventDefault: () => prevented++});
  assert.equal(replies.length, 3);
});

test("commit rows expose a native expandable full message", () => {
 const row = CommitRow({commit:{sha:"1234567890",title:"A title",body:"Full body\nmore",adds:4,dels:2,time:1000}});
 assert.equal(row.type,"details");
 assert.equal(row.props.children[0].type,"summary");
 assert.match(JSON.stringify(row),/Full body/);
 assert.match(JSON.stringify(row),/12345678/);
});

test("edit bars fill one block per power of ten up to the limit", () => {
 assert.deepEqual(editFills(0, 4), [0, 0, 0, 0]);
 assert.ok(editFills(1, 4)[0] > 0);
 assert.deepEqual(editFills(100, 4), [1, 1, 0, 0]);
 assert.deepEqual(editFills(10, 3), [1, 0, 0]);
 assert.ok(Math.abs(editFills(500, 4)[2] - Math.log10(5)) < 1e-9);
 assert.deepEqual(editFills(50000, 4), [1, 1, 1, 1]);
 const bars = EditBars({adds:100,dels:10001,blocks:4});
 const tracks = nodes(bars, n => n.props?.class?.startsWith?.("edit-track"));
 assert.equal(tracks[0].props.class, "edit-track edit-add");
 assert.equal(tracks[1].props.class, "edit-track edit-del over");
 assert.equal(nodes(tracks[0], n => n.type === "i").map(n => n.props.style.width).join(), "100%,100%,0%,0%");
 assert.equal(nodes(EditBars({adds:1,dels:1,blocks:6}), n => n.props?.class === "edit-block").length, 12);
 assert.equal(bars.props["aria-label"], "100 additions, 10001 deletions, over the 10,000 line limit");
});

test("history spacing and hover share commit and elapsed-time positions", () => {
  const points = [0, 10, 100].map(time => ({ time }));
  const commits = historyPositions(points, "commits");
  const times = historyPositions(points, "time");
  assert.equal(commits[1], (commits[0] + commits[2]) / 2);
  assert.ok(Math.abs(times[1] - times[0] - (times[2] - times[0]) / 10) < 1e-9);
  assert.equal(historyNearest(times, times[1] + 1), 1);
  assert.equal(historyNearest(times, -100), 0);
  assert.equal(historyNearest(times, 900), 2);
  assert.deepEqual(historyPositions([{time: 1}, {time: 1}], "time"), historyPositions([{time: 1}, {time: 1}], "commits"));
  assert.deepEqual(historyPositions([], "time"), []);
  // Sampled points sit at their commit's position in history.
  const sampled = historyPositions([{ n: 1, time: 0 }, { n: 3, time: 1 }, { n: 9, time: 2 }], "commits");
  assert.ok(Math.abs(sampled[1] - sampled[0] - (sampled[2] - sampled[0]) / 4) < 1e-9);
});

 test("task heartbeats do not invalidate project data", () => {
   assert.equal(taskOnlyEvent({tasks:true}), true);
   assert.equal(taskOnlyEvent({chat:{}}), false);
   assert.equal(taskOnlyEvent({tasks:true, projects:true}), false);
 });
 test("history refresh preserves loaded depth and pagination sentinel", async () => {
   const commits = Array.from({length:75}, (_, i) => ({sha:String(i)}));
   const calls = [];
   const page = async skip => { calls.push(skip); return commits.slice(skip, skip+31); };
   assert.deepEqual(await historyRows(page,60), commits.slice(0,61));
   assert.deepEqual(calls,[0,30]);
   assert.deepEqual(await historyRows(page,90),commits);
   await assert.rejects(historyRows(async () => { throw Error("offline"); },30), /offline/);
 });

test("workflow actions require a selection to approve", () => {
 assert.deepEqual(workflowActions({}, []).map(a => a.value), ["propose"]);
 assert.ok(workflowActions({proposal: {plan: true}}, []).every(a => a.disabled));
 assert.ok(workflowActions({proposal: {plan: true}}, [0]).every(a => !a.disabled));
 assert.deepEqual(workflowActions({mode: "implement"}, []).map(a => a.value), ["propose"]);
 assert.deepEqual(workflowActions({mode: "implement", proposal: {plan: false}}, []), []);
});


 test("archived projects are excluded from navigation without changing state", () => {
 const state = { projects: [{ slug: "a" }, { slug: "b", archived: true }, { slug: "c" }] };
 assert.deepEqual(activeProjects(state).map(p => p.slug), ["a", "c"]);
 assert.deepEqual(archivedProjects(state).map(p => p.slug), ["b"]);
 assert.equal(state.projects.length, 3);
 state.projects[1].archived = false;
 assert.deepEqual(activeProjects(state).map(p => p.slug), ["a", "b", "c"]);
 });


test("project checks default on, preserve independent choices and mark skipped results", async () => {
  const original = { disabled: ["readme"], readme_max_lines: 90 };
  assert.deepEqual(toggleCheck(original, "readme_length", false), {
    disabled: ["readme", "readme_length"], readme_max_lines: 90,
  });
  assert.deepEqual(toggleCheck(original, "readme", true), { disabled: [], readme_max_lines: 90 });
  assert.deepEqual(original.disabled, ["readme"]);
  const changes = [];
  const props = {
    project: { slug: "p", base: "main" },
    running: false, onRun: async () => {}, onFix: async () => {},
    onPolicy: async policy => changes.push(policy),
  };
  snapshot(projectChecksState());
  const view = ProjectChecks(props);
  const toggles = nodes(view, n => n.type === "input" && n.props.type === "checkbox");
  assert.equal(toggles.length, 14);
  assert.ok(toggles.every(n => n.props.checked));
  assert.equal(nodes(view, n => n.type === "input" && n.props.type !== "checkbox").length, 0);
  assert.equal(nodes(view, n => n.type === "select").length, 0);
  await toggles[0].props.onChange({ currentTarget: { checked: false } });
  assert.deepEqual(changes, [{ disabled: ["format"] }]);

  snapshot(projectChecksState());
  const modified = ProjectChecks({ ...props, project: { ...props.project, check_policy: original } });
  const checks = nodes(modified, n => n.type === "input" && n.props.type === "checkbox");
  assert.equal(checks[5].props.checked, false);
  assert.equal(checks[6].props.checked, true);
  // Unchecked checks dim instead of adding text, so the strip keeps its size.
  const labels = nodes(modified, n => n.type === "label");
  assert.equal(labels[5].props.class, "off");
  assert.equal(nodes(labels[5], n => n.props?.class === "sub").length, 0);

  const failed = { ok: false, steps: [{ step: "lint", ok: false, output: "bad" }] };
  snapshot(projectChecksState());
  const closed = ProjectChecks({ ...props, result: failed });
  assert.equal(nodes(closed, n => n.props?.class === "check-results").length, 0);
  snapshot(projectChecksState({ open: true }));
  const opened = ProjectChecks({ ...props, result: failed });
  assert.equal(nodes(opened, n => n.props?.class === "check-results").length, 1);

  snapshot(projectChecksState({ saving: true }));
  const pending = ProjectChecks(props);
  assert.equal(nodes(pending, n => n.type === "fieldset")[0].props.disabled, true);
  assert.ok(nodes(pending, n => n.type === "button").every(n => n.props.disabled));
  const result = Checks({ result: { steps: [{ step: "format", ok: true, skipped: true }] } });
  const text = nodes(result, n => n.type === "b")[0].props.children.flat().join("");
  assert.match(text, /skipped/);
  assert.ok(!text.includes("✓"));
});

test("activity buckets preserve partial UTC weeks, quiet days and usage categories", () => {
  const range = presetRange(30, "2024-03-09");
  assert.equal(range.from, "2024-02-09");
  const commits = [{date: "2024-02-11", count: 3}, {date: "2024-02-12", count: 1}];
  const usage = [{date:"2024-02-11", turns:1, input:3, output:4, cache_read:90, cache_write:5}];
  const weeks = activityBuckets(range, 160, commits, usage);
  assert.equal(weeks.unit, "week");
  assert.equal(weeks.buckets[0].date, range.from);
  assert.equal(weeks.buckets[0].end, "2024-02-11");
  assert.equal(weeks.buckets[0].cache_read, 90);
  assert.equal(weeks.buckets[1].count, 1);
  assert.equal(weeks.buckets.at(-1).end, range.to);
  const daily = activityBuckets(range, 600, commits, usage);
  assert.equal(daily.buckets.length, 30);
  assert.equal(daily.buckets[0].count, 0);
  assert.equal(daily.buckets.reduce((sum,b)=>sum+b.count,0), 4);
  const months = activityBuckets({from:"2023-12-28",to:"2024-12-19"},240,commits,usage);
  assert.equal(months.unit, "month");
  assert.equal(months.buckets[2].end, "2024-02-29");
  assert.equal(months.buckets[2].count, 4);
  const friction = [{date:"2024-02-12", denied:2, dismissed:0, unmerged:1}, {date:"2024-03-01", denied:0, dismissed:1, unmerged:0}];
  const withFriction = activityBuckets(range, 160, commits, usage, friction);
  assert.equal(withFriction.buckets[1].denied, 2);
  assert.equal(withFriction.buckets[1].unmerged, 1);
  assert.equal(withFriction.buckets.reduce((sum,b)=>sum+b.dismissed,0), 1);
  assert.equal(weeks.buckets[1].denied, 0);
});

test("friction review prompt lists corrections with their chats and asks for common causes", () => {
  const prompt = frictionReviewPrompt({from:"2024-02-09",to:"2024-03-09"}, [
    {kind:"denied", time:Date.UTC(2024,1,12), chat:"c1", title:"Build fix", detail:"rm -rf dist"},
    {kind:"unmerged", time:Date.UTC(2024,2,1), chat:"c2", title:"", detail:"2 commits not landed"},
  ]);
  assert.match(prompt, /from 2024-02-09 to 2024-03-09/);
  assert.match(prompt, /common/);
  assert.match(prompt, /- 2024-02-12 denied \(chat c1: Build fix\): rm -rf dist/);
  assert.match(prompt, /- 2024-03-01 closed unmerged \(chat c2\): 2 commits not landed/);
});

test("slot shapes swap on reuse, colors can repeat, fill the first unused one and step with wrapping", () => {
  const roster = [
    { name: "a", agent: "claude", model: "haiku", icon: "circle", color: "teal" },
    { name: "b", agent: "claude", model: "opus", icon: "slash", color: "violet" },
  ];
  assert.deepEqual(wear(roster, 0, "icon", "slash").map((s) => s.icon), ["slash", "circle"]);
  assert.deepEqual(wear(roster, 1, "icon", "square").map((s) => s.icon), ["circle", "square"]);
  assert.deepEqual(wear(roster, 1, "color", "teal").map((s) => s.color), ["teal", "teal"]);
  assert.deepEqual(wear(roster, 1, "color", "pink").map((s) => s.color), ["teal", "pink"]);
  assert.equal(unused(roster, "icon"), "triangle");
  assert.equal(unused(roster, "color"), "gold");
  assert.equal(stepSlot(["auto", "a", "b"], "b", 1), "auto");
  assert.equal(stepSlot(["auto", "a", "b"], "auto", -1), "b");
  assert.equal(stepSlot(["auto", "a", "b"], "gone", 1), "auto");
  setRosterIcons(roster);
  assert.equal(SlotMark({ name: "b" }).props.icon, "slash");
  assert.equal(SlotMark({ name: "b" }).props.label, "b");
  assert.equal(SlotMark({ name: "b" }).props.color, "violet");
  const named = SlotMark({ name: "b", named: true });
  assert.equal(named.props.children[0].props.icon, "slash");
  assert.equal(named.props.children[1], "b");
  assert.equal(SlotMark({ name: "renamed" }).props.children, "renamed");
  const running = RunningSlots({
    chats: [
      { id: "1", slot: "a", status: "working" },
      { id: "2", slot: "b", status: "idle" },
      { id: "3", slot: "gone", status: "working" },
    ],
  });
  assert.equal(running.props.children[0], "running:");
  const icons = running.props.children[1].map((c) => c.type(c.props).props);
  assert.deepEqual(icons.map((p) => p.icon), ["circle", "default"]);
  assert.equal(icons[1].label, "Runs on gone, no longer in the roster");
  assert.equal(RunningSlots({ chats: [{ id: "2", slot: "b", status: "idle" }] }), null);
});

test("work cycles its model by icon alone; started work skips Default and waits out a turn", () => {
  assert.equal(nextPin(["a", "b"], ""), "a");
  assert.equal(nextPin(["a", "b"], "b"), "");
  assert.equal(nextPin(["a", "b"], "removed"), "a");
  assert.equal(pinnable({ state: "queued" }), true);
  assert.equal(nextPin(["a", "b"], "b", true), "a");
  assert.equal(nextPin(["a", "b"], "removed", true), "a");
  assert.equal(pinnable({ state: "active", chat: "x", lane: "in_flight", status: "working" }), false);
  assert.equal(pinnable({ state: "active", chat: "x", lane: "in_flight", status: "needs_you" }), true);
  assert.equal(pinnable({ state: "active", chat: "x", lane: "stalled", status: "closed" }), true);
  assert.equal(pinnable({ state: "active", chat: "x", lane: "starting" }), false);
  assert.equal(pinnable({ state: "done", chat: "x" }), false);
  setRosterIcons([{ name: "a", agent: "claude", model: "opus", icon: "x" }]);
  const slotOf = (item) => {
    snapshot([]);
    const row = WorkRow({ item: { id: "w", title: "Go", project: "p", updated: 1, ...item }, reload: async () => {} });
    const lead = nodes(row, (n) => n.props?.class === "lead")[0];
    const el = lead.props.children[0];
    return el.type(el.props);
  };
  const ready = slotOf({ state: "queued", lane: "ready", slot: "a" });
  assert.equal(ready.type, "button");
  assert.equal(ready.props.children.props.icon, "x");
  assert.equal(slotOf({ state: "queued", lane: "ready" }).props.children.props.icon, "default");
  assert.equal(slotOf({ state: "active", lane: "starting", chat: "c" }), null);
  assert.equal(slotOf({ state: "active", lane: "starting", chat: "c", slot: "a" }).type, "span");
});

test("an MCP server round-trips through its draft and refuses a command that isn't a JSON array", () => {
  const server = { name: "cad", command: ["solidcraft-cli", "mcp"], projects: ["shop"], allowed: ["measure", "screenshot"] };
  const draft = toServerDraft(server);
  assert.equal(draft.command, '["solidcraft-cli","mcp"]');
  assert.equal(draft.allowed, "measure screenshot");
  assert.deepEqual(toServer(draft), server);
  assert.deepEqual(toServer({ ...draft, runs: "home" }), { ...server, host: true });
  assert.equal(toServerDraft({ name: "cad", host: true }).runs, "home");
  const onMac = { name: "cad", device: "mac.ts.net" };
  assert.deepEqual(toServer(toServerDraft(onMac)), onMac);
  assert.deepEqual(toServer({ name: "docs", command: "", url: " http://127.0.0.1:9000/mcp ", projects: [], allowed: " " }), {
    name: "docs",
    url: "http://127.0.0.1:9000/mcp",
  });
  assert.throws(() => toServer({ ...draft, command: "solidcraft-cli mcp" }), /JSON array/);
  assert.throws(() => toServer({ ...draft, command: "[1]" }), /strings/);
});
