import "./overview.css";
import { useEffect, useLayoutEffect, useRef, useState } from "preact/hooks";
import { canMerge, chatShortcut, closeLabel } from "../chat/chat";
import { ChatPane } from "../chat/pane";
import type { Launch, Launches } from "../chat/start";
import { primeSearch } from "../search/search";
import type { AppState, Chat, Commit, Goal, OpenChat, Project, WorkItem } from "../shared/api";
import { closeChat, post } from "../shared/api";
import { chatChip, mergeState } from "../shared/chat";
import { editFills } from "../shared/components";
import { fail } from "../shared/events";
import { compact } from "../shared/format";
import { chatsProject } from "../shared/navigation";
import { TaskPane } from "../tasks/task-pane";
import { laneOf, sendTask, showStarted, useWork, WorkRow } from "../tasks/tasks";
import type { Bucket } from "./chat-rows";
import {
  bucketChip,
  bucketCounts,
  buckets,
  ChatRow,
  endedAt,
  endedRows,
  reviewedKey,
  reviewedSince,
} from "./chat-rows";
import { CommandBar, type TaskTarget } from "./command";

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

// closable is a chat whose work all landed with nothing left for the person:
// the one time its row offers Close.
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
// the person: the one time its row offers Merge & close.
export function mergeable(chat: Chat) {
  return canMerge(chat) && !chat.proposal && !chat.asks?.length;
}

// rowNote is the one line a row adds under its name: why the chat needs the
// person, and nothing while it just works.
export const rowNote = (chat: OpenChat) => (chat.rank >= 0 ? (chat.reason ?? "") : "");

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

// BlockRanges are the powers of ten a row's token and changed line blocks span.
type BlockRanges = { tokens: [number, number]; lines: [number, number] };

// commitLines sums what the chat's commits added and deleted.
export function commitLines(commits: Commit[] = []) {
  return commits.reduce((t, c) => ({ adds: t.adds + c.adds, dels: t.dels + c.dels }), { adds: 0, dels: 0 });
}

const seatShortcut = (chat: OpenChat) => (chat.seat && chat.seat <= 9 ? `Shift+${chat.seat}` : undefined);

// ChatAction is a running chat's one action: Close once everything merged, or
// Merge & close while commits wait.
function ChatAction({ chat, merge }: { chat: Chat; merge: boolean }) {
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
    <button type="button" class="btn sm" disabled={acting} onClick={() => void act()}>
      {acting ? (merge ? "Merging" : "Closing") : idle}
    </button>
  );
}

// RunningRow is a running chat: its state, the needs-you note, and its token
// and line blocks shrunk to a strip so the scale stays comparable.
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
      note={done || merging ? "" : rowNote(chat)}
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
      actions={(done || merging) && <ChatAction chat={chat} merge={merging} />}
    />
  );
}

// StartingRow holds a place for a chat sent from the Overview until the server
// has it. A failed start stays, so its message can go back into the composer.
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
      onPick={() => {}}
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

// FoldHeading is a list's heading. While a chat or task is picked the list
// folds to this line and the heading opens it; otherwise it is plain text.
function FoldHeading({
  id,
  label,
  count,
  fold,
}: {
  id: string;
  label: string;
  count: number;
  fold?: { folded: boolean; toggle: () => void };
}) {
  const text = (
    <>
      {label} <span class="n">{count}</span>
    </>
  );
  return (
    <h2 id={id}>
      {fold ? (
        <button type="button" class="fold" aria-expanded={!fold.folded} onClick={fold.toggle}>
          {text}
        </button>
      ) : (
        text
      )}
    </h2>
  );
}

// EndedPane lists the project's past chats, newest first, with one filter
// for why they ended and one box that narrows the list as you type and
// searches all history on Enter. Chats ended since the last review carry a
// dot; Mark reviewed clears them.
function EndedPane({
  chats,
  slug,
  selected,
  onPick,
  fold,
}: {
  chats: Chat[];
  slug: string;
  selected?: string;
  onPick: (id: string) => void;
  fold?: { folded: boolean; toggle: () => void };
}) {
  const [show, setShow] = useState<Bucket | "">("");
  const [query, setQuery] = useState("");
  const [since, setSince] = useState(() => reviewedSince(slug));
  const counts = bucketCounts(chats);
  const rows = endedRows(chats, show, query, since);
  const total = show ? counts[show] : Object.values(counts).reduce((n, c) => n + c, 0);
  const fresh = rows.filter((r) => r.fresh).length;
  const markReviewed = () => {
    const at = Math.max(...rows.map((r) => endedAt(r.chat)), Date.now());
    localStorage.setItem(reviewedKey(slug), String(at));
    setSince(at);
  };
  if (fold?.folded) {
    return (
      <section class="ended folded" aria-labelledby="overview-ended">
        <FoldHeading id="overview-ended" label="Ended" count={total} fold={fold} />
      </section>
    );
  }
  return (
    <section class="ended" aria-labelledby="overview-ended">
      <div class="row">
        <FoldHeading id="overview-ended" label="Ended" count={query ? rows.length : total} fold={fold} />
        <select
          class="filter"
          aria-label="Show ended chats by why they ended"
          value={show}
          onChange={(e) => setShow(e.currentTarget.value as Bucket | "")}
        >
          <option value="">All</option>
          {buckets.map(([b, label, title]) => (
            <option key={b} value={b} title={title}>
              {label} ({counts[b]})
            </option>
          ))}
        </select>
        <button type="button" class="btn sm" disabled={!fresh} onClick={markReviewed}>
          Mark reviewed{fresh ? ` (${fresh})` : ""}
        </button>
      </div>
      <input
        type="search"
        class="find"
        placeholder="Filter by name, Enter to search everything"
        aria-label="Filter ended chats by name; Enter searches all history"
        value={query}
        onInput={(e) => setQuery((e.target as HTMLInputElement).value)}
        onKeyDown={(e) => {
          if (e.key !== "Enter") return;
          primeSearch(query);
          location.hash = `#/search/${slug}`;
        }}
      />
      <div class="chat-rows">
        {rows.length ? (
          rows.map(({ chat, bucket, fresh }) => (
            <ChatRow
              key={chat.id}
              chat={chat}
              chips={[bucketChip(bucket)]}
              when={endedAt(chat)}
              working={chat.active_ms ?? 0}
              fresh={fresh}
              selected={chat.id === selected}
              onPick={() => onPick(chat.id)}
            />
          ))
        ) : (
          <p class="empty">{query ? "No ended chat has that name." : "Nothing has ended yet."}</p>
        )}
      </div>
    </section>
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
  const body = useRef<HTMLDivElement>(null);
  const [picks, setPicks] = useState<number[]>([]);
  // Every visit opens on a new chat with the cursor in the composer; picks last only for the visit.
  const [selected, setSelected] = useState<string>();
  const [focus, setFocus] = useState<unknown>(() => ({}));
  const [openingGuide, setOpeningGuide] = useState(false);
  // A selected task takes the pane and composer in place of a chat; picking either clears the other.
  const [selectedTask, setSelectedTask] = useState<string>();
  const [editingTask, setEditingTask] = useState(false);
  // While reading, Queued and Ended fold to their headings; opened is the one
  // list the person unfolded, and any pick folds it again.
  const [opened, setOpened] = useState<"queued" | "ended">();
  const [savingTask, setSavingTask] = useState(false);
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
    setEditingTask(false);
    setOpened(undefined);
  };
  const pickTask = (id: string) => {
    setEditingTask(false);
    setOpened(undefined);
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
  // live is the picked chat, open or ended: both show in the pane and take the command bar.
  const live = open.find((c) => c.id === selected) ?? chats.find((c) => c.id === selected);
  const running = open.find((c) => c.id === selected);
  const proposalKey = JSON.stringify(live?.proposal ?? null);
  useLayoutEffect(() => setPicks([]), [live?.id, proposalKey]);
  const pickRunning = (id: string) => {
    pick(id);
    body.current?.scrollTo({ top: 0 });
  };
  const queued = queuedWork(items ?? [], slug);
  const task = queued.find((w) => w.id === selectedTask);
  // actTask is the one path for every task action: from the command bar's
  // buttons, Enter, the pane's model icon or its edit form.
  const actTask = async (
    action: string,
    fields: { note?: string; title?: string; abstract?: string; slot?: string },
  ) => {
    if (!task) return;
    if (action === "edit" && fields.title === undefined) return setEditingTask(true);
    setSavingTask(true);
    try {
      const next = await sendTask(task, action, fields);
      setEditingTask(false);
      await reload();
      showStarted(action, next, pickRunning);
    } catch (err) {
      fail(err);
      await reload();
    } finally {
      setSavingTask(false);
    }
  };
  const target: TaskTarget | undefined = task && {
    item: task,
    act: (action, note) => actTask(action, { note }),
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
        else if (chatShortcut(e) === "close" && running) void closeChat(running.id).catch(fail);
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
  const reading = !!(live || task);
  const fold = (list: "queued" | "ended") =>
    reading
      ? { folded: opened !== list, toggle: () => setOpened(opened === list ? undefined : list) }
      : undefined;
  const queuedFold = fold("queued");
  const endedFold = fold("ended");
  const guideRow =
    slug !== chatsProject &&
    (guide ? (
      <RunningRow
        chat={guide}
        selected={live?.id === guide.id}
        onPick={() => pick(guide.id)}
        ranges={ranges}
      />
    ) : (
      <button
        type="button"
        class="chat-row guide-open"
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
        <span class="sub">
          <kbd>← →</kbd> move · <kbd>⇧1–9</kbd> select · <kbd>⌥N</kbd> new ·{" "}
          {slug !== chatsProject && (
            <>
              <kbd>⌥G</kbd> guide ·{" "}
            </>
          )}
          <kbd>⌥W</kbd> merge &amp; close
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
          <div class={`focus${live || task ? " on" : ""}`}>
            <section aria-labelledby="overview-running">
              <h2 id="overview-running">
                Running <span class="n">{workers.length}</span>
              </h2>
              <div class="seats chat-rows">
                {guideRow}
                {seats.map((c) =>
                  c ? (
                    <RunningRow
                      key={c.id}
                      chat={c}
                      selected={live?.id === c.id}
                      onPick={() => pick(c.id)}
                      ranges={ranges}
                    />
                  ) : null,
                )}
                {starting.map((l) => (
                  <StartingRow
                    key={l.key}
                    launch={l}
                    onRestore={() => restoreLaunch(l.key)}
                    onDismiss={() => launches.dismiss(l.key)}
                  />
                ))}
                <button
                  type="button"
                  class={`chat-row add${live || task ? "" : " on"}`}
                  aria-label={`New chat in ${project.name}`}
                  aria-keyshortcuts="Alt+N"
                  title={`New chat in ${project.name}`}
                  onClick={newChat}
                >
                  + New chat
                </button>
              </div>
            </section>
            <section
              class={`box queued${queuedFold?.folded ? " folded" : ""}`}
              aria-labelledby="overview-queued"
            >
              <FoldHeading id="overview-queued" label="Queued" count={queued.length} fold={queuedFold} />
              {queuedFold?.folded ? null : queued.length ? (
                queued.map((w) => (
                  <WorkRow
                    key={w.id}
                    item={w}
                    reload={reload}
                    selected={w.id === task?.id}
                    onSelect={() => pickTask(w.id)}
                  />
                ))
              ) : (
                <p class="empty">Nothing queued.</p>
              )}
            </section>
            {live && <ChatPane key={live.id} id={live.id} picks={picks} setPicks={setPicks} />}
            {task && (
              <TaskPane
                key={task.id}
                item={task}
                editing={editingTask}
                saving={savingTask}
                onChat={pickRunning}
                onSlot={(slot) => void actTask("slot", { slot })}
                onSave={(title, abstract) => void actTask("edit", { title, abstract })}
                onCancel={() => setEditingTask(false)}
              />
            )}
          </div>
        </div>
        <aside class={`station-side${endedFold?.folded ? " folded" : ""}`}>
          <EndedPane chats={chats} slug={slug} selected={live?.id} onPick={pickRunning} fold={endedFold} />
        </aside>
      </div>
      <CommandBar
        project={project}
        roster={state.roster}
        chat={live}
        task={target}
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
