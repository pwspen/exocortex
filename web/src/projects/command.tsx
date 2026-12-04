import "./command.css";
import { useState } from "preact/hooks";
import { workflowActions } from "../chat/chat";
import { Composer } from "../chat/composer";
import { newChatDraft, type StartChat } from "../chat/start";
import { newChatItems } from "../chat/tray";
import type { OpenChat, Project, Slot, WorkItem } from "../shared/api";
import { post } from "../shared/api";
import { chatName } from "../shared/chat";
import { fail } from "../shared/events";
import { chatsProject } from "../shared/navigation";
import { noteAction, sendTask, showStarted, taskNotePlaceholder } from "../tasks/tasks";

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
  chat?: OpenChat;
  // task takes the composer: what's typed is the note sent with its Approve or Start.
  task?: { item: WorkItem; reload: () => Promise<void>; onStarted: (chat: string) => void };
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
  const taskAction = task && noteAction(task.item);
  return (
    <div class="command">
      {task && taskAction ? (
        <Composer
          key={`task.${task.item.id}`}
          draft={`task.${task.item.id}`}
          placeholder={taskNotePlaceholder(task.item)}
          // The note is optional, so an empty Enter still approves or starts.
          picked={1}
          focus={focus}
          onSend={async (text, images) => {
            if (images.length)
              throw new Error("A task note can't carry images; attach them in a chat instead.");
            const next = await sendTask(task.item, taskAction, { note: text });
            await task.reload();
            showStarted(taskAction, next, task.onStarted);
          }}
        />
      ) : chat ? (
        <Composer
          key={chat.id}
          draft={`chat.${chat.id}`}
          placeholder={
            live
              ? "The agent is working"
              : picks.length > 0
                ? "Add a note (optional)"
                : chat.role === "guide"
                  ? "Discuss project priorities"
                  : `Reply to ${chatName(chat)}`
          }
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
