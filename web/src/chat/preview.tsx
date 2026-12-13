import type { Chat, Preview } from "../shared/api";
import { post } from "../shared/api";
import { fail } from "../shared/events";

// shortId is how the header names a chat: the last part of its ID.
const shortId = (id = "") => id.split("-").at(-1) ?? "";

// previewStatus is the one-line state of a chat's preview server for the
// header facts, and the detail its tooltip carries. chat is whose header it is,
// so the project's address can say whether it shows this chat.
export function previewStatus(pv: Preview | undefined, chat = ""): { text: string; title: string } {
  if (!pv) return { text: "", title: "" };
  if (pv.up) {
    const extra = Object.entries(pv.ports ?? {}).map(([name, url]) => `\n${name}: ${url}`);
    const target = pv.shows === chat ? "this chat" : `chat #${shortId(pv.shows)}`;
    const shows = pv.address ? `\nThe project's address ${pv.address} shows ${target}` : "";
    return {
      text: "Preview up",
      title: (pv.warn ?? "Reachable from every device on your tailnet") + extra.join("") + shows,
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
// The project's address is a link while it shows this chat, else a button
// that points it here.
export function PreviewControls({ chat, open }: { chat: Chat; open: boolean }) {
  const pv = chat.preview;
  const act = (action: "start" | "restart" | "stop" | "show") =>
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
      {pv?.up &&
        pv.address &&
        (pv.shows === chat.id ? (
          <a
            class="btn"
            href={pv.address}
            target="_blank"
            rel="noopener noreferrer"
            title="The project's fixed address, which shows this chat's preview now; bookmark it"
          >
            Project address
          </a>
        ) : (
          <button
            type="button"
            class="btn"
            title={`Point the project's address ${pv.address} at this chat's preview; it shows chat #${shortId(pv.shows)} now`}
            onClick={() => act("show")}
          >
            Show at project address
          </button>
        ))}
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
