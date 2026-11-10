import type { Chat, ChatEvent, Msg } from "../shared/api";

// ChatSync is a chat as of event seq: what the page shows and later events apply to.
export interface ChatSync {
  chat: Chat;
  msgs: Msg[];
  seq: number;
}

// applyChatEvent returns the chat after ev: cur itself for an event already
// applied, or null when one was missed or doesn't fit, so the chat refetches.
export function applyChatEvent(cur: ChatSync, ev: ChatEvent): ChatSync | null {
  if (ev.seq <= cur.seq) return cur;
  if (ev.seq !== cur.seq + 1) return null;
  const msgs = cur.msgs.slice(0, ev.count);
  for (const change of ev.msgs ?? []) {
    if (change.index > msgs.length) return null;
    if (change.msg) {
      msgs[change.index] = change.msg;
      continue;
    }
    const m = msgs[change.index];
    if (!m) return null;
    let tools = m.tools;
    if (change.tools) {
      tools = [...(m.tools ?? [])];
      for (const { at, ...tool } of change.tools) {
        if (at > tools.length) return null;
        tools[at] = tool;
      }
    }
    msgs[change.index] = { ...m, text: m.text + (change.append ?? ""), tools };
  }
  if (msgs.length !== ev.count) return null;
  const same = !ev.msgs && msgs.length === cur.msgs.length;
  return { chat: ev.chat ?? cur.chat, msgs: same ? cur.msgs : msgs, seq: ev.seq };
}
