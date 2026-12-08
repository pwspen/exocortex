import { type HierarchyCircularNode, hierarchy, pack } from "d3-hierarchy";
import type { Ref } from "preact";
import { useMemo, useRef, useState } from "preact/hooks";
import type { CoverageSnapshot, FileCoverage, LOCSnapshot } from "../shared/api";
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

// foldCoverage sums files' coverage into every folder above them; "" is the root.
export function foldCoverage(files: Record<string, FileCoverage>) {
  const out = new Map<string, FileCoverage>();
  for (const [path, c] of Object.entries(files)) {
    const parts = path.split("/");
    for (let i = parts.length; i >= 0; i--) {
      const key = parts.slice(0, i).join("/");
      const sum = out.get(key) ?? { covered: 0, total: 0 };
      out.set(key, { covered: sum.covered + c.covered, total: sum.total + c.total });
    }
  }
  return out;
}

export const coveragePct = (c?: FileCoverage) =>
  c?.total ? `${Math.round((100 * c.covered) / c.total)}%` : "";

// coverageColor runs from the bad colour at nothing covered to the good one at everything.
export const coverageColor = (c: FileCoverage) =>
  `color-mix(in oklab, var(--good) ${c.total ? Math.round((100 * c.covered) / c.total) : 0}%, var(--bad))`;

// CodePath is the breadcrumb of the folder in view; every ancestor is a link back up.
export function CodePath({
  path,
  rootName,
  navRef,
  onZoom,
}: {
  path: string;
  rootName: string;
  navRef?: Ref<HTMLElement>;
  onZoom: (path: string) => void;
}) {
  const parts = path ? path.split("/") : [];
  const crumbs = [{ name: rootName, path: "" }];
  for (const [i, name] of parts.entries()) crumbs.push({ name, path: parts.slice(0, i + 1).join("/") });
  return (
    <nav ref={navRef} tabIndex={-1} class="code-map-path" aria-label="Code map folder">
      {crumbs.map((crumb) =>
        crumb.path === path ? (
          <span key={crumb.path} aria-current="location">
            {crumb.name}
          </span>
        ) : (
          <button key={crumb.path} type="button" onClick={() => onZoom(crumb.path)}>
            {crumb.name}
          </button>
        ),
      )}
    </nav>
  );
}

export function CodeMap({
  snapshot,
  coverage,
  rootName,
}: {
  snapshot?: LOCSnapshot;
  coverage?: CoverageSnapshot;
  rootName: string;
}) {
  const files = snapshot?.files;
  const root = useMemo(() => (files ? packCode(files) : null), [files]);
  const folded = useMemo(() => (coverage ? foldCoverage(coverage.files) : null), [coverage]);
  const [path, setPath] = useState("");
  const [highlight, setHighlight] = useState<string>();
  const breadcrumb = useRef<HTMLElement>(null);
  if (!root?.value) {
    return (
      <p class="sub" role="status">
        {snapshot?.error ||
          (root ? "No counted code files." : snapshot ? "Counting files…" : "No file counts available.")}
      </p>
    );
  }
  const current = path ? (root.find((node) => node.data.path === path && !!node.children) ?? root) : root;
  const zoomTo = (path: string) => {
    setHighlight(undefined);
    setPath(path);
    breadcrumb.current?.focus();
  };
  const zoom = (node: Circle) => zoomTo(node.data.path);
  const zoomFromCircle = (node: Circle) => {
    while (node.parent && node.parent !== current) node = node.parent;
    zoom(node);
  };
  const span = current.r * 2.06;
  const labelSize = span / 29;
  const covered = (node: Circle) => folded?.get(node.data.path);
  const label = (node: Circle) => {
    const pct = coveragePct(covered(node));
    return pct ? `${total(node)} · ${pct}` : total(node);
  };
  const style = (node: Circle) => {
    const c = covered(node);
    if (!c?.total) return undefined;
    const share = node.children ? 20 : 45;
    return {
      fill: `color-mix(in srgb, ${coverageColor(c)} ${share}%, var(--raised))`,
      stroke: `color-mix(in srgb, ${coverageColor(c)} 75%, var(--line))`,
    };
  };
  const currentPct = coveragePct(covered(current));
  return (
    <div class="code-map">
      <div class="row code-map-title">
        <CodePath path={current.data.path} rootName={rootName} navRef={breadcrumb} onZoom={zoomTo} />
        <span class="sub">
          {total(current)} lines
          {currentPct &&
            ` · ${currentPct} covered${coverage?.commit ? ` at ${coverage.commit.slice(0, 7)}` : ""}`}
        </span>
      </div>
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
                style={node === current ? undefined : style(node)}
                onClick={zoomable ? () => zoomFromCircle(node) : undefined}
              >
                <title>{`${node.data.path || rootName} · ${total(node)} lines${coveragePct(covered(node)) ? ` · ${coveragePct(covered(node))} covered` : ""}`}</title>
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
                  <span>{node.data.name}/</span> <span>{label(node)}</span>
                </button>
              ) : (
                <div title={node.data.name}>
                  <span>{node.data.name}</span> <span>{label(node)}</span>
                </div>
              )}
            </li>
          ))}
        </ul>
      </div>
    </div>
  );
}
