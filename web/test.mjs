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
     contents: `export { Composer, canSend } from "./src/chat/composer";
      export { ChatView, ProposalCard, workflowActions, canMerge, chatShortcut, runState, screenshots, atBottom, heldOnUpdate, sentAt } from "./src/chat/chat";
      export { markdownHTML, imageSource } from "./src/chat/markdown";
      export { EffortSlider, preferredEffort, effortPosition } from "./src/chat/effort";
      export { applyChatEvent } from "./src/chat/sync";
      export { historyRows, CommitRow, laneRows, langLines, langCount, historyPositions, historyNearest, syncLabel } from "./src/projects/project";
      export { activeProjects, sidebarOrder, parseRoute } from "./src/shared/navigation";
      export { taskOnlyEvent } from "./src/shared/events";
      export { ProjectChecks, toggleCheck } from "./src/projects/checks";
      export { EditBars, editWidth, Checks } from "./src/shared/components";
      export { runpodBar, untilShort, quotaName, agentTokens } from "./src/shared/format";
      export { fieldDraft, draftValues } from "./src/settings/fields";
      export { machineHealth, resourceText, uptime, containerGroups } from "./src/machines/machines";
      export { dismissable, taskActions, visibleWork, workStatus, WorkTable } from "./src/tasks/tasks";
      export * from "./src/speech/hotkey";
      export { Dictation as TestDictation } from "./src/speech/stt";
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
      // Dictation isn't exercised here; keep its browser-only runtime out.
      b.onResolve({ filter: /(?:^|\/)stt$/ }, () => ({ path: "stt", namespace: "snapshot" }));
      b.onLoad({ filter: /.*/, namespace: "snapshot" }, ({ path }) => ({
        contents: path === "hooks" ? hooks : `export class Dictation {
          static instances = [];
          constructor(text, state) { this.text = text; this.state = state; Dictation.instances.push(this); }
          start() { this.active = true; this.state("listening"); }
          stop() { this.active = false; this.state("off"); }
          finish() { this.active = false; return new Promise(resolve => { this.complete = resolve; }); }
        }`,
      }));
    },
  }],
});
const { ProjectChecks, toggleCheck, Checks, applyChatEvent, activeProjects, sidebarOrder, historyRows, taskOnlyEvent, EditBars, editWidth, CommitRow, Composer, canSend, ChatView, ProposalCard, workflowActions, canMerge, chatShortcut, runState, screenshots, atBottom, heldOnUpdate, sentAt, EffortSlider, preferredEffort, effortPosition, historyPositions, historyNearest, laneRows, langLines, langCount, syncLabel, runpodBar, untilShort, quotaName, parseRoute, agentTokens, fieldDraft, draftValues, snapshot, captureEffects, mountEffects, TestDictation,
  machineHealth, resourceText, uptime, containerGroups, dismissable, taskActions, visibleWork, workStatus, WorkTable, dictationHotkey, setDictationHotkey, recordHotkey, matchesHotkey, hotkeyLabel, markdownHTML, imageSource } = await import(
  `data:text/javascript;base64,${Buffer.from(outputFiles[0].text).toString("base64")}`
);
const storage = new Map();
globalThis.localStorage = {
  getItem: key => storage.get(key) ?? null,
  setItem: (key, value) => storage.set(key, value),
  removeItem: key => storage.delete(key),
};

// Hook state by name. The mock's useState hands out snapshot values in call
// order, so each component's order lives here and nowhere else.
const composerState = ({ items = [], text = "", images = [], drag = false, busy = false, effortBusy = false,
  finishing = false } = {}) => [items, text, images, drag, busy, effortBusy, finishing];
const chatState = ({ chat, msgs = [], tab = "chat", diff = "", busy = "", picks = [], held = null }) =>
  [chat, msgs, tab, diff, busy, picks, held];
const projectChecksState = ({ saving = false, open = false } = {}) => [saving, open];
const effortState = ({ catalog = null, draft = "", saving = false } = {}) => [catalog, draft, saving];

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

test("work actions keep approval explicit and never redispatch a linked chat", () => {
  assert.deepEqual(taskActions({ state: "pending" }), ["approve", "edit", "dismiss"]);
  assert.deepEqual(taskActions({ state: "queued" }), ["start", "edit", "dismiss"]);
  assert.deepEqual(taskActions({ state: "active", chat: "c" }), []);
  assert.deepEqual(taskActions({ state: "dismissed" }), []);
  const items = [{state: "pending"}, {state: "active", status: "done"}, {state: "dismissed"}, {state:"active",status:"closed"}];
  assert.deepEqual(visibleWork(items), [items[0],items[3]]);
  assert.equal(visibleWork(items,true).length,4);
  const queue = [{state:"pending"},{state:"queued"},{state:"queued",chat:"c"},{state:"dismissed"}];
  assert.deepEqual(dismissable(queue), [queue[0],queue[1]]);
  assert.equal(workStatus({state:"pending"}),"Needs approval");
  const tree = WorkTable({items:[{id:"w",title:"Return to x",project:"p",source_chat:"source",chat:"execution",state:"active",created:1}],state:null,reload:async()=>{}});
  assert.equal(nodes(tree,n=>n.type==="th").length,6);
  assert.deepEqual(nodes(tree,n=>n.type==="a").map(n=>n.props.href),["#/c/source","#/c/execution"]);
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
  const meter = { today: 3.5, cap: 20, burn: 0.69, pods: 1, orphans: 0 };
  assert.deepEqual(runpodBar(meter), { spent: "$3.50 of $20.00", pods: "1 pod · $0.69/h", warn: "" });
  assert.equal(runpodBar({ ...meter, pods: 0, burn: 0 }).pods, "No pods");
  assert.equal(runpodBar({ ...meter, orphans: 1 }).warn, "1 from ended chats");
  assert.equal(runpodBar({ ...meter, today: 25 }).warn, "Over the daily cap");
  assert.equal(runpodBar({ ...meter, orphans: 1, error: "RunPod: 401" }).warn, "Can't reach RunPod");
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

test("a settings section saves typed values, and only valid changes", () => {
  const fields = [
    { key: "n", label: "N", kind: "number", min: 1, max: 5 },
    { key: "t", label: "T", kind: "text", min: 0 },
    { key: "b", label: "B", kind: "bool", min: 0 },
  ];
  const saved = { n: 2, t: "x", b: false };
  const draft = fieldDraft(fields, saved);
  assert.deepEqual(draft, { n: "2", t: "x", b: false });
  assert.deepEqual(draftValues(fields, saved, draft), { values: saved, valid: true, changed: false });
  const next = draftValues(fields, saved, { ...draft, n: "4", t: " y " });
  assert.deepEqual(next, { values: { n: 4, t: "y", b: false }, valid: true, changed: true });
  assert.equal(draftValues(fields, saved, { ...draft, n: "6" }).valid, false);
  assert.equal(draftValues(fields, saved, { ...draft, n: "1.5" }).valid, false);
  assert.equal(draftValues(fields, saved, { ...draft, b: true }).changed, true);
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
});

test("a message's time shows the date only when it isn't today", () => {
  const sent = new Date(2026, 10, 7, 14, 32).getTime();
  assert.doesNotMatch(sentAt(sent, new Date(2026, 10, 7, 20, 0).getTime()), /Nov/);
  assert.match(sentAt(sent, new Date(2026, 10, 9, 9, 0).getTime()), /Nov/);
});

test("look's screenshots are found by the reference in its output", () => {
  const out = "http://127.0.0.1:5000/\nexo\n\n(exo screenshot 0123456789abcdef.png)";
  assert.deepEqual(screenshots(out), ["0123456789abcdef.png"]);
  assert.deepEqual(screenshots("(exo screenshot ../../etc.png)"), []);
  assert.deepEqual(screenshots(undefined), []);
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
    assert.deepEqual(labels, [tab === "chat" ? "Changes ⌥D" : "Chat ⌥D", "Run approval classifier", "Merge ⌥M", "Close ⌥W"]);
    const footer = nodes(tree, n => n.props?.class === "chat-foot")[0];
    assert.equal(nodes(footer, n => n.type === Composer).length, tab === "chat" ? 1 : 0);
  }
});

test("Merge requires commits and keeps its existing restrictions", () => {
  const chat = { id: "c", title: "Test", project: "exo", slot: "test", status: "idle", cost: 0 };
  const commits = [{ sha: "abc1234", title: "x", adds: 1, dels: 0 }];
  for (const [changes, enabled] of [
    [{}, false], [{ commits: [] }, false], [{ commits }, true],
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
  assert.equal(nodes(tree, n => n.type === "button" && n.props?.title === "Auto: Most short-term quota remaining").length, 1);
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

test("Enter clears the draft at once, sends once, and a failed send restores it", async () => {
  let finish;
  const sent = [];
  snapshot(composerState({ text: "hello" }));
  const tree = Composer({ draft: "once", placeholder: "Reply",
    onSend: (text) => { sent.push(text); return new Promise((_, reject) => { finish = reject; }); } });
  const box = nodes(tree, n => n.type === "textarea")[0];
  localStorage.setItem("exo.draft.once", "hello");
  box.props.onKeyDown(keyEvent({ key: "Enter", ctrlKey: false }));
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

test("branch lanes stack only when they overlap, and open lanes run to the end", () => {
  const lane = (from, to) => ({ name: "", status: "merged", from, to, count: 1, start: 0 });
  assert.deepEqual(laneRows([lane(0, 3), lane(1, 2), lane(4, 6), lane(3, -1)], 8), [0, 1, 0, 1]);
  assert.deepEqual(laneRows([lane(2, -1), lane(5, 6)], 8), [0, 1]);
  assert.deepEqual(laneRows([], 8), []);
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
});

test("the run bar combines current-turn commentary with concurrent tools", () => {
  const chat = { id: "c", status: "working", since: 1 };
  const user = { role: "user", text: "go", time: 100 };
  const tool = (name, input, end) => ({ name, input, start: 110, end });
  const reply = (tools, text = "") => ({ role: "assistant", text, tools });
  assert.deepEqual(runState(chat, [user], 500), { doing: "Working", details: [], blocked: false, start: 100 });
  const live = [reply([], "Old turn"), user,
    reply([tool("Read", "a.go", 120), tool("Bash", "make\n&& test")], "Investigating.\n\nChecking tests"),
    reply([{ ...tool("Bash", "go test"), description: "Run authentication tests" }])];
  const state = runState(chat, live, 2110);
  assert.equal(state.doing, "Checking tests");
  assert.deepEqual(state.details, [
    { label: "Bash make", elapsed: "2s" },
    { label: "Run authentication tests", elapsed: "2s" },
  ]);
  assert.equal(runState(chat, [user, reply([tool("Read", "a.go", 120)])], 500).doing, "Working");
  assert.equal(runState(chat, [user, reply([tool("Bash", "make")])], 500).doing, "Running tools");
  assert.deepEqual(runState({ ...chat, status: "blocked" }, live, 500), {
    doing: "Waiting on you", details: [], blocked: true, start: 100,
  });
  assert.equal(runState(chat, [...live, { ...user, time: 600 }], 700).doing, "Working");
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

test("dictation shortcut is opt-in, persisted, matched exactly, and clearable", () => {
  assert.equal(dictationHotkey(), null);
  const shortcut = recordHotkey(keyEvent());
  setDictationHotkey(shortcut);
  assert.deepEqual(dictationHotkey(), shortcut);
  assert.equal(hotkeyLabel(shortcut), "Ctrl + D");
  assert.equal(matchesHotkey(keyEvent({ key: "D" }), shortcut), true);
  for (const overrides of [{ shiftKey: true }, { ctrlKey: false }, { isComposing: true }, { key: "x" }]) {
    assert.equal(matchesHotkey(keyEvent(overrides), shortcut), false);
  }
  for (const overrides of [{ ctrlKey: false }, { key: "Control" }, { key: "Escape" }, { isComposing: true }]) {
    assert.equal(recordHotkey(keyEvent(overrides)), null);
  }
  setDictationHotkey(null);
  assert.equal(dictationHotkey(), null);
  storage.set("exo.stt.hotkey", "broken json");
  assert.equal(dictationHotkey(), null);
  storage.clear();
});

function mountMic({ onSend = async () => {}, onText = () => {}, target = { isConnected: true },
  status, text = "", images = [] } = {}) {
  snapshot(composerState({ text, images }));
  const tree = Composer({ draft: "dictation-test", placeholder: "Reply", status, onSend });
  tree.ref.current = target;
  const micNode = nodes(tree, n => typeof n.type === "function" && n.props?.onFinishing)[0];
  captureEffects();
  snapshot([]);
  const button = micNode.type({ ...micNode.props, onText: text => { micNode.props.onText(text); onText(text); } });
  const unmount = mountEffects();
  const cleanup = () => { target.isConnected = false; unmount(); };
  return { button, cleanup, tree, target };
}

test("shortcut stops, waits for final text, sends once; repeats and wrong panes are ignored", async () => {
  const listeners = new Set();
  globalThis.addEventListener = (_, fn) => listeners.add(fn);
  globalThis.removeEventListener = (_, fn) => listeners.delete(fn);
  let focused;
  globalThis.document = { activeElement: null, querySelector: () => focused };
  setDictationHotkey(recordHotkey(keyEvent()));
  const sent = [];
  const a = mountMic({ onSend: async (...args) => sent.push(args) });
  const b = mountMic();
  focused = a.target;
  const press = overrides => { for (const fn of listeners) fn(keyEvent(overrides)); };
  const before = TestDictation.instances.length;
  press({ repeat: true });
  assert.equal(TestDictation.instances.length, before);
  press();
  assert.equal(TestDictation.instances.length, before + 1);
  const mic = TestDictation.instances.at(-1);
  press();
  press();
  assert.equal(sent.length, 0);
  mic.text("last words");
  mic.complete(true);
  await new Promise(resolve => setImmediate(resolve));
  assert.equal(sent.length, 1);
  assert.equal(sent[0][0], "last words");
  // Focus moves the shortcut to the other pane, even after focus leaves its textarea.
  b.tree.props.onFocusIn();
  press();
  assert.equal(TestDictation.instances.length, before + 2);
  a.cleanup();
  b.cleanup();
  assert.equal(listeners.size, 0);
  setDictationHotkey(null);
});

test("hotkey submission includes existing text and attachments, but keeps drafts while the agent is busy", async () => {
  const listeners = new Set();
  globalThis.addEventListener = (_, fn) => listeners.add(fn);
  globalThis.removeEventListener = (_, fn) => listeners.delete(fn);
  let focused;
  globalThis.document = { activeElement: { closest: () => focused }, querySelector: () => focused };
  setDictationHotkey(recordHotkey(keyEvent()));
  const image = { mime: "image/png", data: "test" };
  for (const status of [undefined, "working", "blocked"]) {
    const sent = [];
    const text = [];
    const pane = mountMic({ status, text: "typed", images: [image],
      onText: said => text.push(said), onSend: async (...args) => sent.push(args) });
    focused = pane.target;
    const press = () => { for (const fn of listeners) fn(keyEvent()); };
    press();
    const mic = TestDictation.instances.at(-1);
    press();
    mic.text("spoken");
    mic.complete(true);
    await new Promise(resolve => setImmediate(resolve));
    assert.deepEqual(text, ["spoken"]);
    assert.deepEqual(sent, status ? [] : [["typed spoken", [image], []]]);
    pane.cleanup();
  }
  setDictationHotkey(null);
});

test("mic click stops without sending; transcription failure and unmount also prevent submission", async () => {
  const listeners = new Set();
  globalThis.addEventListener = (_, fn) => listeners.add(fn);
  globalThis.removeEventListener = (_, fn) => listeners.delete(fn);
  let focused;
  globalThis.document = { activeElement: null, querySelector: () => focused };
  setDictationHotkey(recordHotkey(keyEvent()));
  const sent = [];
  const press = () => { for (const fn of listeners) fn(keyEvent()); };
  for (const action of ["click", "failure", "unmount"]) {
    const pane = mountMic({ onSend: async text => sent.push(text) });
    focused = pane.target;
    press();
    const mic = TestDictation.instances.at(-1);
    if (action === "click") pane.button.props.onClick();
    else {
      press();
      if (action === "unmount") pane.cleanup();
      mic.text("partial text");
      mic.complete(action !== "failure");
    }
    await new Promise(resolve => setImmediate(resolve));
    pane.cleanup();
    assert.deepEqual(sent, []);
  }
  setDictationHotkey(null);
});

test("sending remains disabled while the shortcut finishes transcription", async () => {
  assert.equal(await pressEnter({ text: "hello", finishing: true }), false);
});

const sttBuild = await build({
  stdin: { contents: 'export { Dictation } from "./src/speech/stt";', resolveDir: import.meta.dirname },
  bundle: true, write: false, platform: "node", format: "esm",
  plugins: [{
    name: "speech-engine",
    setup(b) {
      b.onResolve({ filter: /^\.\/parakeet$/ }, () => ({ path: "engine", namespace: "speech-test" }));
      b.onLoad({ filter: /.*/, namespace: "speech-test" }, () => ({ contents: `
        export async function loadParakeet() {
          return { backend: "wasm", engine: { transcribe: pcm => globalThis.transcribeClip(pcm) } };
        }`,
      }));
    },
  }],
});
const { Dictation } = await import(`data:text/javascript;base64,${Buffer.from(sttBuild.outputFiles[0].text).toString("base64")}`);

test("real dictation flushes its last clip, waits for queued clips, and reports failures", async () => {
  let stopped = 0;
  Object.defineProperty(globalThis, "navigator", { configurable: true, value: {
    mediaDevices: { getUserMedia: async () => ({ getTracks: () => [{ stop: () => stopped++ }] }) },
  } });
  class AudioNode {
    gain = {};
    port = {};
    connect() { return this; }
  }
  globalThis.AudioWorkletNode = AudioNode;
  globalThis.AudioContext = class {
    sampleRate = 16000;
    audioWorklet = { addModule: async () => {} };
    createGain() { return new AudioNode(); }
    createMediaStreamSource() { return new AudioNode(); }
    async close() {}
  };
  // exo's settings say dictation uses Parakeet, which the build swaps for the fake engine.
  globalThis.fetch = async () => ({ ok: true, json: async () => [{ id: "speech", use: "parakeet", providers: [] }] });
  const waiting = [];
  globalThis.transcribeClip = () => new Promise((resolve, reject) => waiting.push({ resolve, reject }));
  const tick = () => new Promise(resolve => setImmediate(resolve));
  const speech = mic => {
    for (let i = 0; i < 100; i++) mic.frame(new Float32Array(320).fill(0.001));
    for (let i = 0; i < 25; i++) mic.frame(new Float32Array(320).fill(0.1));
  };
  const delivered = [];
  const errors = [];
  const mic = new Dictation(text => delivered.push(text), () => {}, e => errors.push(e));
  await mic.start();
  speech(mic);
  mic.endClip();
  speech(mic);
  let finished = false;
  const result = mic.finish().then(ok => { finished = true; return ok; });
  await tick();
  assert.equal(stopped, 1);
  assert.equal(finished, false);
  waiting.shift().resolve("first clip");
  await tick();
  assert.deepEqual(delivered, ["first clip"]);
  assert.equal(finished, false);
  waiting.shift().resolve("last clip");
  assert.equal(await result, true);
  assert.deepEqual(delivered, ["first clip", "last clip"]);
  assert.deepEqual(errors, []);

  const broken = new Dictation(() => {}, () => {}, e => errors.push(e));
  await broken.start();
  speech(broken);
  const failed = broken.finish();
  await tick();
  waiting.shift().reject(new Error("transcription failed"));
  assert.equal(await failed, false);
  assert.equal(errors.length, 1);

  const loading = new Dictation(() => {}, () => {}, e => errors.push(e));
  const starting = loading.start();
  assert.equal(await loading.finish(), false);
  await starting;
  assert.equal(loading.active, false);
});

test("quota durations match across agents", () => {
  for (const [name, expected] of [["300m", "5h"], ["10080m", "7d"], ["five_hour", "5h"], ["seven_day", "7d"], ["90m", "90m"], ["120m", "2h"], ["other_limit", "other limit"]]) {
    assert.equal(quotaName(name), expected);
  }
});

test("chat action shortcuts work while typing and reject repeats and extra modifiers", () => {
  for (const [code, action] of Object.entries({KeyM: "merge", KeyW: "close", KeyR: "reopen", KeyD: "diff"})) {
    const event = {altKey: true, code};
    assert.equal(chatShortcut(event), action);
    for (const flag of ["repeat", "metaKey", "ctrlKey", "shiftKey", "isComposing"]) assert.equal(chatShortcut({...event, [flag]: true}), undefined);
    assert.equal(chatShortcut({...event, altKey: false}), undefined);
  }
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

test("edit bars distinguish counts and cap at 1000", () => {
 assert.equal(editWidth(0), 0);
 assert.equal(editWidth(1), 64 * Math.sqrt(0.001));
 assert.ok(editWidth(100) > editWidth(10) * 3);
 assert.equal(editWidth(1000), 64);
 assert.equal(editWidth(10000), 64);
 const bars = EditBars({adds:10,dels:1001});
 const fills = nodes(bars, n => n.props?.class === "edit-add" || n.props?.class === "edit-del");
 assert.equal(fills[0].props.style.width, `${editWidth(10)}px`);
 assert.equal(fills[1].props.style.width, "64px");
 assert.equal(nodes(bars, n => n.type === "small").length, 1);
 assert.equal(bars.props["aria-label"], "10 additions, 1001 deletions");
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
 assert.deepEqual(workflowActions({mode: "implement"}, []), []);
});


 test("archived projects are excluded from navigation without changing state", () => {
 const state = { projects: [{ slug: "a" }, { slug: "b", archived: true }, { slug: "c" }], chats: [{ id: "1", project: "a" }, { id: "2", project: "b" }, { id: "3", project: "c" }] };
 assert.deepEqual(activeProjects(state).map(p => p.slug), ["a", "c"]);
 assert.deepEqual(sidebarOrder(state).map(c => c.id), ["1", "3"]);
 assert.equal(state.projects.length, 3);
 state.projects[1].archived = false;
 assert.deepEqual(sidebarOrder(state).map(c => c.id), ["1", "2", "3"]);
 });

test("machine health distinguishes stale and partial readings", () => {
  assert.equal(machineHealth({ ready: false, success: 10 }), "Unreachable · stale readings");
  assert.equal(machineHealth({ ready: false, success: 0 }), "Unreachable");
  assert.equal(machineHealth({ ready: true, errors: ["stats timed out"] }), "Connected · incomplete readings");
  assert.equal(machineHealth({ ready: true, errors: null }), "Connected");
  assert.equal(resourceText(null), "—");
  assert.equal(resourceText({ used: 2 ** 30, total: 2 ** 31 }), "1.0 / 2.0 GiB");
  assert.equal(resourceText({ used: 512 * 2 ** 20, total: 2 ** 31 }), "512 MiB / 2.0 GiB");
});

test("container uptime and grouping", () => {
  assert.equal(uptime(30_000), "<1m");
  assert.equal(uptime(12 * 60_000), "12m");
  assert.equal(uptime((3 * 60 + 12) * 60_000), "3h 12m");
  assert.equal(uptime((2 * 24 + 4) * 3_600_000 + 59_000), "2d 4h");
  const { running, stopped } = containerGroups([
    { id: "a", state: "running", started: 1, exited: 0 },
    { id: "b", state: "exited", started: 1, exited: 5 },
    { id: "c", state: "running", started: 9, exited: 0 },
    { id: "d", state: "created", started: 0, exited: 0 },
  ]);
  assert.deepEqual(running.map(c => c.id), ["c", "a"]);
  assert.deepEqual(stopped.map(c => c.id), ["b", "d"]);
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
  assert.equal(toggles.length, 7);
  assert.ok(toggles.every(n => n.props.checked));
  assert.equal(nodes(view, n => n.type === "input" && n.props.type !== "checkbox").length, 0);
  assert.equal(nodes(view, n => n.type === "select").length, 0);
  await toggles[0].props.onChange({ currentTarget: { checked: false } });
  assert.deepEqual(changes, [{ disabled: ["format"] }]);

  snapshot(projectChecksState());
  const modified = ProjectChecks({ ...props, project: { ...props.project, check_policy: original } });
  const checks = nodes(modified, n => n.type === "input" && n.props.type === "checkbox");
  assert.equal(checks[4].props.checked, false);
  assert.equal(checks[5].props.checked, true);
  // Unchecked checks dim instead of adding text, so the strip keeps its size.
  const labels = nodes(modified, n => n.type === "label");
  assert.equal(labels[4].props.class, "off");
  assert.equal(nodes(labels[4], n => n.props?.class === "sub").length, 0);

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
