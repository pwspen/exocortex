import { useEffect, useRef, useState } from "preact/hooks";
import type { ImportedServer, MCPServer, ServerProbe } from "../shared/api";
import { api } from "../shared/api";
import { fail, showToast } from "../shared/events";
import "./mcp-servers.css";

interface View {
  servers: MCPServer[];
  builtins: MCPServer[];
  projects: { slug: string; name: string; contained?: boolean }[];
  devices: { host: string; name: string }[];
}

// loopback is a URL on this machine's own loopback, which a container can't reach.
const loopback = /^https?:\/\/(localhost|127\.|\[::1\])/i;

// ServerDraft is a server as typed: the command as JSON text, the tools as one line.
export interface ServerDraft {
  name: string;
  command: string;
  url: string;
  // runs is where the server starts: "" where the chat runs, "home", or a device's tailnet name.
  runs: string;
  projects: string[];
  allowed: string;
}

export function toServerDraft(server: MCPServer): ServerDraft {
  return {
    name: server.name,
    command: server.command?.length ? JSON.stringify(server.command) : "",
    url: server.url ?? "",
    runs: server.device ?? (server.host ? "home" : ""),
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
  if (draft.runs === "home") server.host = true;
  else if (draft.runs) server.device = draft.runs;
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
  const [view, setView] = useState<View>({ servers: [], builtins: [], projects: [], devices: [] });
  const [saved, setSaved] = useState("");
  const [name, setName] = useState("");
  const [error, setError] = useState("");
  const [probes, setProbes] = useState<Record<string, ServerProbe>>({});
  const [checking, setChecking] = useState("");
  const [found, setFound] = useState<ImportedServer[] | null>(null);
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
  // check asks the server for its tools before saving it, so something that isn't
  // an MCP server is refused, and ticks its read-only tools when none are chosen.
  const check = async (draft: ServerDraft, all: ServerDraft[]) => {
    setDrafts(all);
    let server: MCPServer;
    try {
      server = toServer(draft);
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
      return;
    }
    if (!server.command && !server.url && !server.device) return;
    setChecking(draft.name);
    try {
      const probe = await api<ServerProbe>("/api/mcp-servers/probe", "POST", server);
      setProbes((p) => ({ ...p, [draft.name]: probe }));
      const readOnly = probe.tools.filter((t) => t.read_only).map((t) => t.name);
      const next =
        draft.allowed.trim() || !readOnly.length ? draft : { ...draft, allowed: readOnly.join(" ") };
      await save(all.map((d) => (d.name === draft.name ? next : d)));
    } catch (e) {
      setError(
        `${draft.name} isn't an MCP server exo can reach: ${e instanceof Error ? e.message : String(e)}`,
      );
    } finally {
      setChecking("");
    }
  };
  const editAndCheck = (next: ServerDraft) =>
    void check(
      next,
      drafts.map((draft) => (draft.name === next.name ? next : draft)),
    );
  const findImports = () => api<ImportedServer[]>("/api/mcp-servers/import").then(setFound).catch(fail);
  const addImported = (server: ImportedServer) => {
    setFound((list) => list?.filter((entry) => entry.name !== server.name) ?? null);
    const draft = toServerDraft(server);
    openOnMount.current = draft.name;
    void check(draft, [...drafts, draft]);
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
    setDrafts([...drafts, { name: id, command: "", url: "", runs: "", projects: [], allowed: "" }]);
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
        Choose <em>Runs on Home</em> for a program on Home's machine, such as a desktop app: exo starts one
        instance there and relays it to every chat, wherever the chat runs. A server on another of your
        machines with exo installed runs there instead, as that machine's own MCP clients set it up under the
        same name; Import lists them.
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
              {draft.command || draft.url || (draft.runs && draft.runs !== "home" ? "" : "not set up yet")}
              {draft.runs === "home" && " · on Home"}
              {draft.runs && draft.runs !== "home" && `on ${deviceName(view.devices, draft.runs)}`}
              {draft.projects.length > 0 && ` · ${draft.projects.join(", ")}`}
            </span>
          </summary>
          <div class="mcp-fields">
            <label>
              Runs
              <select
                class="field"
                value={draft.runs}
                onChange={(e) => {
                  const runs = e.currentTarget.value;
                  const onDevice = runs !== "" && runs !== "home";
                  editAndCheck({ ...draft, runs, ...(onDevice ? { command: "", url: "" } : {}) });
                }}
              >
                <option value="">Where the chat runs</option>
                <option value="home">On Home, relayed to chats</option>
                {[
                  ...view.devices,
                  ...(draft.runs && draft.runs !== "home" && !view.devices.some((d) => d.host === draft.runs)
                    ? [{ host: draft.runs, name: draft.runs }]
                    : []),
                ].map((d) => (
                  <option key={d.host} value={d.host}>
                    On {d.name}, relayed to chats
                  </option>
                ))}
              </select>
            </label>
            {draft.runs && draft.runs !== "home" ? (
              <p class="sub">
                {deviceName(view.devices, draft.runs)} runs the <code>{draft.name}</code> server its own
                Claude Code, Claude Desktop, Cursor or Codex has set up.
              </p>
            ) : (
              <>
                <label>
                  Command
                  <input
                    class="field mcp-command"
                    spellcheck={false}
                    placeholder='["command", "arg"]'
                    value={draft.command}
                    onInput={(e) => edit({ ...draft, command: e.currentTarget.value })}
                    onChange={(e) => editAndCheck({ ...draft, command: e.currentTarget.value })}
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
                    onChange={(e) => editAndCheck({ ...draft, url: e.currentTarget.value })}
                  />
                </label>
              </>
            )}
            {loopback.test(draft.url.trim()) && !draft.runs && (
              <LoopbackWarning
                projects={view.projects.filter(
                  (p) => p.contained && (!draft.projects.length || draft.projects.includes(p.slug)),
                )}
              />
            )}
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
            <ProbedTools
              probe={probes[draft.name]}
              checking={checking === draft.name}
              allowed={draft.allowed}
              setAllowed={(allowed) => edit({ ...draft, allowed }, true)}
              recheck={() => void check(draft, drafts)}
            />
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
        <button type="button" class="btn" onClick={findImports}>
          Import from other apps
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
      {found && (
        <div class="mcp-found">
          {found.length === 0 && (
            <p class="sub">No new servers in Claude Code, Claude Desktop, Cursor or Codex.</p>
          )}
          {found.map((server) => (
            <div class="row" key={server.name}>
              <button type="button" class="btn" onClick={() => addImported(server)}>
                Add
              </button>
              <code>{server.name}</code>
              <span class="sub">
                {server.source}
                {server.device ? "" : ` · ${server.command?.join(" ") ?? server.url}`}
                {server.dropped?.length ? ` · its ${server.dropped.join(" and ")} aren't copied` : ""}
              </span>
            </div>
          ))}
        </div>
      )}
      {error && <p class="notice bad">Not saved: {error}</p>}
    </section>
  );
}

// ProbedTools is what the server said it has, each tool ticked when it runs
// without review.
function ProbedTools(props: {
  probe?: ServerProbe;
  checking: boolean;
  allowed: string;
  setAllowed: (allowed: string) => void;
  recheck: () => void;
}) {
  const { probe, checking } = props;
  const allowed = props.allowed.split(/[\s,]+/).filter(Boolean);
  return (
    <div class="mcp-probe">
      <button type="button" class="btn" disabled={checking} onClick={props.recheck}>
        {checking ? "Checking…" : probe ? "Check again" : "List its tools"}
      </button>
      {probe?.skipped && <p class="sub">{probe.skipped}</p>}
      {probe && !probe.skipped && (
        <fieldset class="mcp-tools">
          <legend>
            {probe.name} {probe.version} · {probe.tools.length} tools; ticked ones run without review
          </legend>
          {probe.tools.map((tool) => (
            <label key={tool.name} class="row" title={tool.description}>
              <input
                type="checkbox"
                checked={allowed.includes(tool.name)}
                onChange={(e) =>
                  props.setAllowed(
                    (e.currentTarget.checked
                      ? [...allowed, tool.name]
                      : allowed.filter((name) => name !== tool.name)
                    ).join(" "),
                  )
                }
              />
              <code>{tool.name}</code>
              {tool.read_only && <span class="sub">read-only</span>}
            </label>
          ))}
        </fieldset>
      )}
    </div>
  );
}

function LoopbackWarning({ projects }: { projects: { name: string }[] }) {
  if (!projects.length) return null;
  return (
    <p class="notice">
      Chats in {projects.map((p) => p.name).join(", ")} run in a container, which can't reach this machine's
      loopback. If the app has an MCP command, run that on Home instead.
    </p>
  );
}

// deviceName is a device's short name, or its tailnet name when it isn't online.
function deviceName(devices: { host: string; name: string }[], host: string) {
  return devices.find((d) => d.host === host)?.name ?? host;
}
