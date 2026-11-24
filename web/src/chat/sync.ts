import { useCallback, useEffect, useLayoutEffect, useRef, useState } from "preact/hooks";
import type { Chat, ChatEvent, Msg, Phase } from "../shared/api";
import { api, post } from "../shared/api";
import { chatListeners, fail, reconnectListeners } from "../shared/events";

// ChatSync is a chat as of event seq: what the page shows and later events apply to.
export interface ChatSync {
  chat: Chat;
  msgs: Msg[];
  seq: number;
}

// phaseOf is an event's phase as a chat holds it: none when it has no kind.
export function phaseOf(p: NonNullable<ChatEvent["phase"]>): Phase | undefined {
  return p.kind ? (p as Phase) : undefined;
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
  // The chat itself never carries its phase, so a new copy keeps the old one.
  const phase = ev.phase ? phaseOf(ev.phase) : cur.chat.phase;
  let chat = ev.chat ?? cur.chat;
  if (chat.phase !== phase) chat = { ...chat, phase };
  return { chat, msgs: same ? cur.msgs : msgs, seq: ev.seq };
}

// Where each chat was scrolled to, so switching back lands in the same place.
// A chat that isn't here was at the bottom.
const scrolls = new Map<string, number>();

// atBottom is whether a scroller sits at its end, so new output should follow.
export function atBottom(el: { scrollHeight: number; scrollTop: number; clientHeight: number }): boolean {
  return el.scrollHeight - el.scrollTop - el.clientHeight < 8;
}

// heldOnUpdate is what the pane keeps showing when an update arrives: nothing
// held while it follows the bottom, otherwise the messages already on screen,
// so scrolled-up text never moves or re-renders under the reader.
export function heldOnUpdate(pinned: boolean, held: Msg[] | null, shown: Msg[]): Msg[] | null {
  return pinned ? null : (held ?? shown);
}

// useChatSync keeps a chat and its messages live from chat events, and its
// message scroller following new output while it sits at the bottom. Follow is
// false while the scroller shows something else, such as the diff. At is a
// message's time to scroll to and mark, as search links to it.
export function useChatSync(id: string, { at, follow = true }: { at?: number; follow?: boolean } = {}) {
  const [chat, setChat] = useState<Chat | null>(null);
  const [msgs, setMsgs] = useState<Msg[]>([]);
  const [held, setHeld] = useState<Msg[] | null>(null);
  const body = useRef<HTMLDivElement>(null);
  const inner = useRef<HTMLDivElement>(null);
  const restored = useRef(false);
  const pinned = useRef(true);
  const shown = held ?? msgs;
  const shownRef = useRef(shown);
  shownRef.current = shown;
  const following = useRef(false);
  following.current = follow;
  // synced is the chat as of its last event. While a fetch is out, events
  // queue for it, and one more fetch is owed if something asked meanwhile.
  const synced = useRef<ChatSync | null>(null);
  const queued = useRef<ChatEvent[] | null>(null);
  const owed = useRef(false);
  const shownId = useRef(id);
  shownId.current = id;
  const load = useCallback(async () => {
    if (queued.current) {
      owed.current = true;
      return;
    }
    queued.current = [];
    try {
      for (;;) {
        owed.current = false;
        const d = await api<{ chat: Chat; messages: Msg[]; seq: number; phase?: Phase }>(`/api/chats/${id}`);
        if (shownId.current !== id) return;
        let s: ChatSync | null = { chat: { ...d.chat, phase: d.phase }, msgs: d.messages, seq: d.seq };
        for (const ev of queued.current?.splice(0) ?? []) s = s && applyChatEvent(s, ev);
        if (s && !owed.current) {
          synced.current = s;
          setChat(s.chat);
          setMsgs(s.msgs);
          return;
        }
      }
    } finally {
      if (shownId.current === id) queued.current = null;
    }
  }, [id]);
  useEffect(() => {
    setChat(null);
    setHeld(null);
    restored.current = false;
    synced.current = queued.current = null;
    load().catch(fail);
    void post(`/api/chats/${id}/seen`);
  }, [id, load]);
  useEffect(() => {
    const listen = (event: ChatEvent) => {
      if (event.id !== id) return;
      if (queued.current) {
        queued.current.push(event);
        return;
      }
      const cur = synced.current;
      if (!cur) return;
      const next = applyChatEvent(cur, event);
      if (!next) {
        load().catch(fail);
        return;
      }
      if (next === cur) return;
      synced.current = next;
      if (next.msgs !== cur.msgs) {
        setHeld((h) => heldOnUpdate(pinned.current, h, shownRef.current));
        setMsgs(next.msgs);
      }
      setChat(next.chat);
      if (event.chat?.unseen && document.visibilityState === "visible") void post(`/api/chats/${id}/seen`);
    };
    const reconnected = () => void load().catch(fail);
    chatListeners.add(listen);
    reconnectListeners.add(reconnected);
    return () => {
      chatListeners.delete(listen);
      reconnectListeners.delete(reconnected);
    };
  }, [id, load]);
  // Following the bottom happens before paint, so new output never shows a
  // frame at the old position, and only while the person is at the bottom.
  useLayoutEffect(() => {
    const el = body.current;
    if (!el) return;
    if (!restored.current) {
      restored.current = true;
      const found = at ? inner.current?.querySelector<HTMLElement>(`[data-time="${at}"]`) : null;
      if (found) {
        found.classList.add("found");
        found.scrollIntoView({ block: "center" });
        pinned.current = atBottom(el);
        return;
      }
      const kept = scrolls.get(id);
      pinned.current = kept === undefined;
      el.scrollTop = kept ?? el.scrollHeight;
    } else if (pinned.current && following.current) {
      el.scrollTop = el.scrollHeight;
    }
  }, [id, at, shown, chat?.asks?.length]);
  // Images loading and the footer growing change sizes without a render.
  const ready = !!chat;
  useEffect(() => {
    const el = body.current;
    if (!el || !inner.current) return;
    const stick = new ResizeObserver(() => {
      if (pinned.current && following.current) el.scrollTop = el.scrollHeight;
    });
    stick.observe(el);
    stick.observe(inner.current);
    return () => stick.disconnect();
  }, [ready]);
  const toBottom = () => {
    pinned.current = true;
    setHeld(null);
  };
  const onScroll = () => {
    const el = body.current;
    if (!el || !following.current) return;
    pinned.current = atBottom(el);
    if (pinned.current) {
      scrolls.delete(id);
      if (held) setHeld(null);
    } else scrolls.set(id, el.scrollTop);
  };
  return { chat, msgs, shown, held, load, body, inner, toBottom, onScroll };
}
