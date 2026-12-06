import "./command.css";
import { useState } from "preact/hooks";
import { chatReplyable, workflowActions } from "../chat/chat";
import { Composer } from "../chat/composer";
import { newChatDraft, type StartChat } from "../chat/start";
import { newChatItems } from "../chat/tray";
import type { Chat, Project, Slot, WorkItem } from "../shared/api";
import { post } from "../shared/api";
import { chatName } from "../shared/chat";
import { fail } from "../shared/events";
import { chatsProject } from "../shared/navigation";
import { actionLabels, noteAction, taskActions, taskNotePlaceholder } from "../tasks/tasks";

// TaskTarget is the selected task and what the command bar can do to it.
export interface TaskTarget {
  item: WorkItem;
  // act sends one action with the typed note, or opens the edit form for "edit".
  act: (action: string, note: string) => Promise<void>;
}

// replyPlaceholder names what sending does: a reply, a note on a proposal, or
// reopening an ended chat.
export function replyPlaceholder(chat: Chat, picks: number) {
  if (chat.status === "working" || chat.status === "blocked") return "The agent is working";
  if (picks > 0) return "Add a note (optional)";
  if (chat.role === "guide") return "Discuss project priorities";
  const ended = chat.status === "closed" || chat.status === "merged";
  return `Reply to ${ended ? "reopen " : ""}${chatName(chat)}`;
}

// CommandBar writes to the selected task or chat, or starts a new chat.
export function CommandBar({
  project,
  roster,
  chat,
  task,
  focus,
  revision,
  startChat,
  picks,
  setPicks,
}: {
  project: Project;
  roster: Slot[];
  chat?: Chat;
  // task takes the composer: its actions are the bar's buttons, Enter sends the
  // primary one, and what's typed is the note that goes with it.
  task?: TaskTarget;
  focus?: unknown;
  // revision remounts the new-chat composer after its saved draft changes underneath it.
  revision?: number;
  startChat: StartChat;
  picks: number[];
  setPicks: (picks: number[]) => void;
}) {
  const [slot, setSlot] = useState("auto");
  const [runner, setRunner] = useState("");
  const [effortChoice, setEffortChoice] = useState({ target: "", value: "" });
  const current = slot === "auto" || roster.some((s) => s.name === slot) ? slot : (roster[0]?.name ?? "");
  const picked = roster.find((s) => s.name === current);
  const query = new URLSearchParams({
    project: project.slug,
    slot: current,
    agent: picked?.agent ?? "",
    model: picked?.model ?? "",
  }).toString();
  const effort = effortChoice.target === query ? effortChoice.value : "";
  const live = chat && (chat.status === "working" || chat.status === "blocked");
  const primary = task && noteAction(task.item);
  return (
    <div class="command">
      {task ? (
        <Composer
          key={`task.${task.item.id}`}
          draft={`task.${task.item.id}`}
          placeholder={taskNotePlaceholder(task.item) || "Pick an action for this task"}
          // The note is optional, so an empty Enter still approves or starts.
          picked={primary ? 1 : 0}
          focus={focus}
          actions={taskActions(task.item).map((a) => ({ label: actionLabels[a] ?? a, value: a }))}
          onSend={async (text, images, _context, action) => {
            if (images.length)
              throw new Error("A task note can't carry images; attach them in a chat instead.");
            const chosen = action ?? primary;
            if (!chosen) throw new Error("Pick an action for this task.");
            await task.act(chosen, text);
          }}
        />
      ) : chat && !chatReplyable(chat) ? (
        <p class="hint">Imported chats are read-only.</p>
      ) : chat ? (
        <Composer
          key={chat.id}
          draft={`chat.${chat.id}`}
          placeholder={replyPlaceholder(chat, picks.length)}
          status={live ? chat.status : undefined}
          tray={{ project: project.slug, chat: chat.id, defaults: [] }}
          onStop={() => void post(`/api/chats/${chat.id}/stop`).catch(fail)}
          picked={chat.proposal ? picks.length : 0}
          actions={workflowActions(chat, picks)}
          focus={focus}
          onSend={async (text, images, context, action, codeword) => {
            await post(`/api/chats/${chat.id}/send`, {
              text,
              images,
              context,
              action,
              codeword,
              picks: chat.proposal ? picks : [],
            });
            setPicks([]);
          }}
        />
      ) : (
        <Composer
          key={`${newChatDraft(project.slug)}.${revision ?? 0}`}
          draft={newChatDraft(project.slug)}
          roster={roster}
          slot={current}
          onSlot={setSlot}
          runner={runner}
          onRunner={setRunner}
          effortControl={
            current === "auto"
              ? undefined
              : {
                  query,
                  value: effort,
                  onChange: async (value) => setEffortChoice({ target: query, value }),
                }
          }
          placeholder={
            project.slug === chatsProject ? "What’s on your mind?" : `Start a chat in ${project.name}`
          }
          tray={project.slug === chatsProject ? undefined : { project: project.slug, defaults: newChatItems }}
          focus={focus}
          onSend={(text, images, context, _action, codeword) =>
            startChat({
              project: project.slug,
              slot: current,
              effort,
              runner: runner || undefined,
              text,
              images,
              context,
              codeword,
            })
          }
        />
      )}
    </div>
  );
}
