// Focused component-logic tests without adding a DOM or browser dependency.
// Hooks supply state snapshots; JSX stays as Preact vnodes for inspection.
import assert from "node:assert/strict";
import test from "node:test";
import { build } from "esbuild";

const hooks = `
  let values = [];
  export function snapshot(next) { values = [...next]; }
  export function useState(initial) {
    return [values.length ? values.shift() : typeof initial === "function" ? initial() : initial, () => {}];
  }
  export const useRef = current => ({ current });
  export const useEffect = () => {};
  export const useCallback = fn => fn;
`;
const { outputFiles } = await build({
  stdin: {
    contents: `export { Composer } from "./src/composer";
      export { EffortSlider } from "./src/effort";
      export { snapshot } from "preact/hooks";`,
    resolveDir: import.meta.dirname,
  },
  bundle: true,
  write: false,
  platform: "node",
  format: "esm",
  plugins: [{
    name: "component-snapshots",
    setup(b) {
      b.onResolve({ filter: /^preact\/hooks$/ }, () => ({ path: "hooks", namespace: "snapshot" }));
      // Dictation isn't exercised here; keep its browser-only runtime out.
      b.onResolve({ filter: /^\.\/stt$/ }, () => ({ path: "stt", namespace: "snapshot" }));
      b.onLoad({ filter: /.*/, namespace: "snapshot" }, ({ path }) => ({
        contents: path === "hooks" ? hooks : "export class Dictation {}",
      }));
    },
  }],
});
const { Composer, EffortSlider, snapshot } = await import(
  `data:text/javascript;base64,${Buffer.from(outputFiles[0].text).toString("base64")}`
);
globalThis.localStorage = { getItem: () => null };

function nodes(node, predicate) {
  if (!node || typeof node !== "object") return [];
  if (Array.isArray(node)) return node.flatMap(child => nodes(child, predicate));
  return [...(predicate(node) ? [node] : []), ...nodes(node.props?.children, predicate)];
}

test("Think / Build toggle is visible and off when ideating mode is omitted", () => {
  const changes = [];
  snapshot([]);
  const tree = Composer({ draft: "test", placeholder: "Reply", onMode: value => changes.push(value), onSend: async () => {} });
  const switches = nodes(tree, n => n.props?.role === "switch");
  assert.equal(switches.length, 1);
  assert.equal(switches[0].props["aria-checked"], false);
  assert.equal(switches[0].props["aria-label"], "Build mode");
  assert.match(switches[0].props.title, /^Think:/);
  assert.equal(nodes(switches[0], n => n.type === "svg").length, 2);
  assert.equal(nodes(switches[0], n => n.props?.title === "Think").length, 1);
  assert.equal(nodes(switches[0], n => n.props?.title === "Build").length, 1);
  switches[0].props.onClick();
  assert.deepEqual(changes, [true]);
});

test("Think / Build toggle is on while building and absent without a handler", () => {
  const changes = [];
  snapshot([]);
  const props = { draft: "test", placeholder: "Reply", mode: "implement", onSend: async () => {} };
  const on = nodes(Composer({ ...props, onMode: value => changes.push(value) }), n => n.props?.role === "switch");
  assert.equal(on[0].props["aria-checked"], true);
  assert.match(on[0].props.title, /^Build:/);
  on[0].props.onClick();
  assert.deepEqual(changes, [false]);
  snapshot([]);
  assert.equal(nodes(Composer(props), n => n.props?.role === "switch").length, 0);
});

test("effort slider uses model levels and maps steps to the native effort", async () => {
  const changes = [];
  snapshot([{ query: "chat=c", levels: ["low", "high"] }, "low", false]);
  const tree = EffortSlider({
    query: "chat=c", value: "low", disabled: false, onBusy() {},
    onChange: async value => { changes.push(value); },
  });
  const input = nodes(tree, n => n.type === "input")[0];
  assert.equal(input.props.max, 2);
  assert.equal(input.props.value, 1);
  assert.equal(input.props["aria-valuetext"], "Low");
  assert.equal(input.props.disabled, false);
  input.props.onChange({ currentTarget: { value: "2" } });
  await Promise.resolve();
  assert.deepEqual(changes, ["high"]);
  input.props.onChange({ currentTarget: { value: "0" } });
  await Promise.resolve();
  assert.deepEqual(changes, ["high", ""]);
});

test("sending is disabled until an effort change finishes saving", () => {
  // Composer state: context, text, images, dragging, sending, saving effort.
  snapshot([[], "hello", [], false, false, true]);
  const tree = Composer({ draft: "test", placeholder: "Reply", onSend: async () => {} });
  const send = nodes(tree, n => n.type === "button" && n.props?.class?.startsWith("run go"))[0];
  assert.equal(send.props.disabled, true);
});

test("unsupported, loading, failed, and live effort controls are disabled", () => {
  for (const [catalog, disabled] of [
    [{ query: "chat=c", levels: [] }, false],
    [null, false],
    [{ query: "other", levels: ["high"] }, false],
    [{ query: "chat=c", levels: [], error: "offline" }, false],
    [{ query: "chat=c", levels: ["high"] }, true],
  ]) {
    snapshot([catalog, "", false]);
    const tree = EffortSlider({ query: "chat=c", value: "", disabled, onBusy() {}, onChange: async () => {} });
    assert.equal(nodes(tree, n => n.type === "input")[0].props.disabled, true);
  }
});
