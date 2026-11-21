import { type HierarchyCircularNode, hierarchy, pack } from "d3-hierarchy";
import { useMemo, useRef, useState } from "preact/hooks";
import type { LOCSnapshot } from "../shared/api";
import "./code-map.css";

interface CodeNode {
  name: string;
  path: string;
  lines: number;
  children?: CodeNode[];
}

export function packCode(files: Record<string, number>) {
  const root: CodeNode = { name: "", path: "", lines: 0, children: [] };
  const folders = new Map([["", root]]);
  for (const [path, lines] of Object.entries(files)) {
    const parts = path.split("/");
    const name = parts.pop() ?? "";
    let folder = root;
    for (const part of parts) {
      const parent = folder;
      const prefix = parent.path ? `${parent.path}/${part}` : part;
      const existing = folders.get(prefix);
      if (existing) {
        folder = existing;
      } else {
        folder = { name: part, path: prefix, lines: 0, children: [] };
        parent.children?.push(folder);
        folders.set(prefix, folder);
      }
    }
    folder.children?.push({ name, path, lines });
  }
  const tree = hierarchy(root)
    .sum((node) => node.lines)
    .sort((a, b) => (b.value ?? 0) - (a.value ?? 0) || a.data.name.localeCompare(b.data.name));
  // Explicit leaf radii preserve the same area per line across every folder.
  return pack<CodeNode>()
    .radius((node) => Math.sqrt(node.value ?? 0))
    .padding(0.6)(tree);
}

type Circle = HierarchyCircularNode<CodeNode>;
const total = (node: Circle) => (node.value ?? 0).toLocaleString();

export function CodeMap({ snapshot, rootName }: { snapshot?: LOCSnapshot; rootName: string }) {
  const files = snapshot?.files;
  const root = useMemo(() => (files ? packCode(files) : null), [files]);
  const [path, setPath] = useState("");
  const [highlight, setHighlight] = useState<string>();
  const heading = useRef<HTMLHeadingElement>(null);
  if (!snapshot) return null;
  if (!root?.value) {
    return (
      <section class="code-map">
        <h3>Code by folder and file</h3>
        <p class="sub" role="status">
          {snapshot.error || (root ? "No counted code files." : "Counting files…")}
        </p>
      </section>
    );
  }
  const current = path ? (root.find((node) => node.data.path === path && !!node.children) ?? root) : root;
  const zoom = (node: Circle) => {
    setHighlight(undefined);
    setPath(node.data.path);
    heading.current?.focus();
  };
  const zoomFromCircle = (node: Circle) => {
    while (node.parent && node.parent !== current) node = node.parent;
    zoom(node);
  };
  const span = current.r * 2.06;
  const labelSize = span / 29;
  return (
    <section class="code-map">
      <div class="row code-map-title">
        <h3 ref={heading} tabIndex={-1}>
          Code by folder and file
        </h3>
        <span class="sub">{total(current)} lines</span>
      </div>
      <nav class="code-map-path" aria-label="Code map folder">
        {current
          .ancestors()
          .reverse()
          .map((node) => {
            const name = node.data.name || rootName;
            return node === current ? (
              <span key={node.data.path} aria-current="location">
                {name}
              </span>
            ) : (
              <button key={node.data.path} type="button" onClick={() => zoom(node)}>
                {name}
              </button>
            );
          })}
      </nav>
      <div class="code-map-content">
        <svg aria-hidden="true" viewBox={`${current.x - span / 2} ${current.y - span / 2} ${span} ${span}`}>
          {current.descendants().map((node) => {
            const zoomable = node !== current && (node.children || node.parent !== current);
            return (
              // biome-ignore lint/a11y/noStaticElementInteractions: The folder list provides native buttons for the same action.
              <circle
                key={node.data.path}
                class={node === current ? "root" : node.children ? "folder" : "file"}
                data-highlight={highlight === node.data.path ? "true" : undefined}
                data-zoom={zoomable ? "true" : undefined}
                cx={node.x}
                cy={node.y}
                r={node.r}
                onClick={zoomable ? () => zoomFromCircle(node) : undefined}
              >
                <title>{`${node.data.path || rootName} · ${total(node)} lines`}</title>
              </circle>
            );
          })}
          {current.children?.map((node) => {
            const available = Math.floor(node.r / (labelSize * 0.34));
            if (available < 5) return null;
            const { name, path } = node.data;
            return (
              <text key={path} x={node.x} y={node.y} font-size={labelSize}>
                {name.length > available ? `${name.slice(0, available - 1)}…` : name}
              </text>
            );
          })}
        </svg>
        <ul class="code-map-entries" aria-label="Folder contents">
          {current.children?.map((node) => (
            <li
              key={node.data.path}
              onPointerEnter={() => setHighlight(node.data.path)}
              onPointerLeave={() => setHighlight(undefined)}
            >
              {node.children ? (
                <button
                  type="button"
                  onClick={() => zoom(node)}
                  onFocus={() => setHighlight(node.data.path)}
                  onBlur={() => setHighlight(undefined)}
                  title={node.data.name}
                >
                  <span>{node.data.name}/</span> <span>{total(node)}</span>
                </button>
              ) : (
                <div title={node.data.name}>
                  <span>{node.data.name}</span> <span>{total(node)}</span>
                </div>
              )}
            </li>
          ))}
        </ul>
      </div>
    </section>
  );
}
