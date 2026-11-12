import type { Chat, CheckResult } from "./api";
import { chatName, statusText } from "./chat";
import { ago } from "./format";
import { splitClick } from "./navigation";

export function Gauge({ used }: { used: number }) {
  const level = used >= 1 ? "bad" : used >= 0.8 ? "warn" : "";
  return (
    <span class={`gauge ${level}`}>
      <i style={{ width: `${Math.min(used, 1) * 100}%` }} />
    </span>
  );
}

export function ChatRow({ chat, dot, reason }: { chat: Chat; dot: string; reason?: string }) {
  return (
    <a class="item" href={`#/c/${chat.id}`} title={chat.title} onClick={splitClick(chat.id)}>
      <span class={`dot ${dot}`} />
      <span class="main">
        <div class="t">{chatName(chat)}</div>
        <div class="s">{[reason ?? statusText(chat), ago(chat.updated)].join(" · ")}</div>
      </span>
    </a>
  );
}

export function editWidth(count: number): number {
  return count > 0 ? Math.max(2, 64 * Math.sqrt(Math.min(count, 1000) / 1000)) : 0;
}

export function EditBars({ adds, dels }: { adds: number; dels: number }) {
  const label = `${adds} additions, ${dels} deletions`;
  return (
    <span class="edit-bars" role="img" aria-label={label} data-tooltip={label}>
      {[adds, dels].map((count, i) => (
        <span key={i} class="edit-track" aria-hidden="true">
          <span class={i === 0 ? "edit-add" : "edit-del"} style={{ width: `${editWidth(count)}px` }} />
          {count > 1000 && <small>1k+</small>}
        </span>
      ))}
    </span>
  );
}

export function Checks({ result }: { result: CheckResult }) {
  return (
    <div>
      {result.steps.map((s) => (
        <div key={`${s.lang}-${s.step}`} class={`check ${s.ok ? "" : "bad"}`} style={{ display: "block" }}>
          <b>
            {s.skipped ? "–" : s.ok ? "✓" : "✕"} {[s.lang, s.step].filter(Boolean).join(" ")}
            {s.skipped && " (skipped)"}
          </b>
          {s.output && <pre>{s.output}</pre>}
        </div>
      ))}
    </div>
  );
}
