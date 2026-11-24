import { useLayoutEffect, useRef, useState } from "preact/hooks";
import type { Attachment, Chat, ContextItem } from "../shared/api";
import { post } from "../shared/api";
import { chatsProject } from "../shared/navigation";
import { restoreDraft } from "./composer";

interface NewChatRequest {
  project: string;
  slot: string;
  effort?: string;
  text: string;
  images: Attachment[];
  context: ContextItem[];
  codeword?: boolean;
}

export type StartChat = (request: NewChatRequest) => Promise<void>;
export type PendingChat = { request: NewChatRequest; time: number; error?: string };

export const newChatDraft = (project: string) =>
  project === chatsProject ? "standalone" : `project.${project}`;

export const newChatSource = (project: string) =>
  project === chatsProject ? "#/chats/new" : `#/p/${project}/new`;

// Keep requests above the source composers so they survive route changes.
// A completed request needs only its chat ID if the user comes back later.
export function useChatStart(id: string | undefined) {
  const [starts, setStarts] = useState(() => new Map<string, PendingChat | { chatId: string }>());
  const next = useRef(0);
  const pending = id ? starts.get(id) : undefined;
  const hash = `#/starting/${id}`;
  useLayoutEffect(() => {
    if (pending && "chatId" in pending && location.hash === hash) location.replace(`#/c/${pending.chatId}`);
  }, [hash, pending]);

  const start: StartChat = async (request) => {
    const time = Date.now();
    const key = `${time}-${++next.current}`;
    setStarts((current) => new Map(current).set(key, { request, time }));
    location.hash = `#/starting/${key}`;
    try {
      const chat = await post<Chat>("/api/chats", request);
      setStarts((current) => new Map(current).set(key, { chatId: chat.id }));
    } catch (e) {
      const error = e instanceof Error ? e.message : String(e);
      setStarts((current) => new Map(current).set(key, { request, time, error }));
    }
  };

  const restore = () => {
    if (!id || !pending || "chatId" in pending || pending.error === undefined) return false;
    const { request } = pending;
    if (!restoreDraft(newChatDraft(request.project), request)) return false;
    location.replace(newChatSource(request.project));
    setStarts((current) => {
      const updated = new Map(current);
      updated.delete(id);
      return updated;
    });
    return true;
  };
  return { start, pending, restore };
}
