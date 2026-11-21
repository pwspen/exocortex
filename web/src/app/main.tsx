import "../shared/base.css";
import { Fragment, render } from "preact";
import { useCallback, useEffect, useLayoutEffect, useRef, useState } from "preact/hooks";
import { AskCard, CallCard, ChatView, PendingChatView } from "../chat/chat";
import { StandaloneChats } from "../chat/standalone";
import { useChatStart } from "../chat/start";
import { AddProject } from "../projects/add";
import { ImportSessions, ProjectView } from "../projects/project";
import { SearchPage } from "../search/search";
import { SettingsPage } from "../settings/settings";
import type { AgentInfo, AppState, ChatEvent, Meter, OpenChat, RunPodMeter } from "../shared/api";
import { api, closeChat, post, signedOutEvent } from "../shared/api";
import { chatDot, chatName, projectDot, statusText } from "../shared/chat";
import { Gauge } from "../shared/components";
import {
  chatListeners,
  fail,
  onToast,
  reconnectListeners,
  showToast,
  taskOnlyEvent,
  workListeners,
} from "../shared/events";
import { agentTokens, elapsed, money, quotaName, runpodBar, untilShort } from "../shared/format";
import {
  activeProjects,
  chatsProject,
  parseRoute,
  type Route,
  shownChats,
  sidebarOrder,
  splitClick,
  waiting,
} from "../shared/navigation";
import { TasksPage, WorkReminders } from "../tasks/tasks";
import { UsagePage } from "../usage/usage";
import "./main.css";

function Sidebar({ state, route }: { state: AppState | null; route: Route }) {
  const [dragging, setDragging] = useState("");
  const [target, setTarget] = useState("");
  const move = (slug: string, before = "") => {
    setDragging("");
    setTarget("");
    post("/api/projects/reorder", { slug, before }).catch(fail);
  };
  const projects = state ? activeProjects(state) : [];
  const n = waiting(state);
  const shown = shownChats(route);
  const newChat = "#/chats/new";
  return (
    <aside>
      <div class="brand">exo</div>
      <a class={`nav ${route.view === "tasks" ? "on" : ""}`} href="#/tasks">
        Work queue
      </a>
      <a class={`nav ${route.view === "overview" ? "on" : ""}`} href="#/">
        <span class="name">Overview</span>
        {n > 0 && <span class="count hot">{n}</span>}
      </a>
      <a
        class={`nav ${route.view === "search" ? "on" : ""}`}
        href="#/search"
        title="Search ended chats. Press / to open."
      >
        <span class="name">Search</span>
        <kbd>/</kbd>
      </a>
      <a class="nav" href={newChat}>
        + New chat
      </a>
      <a class={`nav ${route.view === "chats" ? "on" : ""}`} href={newChat}>
        Chats
      </a>
      {state?.chats
        .filter((c) => c.project === chatsProject)
        .map((c) => (
          <div key={c.id} class="nav-chat-row">
            <a
              class={`nav nav-chat ${shown.includes(c.id) ? "on" : ""}`}
              href={`#/c/${c.id}`}
              onClick={splitClick(c.id)}
            >
              <span class={`dot ${chatDot(c)}`} />
              <span class="name">{chatName(c)}</span>
            </a>
            <button
              type="button"
              class="nav-close"
              aria-label="Close chat"
              onClick={() => closeChat(c.id).catch(fail)}
            >
              ×
            </button>
          </div>
        ))}
      <div class="section">Projects</div>
      {projects.map((p, i) => (
        <Fragment key={p.slug}>
          {/* biome-ignore lint/a11y/useSemanticElements: project navigation groups contain drag targets and separate keyboard move controls. */}
          <div
            role="group"
            aria-label={p.name}
            class={`nav-project-row ${target === p.slug ? "insert-before" : target === "end" && i === projects.length - 1 ? "insert-after" : ""}`}
            onDragOver={(e) => {
              if (dragging) {
                e.preventDefault();
                setTarget(
                  e.clientY >
                    e.currentTarget.getBoundingClientRect().top +
                      e.currentTarget.getBoundingClientRect().height / 2
                    ? (projects[i + 1]?.slug ?? "end")
                    : p.slug,
                );
              }
            }}
            onDrop={(e) => {
              e.preventDefault();
              if (dragging && target) move(dragging, target === "end" ? "" : target);
            }}
          >
            <button
              type="button"
              class="project-grip"
              draggable
              title={`Drag to reorder ${p.name}`}
              aria-label={`Reorder ${p.name}; use arrow keys to move`}
              onDragStart={(e) => {
                setDragging(p.slug);
                e.dataTransfer?.setData("text/plain", p.slug);
              }}
              onDragEnd={() => {
                setDragging("");
                setTarget("");
              }}
              onKeyDown={(e) => {
                if (e.key === "ArrowUp" && i > 0) {
                  e.preventDefault();
                  move(p.slug, projects[i - 1]?.slug);
                }
                if (e.key === "ArrowDown" && i < projects.length - 1) {
                  e.preventDefault();
                  move(p.slug, projects[i + 2]?.slug);
                }
              }}
            >
              ⠿
            </button>
            <span class="project-moves">
              <button
                type="button"
                aria-label={`Move ${p.name} up`}
                disabled={i === 0}
                onClick={() => move(p.slug, projects[i - 1]?.slug)}
              >
                ↑
              </button>
              <button
                type="button"
                aria-label={`Move ${p.name} down`}
                disabled={i === projects.length - 1}
                onClick={() => move(p.slug, projects[i + 2]?.slug)}
              >
                ↓
              </button>
            </span>
            <a
              class={`nav ${route.view === "project" && route.slug === p.slug ? "on" : ""}`}
              href={`#/p/${p.slug}`}
              title={i < 9 ? `${p.repo}\nPress ${i + 1} to open.` : p.repo}
            >
              <span class={`dot ${projectDot(p)}`} />
              <span class="name">{p.name}</span>
              {i < 9 && <kbd>{i + 1}</kbd>}
            </a>
            <a
              class="nav-new"
              href={`#/p/${p.slug}/new`}
              title={i < 9 ? `New chat in ${p.name} (⌥${i + 1})` : `New chat in ${p.name}`}
              aria-label={`New chat in ${p.name}`}
            >
              +
            </a>
          </div>
          {state?.chats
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
      {state ? (
        <SidebarMeter
          meter={state.meter}
          agents={state.agents}
          runpod={state.runpod}
          on={route.view === "usage"}
        />
      ) : (
        <a class={`nav ${route.view === "usage" ? "on" : ""}`} href="#/usage">
          <span class="name">Usage</span>
        </a>
      )}
      <a class={`nav ${route.view === "settings" ? "on" : ""}`} href="#/settings">
        <span class="name">Settings</span>
      </a>
    </aside>
  );
}

// SidebarMeter shows the subscription quotas, the budget for API-billed turns and
// GPU spend over the last 24 hours as one gauge per line at the foot of the sidebar, and
// links to the Usage page.
function SidebarMeter({
  meter,
  agents,
  runpod,
  on,
}: {
  meter: Meter;
  agents: AgentInfo[];
  runpod?: RunPodMeter;
  on: boolean;
}) {
  const bar = runpod && runpodBar(runpod);
  const title = [
    ...agentTokens(meter, agents),
    `API budget: ${money(meter.spent)} of ${money(meter.limit)} in the last ${meter.period}`,
    bar ? `SkyPilot: ${bar.spent} in the past 24 hours, ${bar.pods}` : "",
  ]
    .filter(Boolean)
    .join("\n");
  return (
    <a class={`nav nav-meter ${on ? "on" : ""}`} href="#/usage" title={title}>
      <span class="name">Usage</span>
      {meter.quota.map((q) => (
        <span key={`${q.agent}/${q.name}`} class="meter-row">
          <span class="meter-name">
            {agents.find((a) => a.id === q.agent)?.name ?? q.agent ?? "Claude"} {quotaName(q.name)}
          </span>
          <Gauge used={q.used} />
          <span class="meter-value">{Math.round(q.used * 100)}%</span>
          <span class="meter-reset">reset in {untilShort(q.resets - Date.now())}</span>
        </span>
      ))}
      <span class="meter-row">
        <span class="meter-name">API</span>
        <Gauge used={meter.spent / meter.limit} />
        <span class="meter-value">
          {money(meter.spent)}
          {meter.unknown_cost ? " + unknown" : ""}
        </span>
        {meter.resets ? (
          <span class="meter-reset" title="When the oldest API usage leaves the rolling budget window">
            reset in {untilShort(meter.resets - Date.now())}
          </span>
        ) : null}
      </span>
      {meter.spent >= meter.limit && <b class="meter-over">Over budget</b>}
      {runpod && bar && (
        <span class="meter-row">
          <span class="meter-name">SkyPilot</span>
          <Gauge used={runpod.spent / runpod.cap} />
          <span class="meter-value">{money(runpod.spent)}</span>
        </span>
      )}
      {bar?.warn && <b class="meter-over">{bar.warn}</b>}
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
  const chats = sidebarOrder(state);
  const working = chats.filter((c) => c.status === "working").length;
  const n = chats.filter((c) => c.rank >= 0).length;
  const summary = [
    `${chats.length} open`,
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
      <WorkReminders />
      {chats.length === 0 && <div class="empty">No open chats. Start a new chat or choose a project.</div>}
      {[...state.projects.filter((p) => p.slug === chatsProject), ...activeProjects(state)].map((p) => {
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
      {state.projects.some((p) => p.archived) && (
        <section>
          <h2>Archived projects</h2>
          <p class="sub">Everything is preserved. Reactivate to resume queued work.</p>
          {state.projects
            .filter((p) => p.archived)
            .map((p) => (
              <div class="row" key={p.slug}>
                <a class="plain" href={`#/p/${p.slug}`}>
                  {p.name}
                </a>
                <button
                  type="button"
                  class="btn"
                  onClick={() => post(`/api/projects/${p.slug}/archive`, { archived: false }).catch(fail)}
                >
                  Reactivate
                </button>
              </div>
            ))}
        </section>
      )}
    </div>
  );
}

// SignIn is shown until this browser has exo's token, which keeps other
// programs on the machine, and agents in containers, away from the API.
function SignIn() {
  const [token, setToken] = useState("");
  const [busy, setBusy] = useState(false);
  const submit = async (e: Event) => {
    e.preventDefault();
    setBusy(true);
    try {
      await post("/api/login", { token });
      location.reload();
    } catch (err) {
      fail(err);
      setBusy(false);
    }
  };
  return (
    <div class="page">
      <h1>Sign in to exo</h1>
      <p class="sub">
        Run <code>exo open</code> in a terminal, which opens a link that signs this browser in. Or paste the
        token from <code>~/.exo/token</code>.
      </p>
      <form class="row" onSubmit={submit}>
        <input
          class="field"
          type="password"
          autocomplete="off"
          placeholder="Token"
          value={token}
          onInput={(e) => setToken(e.currentTarget.value)}
        />
        <button type="submit" class="btn primary" disabled={busy || !token.trim()}>
          {busy ? "Signing in" : "Sign in"}
        </button>
      </form>
    </div>
  );
}

function App() {
  const [signedOut, setSignedOut] = useState(false);
  useEffect(() => {
    const out = () => setSignedOut(true);
    addEventListener(signedOutEvent, out);
    return () => removeEventListener(signedOutEvent, out);
  }, []);
  const [route, setRoute] = useState<Route>(parseRoute);
  const launch = useChatStart(route.view === "starting" ? route.id : undefined);
  const composerFocus = "fresh" in route && route.fresh ? route : undefined;
  useLayoutEffect(() => {
    if (!composerFocus) return;
    // Consume /new without a hashchange so the next click can request focus again.
    const hash = composerFocus.view === "project" ? `#/p/${composerFocus.slug}` : "#/chats";
    history.replaceState(null, "", hash);
  }, [composerFocus]);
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
      const ev = JSON.parse(e.data) as ChatEvent | { restart: true } | { tasks: true };
      if (taskOnlyEvent(ev)) {
        for (const listen of workListeners) listen();
        return;
      }
      if ("seq" in ev) {
        for (const listen of chatListeners) listen(ev);
        const { id, activity } = ev;
        if (activity !== undefined)
          setState((s) => s && { ...s, chats: s.chats.map((c) => (c.id === id ? { ...c, activity } : c)) });
        // An agent's output alone changes nothing else the page shows.
        if (!ev.chat) return;
      }
      // Reload at most every 250ms. Waiting for a quiet moment instead never
      // reloads while a chat streams.
      if (timer.current) return;
      timer.current = window.setTimeout(() => {
        timer.current = 0;
        reload();
        setTick((t) => t + 1);
      }, 250);
    };
    let opened = false;
    es.onopen = () => {
      reload();
      setTick((t) => t + 1);
      if (opened) for (const resync of reconnectListeners) resync();
      opened = true;
    };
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
      // Option+digit starts a chat from anywhere, even mid-draft. Match the
      // physical key, since Option turns the digit into a symbol on a Mac.
      const digit = /^Digit([1-9])$/.exec(e.code);
      if (e.altKey && digit && !e.metaKey && !e.ctrlKey) {
        const p = state ? activeProjects(state)[Number(digit[1]) - 1] : undefined;
        if (p) {
          e.preventDefault();
          location.hash = `#/p/${p.slug}/new`;
        }
        return;
      }
      if (e.metaKey || e.ctrlKey || e.altKey || /INPUT|TEXTAREA/.test((e.target as Element).tagName)) return;
      const p = state ? activeProjects(state)[Number(e.key) - 1] : undefined;
      if (p) location.hash = `#/p/${p.slug}`;
      if (e.key === "0") location.hash = "#/";
      if (e.key === "/") {
        // Search the project on screen, or every project.
        e.preventDefault();
        const slug = route.view === "project" || route.view === "search" ? route.slug : undefined;
        location.hash = slug ? `#/search/${slug}` : "#/search";
      }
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
    // Installed as an app, the count also shows on its Dock icon. Firefox has no badging.
    if ("setAppBadge" in navigator)
      void (n > 0 ? navigator.setAppBadge(n) : navigator.clearAppBadge()).catch(() => {});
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
  if (signedOut) return <SignIn />;
  return (
    <div class="shell">
      <Sidebar state={state} route={route} />
      <main>
        {route.view === "overview" && <Overview state={state} />}
        {route.view === "chats" && (
          <StandaloneChats state={state} focus={composerFocus} startChat={launch.start} />
        )}
        {route.view === "tasks" && <TasksPage state={state} />}
        {route.view === "add" && <AddProject onAdded={reload} />}
        {route.view === "usage" && <UsagePage state={state} tick={tick} onSaved={reload} />}
        {route.view === "settings" && <SettingsPage section={route.section} onSaved={reload} />}
        {route.view === "project" && (
          <ProjectView
            slug={route.slug}
            state={state}
            tick={tick}
            focus={composerFocus}
            startChat={launch.start}
          />
        )}
        {route.view === "sessions" && <ImportSessions slug={route.slug} />}
        {route.view === "search" && <SearchPage state={state} slug={route.slug} />}
        {route.view === "starting" && (
          <div class="panes n1">
            <PendingChatView key={route.id} pending={launch.pending} onRestore={launch.restore} />
          </div>
        )}
        {route.view === "chat" && (
          <div class={`panes n${route.ids.length}`}>
            {route.ids.map((id) => (
              <ChatView
                key={`${id}@${route.at ?? ""}`}
                id={id}
                at={route.ids.length === 1 ? route.at : undefined}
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
