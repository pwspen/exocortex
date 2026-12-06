import type { WorkItem } from "../shared/api";
import { ago } from "../shared/format";
import {
  approvedBy,
  laneOf,
  WorkDetail,
  WorkEditForm,
  WorkSlot,
  workChip,
  workOrigin,
  workStatus,
} from "./tasks";

// TaskPane is a selected task as the project Overview shows it: what the work
// is, where it came from, and the chats around it, each picked in place. The
// command bar under the page carries its actions; Edit opens the form here.
export function TaskPane({
  item,
  editing,
  saving,
  onChat,
  onSlot,
  onSave,
  onCancel,
}: {
  item: WorkItem;
  editing: boolean;
  saving: boolean;
  onChat: (id: string) => void;
  onSlot: (slot: string) => void;
  onSave: (title: string, abstract: string) => void;
  onCancel: () => void;
}) {
  const lane = laneOf(item);
  const chip = workChip(item);
  const execution = item.chat && item.chat !== item.source_chat && lane !== "starting" ? item.chat : "";
  return (
    <section class="task-pane line-item work" aria-label="Selected task">
      <div class="line">
        <span class="lead">
          <WorkSlot item={item} disabled={saving} onPick={onSlot} />
          <span class={`state ${chip.tone}`}>{chip.label}</span>
        </span>
        <span class="t" title={item.title}>
          {item.title}
        </span>
        <span class="meta">
          {lane === "stalled" && item.status === "closed" ? `${workStatus(item)} · ` : ""}
          from {workOrigin(item)}
          {item.source_chat && (
            <>
              {" "}
              <button type="button" class="link" onClick={() => onChat(item.source_chat)}>
                chat
              </button>
            </>
          )}
          {execution && (
            <>
              {" · "}
              <button type="button" class="link" onClick={() => onChat(execution)}>
                execution
              </button>
            </>
          )}
          {approvedBy(item) && ` · approved by ${approvedBy(item)}`}
          {" · "}
          {ago(item.updated)}
        </span>
      </div>
      {editing ? (
        <WorkEditForm item={item} saving={saving} onSave={onSave} onCancel={onCancel} />
      ) : (
        <WorkDetail item={item} onChat={onChat} />
      )}
      {item.note && <p class="note">{item.note}</p>}
    </section>
  );
}
