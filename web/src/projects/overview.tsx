import "./overview.css";
import { useEffect, useLayoutEffect, useRef, useState } from "preact/hooks";
import { canMerge, chatShortcut, closeLabel } from "../chat/chat";
import { ChatPane } from "../chat/pane";
import type { Launch, Launches } from "../chat/start";
import type { AppState, Chat, Commit, Goal, OpenChat, Project, WorkItem } from "../shared/api";
import { closeChat, post } from "../shared/api";
import { chatChip, chatName, mergeState } from "../shared/chat";
import { editFills } from "../shared/components";
import { fail } from "../shared/events";
import { clock, compact, tokenSplit } from "../shared/format";
import { chatsProject } from "../shared/navigation";
import { ChatSlotIcon } from "../shared/slots";
import { laneOf, useWork, WorkRow } from "../tasks/tasks";
import type { Bucket } from "./chat-rows";
import { bucketChip, bucketCounts, buckets, ChatRow, defaultBuckets, endedAt, endedRows } from "./chat-rows";
import { CommandBar } from "./command";
import { ProjectRecap } from "./recap";

export const notifyPermission = () =>
  typeof Notification === "undefined" ? "denied" : Notification.permission;

// Open chats keep their seats until they close. Older chats without seats go after them.
export function projectSeats(chats: OpenChat[], slug: string): (OpenChat | null)[] {
  const seats: (OpenChat | null)[] = [];
  const loose: OpenChat[] = [];
  for (const c of chats) {
    if (c.project !== slug || c.role === "guide") continue;
    if (c.seat && !seats[c.seat - 1]) seats[c.seat - 1] = c;
    else loose.push(c);
  }
  return [...Array.from(seats, (c) => c ?? null), ...loose];
}

export function stepSeat(seats: (OpenChat | null)[], id: string | undefined, direction: -1 | 1) {
  const at = seats.findIndex((c) => c?.id === id && id !== undefined);
  if (at < 0) return seats.find((c) => c)?.id;
  for (let i = at + direction; i >= 0 && i < seats.length; i += direction) {
    if (seats[i]) return seats[i]?.id;
  }
  return id;
}

const laneOrder = ["decide", "starting", "stalled", "ready", "stale"];

export function queuedWork(items: WorkItem[], slug: string) {
  return items
    .filter((w) => w.project === slug && laneOrder.includes(laneOf(w)))
    .sort((a, b) => laneOrder.indexOf(laneOf(a)) - laneOrder.indexOf(laneOf(b)) || a.id.localeCompare(b.id));
}

type Section = "queued" | "running" | "recap" | "ended";
const hiddenKey = "exo.overview.hidden";
// The ended pane's shown buckets and the Running layout both outlast the visit.
const bucketsKey = "exo.overview.ended";
const layoutKey = "exo.overview.layout";
export type Layout = "tiles" | "list";

function savedList<T>(key: string, fallback: T[]): T[] {
  try {
    const saved = JSON.parse(localStorage.getItem(key) ?? "null");
    return Array.isArray(saved) ? saved : fallback;
  } catch {
    return fallback;
  }
}

// hiddenSections reads the hidden list; "merged" is the ended pane's old name.
export function hiddenSections(): Section[] {
  return savedList<string>(hiddenKey, []).map((s) => (s === "merged" ? "ended" : s)) as Section[];
}

const savedBuckets = () => savedList<Bucket>(bucketsKey, defaultBuckets);
const savedLayout = (): Layout => (localStorage.getItem(layoutKey) === "list" ? "list" : "tiles");

// closable is a chat whose work all landed with nothing left for the person:
// the one time its tile offers Close.
export function closable(chat: Chat) {
  return (
    chat.status === "idle" &&
    chat.role !== "guide" &&
    !chat.proposal &&
    !chat.asks?.length &&
    mergeState(chat)?.pending === 0
  );
}

// mergeable is an idle chat with commits waiting to land and nothing else for
// the person: the one time its tile offers Merge & close.
export function mergeable(chat: Chat) {
  return canMerge(chat) && !chat.proposal && !chat.asks?.length;
}

// tileNote is the one line a tile adds under its name: why the chat needs the
// person, and nothing while it just works, so the name can take two lines.
export const tileNote = (chat: OpenChat) => (chat.rank >= 0 ? (chat.reason ?? "") : "");

// blockGroups fills one block per power of ten from 10^from to 10^to, split
// where a comma would go: 3 to 9 gives 1K–1M, then 1M–1B. 50K fills the first
// block and 0.7 of the next. A count under the first power still shows a sliver.
export function blockGroups(value: number, from: number, to: number): number[][] {
  const groups: number[][] = [];
  let group: number[] = [];
  editFills(value / 10 ** from, to - from).forEach((fill, i) => {
    if (i === 0 || (from + i) % 3 === 0) {
      group = [];
      groups.push(group);
    }
    group.push(fill);
  });
  return groups;
}

// activeMs is the chat's working time, counting the turn still running.
export function activeMs(chat: Chat, now: number): number {
  const running = chat.status === "working" && chat.since ? Math.max(0, now - chat.since) : 0;
  return (chat.active_ms ?? 0) + running;
}

// lineGroups fills blocks for every line the commits changed, then colors the
// filled length by share: the added part first, the deleted part after it.
// Each block is [added, deleted], fractions of the block.
export function lineGroups(adds: number, dels: number, from: number, to: number): number[][][] {
  const groups = blockGroups(adds + dels, from, to);
  const filled = groups.flat().reduce((a, b) => a + b, 0);
  let added = adds + dels > 0 ? (filled * adds) / (adds + dels) : 0;
  return groups.map((group) =>
    group.map((fill) => {
      const a = Math.min(fill, Math.max(added, 0));
      added -= fill;
      return [a, fill - a];
    }),
  );
}

// Blocks draws a row of block groups; each block lists the widths of its colored parts.
function Blocks({ kind, groups, label }: { kind: string; groups: number[][][]; label: string }) {
  return (
    <span class={`blocks ${kind}`} role="img" aria-label={label} title={label}>
      {groups.map((group, i) => (
        <span key={i} class="block-group" style={{ flexGrow: group.length }}>
          {group.map((parts, j) => (
            <span key={j} class="block">
              {parts.map((part, k) => (
                <i key={k} style={{ width: `${part * 100}%` }} />
              ))}
            </span>
          ))}
        </span>
      ))}
    </span>
  );
}

// BlockRanges are the powers of ten a tile's token and changed line blocks span.
type BlockRanges = { tokens: [number, number]; lines: [number, number] };

// commitLines sums what the chat's commits added and deleted.
export function commitLines(commits: Commit[] = []) {
  return commits.reduce((t, c) => ({ adds: t.adds + c.adds, dels: t.dels + c.dels }), { adds: 0, dels: 0 });
}

function Tile({
  chat,
  selected,
  onPick,
  ranges,
}: {
  chat: OpenChat;
  selected: boolean;
  onPick: () => void;
  ranges: BlockRanges;
}) {
  const chip = chatChip(chat);
  const merge = mergeState(chat);
  const active = activeMs(chat, Date.now());
  const commits = chat.commits?.length ?? 0;
  const lines = commitLines(chat.commits);
  const linesLabel = `+${lines.adds} −${lines.dels} in ${commits} commit${commits === 1 ? "" : "s"}`;
  const tokensLabel = [
    chat.tokens ? `${compact(chat.tokens)} tokens` : "",
    active > 0 ? `${clock(active)} working` : "",
  ]
    .filter(Boolean)
    .join(" · ");
  const done = closable(chat);
  const merging = !done && mergeable(chat);
  // The tile holds two buttons, so the pick button is the tile's body rather than the tile.
  return (
    <div class={`tile tone-${chip.tone || "idle"}${selected ? " on" : ""}${chat.rank >= 0 ? " needs" : ""}`}>
      <button
        type="button"
        class="pick"
        data-pick={chat.id}
        aria-pressed={selected}
        aria-keyshortcuts={seatShortcut(chat)}
        title={chat.title}
        onClick={onPick}
        onDblClick={() => {
          location.hash = `#/c/${chat.id}`;
        }}
      >
        <span class="top">
          <ChatSlotIcon name={chat.slot} />
          <span class="seat">{chat.seat ?? "·"}</span>
          <span class={`state sm ${chip.tone}`}>{chip.label}</span>
          {merge && <span class={`state sm ${merge.tone}`}>{merge.label}</span>}
          {chat.tokens ? (
            <span class="tokens" title={tokenSplit(chat.counts)}>
              {compact(chat.tokens)}
            </span>
          ) : null}
        </span>
        <span class="name">{chatName(chat)}</span>
        {!done && !merging && tileNote(chat) && <span class="act">{tileNote(chat)}</span>}
      </button>
      {chat.tokens ? (
        <Blocks
          kind="token-blocks"
          groups={blockGroups(chat.tokens, ...ranges.tokens).map((g) => g.map((fill) => [fill]))}
          label={tokensLabel}
        />
      ) : null}
      {/* The line row keeps its space before the first commit, so nothing moves when it lands. */}
      {commits > 0 ? (
        <Blocks
          kind="line-blocks"
          groups={lineGroups(lines.adds, lines.dels, ...ranges.lines)}
          label={linesLabel}
        />
      ) : (
        <span class="line-space" />
      )}
      {(done || merging) && <ChatAction chat={chat} merge={merging} cls="tile-bar" />}
    </div>
  );
}

const seatShortcut = (chat: OpenChat) => (chat.seat && chat.seat <= 9 ? `Shift+${chat.seat}` : undefined);

// ChatAction is a running chat's one action: Close once everything merged, or
// Merge & close while commits wait. The tile draws it as a bar, a row as a button.
function ChatAction({ chat, merge, cls }: { chat: Chat; merge: boolean; cls: string }) {
  const [acting, setActing] = useState(false);
  const act = async () => {
    setActing(true);
    try {
      await closeChat(chat.id, merge);
    } catch (err) {
      fail(err);
    } finally {
      setActing(false);
    }
  };
  const idle = merge ? closeLabel(chat, "") : "Close";
  return (
    <button
      type="button"
      class={`${cls} ${merge ? "merge-bar" : "close-bar"}`}
      disabled={acting}
      onClick={() => void act()}
    >
      {acting ? (merge ? "Merging" : "Closing") : idle}
    </button>
  );
}

// RunningRow is a running chat in the list layout, with the tile's blocks
// shrunk to a strip so the scale stays comparable.
function RunningRow({
  chat,
  selected,
  onPick,
  ranges,
}: {
  chat: OpenChat;
  selected: boolean;
  onPick: () => void;
  ranges: BlockRanges;
}) {
  const chip = chatChip(chat);
  const merge = mergeState(chat);
  const lines = commitLines(chat.commits);
  const done = closable(chat);
  const merging = !done && mergeable(chat);
  return (
    <ChatRow
      chat={chat}
      chips={merge ? [chip, merge] : [chip]}
      tone={chip.tone}
      note={done || merging ? "" : tileNote(chat)}
      when={chat.created}
      working={activeMs(chat, Date.now())}
      seat={chat.role === "guide" ? "G" : (chat.seat ?? "·")}
      selected={selected}
      needs={chat.rank >= 0}
      onPick={onPick}
      shortcut={seatShortcut(chat)}
      strips={
        chat.tokens || chat.commits?.length ? (
          <>
            <Blocks
              kind="token-blocks"
              groups={blockGroups(chat.tokens ?? 0, ...ranges.tokens).map((g) => g.map((fill) => [fill]))}
              label={`${compact(chat.tokens ?? 0)} tokens`}
            />
            <Blocks
              kind="line-blocks"
              groups={lineGroups(lines.adds, lines.dels, ...ranges.lines)}
              label={`+${lines.adds} −${lines.dels}`}
            />
          </>
        ) : undefined
      }
      actions={(done || merging) && <ChatAction chat={chat} merge={merging} cls="btn sm" />}
    />
  );
}

// StartingRow is StartingTile's line in the list layout.
function StartingRow({
  launch,
  onRestore,
  onDismiss,
}: {
  launch: Launch;
  onRestore: () => void;
  onDismiss: () => void;
}) {
  const failed = launch.error !== undefined;
  const { text, images } = launch.request;
  const first = text.trim().split("\n")[0] || (images.length ? "Images only" : "");
  return (
    <ChatRow
      chat={{ id: "", title: text, slot: launch.request.slot, short: first } as Chat}
      chips={[failed ? { label: "Failed", tone: "bad" } : { label: "Starting…", tone: "working" }]}
      tone={failed ? "bad" : "working"}
      note={launch.error}
      when={launch.time}
      actions={
        failed && (
          <>
            <button type="button" class="btn sm" onClick={onRestore}>
              Restore to composer
            </button>
            <button type="button" class="btn sm" aria-label="Dismiss" title="Dismiss" onClick={onDismiss}>
              ×
            </button>
          </>
        )
      }
    />
  );
}

// EndedPane lists the project's past chats by why they ended, with the
// buckets as toggles and a box to find one by name.
function EndedPane({ chats, slug }: { chats: Chat[]; slug: string }) {
  const [show, setShow] = useState(savedBuckets);
  const [query, setQuery] = useState("");
  const counts = bucketCounts(chats);
  const rows = endedRows(chats, show, query);
  // The heading counts every match; the list keeps the latest of each bucket.
  const matching = query ? rows.length : show.reduce((n, b) => n + counts[b], 0);
  const toggle = (b: Bucket) => {
    const next = show.includes(b) ? show.filter((x) => x !== b) : [...show, b];
    setShow(next);
    localStorage.setItem(bucketsKey, JSON.stringify(next));
  };
  return (
    <section class="ended" aria-labelledby="overview-ended">
      <div class="row">
        <h2 id="overview-ended">
          Ended <span class="n">{matching}</span>
        </h2>
        <a class="btn sm" href={`#/search/${slug}`}>
          Search all
        </a>
      </div>
      <div class="buckets">
        {buckets.map(([b, label, title]) => (
          <button
            type="button"
            key={b}
            class="btn sm toggle"
            title={title}
            aria-pressed={show.includes(b)}
            onClick={() => toggle(b)}
          >
            {label} <span class="n">{counts[b]}</span>
          </button>
        ))}
      </div>
      <input
        type="search"
        class="find"
        placeholder="Find by name"
        aria-label="Find an ended chat by name"
        value={query}
        onInput={(e) => setQuery((e.target as HTMLInputElement).value)}
      />
      <div class="chat-rows">
        {rows.length ? (
          rows.map(({ chat, bucket }) => (
            <ChatRow
              key={chat.id}
              chat={chat}
              chips={[bucketChip(bucket)]}
              when={endedAt(chat)}
              working={chat.active_ms ?? 0}
              href={`#/c/${chat.id}`}
            />
          ))
        ) : (
          <p class="empty">{query ? "No ended chat has that name." : "Nothing ended in these buckets."}</p>
        )}
      </div>
    </section>
  );
}

// StartingTile holds a seat for a chat sent from the Overview until the server has it.
// A failed start stays, so its message can go back into the composer.
function StartingTile({
  launch,
  onRestore,
  onDismiss,
}: {
  launch: Launch;
  onRestore: () => void;
  onDismiss: () => void;
}) {
  const failed = launch.error !== undefined;
  const { text, images } = launch.request;
  const first = text.trim().split("\n")[0] || (images.length ? "Images only" : "");
  return (
    <div class={`tile starting tone-${failed ? "bad" : "working"}`}>
      <div class="pick" title={text}>
        <span class="top">
          <ChatSlotIcon name={launch.request.slot} />
          <span class={`state sm ${failed ? "bad" : "working"}`}>{failed ? "Failed" : "Starting…"}</span>
          {failed && (
            <button type="button" class="dismiss" aria-label="Dismiss" title="Dismiss" onClick={onDismiss}>
              ×
            </button>
          )}
        </span>
        <span class="name">{first}</span>
        {failed && (
          <span class="act" title={launch.error}>
            {launch.error}
          </span>
        )}
      </div>
      {failed && (
        <button type="button" class="tile-bar restore-bar" onClick={onRestore}>
          Restore to composer
        </button>
      )}
    </div>
  );
}

// The goal is the first thing on the Overview: it is what every request is
// read against, and its absence is the first thing to fix.
export function ProjectGoal({ slug, goal }: { slug: string; goal: Goal }) {
  if (!goal.text) {
    return (
      <p class="station-goal missing">
        No goal stated. Write one in the README's opening paragraph or under a Goal heading, or set a{" "}
        <a href={`#/p/${slug}/settings`}>private goal</a> for a repository that isn't yours.
      </p>
    );
  }
  return (
    <p
      class="station-goal"
      title={goal.source === "readme" ? `From ${goal.file}` : "Private goal, from this project's settings"}
    >
      {goal.text}
      <small>{goal.source === "readme" ? goal.file : "private"}</small>
    </p>
  );
}

export function ProjectOverview({
  state,
  project,
  goal,
  chats,
  fresh,
  launches,
}: {
  state: AppState;
  project: Project;
  goal?: Goal;
  chats: Chat[];
  fresh?: unknown;
  launches: Launches;
}) {
  const slug = project.slug;
  const [permission, setPermission] = useState(notifyPermission);
  const [hidden, setHidden] = useState(hiddenSections);
  const [layout, setLayout] = useState(savedLayout);
  const body = useRef<HTMLDivElement>(null);
  const [picks, setPicks] = useState<number[]>([]);
  // Every visit opens on a new chat with the cursor in the composer; picks last only for the visit.
  const [selected, setSelected] = useState<string>();
  const [focus, setFocus] = useState<unknown>(() => ({}));
  const [openingGuide, setOpeningGuide] = useState(false);
  // A selected task takes the composer in place of a chat; picking either clears the other.
  const [selectedTask, setSelectedTask] = useState<string>();
  const { items, error, reload } = useWork();
  // A restored launch remounts the new-chat composer so it reads the draft back.
  const [restored, setRestored] = useState(0);
  const starting = launches.list.filter((l) => l.request.project === slug);
  const restoreLaunch = (key: string) => {
    if (!launches.restore(key))
      return fail(new Error("Send or clear the composer's draft first, then restore."));
    pick();
    setRestored((n) => n + 1);
    setFocus({});
  };
  const pick = (id?: string) => {
    setSelected(id);
    setSelectedTask(undefined);
  };
  const pickTask = (id: string) => {
    if (selectedTask === id) return setSelectedTask(undefined);
    setSelected(undefined);
    setSelectedTask(id);
    setFocus({});
  };
  useLayoutEffect(() => {
    if (!fresh) return;
    pick();
    setFocus(fresh);
  }, [fresh]);
  const seats = projectSeats(state.chats, slug);
  const ranges: BlockRanges = {
    tokens: state.token_blocks ?? [3, 9],
    lines: state.line_blocks ?? [0, 4],
  };
  const open = state.chats.filter((c) => c.project === slug);
  const guide = open.find((c) => c.role === "guide");
  const workers = open.filter((c) => c !== guide);
  const live = open.find((c) => c.id === selected);
  const proposalKey = JSON.stringify(live?.proposal ?? null);
  useLayoutEffect(() => setPicks([]), [live?.id, proposalKey]);
  const pickRunning = (id: string) => {
    pick(id);
    body.current?.scrollTo({ top: 0 });
  };
  const newChat = () => {
    pick();
    setFocus({});
  };
  const openGuide = async () => {
    if (guide) {
      pickRunning(guide.id);
      setFocus({});
      return;
    }
    setOpeningGuide(true);
    try {
      const made = await post<Chat>(`/api/projects/${slug}/guide`);
      pickRunning(made.id);
      setFocus({});
    } catch (err) {
      fail(err);
    } finally {
      setOpeningGuide(false);
    }
  };
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.defaultPrevented || e.metaKey || e.ctrlKey || e.isComposing) return;
      if (e.altKey) {
        if (e.shiftKey || e.repeat) return;
        if (e.code === "KeyN") newChat();
        else if (e.code === "KeyG" && slug !== chatsProject) void openGuide();
        else if (chatShortcut(e) === "close" && live) void closeChat(live.id).catch(fail);
        else if (chatShortcut(e) === "merge" && live && canMerge(live))
          void post(`/api/chats/${live.id}/merge`).catch(fail);
        else return;
        e.preventDefault();
        e.stopPropagation();
        return;
      }
      const target = e.target;
      if (!(target instanceof HTMLElement)) return;
      if (target.closest("input, textarea, select, [contenteditable=true]")) {
        if (e.key === "Escape" && target.closest(".command")) target.blur();
        return;
      }
      const control = target.closest("button, a, summary");
      const digit = e.shiftKey ? /^Digit([1-9])$/.exec(e.code) : null;
      if (digit) {
        const seat = Number(digit[1]);
        const chat = seats[seat - 1];
        if (chat?.seat === seat) pickRunning(chat.id);
      } else if (e.key === "ArrowLeft" || e.key === "ArrowRight") {
        if (control && !control.matches("[data-pick]")) return;
        const next = stepSeat(seats, live?.id, e.key === "ArrowLeft" ? -1 : 1);
        if (next) {
          if (control) pick(next);
          else pickRunning(next);
        }
      } else if (e.key === "Enter" && !control) setFocus({});
      else if (!e.shiftKey && /^[1-9]$/.test(e.key) && live?.proposal) {
        const option =
          body.current?.querySelectorAll<HTMLButtonElement>(".chat-pane .option")[Number(e.key) - 1];
        if (!option) return;
        option.click();
      } else return;
      e.preventDefault();
      e.stopPropagation();
    };
    addEventListener("keydown", onKey, true);
    return () => removeEventListener("keydown", onKey, true);
  });
  const queued = queuedWork(items ?? [], slug);
  const task = queued.find((w) => w.id === selectedTask);
  const ended = chats.filter(
    (c) => c.status === "merged" || c.status === "closed" || c.status === "imported",
  );
  const toggle = (section: Section) => {
    const next = hidden.includes(section) ? hidden.filter((s) => s !== section) : [...hidden, section];
    setHidden(next);
    localStorage.setItem(hiddenKey, JSON.stringify(next));
  };
  const switchLayout = (next: Layout) => {
    setLayout(next);
    localStorage.setItem(layoutKey, next);
  };
  const sections: [Section, string, number?][] = [
    ["running", "Running", workers.length],
    ["queued", "Queued", queued.length],
  ];
  if (slug !== chatsProject) sections.push(["recap", "Recap"]);
  sections.push(["ended", "Ended", ended.length]);
  const list = layout === "list";
  const guideTile =
    slug !== chatsProject &&
    (guide ? (
      list ? (
        <RunningRow
          chat={guide}
          selected={live?.id === guide.id}
          onPick={() => pick(guide.id)}
          ranges={ranges}
        />
      ) : (
        <Tile chat={guide} selected={live?.id === guide.id} onPick={() => pick(guide.id)} ranges={ranges} />
      )
    ) : (
      <button
        type="button"
        class={list ? "chat-row guide-open" : "tile guide-open"}
        aria-keyshortcuts="Alt+G"
        title={`Open ${project.name}'s guide`}
        disabled={openingGuide}
        onClick={() => void openGuide()}
      >
        {openingGuide ? "Opening guide" : "Guide"}
      </button>
    ));
  return (
    <div class="station">
      <div class="station-head">
        {sections.map(([s, label, n]) => (
          <button
            type="button"
            key={s}
            class="btn sm toggle"
            aria-pressed={!hidden.includes(s)}
            onClick={() => toggle(s)}
          >
            {label} {n !== undefined && <span class="n">{n}</span>}
          </button>
        ))}
        <span class="layouts">
          {(["tiles", "list"] as Layout[]).map((l) => (
            <button
              type="button"
              key={l}
              class="btn sm toggle"
              aria-pressed={layout === l}
              onClick={() => switchLayout(l)}
            >
              {l === "tiles" ? "Tiles" : "List"}
            </button>
          ))}
        </span>
        <span class="sub">
          <kbd>← →</kbd> move · <kbd>⇧1–9</kbd> select · <kbd>⌥N</kbd> new ·{" "}
          {slug !== chatsProject && (
            <>
              <kbd>⌥G</kbd> guide ·{" "}
            </>
          )}
          <kbd>⌥M</kbd> merge · <kbd>⌥W</kbd> merge &amp; close · <kbd>Enter</kbd> type
        </span>
        {permission === "default" && (
          <button
            type="button"
            class="btn sm"
            onClick={() => void Notification.requestPermission().then(setPermission)}
          >
            Turn on notifications
          </button>
        )}
      </div>
      {goal && <ProjectGoal slug={slug} goal={goal} />}
      <div class="station-body">
        <div class="station-main" ref={body}>
          {error && <p role="alert">{error}</p>}
          <div class={`focus${live ? " on" : ""}`}>
            {!hidden.includes("running") && (
              <section aria-labelledby="overview-running">
                <h2 id="overview-running">
                  Running <span class="n">{workers.length}</span>
                </h2>
                <div class={list ? "seats chat-rows" : "seats"}>
                  {guideTile}
                  {slug !== chatsProject && !list && <span class="guide-rule" aria-hidden="true" />}
                  {seats.map((c, i) =>
                    c ? (
                      list ? (
                        <RunningRow
                          key={c.id}
                          chat={c}
                          selected={live?.id === c.id}
                          onPick={() => pick(c.id)}
                          ranges={ranges}
                        />
                      ) : (
                        <Tile
                          key={c.id}
                          chat={c}
                          selected={live?.id === c.id}
                          onPick={() => pick(c.id)}
                          ranges={ranges}
                        />
                      )
                    ) : list ? null : (
                      <div key={`hole-${i}`} class="tile hole" aria-hidden="true" />
                    ),
                  )}
                  {starting.map((l) =>
                    list ? (
                      <StartingRow
                        key={l.key}
                        launch={l}
                        onRestore={() => restoreLaunch(l.key)}
                        onDismiss={() => launches.dismiss(l.key)}
                      />
                    ) : (
                      <StartingTile
                        key={l.key}
                        launch={l}
                        onRestore={() => restoreLaunch(l.key)}
                        onDismiss={() => launches.dismiss(l.key)}
                      />
                    ),
                  )}
                  <button
                    type="button"
                    class={`${list ? "chat-row" : "tile"} add${live || task ? "" : " on"}`}
                    aria-label={`New chat in ${project.name}`}
                    aria-keyshortcuts="Alt+N"
                    title={`New chat in ${project.name}`}
                    onClick={newChat}
                  >
                    {list ? "+ New chat" : "+"}
                  </button>
                </div>
              </section>
            )}
            {live && <ChatPane key={live.id} id={live.id} picks={picks} setPicks={setPicks} />}
          </div>
          {!hidden.includes("queued") && (
            <section class="box queued" aria-labelledby="overview-queued">
              <h2 id="overview-queued">
                Queued <span class="n">{queued.length}</span>
              </h2>
              {queued.length ? (
                queued.map((w) => (
                  <WorkRow
                    key={w.id}
                    item={w}
                    reload={reload}
                    onStarted={pickRunning}
                    selected={w.id === task?.id}
                    onSelect={() => pickTask(w.id)}
                  />
                ))
              ) : (
                <p class="empty">Nothing queued.</p>
              )}
            </section>
          )}
          {slug !== chatsProject && !hidden.includes("recap") && (
            <ProjectRecap slug={slug} chats={chats} items={items ?? []} />
          )}
        </div>
        {!hidden.includes("ended") && (
          <aside class="station-side">
            <EndedPane chats={chats} slug={slug} />
          </aside>
        )}
      </div>
      <CommandBar
        project={project}
        roster={state.roster}
        chat={live}
        task={task && { item: task, reload, onStarted: pickRunning }}
        focus={focus}
        revision={restored}
        // Starting from the Overview stays here with the cursor in the box, so the next one can follow.
        startChat={async (request) => launches.start(request)}
        picks={picks}
        setPicks={setPicks}
      />
    </div>
  );
}
