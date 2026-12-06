import "./pane.css";
import { Message, ProposalCard, runState, ToolReviewCard } from "./chat";
import { useChatSync } from "./sync";

// ChatPane is a chat as the project Overview shows it: the conversation, what
// it's doing now and what waits on the person, with no header or chat actions.
// The picked row names the chat; the command bar under the page replies. Its
// one link, Open, is the only way off the Overview.
export function ChatPane({
  id,
  picks,
  setPicks,
}: {
  id: string;
  picks: number[];
  setPicks: (p: number[]) => void;
}) {
  const { chat, msgs, shown, held, body, inner, toBottom, onScroll } = useChatSync(id);
  const live = chat?.status === "working" || chat?.status === "blocked";
  const asks = chat ? [...(chat.asks ?? []), ...(live ? [] : (chat.calls ?? []))] : [];
  const proposal = chat && !live ? chat.proposal : undefined;
  const failed = !!chat?.checks && !chat.checks.ok;
  const waiting = !!chat?.error || asks.length > 0 || !!proposal || failed;
  return (
    <section class={`chat-pane${waiting ? " asking" : ""}`} aria-label="Selected conversation">
      <div class="pane-talk">
        <a class="btn sm pane-open" href={`#/c/${id}`} title="Open the chat page">
          Open
        </a>
        <div class="pane-body" ref={body} onScroll={onScroll}>
          <div ref={inner}>
            {shown.map((m, i) => (
              <Message
                key={`${m.role}-${m.time}`}
                chatId={id}
                m={m}
                lead={m.role === "assistant" && !m.auto && shown[i - 1]?.role === "user"}
                fold
              />
            ))}
            {chat && !shown.length && <p class="hint">No messages yet.</p>}
          </div>
        </div>
        {held && (
          <button type="button" class="btn sm new-output" onClick={toBottom}>
            New output ↓
          </button>
        )}
        {chat && live && (
          <div class={`pane-doing ${chat.status}`} role="status">
            {runState(chat, msgs, Date.now()).doing}
          </div>
        )}
      </div>
      {chat && waiting && (
        <div class="pane-asks">
          {chat.error && <div class="notice bad">{chat.error}</div>}
          {failed && <div class="notice">Checks failed. Open the chat for details.</div>}
          {asks.map((a) => (
            <ToolReviewCard key={a.id} chat={id} call={a} />
          ))}
          {proposal && (
            <ProposalCard
              proposal={proposal}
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
    </section>
  );
}
