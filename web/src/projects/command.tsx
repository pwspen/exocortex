import "./command.css";
import { useEffect, useState } from "preact/hooks";
import { canMerge, ProposalCard, ToolReviewCard, workflowActions } from "../chat/chat";
import { Composer } from "../chat/composer";
import { Markdown } from "../chat/markdown";
import { newChatDraft, type StartChat } from "../chat/start";
import { newChatItems } from "../chat/tray";
import type { Chat, Msg, OpenChat, Project, Slot } from "../shared/api";
import { api, closeChat, post } from "../shared/api";
import { chatChip, chatName, mergeState } from "../shared/chat";
import { fail } from "../shared/events";
import { elapsed } from "../shared/format";
import { chatsProject } from "../shared/navigation";

// lastReply is the agent's latest message, once a turn has ended.
export function lastReply(msgs: Msg[]): Msg | undefined {
  return msgs.findLast((m) => m.role === "assistant" && m.text.trim());
}

// useLastReply fetches the chat when it's picked and again when its status
// changes, which is when a reply finishes.
function useLastReply(id: string, status: string, since?: number) {
  const [reply, setReply] = useState<Msg | undefined>();
  useEffect(() => {
    let active = true;
    api<{ chat: Chat; messages: Msg[] }>(`/api/chats/${id}`)
      .then((d) => active && setReply(lastReply(d.messages)))
      .catch(fail);
    return () => {
      active = false;
    };
  }, [id, status, since]);
  return reply;
}

function ChatStrip({
  chat,
  picks,
  setPicks,
}: {
  chat: OpenChat;
  picks: number[];
  setPicks: (p: number[]) => void;
}) {
  const [busy, setBusy] = useState("");
  const reply = useLastReply(chat.id, chat.status, chat.since);
  useEffect(() => {
    if (chat.unseen && document.visibilityState === "visible") void post(`/api/chats/${chat.id}/seen`);
  }, [chat.id, chat.unseen]);
  const chip = chatChip(chat);
  const merge = mergeState(chat);
  const live = chat.status === "working" || chat.status === "blocked";
  const act = async (name: string) => {
    setBusy(name);
    try {
      if (name === "close") await closeChat(chat.id);
      else await post(`/api/chats/${chat.id}/${name}`);
    } catch (e) {
      fail(e);
    } finally {
      setBusy("");
    }
  };
  const asks = [...(chat.asks ?? []), ...(live ? [] : (chat.calls ?? []))];
  const ask = asks.length > 0 || (!live && !!chat.proposal) || !!chat.error;
  return (
    <div class="strip">
      <div class="strip-head">
        <span class={`state ${chip.tone}`}>{chip.label}</span>
        <span class="seat">{chat.seat}</span>
        <b class="t" title={chat.title}>
          {chatName(chat)}
        </b>
        <span class="meta">
          {[chat.slot, chat.since ? `for ${elapsed(chat.since)}` : ""].filter(Boolean).join(" · ")}
        </span>
        {merge && <span class={`state sm ${merge.tone}`}>{merge.label}</span>}
        <span class="spacer" />
        {live && (
          <button type="button" class="btn sm" disabled={!!busy} onClick={() => void act("stop")}>
            Stop
          </button>
        )}
        {chat.project !== chatsProject && chat.role !== "guide" && (
          <button
            type="button"
            class="btn sm"
            disabled={!canMerge(chat) || !!busy}
            onClick={() => void act("merge")}
          >
            {busy === "merge" ? "Merging" : "Merge"}
          </button>
        )}
        <button type="button" class="btn sm" disabled={!!busy} onClick={() => void act("close")}>
          Close
        </button>
        <a class="btn sm" href={`#/c/${chat.id}`}>
          Open chat
        </a>
      </div>
      <div class={`strip-body${ask ? " asking" : ""}`}>
        {ask && (
          <div class="strip-ask">
            {chat.error && <div class="notice bad">{chat.error}</div>}
            {asks.map((a) => (
              <ToolReviewCard key={a.id} chat={chat.id} call={a} />
            ))}
            {!live && chat.proposal && (
              <ProposalCard
                proposal={chat.proposal}
                picks={picks}
                setPicks={setPicks}
                reply={(submit) => {
                  const box = document.querySelector<HTMLTextAreaElement>(".command textarea");
                  box?.focus({ preventScroll: true });
                  if (submit)
                    box?.dispatchEvent(
                      new KeyboardEvent("keydown", { key: "Enter", bubbles: true, cancelable: true }),
                    );
                }}
              />
            )}
          </div>
        )}
        <div class="strip-reply">
          {live && chat.activity && <code class="activity">{chat.activity}</code>}
          {reply ? <Markdown text={reply.text} chatId={chat.id} /> : <p class="hint">No reply yet.</p>}
        </div>
      </div>
    </div>
  );
}

// CommandBar is the bottom of Overview: what the picked chat last said and
// asks, and the one box that writes to it or starts a chat.
export function CommandBar({
  project,
  roster,
  chat,
  focus,
  startChat,
}: {
  project: Project;
  roster: Slot[];
  chat?: OpenChat;
  focus?: unknown;
  startChat: StartChat;
}) {
  const [picks, setPicks] = useState<number[]>([]);
  const [slot, setSlot] = useState("auto");
  const [effortChoice, setEffortChoice] = useState({ target: "", value: "" });
  const proposalKey = JSON.stringify(chat?.proposal ?? null);
  useEffect(() => setPicks([]), [chat?.id, proposalKey]);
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
  return (
    <div class="command">
      {chat && <ChatStrip key={chat.id} chat={chat} picks={picks} setPicks={setPicks} />}
      {chat ? (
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
          onSend={async (text, images, context, action) => {
            await post(`/api/chats/${chat.id}/send`, {
              text,
              images,
              context,
              action,
              picks: chat.proposal ? picks : [],
            });
            setPicks([]);
          }}
        />
      ) : (
        <Composer
          key={newChatDraft(project.slug)}
          draft={newChatDraft(project.slug)}
          roster={roster}
          slot={current}
          onSlot={setSlot}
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
          onSend={(text, images, context) =>
            startChat({ project: project.slug, slot: current, effort, text, images, context })
          }
        />
      )}
    </div>
  );
}
