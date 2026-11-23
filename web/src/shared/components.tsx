import type { Chat, CheckResult, Commit } from "./api";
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

// CommitLine is one commit in a chat's list: a tick once it's on the base, a
// hollow ring while it isn't.
export function CommitLine({ commit: c, landed }: { commit: Commit; landed: boolean }) {
  const state = landed ? "merged" : "not merged";
  return (
    <div class={`commit${landed ? " landed" : ""}`} title={`${c.sha.slice(0, 7)} ${c.title} · ${state}`}>
      <span class="merge-mark" role="img" aria-label={state}>
        {landed ? "✓" : "○"}
      </span>
      <EditBars adds={c.adds} dels={c.dels} /> <span class="ct">{c.title}</span>
    </div>
  );
}

// commitBlocks mirrors the commit size limit setting: one block per power of ten.
let commitBlocks = 4;
export function setCommitBlocks(blocks: number) {
  if (blocks > 0) commitBlocks = blocks;
}

// editFills is how full each block is for a count of lines: +100 fills two,
// +500 about 2.7. A single line still shows a sliver.
export function editFills(count: number, blocks: number): number[] {
  const level = count > 0 ? Math.max(Math.log10(count), 0.15) : 0;
  return Array.from({ length: blocks }, (_, i) => Math.min(Math.max(level - i, 0), 1));
}

export function EditBars({
  adds,
  dels,
  blocks = commitBlocks,
}: {
  adds: number;
  dels: number;
  blocks?: number;
}) {
  const limit = 10 ** blocks;
  const over = adds > limit || dels > limit;
  const label = `${adds} additions, ${dels} deletions${over ? `, over the ${limit.toLocaleString()} line limit` : ""}`;
  return (
    <span class="edit-bars" role="img" aria-label={label} data-tooltip={label}>
      {[adds, dels].map((count, i) => (
        <span
          key={i}
          class={`edit-track ${i === 0 ? "edit-add" : "edit-del"}${count > limit ? " over" : ""}`}
          aria-hidden="true"
        >
          {editFills(count, blocks).map((fill, j) => (
            <span key={j} class="edit-block">
              <i style={{ width: `${fill * 100}%` }} />
            </span>
          ))}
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
