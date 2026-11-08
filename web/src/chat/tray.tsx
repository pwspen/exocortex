// The context tray: what goes to the agent with the next message, with rough
// token counts. Items are sent with the message, never edited into the system
// prompt, so the prompt cache survives. See context.go.

import { useEffect, useRef, useState } from "preact/hooks";
import type { ContextItem } from "../shared/api";
import { api, post } from "../shared/api";
import "./tray.css";

// TrayTarget says where items are read from: a chat's worktree, or the
// project's checkout for a chat that hasn't started.
export interface TrayTarget {
  project: string;
  chat?: string;
}

// A new chat starts with the file map, so agents open the right lines instead
// of whole files.
export const newChatItems: ContextItem[] = [{ kind: "map" }];

// pathMime marks a drag that carries a repo path, from the diff or a tool row.
export const pathMime = "text/x-exo-path";

export function dragPath(path: string) {
  return {
    draggable: true,
    title: "Drag into the context tray",
    onDragStart: (e: DragEvent) => {
      e.dataTransfer?.setData(pathMime, path);
      e.dataTransfer?.setData("text/plain", path);
    },
  };
}

interface FileList {
  top: string;
  files: string[];
}

const fileLists = new Map<string, Promise<FileList>>();

function filesFor(t: TrayTarget): Promise<FileList> {
  const key = `${t.project}|${t.chat ?? ""}`;
  let p = fileLists.get(key);
  if (!p) {
    const q = new URLSearchParams({ project: t.project, chat: t.chat ?? "" });
    p = api<FileList>(`/api/context/files?${q}`);
    p.catch(() => fileLists.delete(key));
    fileLists.set(key, p);
  }
  return p;
}

// repoPath turns a dropped path into one relative to the repo root. Paths from
// tool rows are absolute and may be in another chat's worktree.
export async function repoPath(t: TrayTarget, raw: string): Promise<string | null> {
  const { top, files } = await filesFor(t);
  let p = raw.trim();
  if (p.startsWith(`${top}/`)) p = p.slice(top.length + 1);
  p = p.replace(/^.*\/\.exo\/wt\/[^/]+\//, "").replace(/^\.\//, "");
  return files.includes(p) ? p : null;
}

export function addItem(items: ContextItem[], it: ContextItem): ContextItem[] {
  const same = (a: ContextItem) => a.kind === it.kind && (a.path ?? "") === (it.path ?? "");
  return items.some(same) ? items : [...items, { kind: it.kind, path: it.path }];
}

function tokens(n: number): string {
  return n >= 1000 ? `${(n / 1000).toFixed(n >= 10_000 ? 0 : 1)}k` : String(n);
}

interface Preview {
  items: ContextItem[];
  readmes?: { tokens: number; folders: string[] };
}

export function ContextTray(props: {
  target: TrayTarget;
  items: ContextItem[];
  setItems: (items: ContextItem[]) => void;
}) {
  const { target, items, setItems } = props;
  const [preview, setPreview] = useState<Preview | null>(null);
  const [adding, setAdding] = useState(false);
  const [files, setFiles] = useState<string[]>([]);
  const [query, setQuery] = useState("");
  const input = useRef<HTMLInputElement>(null);
  useEffect(() => {
    if (adding) input.current?.focus();
  }, [adding]);
  const key = JSON.stringify(items);
  useEffect(() => {
    const t = setTimeout(() => {
      post<Preview>("/api/context/preview", { ...target, items })
        .then(setPreview)
        .catch(() => setPreview(null));
    }, 250);
    return () => clearTimeout(t);
    // items is covered by key.
  }, [target.project, target.chat, key]);
  const sized = (it: ContextItem) =>
    preview?.items.find((p) => p.kind === it.kind && (p.path ?? "") === (it.path ?? "")) ?? it;
  const total =
    (preview?.readmes?.tokens ?? 0) +
    items.reduce((n, it) => n + (sized(it).err ? 0 : (sized(it).tokens ?? 0)), 0);
  const startAdding = () => {
    setAdding(true);
    filesFor(target)
      .then((l) => setFiles(l.files))
      .catch(() => setFiles([]));
  };
  const add = (path: string) => {
    if (!files.includes(path)) return;
    setItems(addItem(items, { kind: "file", path }));
    setQuery("");
    setAdding(false);
  };
  const listId = `tray-files-${target.chat ?? target.project}`;
  return (
    <section class="tray" aria-label="Context">
      {preview?.readmes && (
        <span class="chip fixed" title={`Always included: ${preview.readmes.folders.join(", ")}`}>
          READMEs · {tokens(preview.readmes.tokens)}
        </span>
      )}
      {items.map((it) => {
        const s = sized(it);
        const name = s.label ?? (it.kind === "map" ? "File map" : it.path);
        return (
          <span
            key={`${it.kind}:${it.path ?? ""}`}
            class={`chip ${s.err ? "bad" : ""}`}
            title={s.err ?? name}
          >
            {name}
            {s.err ? " · not attached" : s.tokens ? ` · ${tokens(s.tokens)}` : ""}
            <button
              type="button"
              aria-label={`Remove ${name}`}
              onClick={() => setItems(items.filter((x) => x !== it))}
            >
              ×
            </button>
          </span>
        );
      })}
      {!items.some((it) => it.kind === "map") && (
        <button type="button" class="chip add" onClick={() => setItems(addItem(items, { kind: "map" }))}>
          + File map
        </button>
      )}
      {adding ? (
        <input
          class="chip-input"
          list={listId}
          placeholder="path/to/file"
          value={query}
          ref={input}
          onInput={(e) => {
            setQuery(e.currentTarget.value);
            add(e.currentTarget.value);
          }}
          onKeyDown={(e) => {
            if (e.key === "Escape") setAdding(false);
            if (e.key === "Enter") {
              e.preventDefault();
              add(query);
            }
          }}
          onBlur={() => !query && setAdding(false)}
        />
      ) : (
        <button
          type="button"
          class="chip add"
          onClick={startAdding}
          title="Or drag a file from the diff or a tool row"
        >
          + File
        </button>
      )}
      <datalist id={listId}>
        {adding &&
          files
            .filter((f) => f.includes(query))
            .slice(0, 200)
            .map((f) => <option key={f} value={f} />)}
      </datalist>
      {total > 0 && <span class="tray-total">≈{tokens(total)} tokens</span>}
    </section>
  );
}
