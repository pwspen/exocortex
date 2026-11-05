import DOMPurify from "dompurify";
import { marked } from "marked";
import { Fragment, render } from "preact";
import { useCallback, useEffect, useMemo, useRef, useState } from "preact/hooks";
import type {
  AllowlistInfo,
  AppState,
  Ask,
  Attachment,
  Chat,
  ChatEvent,
  CheckResult,
  Commit,
  ContextItem,
  GithubRepo,
  ImportReport,
  LOCPoint,
  Meter,
  ModelInfo,
  Msg,
  OpenChat,
  Project,
  ProjectDetail,
  SessionInfo,
  Slot,
  Tool,
  UsageReport,
  UsageRow,
} from "./api";
import { api, post, readImage } from "./api";
import { addItem, ContextTray, dragPath, newChatItems, pathMime, repoPath, type TrayTarget } from "./tray";

type Route =
  | { view: "sessions"; slug: string }
  | { view: "overview" }
  | { view: "add" }
  | { view: "usage" }
  | { view: "settings"; section: string }
  | { view: "project"; slug: string }
  | { view: "chat"; ids: string[] };

function parseRoute(): Route {
  const [, kind, id, sub] = location.hash.split("/");
  if (kind === "p" && id && sub === "import") return { view: "sessions", slug: id };
  if (kind === "p" && id) return { view: "project", slug: id };
  if (kind === "c" && id) return { view: "chat", ids: id.split(",").filter(Boolean) };
  if (kind === "add") return { view: "add" };
  if (kind === "usage") return { view: "usage" };
  if (kind === "settings") return { view: "settings", section: id ?? "" };
  return { view: "overview" };
}

const shownChats = (r: Route) => (r.view === "chat" ? r.ids : []);

// Shift-click opens a chat beside the ones already showing, up to four, or
// closes it if it's already one of them.
function splitClick(id: string) {
  return (e: MouseEvent) => {
    if (!e.shiftKey) return;
    e.preventDefault();
    const ids = shownChats(parseRoute());
    const next = ids.includes(id) ? ids.filter((x) => x !== id) : [...ids, id].slice(-4);
    location.hash = next.length > 0 ? `#/c/${next.join(",")}` : "#/";
  };
}

let showToast: (msg: string) => void = () => {};
const fail = (e: unknown) => showToast(e instanceof Error ? e.message : String(e));

// Each open chat pane listens for its own events. One shared state value would
// drop updates when several chats report before a render.
const chatListeners = new Set<(e: ChatEvent) => void>();

function ago(ms: number): string {
  const s = (Date.now() - ms) / 1000;
  if (s < 60) return "just now";
  if (s < 3600) return `${Math.floor(s / 60)}m ago`;
  if (s < 86400) return `${Math.floor(s / 3600)}h ago`;
  return `${Math.floor(s / 86400)}d ago`;
}

function elapsed(ms: number): string {
  const s = (Date.now() - ms) / 1000;
  if (s < 60) return "under a minute";
  if (s < 3600) return `${Math.floor(s / 60)}m`;
  if (s < 86400) return `${Math.floor(s / 3600)}h`;
  return `${Math.floor(s / 86400)}d`;
}

const money = (n: number) => (n > 0 && n < 0.01 ? `$${n.toFixed(4)}` : `$${n.toFixed(2)}`);

function compact(n: number): string {
  if (n >= 1e6) return `${(n / 1e6).toFixed(1)}M`;
  if (n >= 1e3) return `${(n / 1e3).toFixed(1)}K`;
  return String(n);
}

function statusText(c: Chat): string {
  if (c.status === "idle") return c.checks && !c.checks.ok ? "checks failed" : "ready";
  return c.status;
}

const chatName = (c: Chat) => c.short || c.title;

// The dot's color is the chat's state: orange needs an answer, red is broken,
// green finished unseen, pulsing blue working, an outline idle.
function chatDot(c: OpenChat): string {
  if (c.rank === 0) return "r0";
  if (c.status === "working") return "working";
  return c.rank > 0 ? `r${c.rank}` : "idle";
}

const projectDot = (p: Project) => (p.top >= 0 ? `r${p.top}` : p.working > 0 ? "working" : "");

// sidebarOrder is every open chat as the sidebar lists them: by project, then
// in the order they started.
const sidebarOrder = (state: AppState) =>
  state.projects.flatMap((p) => state.chats.filter((c) => c.project === p.slug));

const waiting = (state: AppState | null) => state?.chats.filter((c) => c.rank >= 0).length ?? 0;

function Sidebar({ state, route }: { state: AppState | null; route: Route }) {
  const n = waiting(state);
  const shown = shownChats(route);
  return (
    <aside>
      <div class="brand">exo</div>
      <a class={`nav ${route.view === "overview" ? "on" : ""}`} href="#/">
        <span class="name">Overview</span>
        {n > 0 && <span class="count hot">{n}</span>}
      </a>
      <div class="section">Projects</div>
      {state?.projects.map((p, i) => (
        <Fragment key={p.slug}>
          <a
            class={`nav ${route.view === "project" && route.slug === p.slug ? "on" : ""}`}
            href={`#/p/${p.slug}`}
            title={p.repo}
          >
            <span class={`dot ${projectDot(p)}`} />
            <span class="name">{p.name}</span>
            {i < 9 && <kbd>{i + 1}</kbd>}
          </a>
          {state.chats
            .filter((c) => c.project === p.slug)
            .map((c) => (
              <a
                key={c.id}
                class={`nav nav-chat ${shown.includes(c.id) ? "on" : ""}`}
                href={`#/c/${c.id}`}
                title={`${c.title}\n${c.reason ?? statusText(c)}. Shift-click to open beside.`}
                onClick={splitClick(c.id)}
              >
                <span class={`dot ${chatDot(c)}`} />
                <span class="name">{chatName(c)}</span>
              </a>
            ))}
        </Fragment>
      ))}
      <a class={`nav ${route.view === "add" ? "on" : ""}`} href="#/add">
        <span class="name">Add project</span>
      </a>
      <span class="spacer" />
      <a class={`nav ${route.view === "usage" ? "on" : ""}`} href="#/usage">
        <span class="name">Usage</span>
      </a>
      <a class={`nav ${route.view === "settings" ? "on" : ""}`} href="#/settings">
        <span class="name">Settings</span>
      </a>
    </aside>
  );
}

const quotaNames: Record<string, string> = { five_hour: "5h", seven_day: "7d" };
const quotaName = (name: string) => quotaNames[name] ?? name.replaceAll("_", " ");

function Gauge({ used }: { used: number }) {
  const level = used >= 1 ? "bad" : used >= 0.8 ? "warn" : "";
  return (
    <span class={`gauge ${level}`}>
      <i style={{ width: `${Math.min(used, 1) * 100}%` }} />
    </span>
  );
}

function TopBar({ meter }: { meter: Meter }) {
  return (
    <a class="topbar" href="#/usage">
      <div class="topbar-col">
        {meter.quota.length > 0 && (
          <>
            <span class="topbar-wide">Claude Code</span>
            {meter.quota.map((q) => (
              <span key={q.name} class="topbar-meter">
                {quotaName(q.name)}
                <Gauge used={q.used} />
                {Math.round(q.used * 100)}%
              </span>
            ))}
          </>
        )}
      </div>
      <div class="topbar-col">
        <span class="topbar-wide">OpenCode</span>
        <span class="topbar-meter">
          <span>
            {money(meter.spent)} of {money(meter.limit)}
            <span class="topbar-wide"> in the last {meter.period}</span>
          </span>
          <Gauge used={meter.spent / meter.limit} />
        </span>
        {meter.spent >= meter.limit && <b class="topbar-wide">Over budget</b>}
      </div>
    </a>
  );
}

function ChatRow({ chat, dot, reason }: { chat: Chat; dot: string; reason?: string }) {
  return (
    <a class="item" href={`#/c/${chat.id}`} title={chat.title} onClick={splitClick(chat.id)}>
      <span class={`dot ${dot}`} />
      <span class="main">
        <div class="t">{chatName(chat)}</div>
        <div class="s">{[reason ?? statusText(chat), ago(chat.updated)].join(" · ")}</div>
      </span>
    </a>
  );
}

function ChatCard({ chat }: { chat: OpenChat }) {
  const cost =
    chat.cost > 0 ? `${money(chat.cost)}${chat.billing === "subscription" ? " API equivalent" : ""}` : "";
  const facts = [
    chat.reason ?? statusText(chat),
    chat.since ? `for ${elapsed(chat.since)}` : "",
    chat.slot,
    cost,
  ].filter(Boolean);
  return (
    <div class={`card ${chatDot(chat)}`}>
      <a class="card-head" href={`#/c/${chat.id}`} title={chat.title} onClick={splitClick(chat.id)}>
        <span class={`dot ${chatDot(chat)}`} />
        <span class="t">{chatName(chat)}</span>
      </a>
      <div class="s">{facts.join(" · ")}</div>
      {chat.activity && <div class="activity">{chat.activity}</div>}
      {chat.asks?.map((a) => (
        <AskCard key={a.id} chat={chat.id} ask={a} />
      ))}
    </div>
  );
}

const notifyPermission = () => (typeof Notification === "undefined" ? "denied" : Notification.permission);

function Overview({ state }: { state: AppState | null }) {
  const [permission, setPermission] = useState(notifyPermission);
  if (!state) return null;
  if (state.projects.length === 0) {
    return (
      <div class="page">
        <h1>Welcome</h1>
        <p class="sub">Add a repo to start your first chat.</p>
        <a class="btn primary" href="#/add">
          Add project
        </a>
      </div>
    );
  }
  const working = state.chats.filter((c) => c.status === "working").length;
  const n = waiting(state);
  const summary = [
    `${state.chats.length} open`,
    working > 0 ? `${working} working` : "",
    n > 0 ? `${n} need${n === 1 ? "s" : ""} you` : "",
  ].filter(Boolean);
  return (
    <div class="page wide">
      <div class="row">
        <h1 style={{ flex: 1 }}>Overview</h1>
        {permission === "default" && (
          <button
            type="button"
            class="btn"
            onClick={() => void Notification.requestPermission().then(setPermission)}
          >
            Turn on notifications
          </button>
        )}
      </div>
      <p class="sub">
        {summary.join(" · ")}. Press <kbd>n</kbd> for the next chat that needs you, and shift-click a chat to
        open it beside the others.
      </p>
      {state.chats.length === 0 && <div class="empty">No open chats. Start one from a project.</div>}
      {state.projects.map((p) => {
        const chats = state.chats.filter((c) => c.project === p.slug);
        if (chats.length === 0) return null;
        return (
          <section key={p.slug}>
            <h2>
              <a class="plain" href={`#/p/${p.slug}`}>
                {p.name}
              </a>
            </h2>
            <div class="cards">
              {chats.map((c) => (
                <ChatCard key={c.id} chat={c} />
              ))}
            </div>
          </section>
        );
      })}
    </div>
  );
}

function ImportDetails({
  report,
  onDone,
  onBack,
}: {
  report: ImportReport;
  onDone: () => void;
  onBack: () => void;
}) {
  const [base, setBase] = useState(report.base);
  const [mono, setMono] = useState(report.monorepo);
  const [grace, setGrace] = useState(true);
  const [busy, setBusy] = useState(false);
  const failed = report.checks.steps.filter((s) => !s.ok);
  const langs = Object.entries(report.languages).sort((a, b) => b[1] - a[1]);
  const add = async () => {
    setBusy(true);
    try {
      const added = await post<Project[]>("/api/projects", {
        path: report.path,
        monorepo: mono,
        base,
        grace,
      });
      onDone();
      const first = added[0];
      if (first) location.hash = `#/p/${first.slug}`;
    } catch (e) {
      fail(e);
    } finally {
      setBusy(false);
    }
  };
  return (
    <div class="page">
      <h1>{report.name}</h1>
      <p class="sub">
        {report.path}
        {report.cloned ? " · cloned" : ""}
      </p>
      {report.added && <div class="notice">This project is already added.</div>}
      {report.other_hook && (
        <div class="notice">
          This repo already has a pre-commit hook. exo will leave it in place, so its checks won't run at
          commit. They still run after each agent turn and before merges.
        </div>
      )}
      {report.missing_tools.length > 0 && (
        <div class="notice">Not installed on this machine: {report.missing_tools.join(", ")}</div>
      )}
      {report.not_installed && (
        <div class="notice">
          Its JavaScript dependencies aren't installed here, so type checks may fail for that reason alone.
          Chats install them in their own worktrees.
        </div>
      )}
      <h2>Languages</h2>
      <p class="sub">
        {langs.length > 0
          ? langs.map(([lang, n]) => `${lang}: ${n} ${n === 1 ? "file" : "files"}`).join(", ")
          : "No supported languages found."}
      </p>
      <h2>Checks</h2>
      {failed.length === 0 ? (
        <p class="sub">Everything passes.</p>
      ) : (
        <Checks result={{ ...report.checks, steps: failed }} />
      )}
      <h2>Setup</h2>
      <label class="row" style={{ marginBottom: 8 }}>
        Base branch
        <select
          class="field"
          style={{ width: "auto" }}
          value={base}
          onChange={(e) => setBase(e.currentTarget.value)}
        >
          {report.branches.map((b) => (
            <option key={b} value={b}>
              {b}
            </option>
          ))}
        </select>
      </label>
      {report.folders.length > 1 && (
        <p>
          <label class="row">
            <input type="checkbox" checked={mono} onChange={(e) => setMono(e.currentTarget.checked)} />
            Add each top-level folder as its own project
          </label>
        </p>
      )}
      <p>
        <label class="row">
          <input type="checkbox" checked={grace} onChange={(e) => setGrace(e.currentTarget.checked)} />
          Start with a grace period: failed checks warn but don't block, until the project first passes
        </label>
      </p>
      <p class="sub">Adding creates an exo/logs branch and a pre-commit hook. It doesn't change your code.</p>
      <div class="row">
        <button type="button" class="btn primary" disabled={busy} onClick={add}>
          {busy ? "Adding" : "Add project"}
        </button>
        <button type="button" class="btn" onClick={onBack}>
          Back
        </button>
      </div>
    </div>
  );
}

function AddProject({ onAdded }: { onAdded: () => void }) {
  const [source, setSource] = useState("");
  const [found, setFound] = useState<string[]>([]);
  const [github, setGithub] = useState<GithubRepo[]>([]);
  const [report, setReport] = useState<ImportReport | null>(null);
  const [busy, setBusy] = useState("");
  useEffect(() => {
    api<string[]>("/api/scan").then(setFound).catch(fail);
    // Not everyone has gh, and local repos work without it.
    api<GithubRepo[]>("/api/import/github")
      .then(setGithub)
      .catch(() => {});
  }, []);
  const inspect = async (s: string) => {
    setBusy(s);
    try {
      setReport(await post<ImportReport>("/api/import/inspect", { source: s }));
    } catch (e) {
      fail(e);
    } finally {
      setBusy("");
    }
  };
  if (report) return <ImportDetails report={report} onDone={onAdded} onBack={() => setReport(null)} />;
  const q = source.trim().toLowerCase();
  const local = new Set(found.map((p) => p.split("/").pop()?.toLowerCase()));
  const remote = github
    .filter(
      (r) =>
        !local.has(r.nameWithOwner.split("/")[1]?.toLowerCase()) && r.nameWithOwner.toLowerCase().includes(q),
    )
    .slice(0, 12);
  return (
    <div class="page">
      <h1>Add project</h1>
      <p class="sub">
        Paste a local path, a folder inside a repo, or a GitHub repo. Nothing changes until you confirm.
      </p>
      <form
        class="row"
        onSubmit={(e) => {
          e.preventDefault();
          void inspect(source);
        }}
      >
        <input
          class="field"
          style={{ flex: 1 }}
          placeholder="~/projects/my-repo or owner/repo"
          value={source}
          onInput={(e) => setSource(e.currentTarget.value)}
        />
        <button class="btn primary" disabled={!!busy || !q} type="submit">
          Inspect
        </button>
      </form>
      {busy && (
        <p class="sub">Inspecting {busy}. Checks can take a minute, and GitHub repos are cloned first.</p>
      )}
      {found.length > 0 && <h2>On this machine</h2>}
      {found
        .filter((p) => p.toLowerCase().includes(q))
        .map((p) => (
          <button key={p} type="button" class="item" disabled={!!busy} onClick={() => inspect(p)}>
            <span class="main t">{p}</span>
          </button>
        ))}
      {remote.length > 0 && <h2>On GitHub</h2>}
      {remote.map((r) => (
        <button
          key={r.nameWithOwner}
          type="button"
          class="item"
          disabled={!!busy}
          onClick={() => inspect(r.nameWithOwner)}
        >
          <span class="main t">{r.nameWithOwner}</span>
          <span class="s">{r.isPrivate ? "Private" : "Public"}</span>
        </button>
      ))}
    </div>
  );
}

function ModelsSettings({ onSaved }: { onSaved: () => void }) {
  const [info, setInfo] = useState<ModelInfo | null>(null);
  const [roster, setRoster] = useState<Slot[]>([]);
  const [subagent, setSubagent] = useState("");
  const [saved, setSaved] = useState("");
  const [busy, setBusy] = useState(false);
  const snapshot = JSON.stringify([roster, subagent]);
  useEffect(() => {
    api<ModelInfo>("/api/models")
      .then((m) => {
        setInfo(m);
        setRoster(m.roster);
        setSubagent(m.subagent_model ?? "");
        setSaved(JSON.stringify([m.roster, m.subagent_model ?? ""]));
      })
      .catch(fail);
  }, []);
  if (!info) return <p class="sub">Loading models</p>;
  const edit = (i: number, patch: Partial<Slot>) =>
    setRoster(roster.map((s, j) => (j === i ? { ...s, ...patch } : s)));
  const move = (i: number, by: number) => {
    const next = [...roster];
    const [slot] = next.splice(i, 1);
    if (slot) next.splice(i + by, 0, slot);
    setRoster(next);
  };
  const save = async () => {
    setBusy(true);
    try {
      await api("/api/models", "PUT", { roster, subagent_model: subagent });
      setSaved(snapshot);
      onSaved();
      showToast("Saved");
    } catch (e) {
      fail(e);
    } finally {
      setBusy(false);
    }
  };
  const known = (s: Slot) => (s.agent === "claude" ? info.claude : info.opencode).includes(s.model);
  return (
    <>
      <p class="sub">
        The first slot is the default for new chats. Open chats keep the model they started with.
      </p>
      <datalist id="models-claude">
        {info.claude.map((m) => (
          <option key={m} value={m} />
        ))}
      </datalist>
      <datalist id="models-opencode">
        {info.opencode.map((m) => (
          <option key={m} value={m} />
        ))}
      </datalist>
      {roster.map((s, i) => (
        <div class="slot" key={i}>
          <input
            class="field"
            aria-label="Slot name"
            placeholder="Name"
            maxLength={24}
            value={s.name}
            onInput={(e) => edit(i, { name: e.currentTarget.value })}
          />
          <select
            class="field"
            aria-label="Agent"
            value={s.agent}
            onChange={(e) => edit(i, { agent: e.currentTarget.value })}
          >
            <option value="claude">Claude Code</option>
            <option value="opencode">OpenCode</option>
          </select>
          <input
            class="field"
            aria-label="Model"
            list={`models-${s.agent}`}
            placeholder={s.agent === "claude" ? "haiku" : "provider/model"}
            value={s.model}
            onInput={(e) => edit(i, { model: e.currentTarget.value })}
          />
          <div class="row slot-actions">
            <button
              type="button"
              class="btn"
              aria-label="Move up"
              disabled={i === 0}
              onClick={() => move(i, -1)}
            >
              ↑
            </button>
            <button
              type="button"
              class="btn"
              aria-label="Move down"
              disabled={i === roster.length - 1}
              onClick={() => move(i, 1)}
            >
              ↓
            </button>
            <button
              type="button"
              class="btn danger"
              disabled={roster.length <= 2}
              onClick={() => setRoster(roster.filter((_, j) => j !== i))}
            >
              Remove
            </button>
          </div>
          <div class="slot-note">
            {[i === 0 ? "Default" : "", s.model && !known(s) ? "Not in the known model list" : ""]
              .filter(Boolean)
              .join(" · ")}
          </div>
        </div>
      ))}
      <button
        type="button"
        class="btn"
        disabled={roster.length >= 5}
        onClick={() => setRoster([...roster, { name: "", agent: "opencode", model: "" }])}
      >
        Add slot
      </button>
      <h2>Subagent model</h2>
      <p class="sub">
        Every subagent in Claude Code chats uses this, including Explore and Plan. Leave it empty to use each
        subagent's own default. Running agents pick it up when they next start.
      </p>
      <input
        class="field"
        style={{ maxWidth: 320 }}
        aria-label="Subagent model"
        list="models-claude"
        placeholder="Default"
        value={subagent}
        onInput={(e) => setSubagent(e.currentTarget.value)}
      />
      <h2>OpenCode</h2>
      <p class="sub">
        {info.opencode_error ??
          `${info.opencode.length} models available. Add providers with opencode auth login, or local models in OpenCode's config.`}
      </p>
      <button type="button" class="btn primary" disabled={busy || snapshot === saved} onClick={save}>
        {busy ? "Saving" : "Save"}
      </button>
    </>
  );
}

function ApprovalSettings() {
  const [info, setInfo] = useState<AllowlistInfo | null>(null);
  const [text, setText] = useState("");
  const [busy, setBusy] = useState(false);
  const load = useCallback(async () => {
    const l = await api<AllowlistInfo>("/api/allowlist");
    setInfo(l);
    setText(l.bash.join("\n"));
  }, []);
  useEffect(() => {
    load().catch(fail);
  }, [load]);
  if (!info) return <p class="sub">Loading the allowlist</p>;
  const save = async () => {
    setBusy(true);
    try {
      await api("/api/allowlist", "PUT", { bash: text.split("\n") });
      await load();
      showToast("Saved");
    } catch (e) {
      fail(e);
    } finally {
      setBusy(false);
    }
  };
  return (
    <>
      <p class="sub">
        Shell commands agents run without asking, one per line. Anything else stops at an approval card.
      </p>
      <p class="sub">
        Each line is a prefix, so <code>git</code> would also allow <code>git push</code>. List subcommands
        where the bare command can do harm.
      </p>
      <textarea
        class="field allowlist"
        aria-label="Allowed commands"
        rows={Math.max(12, text.split("\n").length + 1)}
        spellcheck={false}
        value={text}
        onInput={(e) => setText(e.currentTarget.value)}
      />
      <p class="sub">
        New chats use this right away. Open Claude Code chats pick it up when their agent next starts, and
        OpenCode on the next message sent while no other OpenCode chat is working.
      </p>
      <div class="row">
        <button
          type="button"
          class="btn primary"
          disabled={busy || text === info.bash.join("\n")}
          onClick={save}
        >
          {busy ? "Saving" : "Save"}
        </button>
        <button type="button" class="btn" onClick={() => setText(info.defaults.join("\n"))}>
          Use defaults
        </button>
      </div>
    </>
  );
}

const firstSection = { id: "models", label: "Models", View: ModelsSettings };
const settingsSections = [
  firstSection,
  { id: "approval", label: "Command approval", View: ApprovalSettings },
];

function SettingsPage({ section, onSaved }: { section: string; onSaved: () => void }) {
  const current = settingsSections.find((s) => s.id === section) ?? firstSection;
  return (
    <div class="page">
      <h1>Settings</h1>
      <nav class="tabs">
        {settingsSections.map((s) => (
          <a key={s.id} class={s === current ? "on" : ""} href={`#/settings/${s.id}`}>
            {s.label}
          </a>
        ))}
      </nav>
      <current.View onSaved={onSaved} />
    </div>
  );
}

type Measure = "billed" | "equivalent" | "tokens";

const measures: { id: Measure; label: string }[] = [
  { id: "billed", label: "Billed" },
  { id: "equivalent", label: "API equivalent" },
  { id: "tokens", label: "Tokens" },
];

const showMeasure = (m: Measure, n: number) => (m === "tokens" ? compact(n) : money(n));

// The next round number at or above n, so the axis reads cleanly.
function roundUp(n: number): number {
  const e = 10 ** Math.floor(Math.log10(n));
  const f = n / e;
  return (f <= 1 ? 1 : f <= 2 ? 2 : f <= 5 ? 5 : 10) * e;
}

function UsageBars({ report, measure }: { report: UsageReport; measure: Measure }) {
  const [hover, setHover] = useState<number | null>(null);
  const box = useRef<HTMLDivElement>(null);
  const rows = report.buckets;
  const peak = Math.max(...rows.map((r) => r[measure]), 0);
  if (peak === 0) return <div class="empty">Nothing to show for this measure in this period.</div>;
  const top = roundUp(peak);
  const shortTimes = report.period === "hour" || report.period === "day";
  const when = (r: UsageRow) => {
    const d = new Date(Number(r.key));
    return shortTimes
      ? d.toLocaleTimeString([], { hour: "numeric", minute: "2-digit" })
      : d.toLocaleDateString([], { month: "short", day: "numeric" });
  };
  const move = (e: MouseEvent) => {
    const r = box.current?.getBoundingClientRect();
    if (r) setHover(Math.min(Math.floor(((e.clientX - r.left) / r.width) * rows.length), rows.length - 1));
  };
  const shown = hover === null ? undefined : rows[hover];
  const first = rows[0];
  const last = rows[rows.length - 1];
  return (
    <div class="usage-chart">
      <div class="usage-axis">
        <span>{showMeasure(measure, top)}</span>
        <span>{showMeasure(measure, top / 2)}</span>
        <span>{showMeasure(measure, 0)}</span>
      </div>
      <div class="usage-plot">
        {/* biome-ignore lint/a11y/noStaticElementInteractions: hover only; the tables below hold the same data */}
        <div ref={box} class="usage-bars" onMouseMove={move} onMouseLeave={() => setHover(null)}>
          {rows.map((r) => (
            <div key={r.key} class="usage-slot">
              {r[measure] > 0 && <i style={{ height: `${(r[measure] / top) * 100}%` }} />}
            </div>
          ))}
          {shown && hover !== null && (
            <div class="tip" style={{ left: `min(${(hover / rows.length) * 100}%, calc(100% - 170px))` }}>
              {when(shown)} · {showMeasure(measure, shown[measure])}
            </div>
          )}
        </div>
        {first && last && (
          <div class="usage-times">
            <span>{when(first)}</span>
            <span>{when(last)}</span>
          </div>
        )}
      </div>
    </div>
  );
}

function UsageTable({ title, rows, link }: { title: string; rows: UsageRow[]; link?: boolean }) {
  if (rows.length === 0) return null;
  return (
    <>
      <h2>{title}</h2>
      <table class="usage-table">
        <thead>
          <tr>
            <th />
            <th>Billed</th>
            <th>API equivalent</th>
            <th>Tokens</th>
            <th>Cached</th>
          </tr>
        </thead>
        <tbody>
          {rows.map((r) => (
            <tr key={r.key}>
              <td>{link ? <a href={`#/c/${r.key}`}>{r.label}</a> : r.label}</td>
              <td>{money(r.billed)}</td>
              <td>{money(r.equivalent)}</td>
              <td>{compact(r.tokens)}</td>
              <td>{compact(r.cached)}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </>
  );
}

function UsagePage({ state, tick, onSaved }: { state: AppState | null; tick: number; onSaved: () => void }) {
  const [period, setPeriod] = useState("week");
  const [measure, setMeasure] = useState<Measure>("billed");
  const [report, setReport] = useState<UsageReport | null>(null);
  const [limit, setLimit] = useState("");
  const [budgetPeriod, setBudgetPeriod] = useState("");
  const meter = state?.meter;
  useEffect(() => {
    api<UsageReport>(`/api/usage?period=${period}`).then(setReport).catch(fail);
  }, [period, tick]);
  const shownLimit = limit || String(meter?.limit ?? "");
  const shownPeriod = budgetPeriod || meter?.period || "day";
  const saveBudget = async () => {
    try {
      await api("/api/usage/budget", "PUT", { limit: Number(shownLimit), period: shownPeriod });
      onSaved();
      showToast("Saved");
    } catch (e) {
      fail(e);
    }
  };
  return (
    <div class="page">
      <h1>Usage</h1>
      <p class="sub">
        Billed is what API logins cost. API equivalent prices subscription use at API rates, which is useful
        for comparison but isn't money you paid.
      </p>
      <div class="pills" style={{ marginBottom: 14 }}>
        {[
          ["hour", "Hour"],
          ["day", "Day"],
          ["week", "Week"],
          ["month", "Month"],
          ["all", "All"],
        ].map(([id, label]) => (
          <button
            key={id}
            type="button"
            class={`pill ${period === id ? "on" : ""}`}
            onClick={() => setPeriod(id ?? "week")}
          >
            {label}
          </button>
        ))}
      </div>
      {report && report.period === period && (
        <>
          <div class="tiles">
            <div>
              <div class="stat">{money(report.total.billed)}</div>
              <div class="sub">Billed</div>
            </div>
            <div>
              <div class="stat">{money(report.total.equivalent)}</div>
              <div class="sub">API equivalent</div>
            </div>
            <div>
              <div class="stat">{compact(report.total.tokens)}</div>
              <div class="sub">Tokens</div>
            </div>
            <div>
              <div class="stat">{compact(report.total.cached)}</div>
              <div class="sub">Cached tokens read</div>
            </div>
          </div>
          {meter && meter.quota.length > 0 && (
            <>
              <h2>Claude subscription</h2>
              {meter.quota.map((q) => (
                <div key={q.name} class="quota">
                  <span>{quotaName(q.name)}</span>
                  <Gauge used={q.used} />
                  <span>
                    {Math.round(q.used * 100)}% · resets{" "}
                    {new Date(q.resets).toLocaleString([], {
                      weekday: "short",
                      hour: "numeric",
                      minute: "2-digit",
                    })}
                  </span>
                </div>
              ))}
            </>
          )}
          {report.total.turns === 0 ? (
            <div class="empty">No agent turns in this period.</div>
          ) : (
            <>
              <h2 class="row">
                Over time
                <span class="spacer" />
                <span class="pills">
                  {measures.map((m) => (
                    <button
                      key={m.id}
                      type="button"
                      class={`pill ${measure === m.id ? "on" : ""}`}
                      onClick={() => setMeasure(m.id)}
                    >
                      {m.label}
                    </button>
                  ))}
                </span>
              </h2>
              <UsageBars report={report} measure={measure} />
              <UsageTable title="Projects" rows={report.projects} />
              <UsageTable title="Models" rows={report.models} />
              <UsageTable title="Biggest chats" rows={report.chats} link />
            </>
          )}
        </>
      )}
      <h2>Budget bar</h2>
      <p class="sub">The bar at the top of the app shows billed dollars against this limit.</p>
      <div class="row">
        <label class="row">
          Limit in dollars
          <input
            class="field"
            style={{ width: 90 }}
            type="number"
            min="0"
            step="any"
            value={shownLimit}
            onInput={(e) => setLimit(e.currentTarget.value)}
          />
        </label>
        <label class="row">
          Over the last
          <select
            class="field"
            style={{ width: "auto" }}
            value={shownPeriod}
            onChange={(e) => setBudgetPeriod(e.currentTarget.value)}
          >
            <option value="hour">Hour</option>
            <option value="day">Day</option>
            <option value="week">Week</option>
            <option value="month">Month</option>
          </select>
        </label>
        <button type="button" class="btn primary" onClick={saveBudget}>
          Save
        </button>
      </div>
    </div>
  );
}

// Unsent text is kept in localStorage so it survives a reload. Images only last until
// then, because they can overflow its quota.
const draftImages = new Map<string, Attachment[]>();

// cacheExpired is true when replying would rewrite a large history: Claude
// Code's prompt cache lasts an hour after the last model call.
function cacheExpired(c: Chat): boolean {
  return (c.context ?? 0) >= 50_000 && !!c.context_at && Date.now() - c.context_at > 60 * 60_000;
}

function Composer(props: {
  draft: string;
  roster?: Slot[];
  slot?: string;
  onSlot?: (s: string) => void;
  placeholder: string;
  // status is the agent's run state, "working" or "blocked", while a turn is live.
  status?: string;
  // onStop adds the stop button, enabled while status is set.
  onStop?: () => void;
  // mode adds the implement switch beside the stop button; mode is "ideate" or "implement".
  mode?: string;
  onMode?: (implement: boolean) => void;
  // tray turns on the context tray, starting from defaults.
  tray?: TrayTarget & { defaults: ContextItem[] };
  onSend: (text: string, images: Attachment[], context: ContextItem[]) => Promise<void>;
}) {
  const key = `exo.draft.${props.draft}`;
  const ctxKey = `exo.ctx.${props.draft}`;
  const defaults = props.tray?.defaults ?? [];
  const [items, setItems] = useState<ContextItem[]>(() => {
    try {
      return JSON.parse(localStorage.getItem(ctxKey) ?? "") as ContextItem[];
    } catch {
      return defaults;
    }
  });
  const [text, setText] = useState(() => localStorage.getItem(key) ?? "");
  const [images, setImages] = useState(() => draftImages.get(key) ?? []);
  const [drag, setDrag] = useState(false);
  const [busy, setBusy] = useState(false);
  useEffect(() => {
    if (text) localStorage.setItem(key, text);
    else localStorage.removeItem(key);
    draftImages.set(key, images);
  }, [key, text, images]);
  useEffect(() => {
    if (JSON.stringify(items) === JSON.stringify(defaults)) localStorage.removeItem(ctxKey);
    else localStorage.setItem(ctxKey, JSON.stringify(items));
  }, [ctxKey, items]);
  const addPath = async (raw: string) => {
    if (!props.tray) return;
    const path = await repoPath(props.tray, raw);
    if (path) setItems((cur) => addItem(cur, { kind: "file", path }));
    else fail(new Error(`${raw} isn't a file in this repo`));
  };
  const addFiles = async (files: Iterable<File>) => {
    const pics = [...files].filter((f) => f.type.startsWith("image/"));
    const read = await Promise.all(pics.map(readImage));
    setImages((cur) => [...cur, ...read]);
  };
  const canSend = !busy && !props.status && (!!text.trim() || images.length > 0);
  const spinning = busy || props.status === "working";
  const goTitle =
    props.status === "working"
      ? "The agent is working"
      : props.status === "blocked"
        ? "The agent is waiting on you"
        : busy
          ? "Sending"
          : "Send (Enter)";
  const send = async () => {
    if (!canSend) return;
    setBusy(true);
    try {
      await props.onSend(text, images, props.tray ? items : []);
      // Sending can navigate away, and an unmounted composer can't clear these through state.
      localStorage.removeItem(key);
      localStorage.removeItem(ctxKey);
      draftImages.delete(key);
      setText("");
      setImages([]);
      setItems(defaults);
    } catch (e) {
      fail(e);
    } finally {
      setBusy(false);
    }
  };
  return (
    <section
      aria-label="Message"
      class={`composer ${drag ? "drag" : ""}`}
      onDragOver={(e) => {
        e.preventDefault();
        setDrag(true);
      }}
      onDragLeave={() => setDrag(false)}
      onDrop={(e) => {
        e.preventDefault();
        setDrag(false);
        const path = e.dataTransfer?.getData(pathMime);
        if (path) void addPath(path).catch(fail);
        else void addFiles(e.dataTransfer?.files ?? []);
      }}
    >
      {props.tray && <ContextTray target={props.tray} items={items} setItems={setItems} />}
      {images.length > 0 && (
        <div class="thumbs">
          {images.map((img, i) => (
            <button
              key={img.data.slice(0, 40)}
              type="button"
              class="pill"
              title="Remove"
              onClick={() => setImages(images.filter((_, j) => j !== i))}
            >
              <img src={`data:${img.mime};base64,${img.data}`} alt="Attachment" />
            </button>
          ))}
        </div>
      )}
      <textarea
        rows={2}
        value={text}
        placeholder={props.placeholder}
        onInput={(e) => setText(e.currentTarget.value)}
        onPaste={(e) => void addFiles(e.clipboardData?.files ?? [])}
        onKeyDown={(e) => {
          if (e.key === "Enter" && !e.shiftKey) {
            e.preventDefault();
            void send();
          }
        }}
      />
      <div class="row">
        {props.roster && (
          <div class="pills">
            {props.roster.map((s) => (
              <button
                key={s.name}
                type="button"
                class={`pill ${props.slot === s.name ? "on" : ""}`}
                title={`${s.agent}: ${s.model}`}
                onClick={() => props.onSlot?.(s.name)}
              >
                {s.name}
              </button>
            ))}
          </div>
        )}
        <span class="spacer" />
        {props.mode !== undefined && (
          <button
            type="button"
            class={`switch${props.mode === "implement" ? " on" : ""}`}
            role="switch"
            aria-checked={props.mode === "implement"}
            title={
              props.mode === "implement"
                ? "On: the agent edits files and commits before each turn ends"
                : "Off: ideating, the agent reads and discusses but doesn't edit"
            }
            onClick={() => props.onMode?.(props.mode !== "implement")}
          >
            <span class="knob" />
            Implement
          </button>
        )}
        {props.onStop && (
          <button
            type="button"
            class="run stop"
            title={props.status ? "Stop the agent" : "Nothing is running"}
            aria-label="Stop"
            disabled={!props.status}
            onClick={props.onStop}
          >
            <svg viewBox="0 0 16 16" aria-hidden="true">
              <rect x="4" y="4" width="8" height="8" rx="1.5" />
            </svg>
          </button>
        )}
        <button
          type="button"
          class={`run go ${spinning ? "spinning" : ""} ${props.status === "blocked" ? "blocked" : ""}`}
          title={goTitle}
          aria-label={goTitle}
          aria-busy={spinning}
          disabled={!canSend}
          onClick={send}
        >
          {spinning ? (
            <span class="spin" aria-hidden="true" />
          ) : (
            <svg viewBox="0 0 16 16" aria-hidden="true">
              <path d="M8 13V3M3.5 7.5 8 3l4.5 4.5" fill="none" />
            </svg>
          )}
        </button>
      </div>
    </section>
  );
}

function LOCChart({ points }: { points: LOCPoint[] }) {
  const [hover, setHover] = useState<number | null>(null);
  const box = useRef<HTMLDivElement>(null);
  const W = 800;
  const H = 170;
  const L = 44;
  const B = 22;
  const last = points[points.length - 1];
  if (!last) return null;
  const maxY = Math.max(...points.map((p) => p.total), 1);
  const ticks = [0, maxY / 2, maxY].map((v) => Math.round(v));
  const x = (i: number) => L + (i / Math.max(points.length - 1, 1)) * (W - L - 10);
  const y = (v: number) => H - B - (v / maxY) * (H - B - 10);
  const path = points.map((p, i) => `${i ? "L" : "M"}${x(i).toFixed(1)} ${y(p.total).toFixed(1)}`).join("");
  const shown = hover === null ? null : (points[hover] ?? null);
  const shownX = hover === null ? 0 : x(hover);
  const move = (e: MouseEvent) => {
    const r = box.current?.getBoundingClientRect();
    if (!r) return;
    const offset = ((e.clientX - r.left) / r.width) * W - L;
    const i = Math.round((offset / (W - L - 10)) * (points.length - 1));
    setHover(Math.max(0, Math.min(points.length - 1, i)));
  };
  const langs = Object.entries(last.by_lang).sort((a, b) => b[1] - a[1]);
  return (
    <div>
      <div class="row">
        <span class="stat">{last.total.toLocaleString()}</span>
        <span class="sub" style={{ margin: 0 }}>
          lines of code
          {langs.length > 0 ? `: ${langs.map(([l, n]) => `${l} ${n.toLocaleString()}`).join(", ")}` : ""}
        </span>
      </div>
      {points.length > 1 && (
        // biome-ignore lint/a11y/noStaticElementInteractions: hover only; the table of values is in the stat above
        <div ref={box} class="chart" onMouseMove={move} onMouseLeave={() => setHover(null)}>
          <svg
            viewBox={`0 0 ${W} ${H}`}
            preserveAspectRatio="none"
            role="img"
            aria-label="Lines of code per commit"
          >
            {ticks.map((t) => (
              <g key={t}>
                <line
                  class="grid"
                  x1={L}
                  x2={W - 10}
                  y1={y(t)}
                  y2={y(t)}
                  vector-effect="non-scaling-stroke"
                />
                <text class="axis" x={L - 6} y={y(t) + 4} text-anchor="end">
                  {t.toLocaleString()}
                </text>
              </g>
            ))}
            <path class="line" d={path} vector-effect="non-scaling-stroke" />
            {shown && (
              <>
                <line
                  class="cross"
                  x1={shownX}
                  x2={shownX}
                  y1={10}
                  y2={H - B}
                  vector-effect="non-scaling-stroke"
                />
                <circle class="mark" cx={shownX} cy={y(shown.total)} r={4} />
              </>
            )}
          </svg>
          {shown && (
            <div class="tip" style={{ left: `min(${(shownX / W) * 100}%, calc(100% - 170px))` }}>
              {shown.total.toLocaleString()} lines · {shown.commit.slice(0, 7)} ·{" "}
              {new Date(shown.time).toLocaleDateString()}
            </div>
          )}
        </div>
      )}
    </div>
  );
}

function Checks({ result }: { result: CheckResult }) {
  return (
    <div>
      {result.steps.map((s) => (
        <div key={`${s.lang}-${s.step}`} class={`check ${s.ok ? "" : "bad"}`} style={{ display: "block" }}>
          <b>
            {s.ok ? "✓" : "✕"} {[s.lang, s.step].filter(Boolean).join(" ")}
          </b>
          {s.output && <pre>{s.output}</pre>}
        </div>
      ))}
    </div>
  );
}

function ImportSessions({ slug }: { slug: string }) {
  const [list, setList] = useState<SessionInfo[] | null>(null);
  const [picked, setPicked] = useState<Set<string>>(new Set());
  const [busy, setBusy] = useState(false);
  useEffect(() => {
    api<SessionInfo[]>(`/api/projects/${slug}/sessions`).then(setList).catch(fail);
  }, [slug]);
  if (!list) return <div class="page sub">Reading Claude Code sessions</div>;
  const available = list.filter((s) => !s.imported);
  const toggle = (id: string) => {
    const next = new Set(picked);
    if (!next.delete(id)) next.add(id);
    setPicked(next);
  };
  const chosen = available.filter((s) => picked.has(s.id));
  const redactions = chosen.reduce((n, s) => n + s.redactions, 0);
  const images = chosen.reduce((n, s) => n + s.images, 0);
  const run = async () => {
    setBusy(true);
    try {
      const r = await post<{ imported: number }>(`/api/projects/${slug}/sessions`, { sessions: [...picked] });
      showToast(`Imported ${r.imported} ${r.imported === 1 ? "chat" : "chats"}`);
      location.hash = `#/p/${slug}`;
    } catch (e) {
      fail(e);
    } finally {
      setBusy(false);
    }
  };
  return (
    <div class="page">
      <h1>Import Claude Code chats</h1>
      <p class="sub">
        Chosen chats become permanent history on this repo's exo/logs branch. Secrets are redacted on a
        best-effort basis, so only import what you're comfortable keeping in git. Images are left out.
      </p>
      {list.length === 0 && <div class="empty">No Claude Code sessions ran in this project.</div>}
      {available.length > 0 && (
        <p>
          <button
            type="button"
            class="btn"
            onClick={() =>
              setPicked(new Set(picked.size === available.length ? [] : available.map((s) => s.id)))
            }
          >
            {picked.size === available.length ? "Select none" : "Select all"}
          </button>
        </p>
      )}
      {list.map((s) => (
        <label key={s.id} class="item">
          <input
            type="checkbox"
            disabled={s.imported}
            checked={s.imported || picked.has(s.id)}
            onChange={() => toggle(s.id)}
          />
          <span class="main">
            <div class="t">{s.title}</div>
            <div class="s">
              {[
                new Date(s.time).toLocaleDateString(),
                `${s.messages} messages`,
                s.branch,
                s.redactions > 0 ? `${s.redactions} redactions` : "",
                s.images > 0 ? `${s.images} images left out` : "",
                s.imported ? "already imported" : "",
              ]
                .filter(Boolean)
                .join(" · ")}
            </div>
          </span>
        </label>
      ))}
      {chosen.length > 0 && (
        <p class="sub">
          {chosen.length} chosen, with {redactions} redactions and {images} images left out.
        </p>
      )}
      <button type="button" class="btn primary" disabled={busy || chosen.length === 0} onClick={run}>
        {busy ? "Importing" : "Import"}
      </button>
    </div>
  );
}

function ProjectView({ slug, state, tick }: { slug: string; state: AppState | null; tick: number }) {
  const [d, setD] = useState<ProjectDetail | null>(null);
  const [slot, setSlot] = useState("");
  const [running, setRunning] = useState(false);
  useEffect(() => {
    api<ProjectDetail>(`/api/projects/${slug}`).then(setD).catch(fail);
  }, [slug, tick]);
  const roster = state?.roster ?? [];
  // A saved roster may have dropped the picked slot.
  const current = roster.some((s) => s.name === slot) ? slot : (roster[0]?.name ?? "");
  if (!d || d.project.slug !== slug) return null;
  const start = async (text: string, images: Attachment[], context: ContextItem[]) => {
    const c = await post<Chat>("/api/chats", { project: slug, slot: current, text, images, context });
    location.hash = `#/c/${c.id}`;
  };
  const check = async () => {
    setRunning(true);
    try {
      const res = await post<CheckResult>(`/api/projects/${slug}/check`);
      setD({ ...d, checks: res });
    } catch (e) {
      fail(e);
    } finally {
      setRunning(false);
    }
  };
  const settings = async (patch: { base?: string; grace?: boolean; auto_restart?: boolean }) => {
    try {
      await post(`/api/projects/${slug}/settings`, {
        base: d.project.base,
        grace: !!d.project.grace,
        auto_restart: !!d.project.auto_restart,
        ...patch,
      });
      setD({ ...d, project: { ...d.project, ...patch } });
    } catch (e) {
      fail(e);
    }
  };
  const remove = async () => {
    if (!confirm(`Remove ${d.project.name} from exo? The repository and chat logs will not be deleted.`))
      return;
    try {
      await api<unknown>(`/api/projects/${slug}`, "DELETE");
      location.hash = "#/";
    } catch (e) {
      fail(e);
    }
  };
  const fixThese = () => {
    const failures = (d.checks?.steps ?? [])
      .filter((s) => !s.ok)
      .map((s) => `${[s.lang, s.step].filter(Boolean).join(" ")}:\n${s.output ?? ""}`)
      .join("\n\n");
    return start(
      `Fix these exo check failures. Keep behavior the same.\n\n${failures}`,
      [],
      newChatItems,
    ).catch(fail);
  };
  const restart = async (part: "frontend" | "backend") => {
    const busy = state?.chats.filter((c) => c.status === "working" || c.status === "blocked").length ?? 0;
    if (
      part === "backend" &&
      busy > 0 &&
      !confirm(
        `This stops ${busy} running chat(s). They pick up again when you next message them. Restart the backend?`,
      )
    )
      return;
    try {
      await post(`/api/projects/${slug}/restart/${part}`);
    } catch (e) {
      fail(e);
    }
  };
  const status = state?.restart;
  const live = new Map(state?.chats.map((c) => [c.id, c]));
  const open = d.chats.filter((c) => !["merged", "closed", "imported"].includes(c.status));
  const done = d.chats.filter((c) => c.status === "merged" || c.status === "closed");
  const imported = d.chats.filter((c) => c.status === "imported");
  return (
    <div class="page">
      <div class="row">
        <h1 style={{ flex: 1 }}>{d.project.name}</h1>
        {d.restart && (
          <>
            <button
              type="button"
              class={`switch${d.project.auto_restart ? " on" : ""}`}
              role="switch"
              aria-checked={!!d.project.auto_restart}
              title="After each merge, restart whatever it changed. The backend waits for running chats to finish."
              onClick={() => void settings({ auto_restart: !d.project.auto_restart })}
            >
              <span class="knob" />
              Restart on merge
            </button>
            <button type="button" class="btn" onClick={() => void restart("frontend")}>
              Restart frontend
            </button>
            {d.restart.backend && (
              <button
                type="button"
                class="btn"
                disabled={status?.running}
                onClick={() => void restart("backend")}
              >
                {status?.running ? "Restarting backend" : "Restart backend"}
              </button>
            )}
          </>
        )}
      </div>
      {d.restart && status?.pending && (
        <div class="notice">The backend restarts when {status.waiting} running chat(s) finish.</div>
      )}
      {d.restart && status?.failed && (
        <div class="notice bad">{`The last restart failed, and exo is still running.\n\n${status.log ?? ""}`}</div>
      )}
      <p class="sub">
        {d.project.path === "." ? d.project.repo : `${d.project.repo}/${d.project.path}`} · {d.project.base}
        {d.site && (
          <>
            {" · "}
            <a href={d.site} target="_blank" rel="noreferrer">
              Open site
            </a>
          </>
        )}
      </p>
      <Composer
        key={slug}
        draft={`project.${slug}`}
        roster={roster}
        slot={current}
        onSlot={setSlot}
        placeholder="Start a chat in this project"
        tray={{ project: slug, defaults: newChatItems }}
        onSend={start}
      />
      {open.length > 0 && <h2>Open chats</h2>}
      {open.map((c) => {
        const o = live.get(c.id);
        return <ChatRow key={c.id} chat={o ?? c} dot={o ? chatDot(o) : "idle"} reason={o?.reason} />;
      })}
      <h2>Code</h2>
      {d.loc_error && <div class="notice bad">{d.loc_error}</div>}
      <LOCChart points={d.loc} />
      <h2 class="row">
        Checks
        <span class="spacer" />
        <button type="button" class="btn" disabled={running} onClick={check}>
          {running ? "Running" : "Run checks"}
        </button>
      </h2>
      <div class="row" style={{ marginBottom: 8 }}>
        <label class="row">
          Base branch
          <select
            class="field"
            style={{ width: "auto" }}
            value={d.project.base}
            onChange={(e) => settings({ base: e.currentTarget.value })}
          >
            {d.branches.map((b) => (
              <option key={b} value={b}>
                {b}
              </option>
            ))}
          </select>
        </label>
        <label class="row">
          <input
            type="checkbox"
            checked={!!d.project.grace}
            onChange={(e) => settings({ grace: e.currentTarget.checked })}
          />
          Grace period: failed checks warn but don't block
        </label>
      </div>
      {d.checks && !d.checks.ok && (
        <button type="button" class="btn primary" style={{ marginBottom: 8 }} onClick={fixThese}>
          Fix these
        </button>
      )}
      {d.checks ? (
        <Checks result={d.checks} />
      ) : (
        <div class="sub">Run them on {d.project.base} to see the result.</div>
      )}
      {done.length > 0 && <h2>Finished chats</h2>}
      {done.slice(0, 20).map((c) => (
        <ChatRow key={c.id} chat={c} dot="" />
      ))}
      {imported.length > 0 && <h2>Imported chats</h2>}
      {imported.slice(0, 50).map((c) => (
        <ChatRow key={c.id} chat={c} dot="" />
      ))}
      <div class="row">
        <a class="btn" href={`#/p/${slug}/import`}>
          Import Claude Code chats
        </a>
        <button type="button" class="btn danger" onClick={remove}>
          Remove project
        </button>
      </div>
    </div>
  );
}

function AskCard({ chat, ask }: { chat: string; ask: Ask }) {
  const [picked, setPicked] = useState<Record<string, string>>({});
  const send = (body: object) => post(`/api/chats/${chat}/answer`, { ask: ask.id, ...body }).catch(fail);
  if (ask.kind === "permission") {
    return (
      <div class="ask">
        <b>Allow {ask.tool}?</b>
        {ask.detail && <pre>{ask.detail}</pre>}
        <div class="row">
          <button type="button" class="btn primary" onClick={() => send({ decision: "allow" })}>
            Allow
          </button>
          <button type="button" class="btn" onClick={() => send({ decision: "always" })}>
            Always
          </button>
          <button type="button" class="btn danger" onClick={() => send({ decision: "deny" })}>
            Deny
          </button>
        </div>
      </div>
    );
  }
  const qs = ask.questions ?? [];
  const ready = qs.every((q) => picked[q.key]);
  return (
    <div class="ask">
      {ask.detail && <b>{ask.detail}</b>}
      {qs.map((q) => (
        <div key={q.key} style={{ marginBottom: 8 }}>
          <div>{q.text}</div>
          <div class="pills" style={{ marginTop: 4 }}>
            {q.options?.map((o) => (
              <button
                key={o.value}
                type="button"
                title={o.description}
                class={`pill ${picked[q.key] === o.value ? "on" : ""}`}
                onClick={() => setPicked({ ...picked, [q.key]: o.value })}
              >
                {o.label}
              </button>
            ))}
          </div>
          <input
            class="field"
            style={{ marginTop: 6 }}
            placeholder="Or type an answer"
            value={q.options?.some((o) => o.value === picked[q.key]) ? "" : (picked[q.key] ?? "")}
            onInput={(e) => setPicked({ ...picked, [q.key]: e.currentTarget.value })}
          />
        </div>
      ))}
      <button type="button" class="btn primary" disabled={!ready} onClick={() => send({ answers: picked })}>
        Answer
      </button>
    </div>
  );
}

function took(ms: number): string {
  const s = ms / 1000;
  if (s < 10) return `${s.toFixed(1)}s`;
  if (s < 60) return `${Math.round(s)}s`;
  return `${Math.floor(s / 60)}m ${Math.round(s % 60)}s`;
}

function toolKind(t: Tool): string {
  if (t.error) return "err";
  if (/^(read|grep|glob|ls|list|webfetch|websearch)$/i.test(t.name)) return "read";
  if (/^(edit|write|multiedit|notebookedit|patch)$/i.test(t.name)) return "edit";
  if (/^bash$/i.test(t.name)) return "bash";
  return "other";
}

// Waterfall lays out a message's tool calls on one time axis, like a browser's
// network tab. It returns null for messages without timings.
function useWaterfall(tools: Tool[] | undefined) {
  const timed = tools?.filter((t) => t.start) ?? [];
  const running = timed.some((t) => !t.end);
  const [now, setNow] = useState(Date.now());
  useEffect(() => {
    if (!running) return;
    const tick = setInterval(() => setNow(Date.now()), 1000);
    return () => clearInterval(tick);
  }, [running]);
  if (timed.length === 0) return null;
  const from = Math.min(...timed.map((t) => t.start ?? 0));
  const to = Math.max(...timed.map((t) => t.end || (running ? now : (t.start ?? 0))));
  const span = Math.max(to - from, 1);
  return (t: Tool) => {
    if (!t.start) return null;
    const end = t.end || Math.max(now, t.start);
    const left = ((t.start - from) / span) * 100;
    const width = ((end - t.start) / span) * 100;
    const label = took(end - t.start);
    return (
      <span class="fall" title={`${t.name} ${t.input ?? ""} · +${took(t.start - from)} · took ${label}`}>
        <span class="took">{label}</span>
        <span class="track">
          <span
            class={`bar ${toolKind(t)}${t.end ? "" : " live"}`}
            style={{ left: `${left}%`, width: `${width}%` }}
          />
        </span>
      </span>
    );
  };
}

// CommitList sits in the gutter right of the column, beside the turn that
// made each commit.
function CommitList({ commits }: { commits?: Commit[] }) {
  if (!commits?.length) return null;
  return (
    <div class="commits">
      {commits.map((c) => (
        <div key={c.sha} class="commit" title={`${c.sha.slice(0, 7)} ${c.title}`}>
          <span class="add">+{c.adds}</span> <span class="del">−{c.dels}</span>{" "}
          <span class="ct">{c.title}</span>
        </div>
      ))}
    </div>
  );
}

// commitsByMessage files each commit under the last message sent before it.
function commitsByMessage(msgs: Msg[], commits: Commit[] = []): Map<Msg, Commit[]> {
  const by = new Map<Msg, Commit[]>();
  for (const c of commits) {
    let at = msgs[msgs.length - 1];
    for (const m of msgs) if (m.time <= c.time) at = m;
    if (!at) continue;
    by.set(at, [...(by.get(at) ?? []), c]);
  }
  return by;
}

function Message({ chatId, m, commits }: { chatId: string; m: Msg; commits?: Commit[] }) {
  const fall = useWaterfall(m.tools);
  const html = useMemo(
    () => (m.role === "assistant" ? DOMPurify.sanitize(marked.parse(m.text, { async: false })) : ""),
    [m.role, m.text],
  );
  if (m.auto) {
    return (
      <div class="msg">
        <CommitList commits={commits} />
        <details class="tool">
          <summary>exo sent the failed checks back to the agent</summary>
          <pre>{m.text}</pre>
        </details>
      </div>
    );
  }
  if (m.role === "user") {
    return (
      <div class="msg user">
        <CommitList commits={commits} />
        {m.text}
        {m.context && m.context.length > 0 && (
          <div class="attached">
            Attached:{" "}
            {m.context
              .map((c) => `${c.label ?? c.path ?? c.kind}${c.err ? ` (not attached: ${c.err})` : ""}`)
              .join(", ")}
          </div>
        )}
        {m.images?.map((name) => (
          <img key={name} src={`/api/chats/${chatId}/images/${name}`} alt="Attachment" />
        ))}
      </div>
    );
  }
  return (
    <div class="msg">
      <CommitList commits={commits} />
      {m.tools?.map((t, i) => (
        <details key={i} class={`tool ${t.error ? "err" : ""}`}>
          <summary {...(/^(Read|Edit|Write|MultiEdit)$/.test(t.name) && t.input ? dragPath(t.input) : {})}>
            {fall?.(t)}
            {t.name} {t.input}
          </summary>
          {t.output && <pre>{t.output}</pre>}
        </details>
      ))}
      <div class="md" dangerouslySetInnerHTML={{ __html: html }} />
    </div>
  );
}

function DiffView({ text }: { text: string }) {
  if (!text.trim()) return <div class="sub">No changes yet.</div>;
  const kind = (l: string) => {
    if (l.startsWith("+++") || l.startsWith("---") || l.startsWith("diff ") || l.startsWith("@@")) return "h";
    if (l.startsWith("+")) return "a";
    if (l.startsWith("-")) return "d";
    return "";
  };
  return (
    <pre class="diff">
      {text.split("\n").map((l, i) => {
        const file = l.startsWith("+++ b/") ? l.slice(6) : null;
        return (
          <div key={i} class={kind(l)} {...(file ? dragPath(file) : {})}>
            {l}
          </div>
        );
      })}
    </pre>
  );
}

// Where each chat was scrolled to, so switching back lands in the same place.
// A chat that isn't here was at the bottom.
const scrolls = new Map<string, number>();

function ChatView({ id, onClose }: { id: string; onClose?: () => void }) {
  const [chat, setChat] = useState<Chat | null>(null);
  const [msgs, setMsgs] = useState<Msg[]>([]);
  const [tab, setTab] = useState<"chat" | "changes">("chat");
  const [diff, setDiff] = useState("");
  const [busy, setBusy] = useState("");
  const body = useRef<HTMLDivElement>(null);
  const restored = useRef(false);
  const load = useCallback(async () => {
    const d = await api<{ chat: Chat; messages: Msg[] }>(`/api/chats/${id}`);
    setChat(d.chat);
    setMsgs(d.messages);
  }, [id]);
  useEffect(() => {
    setChat(null);
    setTab("chat");
    restored.current = false;
    load().catch(fail);
    void post(`/api/chats/${id}/seen`);
  }, [id, load]);
  useEffect(() => {
    const listen = (event: ChatEvent) => {
      if (event.chat.id !== id) return;
      setChat(event.chat);
      const last = event.last;
      if (last) {
        setMsgs((cur) => {
          const end = cur[cur.length - 1];
          if (end && end.role === last.role && end.time === last.time) return [...cur.slice(0, -1), last];
          return [...cur, last];
        });
      }
      if (event.chat.unseen && document.visibilityState === "visible") void post(`/api/chats/${id}/seen`);
    };
    chatListeners.add(listen);
    return () => {
      chatListeners.delete(listen);
    };
  }, [id]);
  useEffect(() => {
    const el = body.current;
    if (!el) return;
    if (!restored.current) {
      restored.current = true;
      el.scrollTop = scrolls.get(id) ?? el.scrollHeight;
    } else if (el.scrollHeight - el.scrollTop - el.clientHeight < 200) {
      el.scrollTop = el.scrollHeight;
    }
  }, [id, msgs, chat?.asks?.length]);
  const onScroll = () => {
    const el = body.current;
    if (!el || tab !== "chat") return;
    if (el.scrollHeight - el.scrollTop - el.clientHeight < 40) scrolls.delete(id);
    else scrolls.set(id, el.scrollTop);
  };
  const showDiff = async () => {
    setTab("changes");
    const d = await api<{ diff: string }>(`/api/chats/${id}/diff`);
    setDiff(d.diff);
  };
  if (!chat) return null;
  const byMsg = commitsByMessage(msgs, chat.commits);
  const live = chat.status === "working" || chat.status === "blocked";
  const imported = chat.status === "imported";
  const open = !imported && chat.status !== "merged" && chat.status !== "closed";
  const act = async (name: string) => {
    if (name === "close" && !confirm("Close this chat? Its branch stays, but the worktree is removed."))
      return;
    setBusy(name);
    try {
      await post(`/api/chats/${id}/${name}`);
      await load();
    } catch (e) {
      fail(e);
    } finally {
      setBusy("");
    }
  };
  return (
    <div class="chat">
      <div class="chat-head">
        <div class="row">
          <div class="t" style={{ flex: 1, minWidth: 0 }}>
            {chat.title}
          </div>
          <button
            type="button"
            class="btn"
            onClick={() => (tab === "chat" ? void showDiff().catch(fail) : setTab("chat"))}
          >
            {tab === "chat" ? "Changes" : "Chat"}
          </button>
          {imported && (
            <button type="button" class="btn primary" disabled={!!busy} onClick={() => act("continue")}>
              {busy === "continue" ? "Continuing" : "Continue"}
            </button>
          )}
          {open && (
            <>
              <button
                type="button"
                class={`switch${chat.auto_approve ? "" : " on"}`}
                role="switch"
                aria-checked={!chat.auto_approve}
                title={
                  chat.auto_approve
                    ? "Off: every shell command runs without asking"
                    : "On: commands outside the allowlist ask first"
                }
                onClick={() =>
                  void post(`/api/chats/${id}/auto-approve`, { on: !chat.auto_approve })
                    .then(load)
                    .catch(fail)
                }
              >
                <span class="knob" />
                Run approval classifier
              </button>
              <button
                type="button"
                class="btn primary"
                disabled={live || !!busy}
                onClick={() => act("merge")}
              >
                {busy === "merge" ? "Merging" : "Merge"}
              </button>
              <button type="button" class="btn" disabled={!!busy} onClick={() => act("close")}>
                Close
              </button>
            </>
          )}
          {onClose && (
            <button type="button" class="btn" title="Close this pane" onClick={onClose}>
              ×
            </button>
          )}
        </div>
        <div class="sub" style={{ margin: 0, fontSize: 12 }}>
          <a href={`#/p/${chat.project}`}>{chat.project}</a> · {chat.slot} · {statusText(chat)}
          {chat.tokens ? ` · ${compact(chat.tokens)} tokens` : ""}
          {chat.cost > 0
            ? ` · ${money(chat.cost)}${chat.billing === "subscription" ? " API equivalent" : ""}`
            : ""}
        </div>
      </div>
      <div class="chat-body" ref={body} onScroll={onScroll}>
        <div class="chat-inner">
          {tab === "changes" ? (
            <DiffView text={diff} />
          ) : (
            msgs.map((m) => <Message key={`${m.role}-${m.time}`} chatId={id} m={m} commits={byMsg.get(m)} />)
          )}
        </div>
      </div>
      {tab === "chat" && (
        <div class="chat-foot">
          <div class="chat-inner">
            {chat.error && <div class="notice bad">{chat.error}</div>}
            {chat.stray && (
              <div class="notice">
                Files changed while ideating. Switch to implement to keep them, or ask the agent to undo them.
              </div>
            )}
            {chat.checks && !chat.checks.ok && (
              <div class="notice">
                <Checks result={{ ...chat.checks, steps: chat.checks.steps.filter((s) => !s.ok) }} />
              </div>
            )}
            {chat.checks?.warnings?.map((w) => (
              <div key={w} class="notice">
                {w}
              </div>
            ))}
            {chat.asks?.map((a) => (
              <AskCard key={a.id} chat={id} ask={a} />
            ))}
            {open && !live && cacheExpired(chat) && (
              <div class="notice">
                This chat's prompt cache has expired. A reply sends its {compact(chat.context ?? 0)} tokens of
                history again at the full cache-write price. If you don't need that history, a new chat is
                cheaper.
              </div>
            )}
            {open && (
              <Composer
                key={id}
                draft={`chat.${id}`}
                placeholder={live ? "The agent is working" : "Reply"}
                status={live ? chat.status : undefined}
                onStop={() => void act("stop")}
                mode={chat.mode}
                onMode={(implement) =>
                  void post(`/api/chats/${id}/mode`, { implement }).then(load).catch(fail)
                }
                tray={{ project: chat.project, chat: id, defaults: [] }}
                onSend={async (text, images, context) => {
                  await post(`/api/chats/${id}/send`, { text, images, context });
                }}
              />
            )}
          </div>
        </div>
      )}
    </div>
  );
}

function App() {
  const [route, setRoute] = useState<Route>(parseRoute);
  const [state, setState] = useState<AppState | null>(null);
  const [tick, setTick] = useState(0);
  const [toast, setToast] = useState("");
  const timer = useRef(0);
  showToast = (msg) => {
    setToast(msg);
    setTimeout(() => setToast(""), 6000);
  };
  const reload = useCallback(() => {
    api<AppState>("/api/state").then(setState).catch(fail);
  }, []);
  useEffect(reload, [reload, route]);
  useEffect(() => {
    const onHash = () => setRoute(parseRoute());
    addEventListener("hashchange", onHash);
    const es = new EventSource("/api/events");
    es.onmessage = (e) => {
      const ev = JSON.parse(e.data) as ChatEvent | { restart: true };
      if ("chat" in ev) for (const listen of chatListeners) listen(ev);
      clearTimeout(timer.current);
      timer.current = window.setTimeout(() => {
        reload();
        setTick((t) => t + 1);
      }, 250);
    };
    es.onopen = reload;
    return () => {
      removeEventListener("hashchange", onHash);
      es.close();
    };
  }, [reload]);
  // The bar's window slides even when no chat is running.
  useEffect(() => {
    const id = setInterval(reload, 60_000);
    return () => clearInterval(id);
  }, [reload]);
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.metaKey || e.ctrlKey || e.altKey || /INPUT|TEXTAREA/.test((e.target as Element).tagName)) return;
      const p = state?.projects[Number(e.key) - 1];
      if (p) location.hash = `#/p/${p.slug}`;
      if (e.key === "0") location.hash = "#/";
      if (e.key === "n" && state) {
        // The next chat that needs you after the one showing, in sidebar order.
        const order = sidebarOrder(state);
        const shown = shownChats(route);
        const at = order.findIndex((c) => c.id === shown[0]);
        const next = [...order.slice(at + 1), ...order.slice(0, at + 1)].find(
          (c) => c.rank >= 0 && !shown.includes(c.id),
        );
        if (next) location.hash = `#/c/${next.id}`;
        else showToast("Nothing else needs you right now.");
      }
    };
    addEventListener("keydown", onKey);
    return () => removeEventListener("keydown", onKey);
  }, [state, route]);
  // A restart shows up as a new boot or frontend version, and every open page
  // reloads to pick it up.
  const loaded = useRef<AppState | null>(null);
  useEffect(() => {
    if (!state) return;
    const was = loaded.current;
    loaded.current = state;
    if (!was) return;
    if (was.boot !== state.boot || was.restart.ui !== state.restart.ui) location.reload();
    else if (state.restart.pending && !was.restart.pending)
      showToast(`The backend restarts when ${state.restart.waiting} running chat(s) finish.`);
    else if (state.restart.failed && !was.restart.failed)
      showToast("A restart failed. See the exo project page.");
  }, [state]);
  useEffect(() => {
    const n = waiting(state);
    document.title = n > 0 ? `(${n}) exo` : "exo";
  }, [state]);
  // Notify when a chat newly needs you, or needs you more urgently, unless it's
  // already on screen.
  const ranks = useRef<Map<string, number> | null>(null);
  useEffect(() => {
    if (!state) return;
    const before = ranks.current;
    ranks.current = new Map(state.chats.map((c) => [c.id, c.rank]));
    if (!before || notifyPermission() !== "granted") return;
    const shown = document.visibilityState === "visible" ? shownChats(route) : [];
    for (const c of state.chats) {
      const was = before.get(c.id) ?? -1;
      if (c.rank < 0 || (was >= 0 && c.rank >= was) || shown.includes(c.id)) continue;
      const project = state.projects.find((p) => p.slug === c.project)?.name ?? c.project;
      const note = new Notification(c.reason ?? "Needs you", {
        body: `${project}: ${chatName(c)}`,
        tag: c.id,
      });
      note.onclick = () => {
        window.focus();
        location.hash = `#/c/${c.id}`;
      };
    }
  }, [state]);
  return (
    <div class="shell">
      {state && <TopBar meter={state.meter} />}
      <Sidebar state={state} route={route} />
      <main>
        {route.view === "overview" && <Overview state={state} />}
        {route.view === "add" && <AddProject onAdded={reload} />}
        {route.view === "usage" && <UsagePage state={state} tick={tick} onSaved={reload} />}
        {route.view === "settings" && <SettingsPage section={route.section} onSaved={reload} />}
        {route.view === "project" && <ProjectView slug={route.slug} state={state} tick={tick} />}
        {route.view === "sessions" && <ImportSessions slug={route.slug} />}
        {route.view === "chat" && (
          <div class={`panes n${route.ids.length}`}>
            {route.ids.map((id) => (
              <ChatView
                key={id}
                id={id}
                onClose={
                  route.ids.length > 1
                    ? () => {
                        location.hash = `#/c/${route.ids.filter((x) => x !== id).join(",")}`;
                      }
                    : undefined
                }
              />
            ))}
          </div>
        )}
      </main>
      {toast && <div class="toast">{toast}</div>}
    </div>
  );
}

const root = document.getElementById("root");
if (root) render(<App />, root);
