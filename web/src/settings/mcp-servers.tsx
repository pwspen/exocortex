import { useEffect, useRef, useState } from "preact/hooks";
import type { MCPServer } from "../shared/api";
import { api } from "../shared/api";
import { Switch } from "../shared/controls";
import { fail, showToast } from "../shared/events";
import "./mcp-servers.css";

interface View {
  servers: MCPServer[];
  builtins: MCPServer[];
  projects: { slug: string; name: string }[];
}

// ServerDraft is a server as typed: the command as JSON text, the tools as one line.
export interface ServerDraft {
  name: string;
  command: string;
  url: string;
  host: boolean;
  projects: string[];
  allowed: string;
}

export function toServerDraft(server: MCPServer): ServerDraft {
  return {
    name: server.name,
    command: server.command?.length ? JSON.stringify(server.command) : "",
    url: server.url ?? "",
    host: server.host ?? false,
    projects: server.projects ?? [],
    allowed: (server.allowed ?? []).join(" "),
  };
}

export function toServer(draft: ServerDraft): MCPServer {
  const server: MCPServer = { name: draft.name };
  const text = draft.command.trim();
  if (text) {
    let args: unknown;
    try {
      args = JSON.parse(text);
    } catch {
      throw new Error(`${draft.name} needs a JSON array of command arguments.`);
    }
    if (!Array.isArray(args) || args.length === 0 || args.some((arg) => typeof arg !== "string")) {
      throw new Error(`${draft.name} needs a JSON array of strings.`);
    }
    server.command = args;
  }
  if (draft.url.trim()) server.url = draft.url.trim();
  if (draft.host) server.host = true;
  if (draft.projects.length) server.projects = draft.projects;
  const allowed = draft.allowed
    .trim()
    .split(/[\s,]+/)
    .filter(Boolean);
  if (allowed.length) server.allowed = allowed;
  return server;
}

// MCPServerSettings lists the servers chats get, with the projects each applies
// to and the tools that run without review. The list saves as a whole.
export function MCPServerSettings() {
  const [drafts, setDrafts] = useState<ServerDraft[] | null>(null);
  const [view, setView] = useState<View>({ servers: [], builtins: [], projects: [] });
  const [saved, setSaved] = useState("");
  const [name, setName] = useState("");
  const [error, setError] = useState("");
  const openOnMount = useRef("");
  useEffect(() => {
    api<View>("/api/mcp-servers")
      .then((v) => {
        const next = v.servers.map(toServerDraft);
        setSaved(JSON.stringify(next));
        setDrafts(next);
        setView(v);
      })
      .catch(fail);
  }, []);
  if (!drafts) return <p class="sub">Loading MCP servers…</p>;

  // save keeps every change it can, and says why one it can't keep isn't saved.
  const save = async (next: ServerDraft[]) => {
    setDrafts(next);
    if (JSON.stringify(next) === saved) return;
    try {
      await api("/api/mcp-servers", "PUT", next.map(toServer));
      setSaved(JSON.stringify(next));
      setError("");
      showToast("MCP servers saved. New chats get them.");
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    }
  };
  const edit = (next: ServerDraft, commit = false) => {
    const all = drafts.map((draft) => (draft.name === next.name ? next : draft));
    if (commit) void save(all);
    else setDrafts(all);
  };
  const restore = view.builtins.filter((b) => !drafts.some((draft) => draft.name === b.name));
  const add = () => {
    const id = name
      .trim()
      .toLowerCase()
      .replace(/[^a-z0-9_-]+/g, "-")
      .replace(/^-|-$/g, "");
    if (!id || id === "exo" || drafts.some((draft) => draft.name === id)) {
      fail(new Error("Choose a unique server name."));
      return;
    }
    openOnMount.current = id;
    setDrafts([...drafts, { name: id, command: "", url: "", host: false, projects: [], allowed: "" }]);
    setName("");
  };

  return (
    <section class="mcp-settings">
      <h2>MCP servers</h2>
      <p class="sub">
        Every chat gets exo's own tools. These servers are added for the projects you pick, and new chats
        start them beside the agent. A tool listed as running without review is called freely; any other call
        goes through request review. Changes reach chats started from now on.
      </p>
      <p class="sub">
        Enter the command as a JSON array, for example <code>["solidcraft-cli", "mcp"]</code>, or give the URL
        of a server that is already running. A command may use <code>{"$" + "{dir}"}</code> for the project
        folder, <code>{"$" + "{chat}"}</code> for the chat ID, and <code>{"$" + "{exo}"}</code>,{" "}
        <code>{"$" + "{home}"}</code> and <code>{"$" + "{mcp}"}</code> for exo's binary, folder and MCP URL. A
        command normally starts where the chat runs, so a container chat can only run what its image holds.
        Turn on <em>Run on Home</em> for a program on this machine, such as a desktop app: exo starts one
        instance here and relays it to every chat, wherever the chat runs.
      </p>
      {drafts.map((draft) => (
        <details
          class="mcp-server"
          key={draft.name}
          ref={(element) => {
            if (element && openOnMount.current === draft.name) {
              element.open = true;
              openOnMount.current = "";
            }
          }}
        >
          <summary>
            <code>{draft.name}</code>{" "}
            <span class="sub">
              {draft.command || draft.url || "not set up yet"}
              {draft.host && " · on Home"}
              {draft.projects.length > 0 && ` · ${draft.projects.join(", ")}`}
            </span>
          </summary>
          <div class="mcp-fields">
            <label>
              Command
              <input
                class="field mcp-command"
                spellcheck={false}
                placeholder='["command", "arg"]'
                value={draft.command}
                onInput={(e) => edit({ ...draft, command: e.currentTarget.value })}
                onChange={(e) => edit({ ...draft, command: e.currentTarget.value }, true)}
              />
            </label>
            <label>
              URL
              <input
                class="field mcp-command"
                spellcheck={false}
                placeholder="http://127.0.0.1:8000/mcp"
                value={draft.url}
                onInput={(e) => edit({ ...draft, url: e.currentTarget.value })}
                onChange={(e) => edit({ ...draft, url: e.currentTarget.value }, true)}
              />
            </label>
            <Switch
              on={draft.host}
              label="Run on Home and relay it to chats"
              title="exo starts one instance on this machine and fronts it over its own HTTP"
              toggle={(on) => edit({ ...draft, host: on }, true)}
            />
            <label>
              Tools that run without review
              <input
                class="field mcp-command"
                spellcheck={false}
                placeholder="tool names, separated by spaces"
                value={draft.allowed}
                onInput={(e) => edit({ ...draft, allowed: e.currentTarget.value })}
                onChange={(e) => edit({ ...draft, allowed: e.currentTarget.value }, true)}
              />
            </label>
            {view.projects.length > 0 && (
              <fieldset class="mcp-projects">
                <legend>Projects (none checked means all)</legend>
                {view.projects.map((p) => (
                  <label key={p.slug} class="row">
                    <input
                      type="checkbox"
                      checked={draft.projects.includes(p.slug)}
                      onChange={(e) =>
                        edit(
                          {
                            ...draft,
                            projects: e.currentTarget.checked
                              ? [...draft.projects, p.slug]
                              : draft.projects.filter((slug) => slug !== p.slug),
                          },
                          true,
                        )
                      }
                    />
                    {p.name}
                  </label>
                ))}
              </fieldset>
            )}
            <button
              type="button"
              class="btn danger"
              onClick={() => void save(drafts.filter((entry) => entry.name !== draft.name))}
            >
              Remove {draft.name}
            </button>
          </div>
        </details>
      ))}
      <div class="row mcp-actions">
        <input
          class="field"
          aria-label="New server name"
          placeholder="Server name"
          value={name}
          onInput={(e) => setName(e.currentTarget.value)}
          onKeyDown={(e) => {
            if (e.key === "Enter" && name.trim()) add();
          }}
        />
        <button type="button" class="btn" disabled={!name.trim()} onClick={add}>
          Add server
        </button>
        {restore.length > 0 && (
          <select
            class="field"
            aria-label="Add a built-in server"
            value=""
            onChange={(e) => {
              const server = restore.find((entry) => entry.name === e.currentTarget.value);
              if (server) void save([...drafts, toServerDraft(server)]);
            }}
          >
            <option value="">Add built-in…</option>
            {restore.map((server) => (
              <option key={server.name} value={server.name}>
                {server.name}
              </option>
            ))}
          </select>
        )}
      </div>
      {error && <p class="notice bad">Not saved: {error}</p>}
    </section>
  );
}
