import "./tasks.css";
import { useCallback, useEffect, useRef, useState } from "preact/hooks";
import { Markdown } from "../chat/markdown";
import type { WorkItem } from "../shared/api";
import { api, post } from "../shared/api";
import { fail, reconnectListeners, workListeners } from "../shared/events";
import { ago } from "../shared/format";
import { rosterSlots, SlotIcon, stepSlot } from "../shared/slots";

export type Lane = NonNullable<WorkItem["lane"]>;

export function laneOf(w: WorkItem): Lane {
  if (w.lane) return w.lane;
  if (["done", "dismissed"].includes(w.state)) return "closed";
  if (w.state === "pending") return "decide";
  return w.chat ? "in_flight" : "ready";
}
export function taskActions(w: WorkItem) {
  const lane = laneOf(w);
  if (lane === "closed" || lane === "starting" || lane === "in_flight") return [];
  if (lane === "stalled") return [...(w.can_retry ? ["retry-start"] : []), "dismiss"];
  return [w.state === "pending" ? "approve" : "start", "edit", "dismiss"];
}
export function workOrigin(w: WorkItem) {
  return ({ human: "you", chat: "agent", sync: "GitHub sync", guide: "guide" } as Record<string, string>)[
    w.origin ?? "chat"
  ];
}
export function workStatus(w: WorkItem) {
  const status = w.status ?? w.state;
  return (
    (
      {
        pending: "approve?",
        queued: "ready to start",
        active: "started",
        review: "ready for review",
        needs_you: "needs you",
        closed: "closed unmerged",
        done: "done",
        dismissed: "dismissed",
      } as Record<string, string>
    )[status] ?? status.replaceAll("_", " ")
  );
}
// approvedBy says who approved the work when it wasn't the person.
export function approvedBy(w: WorkItem) {
  return w.approval?.source === "guide" ? "guide" : "";
}
export const actionLabels: Record<string, string> = {
  approve: "Approve",
  start: "Start",
  "retry-start": "Retry",
  edit: "Edit",
  dismiss: "Dismiss",
};
export const primaryActions = ["approve", "start", "retry-start"];
// Only a fresh Approve or Start carries a note; Retry reuses its approval.
const notable = (action: string) => action === "approve" || action === "start";

// noteAction is the action a note can go with on this task, if any.
export function noteAction(w: WorkItem) {
  const primary = taskActions(w).find((a) => primaryActions.includes(a));
  return primary && notable(primary) ? primary : undefined;
}

// taskNotePlaceholder is the composer's prompt while a task is selected.
export function taskNotePlaceholder(w: WorkItem) {
  const action = noteAction(w);
  return action ? `Note to send with ${actionLabels[action]} of ‘${w.title}’ (optional)` : "";
}

// sendTask posts one task action. The server records the note as the person's
// words in the approved scope, so every caller sends it this one way.
export async function sendTask(
  w: WorkItem,
  action: string,
  fields: { title?: string; abstract?: string; slot?: string; note?: string } = {},
) {
  return post<WorkItem>("/api/tasks", {
    action,
    id: w.id,
    updated: w.updated,
    title: fields.title ?? w.title,
    abstract: fields.abstract ?? w.abstract,
    slot: fields.slot,
    note: notable(action) ? (fields.note ?? "") : "",
  });
}

// showStarted opens a started task's new chat, or hands it to onStarted.
export function showStarted(action: string, next: WorkItem, onStarted?: (chat: string) => void) {
  if ((action !== "start" && action !== "retry-start") || !next.chat) return;
  if (onStarted) onStarted(next.chat);
  else location.hash = `/c/${next.chat}`;
}

// workChip names the lane in words. Ready is outlined rather than blue so it
// can't be mistaken for running work.
export function workChip(w: WorkItem): { label: string; tone: string } {
  const lane = laneOf(w);
  if (lane === "decide") return { label: "Approve?", tone: "warn" };
  if (lane === "stalled") return { label: "Stalled", tone: "bad" };
  if (lane === "ready") return { label: "Ready", tone: "outline" };
  if (lane === "starting") return { label: "Starting", tone: "working" };
  if (lane === "in_flight") return { label: "Running", tone: "working" };
  if (lane === "stale") return { label: "Stale", tone: "" };
  const status = workStatus(w);
  return { label: status.charAt(0).toUpperCase() + status.slice(1), tone: "" };
}

export function useWork() {
  const [items, setItems] = useState<WorkItem[] | null>(null);
  const [error, setError] = useState("");
  const request = useRef(0);
  const reload = useCallback(async () => {
    const seq = ++request.current;
    try {
      const q = await api<{ items: WorkItem[] }>("/api/tasks");
      if (seq !== request.current) return;
      setItems(q.items ?? []);
      setError("");
    } catch (err) {
      if (seq === request.current) setError(err instanceof Error ? err.message : String(err));
    }
  }, []);
  useEffect(() => {
    const refresh = () => void reload();
    refresh();
    workListeners.add(refresh);
    reconnectListeners.add(refresh);
    return () => {
      request.current++;
      workListeners.delete(refresh);
      reconnectListeners.delete(refresh);
    };
  }, [reload]);
  return { items, error, reload };
}

// pinnable is work whose model can still change: unstarted work, or work whose
// chat isn't mid-turn. Started work switches its chat's slot instead.
export function pinnable(w: WorkItem) {
  const lane = laneOf(w);
  if (lane === "closed" || lane === "starting") return false;
  return lane !== "in_flight" || (w.status !== "working" && w.status !== "blocked");
}

// nextPin cycles Default (empty) and then each roster slot. Started work has
// no Default: its chat is already on a slot.
export function nextPin(names: string[], current: string, started = false) {
  const cycle = started ? names : ["", ...names];
  return stepSlot(cycle, cycle.includes(current) ? current : "", 1);
}

// WorkSlot is the model work starts or runs on, as an icon only: Overview has
// no room for model names on every row.
export function WorkSlot({
  item,
  disabled,
  onPick,
}: {
  item: WorkItem;
  disabled: boolean;
  onPick: (slot: string) => void;
}) {
  const slots = rosterSlots();
  const slot = slots.find((s) => s.name === item.slot);
  const started = !!item.chat;
  const label = started
    ? `Runs on ${slot?.name ?? "a removed model"}`
    : slot
      ? `Starts on ${slot.name}`
      : "Starts on the Worker role's model";
  const icon = <SlotIcon icon={slot?.icon ?? "default"} color={slot?.color} label={label} />;
  if (!pinnable(item)) return slot ? <span class="work-slot">{icon}</span> : null;
  return (
    <button
      type="button"
      class="work-slot"
      disabled={disabled}
      title={`${label}. Click for the next model${started ? "; another harness re-reads the whole chat" : ""}.`}
      onClick={() =>
        onPick(
          nextPin(
            slots.map((s) => s.name),
            item.slot ?? "",
            started,
          ),
        )
      }
    >
      {icon}
    </button>
  );
}

// WorkEditForm edits the title and abstract in place; saving revokes approval.
export function WorkEditForm({
  item,
  saving,
  onSave,
  onCancel,
}: {
  item: WorkItem;
  saving: boolean;
  onSave: (title: string, abstract: string) => void;
  onCancel: () => void;
}) {
  const [title, setTitle] = useState(item.title);
  const [abstract, setAbstract] = useState(item.abstract);
  return (
    <form
      class="more"
      onSubmit={(e) => {
        e.preventDefault();
        onSave(title, abstract);
      }}
    >
      <label>
        Title
        <input value={title} maxLength={300} required onInput={(e) => setTitle(e.currentTarget.value)} />
      </label>
      <label>
        Abstract
        <textarea
          value={abstract}
          maxLength={30000}
          required
          onInput={(e) => setAbstract(e.currentTarget.value)}
        />
      </label>
      <p class="hint">Saving changes requires a new approval before this work can start.</p>
      <div class="row">
        <button type="submit" class="btn primary" disabled={saving}>
          Save changes
        </button>
        <button type="button" class="btn" disabled={saving} onClick={onCancel}>
          Cancel
        </button>
      </div>
    </form>
  );
}

// WorkDetail is the abstract and what came with it. With onChat, chats it
// names are picked in place; without, they are links.
export function WorkDetail({ item, onChat }: { item: WorkItem; onChat?: (id: string) => void }) {
  return (
    <div class="more">
      <Markdown text={item.abstract} chatId={item.source_chat} />
      {item.images_chat && item.images?.length ? (
        <div class="work-images">
          {item.images.map((name) => (
            <a
              key={name}
              href={`/api/chats/${item.images_chat}/images/${name}`}
              target="_blank"
              rel="noreferrer"
            >
              <img src={`/api/chats/${item.images_chat}/images/${name}`} alt="Attached context" />
            </a>
          ))}
        </div>
      ) : null}
      {item.approval && (
        <p class="hint">
          Approved {approvedBy(item) && `by ${approvedBy(item)} `}
          {new Date(item.approval.at).toLocaleString()}
        </p>
      )}
      {item.discussion_chat &&
        (onChat ? (
          <button type="button" class="link" onClick={() => onChat(item.discussion_chat ?? "")}>
            Existing discussion
          </button>
        ) : (
          <a href={`#/c/${item.discussion_chat}`}>Existing discussion</a>
        ))}
    </div>
  );
}

// WorkRow is one line: title, what it needs, where it came from, and its
// actions. The title expands the abstract, and Edit opens the form in place.
// With onSelect the row is brief: the title selects it, and the Overview's
// pane and command bar carry the detail and actions.
export function WorkRow({
  item,
  reload,
  onStarted,
  selected,
  onSelect,
}: {
  item: WorkItem;
  reload: () => Promise<void>;
  // onStarted takes the new chat instead of opening it.
  onStarted?: (chat: string) => void;
  selected?: boolean;
  onSelect?: () => void;
}) {
  const [expanded, setExpanded] = useState(false);
  const [editing, setEditing] = useState(false);
  const [saving, setSaving] = useState(false);
  const brief = !!onSelect;
  const change = async (
    action: string,
    fields: { title?: string; abstract?: string; slot?: string } = {},
  ) => {
    setSaving(true);
    try {
      const next = await sendTask(item, action, fields);
      setEditing(false);
      await reload();
      showStarted(action, next, onStarted);
    } catch (err) {
      fail(err);
      await reload();
    } finally {
      setSaving(false);
    }
  };
  const act = (action: string) => (action === "edit" ? setEditing(true) : void change(action));
  const lane = laneOf(item);
  const chip = workChip(item);
  const actions = brief ? [] : taskActions(item);
  const primary = actions.find((a) => primaryActions.includes(a));
  const others = actions.filter((a) => a !== primary);
  // Stalled work nobody can retry still needs a way in: its chat.
  const openChat = !brief && !primary && lane === "stalled" ? item.chat || item.source_chat : "";
  return (
    <div class={`line-item work ${lane}${selected ? " on" : ""}`}>
      <div class="line">
        <span class="lead">
          <WorkSlot item={item} disabled={saving || brief} onPick={(slot) => void change("slot", { slot })} />
          <span class={`state ${chip.tone}`}>{chip.label}</span>
        </span>
        <button
          type="button"
          class="t"
          aria-expanded={brief ? undefined : expanded}
          aria-pressed={brief ? !!selected : undefined}
          title={item.title}
          onClick={onSelect ?? (() => setExpanded(!expanded))}
        >
          {item.title}
        </button>
        <span class="meta">
          {/* The chip already says what the lane says; only a closed execution adds to it. */}
          {lane === "stalled" && item.status === "closed" ? `${workStatus(item)} · ` : ""}
          from {workOrigin(item)}
          {!brief && item.source_chat && (
            <>
              {" "}
              <a href={`#/c/${item.source_chat}`}>chat</a>
            </>
          )}
          {!brief && item.chat && item.chat !== item.source_chat && lane !== "starting" && (
            <>
              {" · "}
              <a href={`#/c/${item.chat}`}>execution</a>
            </>
          )}
          {approvedBy(item) && ` · approved by ${approvedBy(item)}`}
          {" · "}
          {ago(item.updated)}
        </span>
        {!brief && (
          <span class="acts">
            {primary && (
              <button type="button" class="btn sm primary" disabled={saving} onClick={() => act(primary)}>
                {actionLabels[primary]}
              </button>
            )}
            {openChat && (
              <a class="btn sm primary" href={`#/c/${openChat}`}>
                Open chat
              </a>
            )}
            {others.map((a) => (
              <button type="button" key={a} class="btn sm" disabled={saving} onClick={() => act(a)}>
                {actionLabels[a]}
              </button>
            ))}
          </span>
        )}
      </div>
      {editing ? (
        <WorkEditForm
          item={item}
          saving={saving}
          onSave={(title, abstract) => void change("edit", { title, abstract })}
          onCancel={() => setEditing(false)}
        />
      ) : (
        expanded && !brief && <WorkDetail item={item} />
      )}
      {item.note && <p class="note">{item.note}</p>}
    </div>
  );
}

// Work a chat filed that is still waiting for its execution chat.
export function WorkReminders({ sourceChat }: { sourceChat: string }) {
  const { items, error, reload } = useWork();
  const shown = (items ?? []).filter(
    (w) => w.source_chat === sourceChat && ((!w.chat && laneOf(w) !== "closed") || laneOf(w) === "starting"),
  );
  if (!shown.length && !error) return null;
  return (
    <section class="work-reminders" aria-label="Work from this chat">
      <h2>Work from this chat</h2>
      {error && <p role="alert">{error}</p>}
      {shown.map((w) => (
        <WorkRow key={w.id} item={w} reload={reload} />
      ))}
    </section>
  );
}
