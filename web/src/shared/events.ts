import type { ChatEvent } from "./api";

let toastTo: (msg: string) => void = () => {};
export const showToast = (msg: string) => toastTo(msg);
export const onToast = (f: (msg: string) => void) => {
  toastTo = f;
};
export const fail = (e: unknown) => showToast(e instanceof Error ? e.message : String(e));

// Each open chat pane listens for its own events. One shared state value would
// drop updates when several chats report before a render.
export const chatListeners = new Set<(e: ChatEvent) => void>();
// Reconnecting may have missed events, so open panes refetch.
export const workListeners = new Set<() => void>();
export const reconnectListeners = new Set<() => void>();

export function taskOnlyEvent(event: object): boolean {
  return "tasks" in event && Object.keys(event).length === 1;
}
