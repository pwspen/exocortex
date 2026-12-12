// Opening a chat's preview server in a tab when it comes up is a device
// preference: a laptop wants it, a phone doesn't. It is kept in localStorage.

import type { PreviewEvent } from "./api";
import { showToast } from "./events";

const key = "exo.preview";

export function previewAutoOpen(): boolean {
  return localStorage.getItem(key) === "open";
}

export function setPreviewAutoOpen(on: boolean) {
  if (on) localStorage.setItem(key, "open");
  else localStorage.removeItem(key);
}

export function previewEvent(event: object): event is PreviewEvent {
  return "preview" in event && Object.keys(event).length === 1;
}

// previewCameUp opens a tab for the preview when this device wants one. A tab
// per chat, named so a restarted preview reuses it. Browsers may block a tab
// opened outside a click; the header's link is the fallback.
export function previewCameUp(
  ev: PreviewEvent,
  open = (url: string, name: string) => window.open(url, name),
) {
  if (!previewAutoOpen()) return;
  if (!open(ev.preview.url, `exo-preview-${ev.preview.chat}`)) {
    showToast("A preview is up; this browser blocked the tab. Open it from the chat header.");
  }
}
