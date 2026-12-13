import type { Chat, Preview } from "../shared/api";
import { post } from "../shared/api";
import { fail } from "../shared/events";

// previewStatus is the one-line state of a chat's preview server for the
// header facts, and the detail its tooltip carries.
export function previewStatus(pv: Preview | undefined): { text: string; title: string } {
  if (!pv) return { text: "", title: "" };
  if (pv.up) {
    const extra = Object.entries(pv.ports ?? {}).map(([name, url]) => `\n${name}: ${url}`);
    return {
      text: "Preview up",
      title: (pv.warn ?? "Reachable from every device on your tailnet") + extra.join(""),
    };
  }
  if (pv.running)
    return { text: "Preview starting…", title: "Waiting for the preview command to answer on its port" };
  if (pv.error) {
    const [first = ""] = pv.error.split("\n");
    return {
      text: first.replace(/\.$/, "") === "Stopped" ? "Preview stopped" : `Preview: ${first}`,
      title: pv.error,
    };
  }
  return { text: "", title: "" };
}

// PreviewControls starts, restarts or stops the chat's preview server and
// links to it. The link opens a new tab, since the server is its own origin.
export function PreviewControls({ chat, open }: { chat: Chat; open: boolean }) {
  const pv = chat.preview;
  const act = (action: "start" | "restart" | "stop") =>
    void post(`/api/chats/${chat.id}/preview`, { action }).catch(fail);
  return (
    <>
      {pv?.up && pv.url && (
        <a
          class="btn"
          href={pv.url}
          target="_blank"
          rel="noopener noreferrer"
          title={pv.warn ?? "Open the chat's preview server in a new tab"}
        >
          Open preview
        </a>
      )}
      {open && (
        <button
          type="button"
          class="btn"
          title="Run the preview command from exo.json in this chat's sandbox and publish it on your tailnet"
          onClick={() => act(pv?.running ? "restart" : "start")}
        >
          {pv?.running ? "Restart preview" : "Start preview"}
        </button>
      )}
      {open && pv?.running && (
        <button type="button" class="btn" title="End the preview command" onClick={() => act("stop")}>
          Stop preview
        </button>
      )}
    </>
  );
}
