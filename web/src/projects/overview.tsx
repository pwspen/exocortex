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
import { ago, clock, compact, tokenSplit } from "../shared/format";
import { chatsProject, splitClick } from "../shared/navigation";
import { ChatSlotIcon } from "../shared/slots";
import { laneOf, useWork, WorkRow } from "../tasks/tasks";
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

export function endedInProject(chats: Chat[]) {
  const ended = chats.filter((c) => c.status === "merged" || c.status === "closed");
  ended.sort((a, b) => (b.since || b.updated) - (a.since || a.updated) || a.id.localeCompare(b.id));
  return [...ended.slice(0, 30), ...chats.filter((c) => c.status === "imported").slice(0, 50)];
}

type Section = "queued" | "running" | "recap" | "merged";
const hiddenKey = "exo.overview.hidden";

function hiddenSections(): Section[] {
  try {
    const saved = JSON.parse(localStorage.getItem(hiddenKey) ?? "[]");
    return Array.isArray(saved) ? saved : [];
  } catch {
    return [];
  }
}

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
  const [acting, setActing] = useState(false);
  const act = async (run: () => Promise<unknown>) => {
    setActing(true);
    try {
      await run();
    } catch (err) {
      fail(err);
    } finally {
      setActing(false);
    }
  };
  const done = closable(chat);
  const merging = !done && mergeable(chat);
  // The tile holds two buttons, so the pick button is the tile's body rather than the tile.
  return (
    <div class={`tile tone-${chip.tone || "idle"}${selected ? " on" : ""}${chat.rank >= 0 ? " needs" : ""}`}>
      <button
        type="button"
        class="pick"
        aria-pressed={selected}
        aria-keyshortcuts={chat.seat && chat.seat <= 9 ? `Shift+${chat.seat}` : undefined}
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
      {done && (
        <button
          type="button"
          class="tile-bar close-bar"
          disabled={acting}
          onClick={() => void act(() => closeChat(chat.id))}
        >
          {acting ? "Closing" : "Close"}
        </button>
      )}
      {merging && (
        <button
          type="button"
          class="tile-bar merge-bar"
          disabled={acting}
          onClick={() => void act(() => closeChat(chat.id, true))}
        >
          {acting ? "Merging" : closeLabel(chat, "")}
        </button>
      )}
    </div>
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

function EndedRow({ chat }: { chat: Chat }) {
  const merged = chat.status === "merged";
  const commits = chat.commits?.length ?? 0;
  return (
    <div class="line-item">
      <div class="line">
        <span class={`state ${merged ? "good" : ""}`}>
          {merged ? "Merged" : chat.status === "imported" ? "Imported" : "Closed"}
        </span>
        <a class="t" href={`#/c/${chat.id}`} title={chat.title} onClick={splitClick(chat.id)}>
          {chatName(chat)}
        </a>
        <span class="meta">
          {[ago(chat.since || chat.updated), commits ? `${commits} commit${commits === 1 ? "" : "s"}` : ""]
            .filter(Boolean)
            .join(" · ")}
        </span>
      </div>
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
        if (control && !control.matches(".seats .tile .pick")) return;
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
  const ended = endedInProject(chats);
  const toggle = (section: Section) => {
    const next = hidden.includes(section) ? hidden.filter((s) => s !== section) : [...hidden, section];
    setHidden(next);
    localStorage.setItem(hiddenKey, JSON.stringify(next));
  };
  const sections: [Section, string, number?][] = [
    ["running", "Running", workers.length],
    ["queued", "Queued", queued.length],
  ];
  if (slug !== chatsProject) sections.push(["recap", "Recap"]);
  sections.push(["merged", "Merged", ended.length]);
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
      <div class="station-body" ref={body}>
        {error && <p role="alert">{error}</p>}
        <div class={`focus${live ? " on" : ""}`}>
          {!hidden.includes("running") && (
            <section aria-labelledby="overview-running">
              <h2 id="overview-running">
                Running <span class="n">{workers.length}</span>
              </h2>
              <div class="seats">
                {slug !== chatsProject &&
                  (guide ? (
                    <Tile
                      chat={guide}
                      selected={live?.id === guide.id}
                      onPick={() => pick(guide.id)}
                      ranges={ranges}
                    />
                  ) : (
                    <button
                      type="button"
                      class="tile guide-open"
                      aria-keyshortcuts="Alt+G"
                      title={`Open ${project.name}'s guide`}
                      disabled={openingGuide}
                      onClick={() => void openGuide()}
                    >
                      {openingGuide ? "Opening guide" : "Guide"}
                    </button>
                  ))}
                {slug !== chatsProject && <span class="guide-rule" aria-hidden="true" />}
                {seats.map((c, i) =>
                  c ? (
                    <Tile
                      key={c.id}
                      chat={c}
                      selected={live?.id === c.id}
                      onPick={() => pick(c.id)}
                      ranges={ranges}
                    />
                  ) : (
                    <div key={`hole-${i}`} class="tile hole" aria-hidden="true" />
                  ),
                )}
                {starting.map((l) => (
                  <StartingTile
                    key={l.key}
                    launch={l}
                    onRestore={() => restoreLaunch(l.key)}
                    onDismiss={() => launches.dismiss(l.key)}
                  />
                ))}
                <button
                  type="button"
                  class={`tile add${live || task ? "" : " on"}`}
                  aria-label={`New chat in ${project.name}`}
                  aria-keyshortcuts="Alt+N"
                  title={`New chat in ${project.name}`}
                  onClick={newChat}
                >
                  +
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
        {!hidden.includes("merged") && (
          <section class="box merged" aria-labelledby="overview-merged">
            <div class="row">
              <h2 id="overview-merged">
                Merged <span class="n">{ended.length}</span>
              </h2>
              <a class="btn sm" href={`#/search/${slug}`}>
                Search all ended chats
              </a>
            </div>
            {ended.length ? (
              ended.map((c) => <EndedRow key={c.id} chat={c} />)
            ) : (
              <p class="empty">Nothing merged or closed yet.</p>
            )}
          </section>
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
