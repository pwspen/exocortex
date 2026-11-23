import "./home.css";
import { useState } from "preact/hooks";
import { ToolReviewCard } from "../chat/chat";
import type { AppState, OpenChat, WorkItem } from "../shared/api";
import { post } from "../shared/api";
import { chatChip, chatName, mergeState, statusText } from "../shared/chat";
import { fail } from "../shared/events";
import { elapsed, money } from "../shared/format";
import { sidebarOrder, splitClick } from "../shared/navigation";
import { type Lane, laneOf, useWork, WorkRow } from "../tasks/tasks";

export const notifyPermission = () =>
  typeof Notification === "undefined" ? "denied" : Notification.permission;

export type HomeEntry = { kind: "chat"; chat: OpenChat } | { kind: "work"; item: WorkItem };

// homeSections sorts open chats and work into what the person does next.
// Answers and breakage come first, then proposals and stalled work, then
// finished chats nobody has looked at.
export function homeSections(chats: OpenChat[], work: WorkItem[]) {
  const lane = (l: Lane): HomeEntry[] =>
    work
      .filter((w) => laneOf(w) === l)
      .sort((a, b) => b.updated - a.updated)
      .map((item) => ({ kind: "work", item }));
  const where = (keep: (c: OpenChat) => boolean): HomeEntry[] =>
    chats.filter(keep).map((chat) => ({ kind: "chat", chat }));
  const urgent = chats.filter((c) => c.rank >= 0 && c.rank < 3).sort((a, b) => a.rank - b.rank);
  return {
    needs: [
      ...urgent.map((chat): HomeEntry => ({ kind: "chat", chat })),
      ...lane("decide"),
      ...lane("stalled"),
      ...where((c) => c.rank === 3),
    ],
    ready: lane("ready"),
    running: where((c) => c.rank < 0 && c.status === "working"),
    open: where((c) => c.rank < 0 && c.status !== "working"),
    older: [...lane("stale"), ...lane("closed")],
  };
}

function ChatRow({ chat, project }: { chat: OpenChat; project?: string }) {
  const cost =
    chat.cost > 0 ? `${money(chat.cost)}${chat.billing === "subscription" ? " API equivalent" : ""}` : "";
  const chip = chatChip(chat);
  const merge = mergeState(chat);
  // Leave out a status the chip already says.
  const status = chat.reason ?? statusText(chat);
  const facts = [
    status === "ready" || status.toLowerCase() === chip.label.toLowerCase() ? "" : status,
    chat.since ? `for ${elapsed(chat.since)}` : "",
    chat.slot,
    cost,
  ].filter(Boolean);
  return (
    <div class="line-item">
      <div class="line">
        <span class={`state ${chip.tone}`}>{chip.label}</span>
        <a class="t" href={`#/c/${chat.id}`} title={chat.title} onClick={splitClick(chat.id)}>
          {chatName(chat)}
        </a>
        {project && <span class="proj">{project}</span>}
        <span class="meta">
          {merge && <span class={`state sm ${merge.tone}`}>{merge.label}</span>}
          {facts.join(" · ")}
          {chat.activity && <code> {chat.activity}</code>}
        </span>
        {chat.rank >= 0 && (
          <span class="acts">
            <a class="btn sm primary" href={`#/c/${chat.id}`} onClick={splitClick(chat.id)}>
              {chat.rank === 0 ? "Answer" : chat.rank === 3 ? "Review" : "Open"}
            </a>
          </span>
        )}
      </div>
      {chat.asks?.map((a) => (
        <ToolReviewCard key={a.id} chat={chat.id} call={a} />
      ))}
      {chat.status === "idle" &&
        chat.calls?.map((c) => <ToolReviewCard key={c.id} chat={chat.id} call={c} />)}
    </div>
  );
}

function Section({
  title,
  entries,
  names,
  reload,
}: {
  title: string;
  entries: HomeEntry[];
  names: Map<string, string>;
  reload: () => Promise<void>;
}) {
  if (!entries.length) return null;
  return (
    <section class="home-section" aria-label={title}>
      <h2>
        {title} <span class="n">{entries.length}</span>
      </h2>
      {entries.map((e) =>
        e.kind === "chat" ? (
          <ChatRow key={e.chat.id} chat={e.chat} project={names.get(e.chat.project)} />
        ) : (
          <WorkRow key={e.item.id} item={e.item} project={names.get(e.item.project)} reload={reload} />
        ),
      )}
    </section>
  );
}

// Home is the one page for what's going on: chats and work in a single list,
// grouped by what each needs next. See navigation.md.
export function Home({ state }: { state: AppState | null }) {
  const [permission, setPermission] = useState(notifyPermission);
  const [older, setOlder] = useState(false);
  const { items, error, reload } = useWork();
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
  // A project column only helps when rows come from more than one project.
  const used = new Set([
    ...sidebarOrder(state).map((c) => c.project),
    ...(items ?? []).map((w) => w.project),
  ]);
  const names = new Map(used.size > 1 ? state.projects.map((p) => [p.slug, p.name]) : []);
  // Archived projects pause their queued work, so it stays off this page.
  const archived = new Set(state.projects.filter((p) => p.archived).map((p) => p.slug));
  const s = homeSections(
    sidebarOrder(state),
    (items ?? []).filter((w) => !archived.has(w.project)),
  );
  const summary = [
    s.needs.length ? `${s.needs.length} need${s.needs.length === 1 ? "s" : ""} you` : "",
    s.ready.length ? `${s.ready.length} ready to start` : "",
    s.running.length ? `${s.running.length} running` : "",
    s.open.length ? `${s.open.length} open` : "",
  ].filter(Boolean);
  return (
    <div class="page wide home" style={names.size ? undefined : { "--proj": "0px" }}>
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
        {summary.length ? `${summary.join(" · ")}.` : "Nothing open."} Press <kbd>n</kbd> for the next chat
        that needs you.
      </p>
      {error && <p role="alert">{error}</p>}
      <Section title="Needs you" entries={s.needs} names={names} reload={reload} />
      <Section title="Ready to start" entries={s.ready} names={names} reload={reload} />
      <Section title="Running" entries={s.running} names={names} reload={reload} />
      <Section title="Open" entries={s.open} names={names} reload={reload} />
      {s.older.length > 0 && (
        <button
          type="button"
          class="btn sm show-older"
          aria-expanded={older}
          onClick={() => setOlder(!older)}
        >
          {older ? "Hide" : "Show"} older work ({s.older.length})
        </button>
      )}
      {older && <Section title="Older work" entries={s.older} names={names} reload={reload} />}
      {archived.size > 0 && (
        <section class="home-section" aria-label="Archived projects">
          <h2>Archived projects</h2>
          {state.projects
            .filter((p) => p.archived)
            .map((p) => (
              <div class="line" key={p.slug}>
                <span class="state">Archived</span>
                <a class="t" href={`#/p/${p.slug}`}>
                  {p.name}
                </a>
                <span class="meta">everything is preserved</span>
                <span class="acts">
                  <button
                    type="button"
                    class="btn sm"
                    onClick={() => post(`/api/projects/${p.slug}/archive`, { archived: false }).catch(fail)}
                  >
                    Reactivate
                  </button>
                </span>
              </div>
            ))}
        </section>
      )}
    </div>
  );
}
