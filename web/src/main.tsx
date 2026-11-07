import "./base.css";
import { Fragment, render } from "preact";
import { useCallback, useEffect, useRef, useState } from "preact/hooks";
import { AddProject } from "./add";
import type { AppState, ChatEvent, Meter, OpenChat, RunPodMeter, TokenCounts } from "./api";
import { api, closeChat } from "./api";
import { AskCard, CallCard, ChatView } from "./chat";
import { ImportSessions, ProjectView } from "./project";
import { SettingsPage } from "./settings";
import { UsagePage } from "./usage";
import {
  chatDot,
  chatListeners,
  chatName,
  compact,
  elapsed,
  fail,
  Gauge,
  money,
  onToast,
  parseRoute,
  projectDot,
  quotaName,
  type Route,
  runpodBar,
  shownChats,
  showToast,
  sidebarOrder,
  splitClick,
  statusText,
  waiting,
} from "./util";
import "./main.css";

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
              <div key={c.id} class="nav-chat-row">
                <a
                  class={`nav nav-chat ${shown.includes(c.id) ? "on" : ""}`}
                  href={`#/c/${c.id}`}
                  title={`${c.title}\n${c.reason ?? statusText(c)}. Shift-click to open beside.`}
                  onClick={splitClick(c.id)}
                >
                  <span class={`dot ${chatDot(c)}`} />
                  <span class="name">{chatName(c)}</span>
                </a>
                <button
                  type="button"
                  class="nav-close"
                  title="Close chat"
                  aria-label="Close chat"
                  onClick={() => closeChat(c.id).catch(fail)}
                >
                  ×
                </button>
                {c.commits?.length ? (
                  <div class="nav-commits">
                    {c.commits.map((m) => (
                      <div key={m.sha} class="commit" title={`${m.sha.slice(0, 7)} ${m.title}`}>
                        <span class="add">+{m.adds}</span> <span class="del">−{m.dels}</span>{" "}
                        <span class="ct">{m.title}</span>
                      </div>
                    ))}
                  </div>
                ) : null}
              </div>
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

function TokenLine({ tokens }: { tokens?: TokenCounts }) {
  if (!tokens || tokens.input + tokens.output + tokens.cache_read + tokens.cache_write === 0) return null;
  const parts: [string, number][] = [
    ["in", tokens.input],
    ["out", tokens.output],
    ["cache read", tokens.cache_read],
    ["cache write", tokens.cache_write],
  ];
  return (
    <span class="topbar-meter topbar-tokens">
      {parts.map(([name, n], i) => (
        <span key={name}>
          {i > 0 && " · "}
          <span class="topbar-wide">{name} </span>
          {compact(n)}
        </span>
      ))}
    </span>
  );
}

function RunPodColumn({ meter }: { meter: RunPodMeter }) {
  const bar = runpodBar(meter);
  return (
    <div class="topbar-col">
      <span class="topbar-wide">RunPod</span>
      <span class="topbar-meter">
        <span>
          {bar.spent}
          <span class="topbar-wide"> today</span>
        </span>
        <Gauge used={meter.today / meter.cap} />
      </span>
      <span class="topbar-meter">
        {bar.pods}
        {bar.warn && <b>{bar.warn}</b>}
      </span>
    </div>
  );
}

function TopBar({ meter, runpod }: { meter: Meter; runpod?: RunPodMeter }) {
  const claude = meter.tokens.claude;
  return (
    <a class="topbar" href="#/usage">
      <div class="topbar-col">
        {(meter.quota.length > 0 || claude) && (
          <>
            <span class="topbar-wide">Claude Code</span>
            {meter.quota.map((q) => (
              <span key={q.name} class="topbar-meter">
                {quotaName(q.name)}
                <Gauge used={q.used} />
                {Math.round(q.used * 100)}%
              </span>
            ))}
            <TokenLine tokens={claude} />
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
        <TokenLine tokens={meter.tokens.opencode} />
        {meter.spent >= meter.limit && <b class="topbar-wide">Over budget</b>}
      </div>
      {runpod && <RunPodColumn meter={runpod} />}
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
      {chat.status === "idle" &&
        chat.calls?.map((c) => (
          <CallCard key={c.id} chat={chat.id} call={c} waiting={chat.calls?.length ?? 0} />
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

function App() {
  const [route, setRoute] = useState<Route>(parseRoute);
  const [state, setState] = useState<AppState | null>(null);
  const [tick, setTick] = useState(0);
  const [toast, setToast] = useState("");
  const timer = useRef(0);
  onToast((msg) => {
    setToast(msg);
    setTimeout(() => setToast(""), 6000);
  });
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
      {state && <TopBar meter={state.meter} runpod={state.runpod} />}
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
