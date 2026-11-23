import "./command.css";
import { useEffect, useState } from "preact/hooks";
import { canMerge, ProposalCard, ToolReviewCard, workflowActions } from "../chat/chat";
import { Composer } from "../chat/composer";
import { Markdown } from "../chat/markdown";
import { newChatDraft } from "../chat/start";
import type { AppState, Chat, Msg, OpenChat } from "../shared/api";
import { api, closeChat, post } from "../shared/api";
import { chatChip, chatName, mergeState } from "../shared/chat";
import { fail } from "../shared/events";
import { elapsed } from "../shared/format";
import { activeProjects, chatsProject } from "../shared/navigation";

// Target is what the command bar talks to: an open chat, or a new chat in a
// project when no chat is picked.
export type Target = { chat: string; project: string } | { project: string };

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
  project,
  picks,
  setPicks,
}: {
  chat: OpenChat;
  project: string;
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
          {[project, chat.slot, chat.since ? `for ${elapsed(chat.since)}` : ""].filter(Boolean).join(" · ")}
        </span>
        {merge && <span class={`state sm ${merge.tone}`}>{merge.label}</span>}
        <span class="spacer" />
        {live && (
          <button type="button" class="btn sm" disabled={!!busy} onClick={() => void act("stop")}>
            Stop
          </button>
        )}
        {chat.project !== chatsProject && (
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
  state,
  target,
  chat,
  names,
  pick,
  focus,
}: {
  state: AppState;
  target: Target;
  chat?: OpenChat;
  names: Map<string, string>;
  pick: (t: Target) => void;
  focus: number;
}) {
  const [picks, setPicks] = useState<number[]>([]);
  const [slot, setSlot] = useState("auto");
  const proposalKey = JSON.stringify(chat?.proposal ?? null);
  useEffect(() => setPicks([]), [chat?.id, proposalKey]);
  const project = target.project;
  const roster = state.roster ?? [];
  const current = slot === "auto" || roster.some((s) => s.name === slot) ? slot : (roster[0]?.name ?? "");
  const live = chat && (chat.status === "working" || chat.status === "blocked");
  const projects = [{ slug: chatsProject, name: "Chats" }, ...activeProjects(state)];
  return (
    <div class="command">
      {chat ? (
        <ChatStrip
          chat={chat}
          project={names.get(chat.project) ?? chat.project}
          picks={picks}
          setPicks={setPicks}
        />
      ) : (
        <div class="strip">
          <div class="strip-head">
            <span class="state outline">New chat</span>
            <label class="meta">
              in{" "}
              <select value={project} onChange={(e) => pick({ project: e.currentTarget.value })}>
                {projects.map((p) => (
                  <option key={p.slug} value={p.slug}>
                    {p.name}
                  </option>
                ))}
              </select>
            </label>
          </div>
          <div class="strip-body">
            <p class="hint">
              Pick a tile to talk to its chat, or write here to start one in {names.get(project) ?? project}.
            </p>
          </div>
        </div>
      )}
      {chat ? (
        <Composer
          key={chat.id}
          draft={`chat.${chat.id}`}
          placeholder={
            live
              ? "The agent is working"
              : picks.length > 0
                ? "Add a note (optional)"
                : `Reply to ${chatName(chat)}`
          }
          status={live ? chat.status : undefined}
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
          key={`new.${project}`}
          draft={newChatDraft(project)}
          roster={roster}
          slot={current}
          onSlot={setSlot}
          placeholder={`Start a chat in ${names.get(project) ?? project}`}
          focus={focus}
          onSend={async (text, images, context) => {
            const c = await post<Chat>("/api/chats", { project, slot: current, text, images, context });
            pick({ chat: c.id, project });
          }}
        />
      )}
    </div>
  );
}
