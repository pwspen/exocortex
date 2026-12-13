import { useEffect, useRef, useState } from "preact/hooks";
import type { Chat, Commit, ModelReview, Msg, Phase, Proposal, Tool, ToolReview } from "../shared/api";
import { api, closeChat, post, shelveChat, unlanded } from "../shared/api";
import { mergeState, statusText } from "../shared/chat";
import { Checks, CommitLine } from "../shared/components";
import { fail, showToast } from "../shared/events";
import { clock, compact, money, tokenSplit } from "../shared/format";
import { chatsProject } from "../shared/navigation";
import { runnerLabel } from "../shared/runners";
import { rosterSlots, SlotIcon, SlotMark } from "../shared/slots";
import { WorkReminders } from "../tasks/tasks";
import { Composer, cacheExpired } from "./composer";
import { Markdown } from "./markdown";
import { PreviewControls, previewStatus } from "./preview";
import { ProjectHandoff } from "./standalone";
import { newChatSource, type PendingChat } from "./start";
import { useChatSync } from "./sync";
import { dragPath } from "./tray";
import "./chat.css";

export function workflowActions(chat: Chat, picks: number[]) {
  if (chat.role === "guide") return [];
  if (chat.proposal?.plan)
    return [
      { label: "Do now", value: "now", disabled: !picks.length },
      { label: "Save for later", value: "later", disabled: !picks.length },
    ];
  // Propose plans is also the way back to ideating once a chat implements.
  return chat.proposal ? [] : [{ label: "Propose plans", value: "propose" }];
}

const safetyPercent = new Intl.NumberFormat(undefined, { style: "percent", maximumFractionDigits: 2 });

function SafetyMeter({ safety, threshold }: { safety: number; threshold: number }) {
  const marker = `clamp(0px, calc(${threshold * 100}% - 1px), calc(100% - 2px))`;
  const label = `Model safety ${safetyPercent.format(safety)} · threshold ${safetyPercent.format(threshold)}`;
  return (
    <span
      title={label}
      style={{
        display: "inline-block",
        position: "relative",
        width: "4em",
        verticalAlign: "middle",
        marginInlineEnd: "0.5em",
        lineHeight: 0,
      }}
    >
      <meter
        aria-label="Model safety"
        aria-valuetext={label}
        min={0}
        max={1}
        low={threshold}
        optimum={1}
        value={safety}
        style={{ width: "100%", height: "0.65em" }}
      />
      <span
        aria-hidden="true"
        style={{
          position: "absolute",
          left: marker,
          top: 0,
          bottom: 0,
          pointerEvents: "none",
          width: "2px",
          background: "var(--text)",
        }}
      />
    </span>
  );
}

const stageNames: Record<string, string> = { decision: "Decision model", second: "Second opinion" };

export function StageReview({ review }: { review: ModelReview }) {
  const { stage, safety, threshold, reason, outcome, summary } = review;
  return (
    <>
      <p class="hint">
        {stageNames[stage] ?? stage}
        {outcome === "allow" && " approved"}
        {safety !== undefined && (
          <>
            {" · "}
            <SafetyMeter safety={safety} threshold={threshold} />
            Safety {safetyPercent.format(safety)} · Needs {safetyPercent.format(threshold)}
          </>
        )}
        {reason && ` · ${reason}`}
      </p>
      {summary && <p class="hint">{summary}</p>}
    </>
  );
}

export function ToolReviewCard({ chat, call }: { chat: string; call: ToolReview }) {
  const decide = (decision: "allow" | "deny", remember = false) =>
    post(`/api/chats/${chat}/answer`, { call: call.id, decision, remember }).catch(fail);
  const { command, ...payload } = call.args ?? {};
  const other = Object.fromEntries(Object.entries(payload).filter(([, value]) => value != null));
  return (
    <div class="ask call">
      <b>Allow {call.title || call.tool}?</b>
      {(call.boundary || call.cwd) && (
        <div class="hint">{[call.boundary, call.cwd].filter(Boolean).join(" · ")}</div>
      )}
      {call.detail && (call.title ? <Markdown text={call.detail} /> : <p>{call.detail}</p>)}
      {!call.title && typeof command === "string" && <pre>{command}</pre>}
      {!call.title && Object.keys(other).length > 0 && <pre>{JSON.stringify(other, null, 2)}</pre>}
      {call.model_reviews?.map((review) => (
        <StageReview key={review.stage} review={review} />
      ))}
      {call.running ? (
        <div class="hint">Approved and running. The agent hears back when it finishes.</div>
      ) : call.decision ? (
        <div class="hint">{call.decision === "allow" ? "Approved" : "Denied"}</div>
      ) : (
        <div class="row">
          {!call.deny_only && (
            <button type="button" class="btn primary" onClick={() => decide("allow")}>
              {call.scope === "turn" ? "Allow for this turn" : "Allow once"}
            </button>
          )}
          {!call.deny_only && call.prefix && (
            <button
              type="button"
              class="btn"
              title={`Run commands starting with ${call.prefix} without asking again until this chat closes`}
              onClick={() => decide("allow", true)}
            >
              Allow <code>{call.prefix}</code> for this chat
            </button>
          )}
          <button type="button" class="btn danger" onClick={() => decide("deny")}>
            Deny
          </button>
        </div>
      )}
    </div>
  );
}

// ProposalCard shows the options a turn ended on. Picks are sent from the
// composer, along with anything typed there.
export function ProposalCard({
  proposal,
  picks,
  setPicks,
  reply,
}: {
  proposal: Proposal;
  picks: number[];
  setPicks: (p: number[]) => void;
  reply: (submit: boolean) => void;
}) {
  const toggle = (i: number) => {
    if (picks.includes(i)) setPicks(picks.filter((p) => p !== i));
    else setPicks(proposal.multi ? [...picks, i].sort((x, y) => x - y) : [i]);
  };
  return (
    <div class="ask proposal">
      <b>{proposal.question || (proposal.plan ? "Pick a plan" : "Pick an option")}</b>
      <div class="hint">
        {proposal.plan ? "Approve with Do now or Save for later below. Enter starts now. " : ""}
        {proposal.multi ? "Pick any number" : "Pick one"}, add a note below if you like, and send.
      </div>
      {proposal.options.map((o, i) => (
        <button
          key={o.value}
          type="button"
          class={`option ${picks.includes(i) ? "on" : ""}`}
          aria-pressed={picks.includes(i)}
          onClick={() => {
            toggle(i);
            reply(false);
          }}
          onKeyDown={(e) => {
            if (e.key !== "Enter" || e.shiftKey || e.isComposing) return;
            e.preventDefault();
            if (!e.repeat) reply(true);
          }}
        >
          <b>{o.label}</b>
          {o.description && <Markdown text={o.description} />}
        </button>
      ))}
    </div>
  );
}

// exoToolLabel names a call to exo's own tools in the transcript, which keeps
// their full JSON input.
function exoToolLabel(t: Tool): string | undefined {
  const m = /^(?:mcp__exo__|exo_)(propose|ask)$/.exec(t.name);
  if (!m) return undefined;
  try {
    const input = JSON.parse(t.input ?? "") as {
      question?: string;
      plans?: { title?: string }[];
      options?: { label?: string }[];
    };
    const list: { title?: string; label?: string }[] = input.plans ?? input.options ?? [];
    const names = list.map((o) => o.title ?? o.label);
    return `${m[1] === "propose" ? "Proposed" : "Asked"}: ${input.question ? `${input.question} ` : ""}${names.join(" · ")}`;
  } catch {
    return m[1];
  }
}

function took(ms: number): string {
  const s = ms / 1000;
  if (s < 10) return `${s.toFixed(1)}s`;
  if (s < 60) return `${Math.round(s)}s`;
  return `${Math.floor(s / 60)}m ${Math.round(s % 60)}s`;
}

function toolKind(t: Tool): string {
  if (t.error) return "err";
  if (/^(read|grep|glob|find|ls|list|webfetch|websearch)$/i.test(t.name)) return "read";
  if (/^(edit|write|multiedit|notebookedit|patch)$/i.test(t.name)) return "edit";
  if (/^bash$/i.test(t.name)) return "bash";
  return "other";
}

// Waterfall lays out a message's tool calls on one time axis, like a browser's
// network tab. It returns null for messages without timings.
function useWaterfall(tools: Tool[] | undefined) {
  const timed = tools?.filter((t) => t.start) ?? [];
  const running = timed.some((t) => !t.end);
  const [now, setNow] = useState(Date.now());
  useEffect(() => {
    if (!running) return;
    const tick = setInterval(() => setNow(Date.now()), 1000);
    return () => clearInterval(tick);
  }, [running]);
  if (timed.length === 0) return null;
  const from = Math.min(...timed.map((t) => t.start ?? 0));
  const to = Math.max(...timed.map((t) => t.end || (running ? now : (t.start ?? 0))));
  const span = Math.max(to - from, 1);
  return (t: Tool) => {
    if (!t.start) return null;
    const end = t.end || Math.max(now, t.start);
    const left = ((t.start - from) / span) * 100;
    const width = ((end - t.start) / span) * 100;
    const label = took(end - t.start);
    return (
      <span class="fall" title={`${t.name} ${t.input ?? ""} · +${took(t.start - from)} · took ${label}`}>
        <span class="took">{label}</span>
        <span class="track">
          <span
            class={`bar ${toolKind(t)}${t.end ? "" : " live"}`}
            style={{ left: `${left}%`, width: `${width}%` }}
          />
        </span>
      </span>
    );
  };
}

// runState is what the run bar shows: what the agent is doing, whether it's
// waiting on the person, and when the turn started (the last user message).
// Running tools come first, then what the agent reports the model producing.
export function runState(chat: Chat, msgs: Msg[], now: number) {
  const start = msgs.findLast((m) => m.role === "user")?.time ?? chat.since ?? now;
  const turn = msgs.slice(msgs.findLastIndex((m) => m.role === "user") + 1);
  const tools = turn
    .flatMap((m) => (m.role === "assistant" ? (m.tools ?? []) : []))
    .filter((t) => t.start && !t.end);
  const blocked = chat.status === "blocked";
  const details = blocked
    ? []
    : tools.map((t) => ({
        label: (t.description || `${t.name} ${t.input ?? ""}`).split("\n")[0]?.trim() ?? t.name,
        elapsed: clock(now - (t.start ?? now)),
      }));
  let doing = phaseLabel(chat.phase);
  if (blocked) doing = "Waiting on you";
  else if (tools.length > 1) doing = `Running ${tools.length} tools`;
  else if (tools[0]) doing = `Running ${shortTool(tools[0].name)}`;
  return { doing, details, blocked, start };
}

// shortTool drops an MCP tool's server prefix: mcp__exo__propose is propose.
function shortTool(name: string): string {
  return name.split("__").at(-1) || name;
}

function phaseLabel(phase?: Phase): string {
  switch (phase?.kind) {
    case "waiting":
      return "Waiting for the model";
    case "thinking":
      return "Thinking";
    case "writing":
      return "Writing reply";
    case "calling":
      return phase.tool ? `Preparing ${shortTool(phase.tool)} call` : "Preparing a tool call";
  }
  return "Working";
}

// RunBar sits above the reply box while a turn is live, with the turn's run time.
function RunBar({ chat, msgs }: { chat: Chat; msgs: Msg[] }) {
  const [now, setNow] = useState(Date.now());
  useEffect(() => {
    const tick = setInterval(() => setNow(Date.now()), 1000);
    return () => clearInterval(tick);
  }, []);
  const { doing, details, blocked, start } = runState(chat, msgs, now);
  return (
    <div class={`runbar ${blocked ? "blocked" : "working"}`} role="status" aria-live="polite">
      <div class="runtime">Running {clock(now - start)}</div>
      <div class="doing" title={doing}>
        {doing}
        {details.map((detail) => (
          <div class="tool-activity" title={detail.label}>
            {detail.label} · {detail.elapsed}
          </div>
        ))}
      </div>
    </div>
  );
}

// CommitList sits in the chat's side column, newest at the bottom, so commits
// stay readable however far the messages scroll.
function CommitList({
  commits,
  landed = 0,
  target,
}: {
  commits?: Commit[];
  landed?: number;
  target?: string;
}) {
  const rail = useRef<HTMLDivElement>(null);
  const count = commits?.length ?? 0;
  useEffect(() => {
    const el = rail.current;
    const selected = el?.querySelector('[aria-current="true"]');
    if (selected) selected.scrollIntoView({ block: "nearest" });
    else if (el) el.scrollTop = el.scrollHeight;
  }, [count, target]);
  if (!commits?.length) return null;
  return (
    <div class="commits" ref={rail}>
      {commits.map((c, i) => (
        <CommitLine key={c.sha} commit={c} landed={i < landed} targeted={c.sha === target} />
      ))}
    </div>
  );
}

// sentAt is when a message was sent: the time today, else the date and time.
export function sentAt(time: number, now: number): string {
  const d = new Date(time);
  const hm = d.toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" });
  if (d.toDateString() === new Date(now).toDateString()) return hm;
  return `${d.toLocaleDateString([], { month: "short", day: "numeric" })} ${hm}`;
}

// userWho labels a message from the person, noting when the codeword sent it
// or it was spoken.
export function userWho(m: Msg, now: number): string {
  return `You · ${sentAt(m.time, now)}${m.codeword ? " · via codeword" : ""}${m.voice ? " · by voice" : ""}`;
}

function UserMessage({ m, images }: { m: Msg; images: string[] }) {
  const title = m.voice
    ? "Spoken; the agent was told its reply will be read aloud"
    : m.codeword
      ? "The agent was told it may be dictated"
      : undefined;
  return (
    <div class="msg user" data-time={m.time}>
      <div class="who" title={title}>
        {userWho(m, Date.now())}
      </div>
      <div class="bubble">
        {m.picked && m.picked.length > 0 && <div class="attached">Picked: {m.picked.join(", ")}</div>}
        {m.text}
        {m.context && m.context.length > 0 && (
          <div class="attached">
            Attached:{" "}
            {m.context
              .map((c) => `${c.label ?? c.path ?? c.kind}${c.err ? ` (not attached: ${c.err})` : ""}`)
              .join(", ")}
          </div>
        )}
        {images.map((src) => (
          <img key={src} src={src} alt="Attachment" />
        ))}
      </div>
    </div>
  );
}

export function PendingChatView({
  pending,
  onRestore,
}: {
  pending?: PendingChat | { chatId: string };
  onRestore: () => boolean;
}) {
  const [conflict, setConflict] = useState(false);
  if (!pending || "chatId" in pending) {
    return (
      <div class="chat">
        <div class="chat-body">
          {pending ? (
            <div role="status">Opening chat…</div>
          ) : (
            <div class="notice">
              This startup is no longer available. <a href="#/">Go to home</a>
            </div>
          )}
        </div>
      </div>
    );
  }
  const { request, time, error } = pending;
  const source = newChatSource(request.project);
  return (
    <div class="chat">
      <div class="chat-grid">
        <div class="chat-side">
          <div class="chat-title">
            <div class="t">New chat</div>
          </div>
          <div class="chat-facts">
            <a href={source}>{request.project === chatsProject ? "Chats" : request.project}</a>
            <span>
              <SlotMark name={request.slot} named />
            </span>
          </div>
        </div>
        <div class="chat-main">
          <div class="chat-body">
            <div class="chat-inner">
              <UserMessage
                m={{ role: "user", text: request.text, time, context: request.context }}
                images={request.images.map((img) => `data:${img.mime};base64,${img.data}`)}
              />
            </div>
          </div>
        </div>
        <div class="chat-foot">
          <div class="chat-inner">
            {error === undefined ? (
              <div class="runbar" role="status">
                <div class="doing">Starting workspace…</div>
              </div>
            ) : (
              <>
                <div class="notice bad" role="alert">
                  Couldn’t start chat. {error}
                </div>
                {conflict ? (
                  <div class="notice">
                    The <a href={source}>original composer</a> has a draft. Clear or send it, then return here
                    to restore this message.
                  </div>
                ) : null}
                <button type="button" class="btn" onClick={() => setConflict(!onRestore())}>
                  Restore draft
                </button>
              </>
            )}
          </div>
        </div>
      </div>
    </div>
  );
}

// toolSummary folds a reply's tool calls into one line: how many, how long
// they spanned and how many failed.
export function toolSummary(tools: Tool[], now: number): string {
  const timed = tools.filter((t) => t.start);
  const from = Math.min(...timed.map((t) => t.start ?? 0));
  const to = Math.max(...timed.map((t) => t.end || now));
  const failed = tools.filter((t) => t.error).length;
  return [
    `${tools.length} tool${tools.length === 1 ? "" : "s"}`,
    timed.length ? took(Math.max(to - from, 0)) : "",
    failed ? `${failed} failed` : "",
  ]
    .filter(Boolean)
    .join(" · ");
}

const autoLabels: Record<string, string> = {
  checks: "exo sent the failed checks back to the agent",
  calls: "exo sent the command results to the agent",
  merge: "exo sent the merge failure back to the agent",
  commit: "exo reminded the agent to commit",
  quota: "exo handed the chat to another agent",
  dispatch: "exo started the agent on its task",
};

// autoLabel names a message exo sent itself; older ones carry no reason.
export function autoLabel(m: Msg): string {
  return autoLabels[m.why ?? ""] ?? "exo sent this to the agent";
}

// Message renders one message. Lead marks the agent's first message after the
// person's, which gets the "Agent" label that opens its reply. Fold puts the
// reply's tool calls behind one summary line.
export function Message({
  chatId,
  m,
  lead,
  fold,
}: {
  chatId: string;
  m: Msg;
  lead: boolean;
  fold?: boolean;
}) {
  const fall = useWaterfall(m.tools);
  if (m.auto) {
    return (
      <div class="msg" data-time={m.time}>
        <details class="tool">
          <summary>{autoLabel(m)}</summary>
          <pre>{m.text}</pre>
        </details>
      </div>
    );
  }
  if (m.role === "user") {
    return (
      <UserMessage m={m} images={m.images?.map((name) => `/api/chats/${chatId}/images/${name}`) ?? []} />
    );
  }
  const calls = m.tools?.map((t, i) => {
    const approval = t.model_reviews?.at(-1);
    return (
      <details key={i} class={`tool ${t.error ? "err" : ""}`}>
        <summary {...(/^(Read|Edit|Write|MultiEdit)$/.test(t.name) && t.input ? dragPath(t.input) : {})}>
          {fall?.(t)}
          {approval?.outcome === "allow" && approval.safety !== undefined && (
            <SafetyMeter safety={approval.safety} threshold={approval.threshold} />
          )}
          {exoToolLabel(t) ?? `${t.name} ${t.input ?? ""}`}
        </summary>
        {t.output && <pre>{t.output}</pre>}
      </details>
    );
  });
  return (
    <div class="msg" data-time={m.time}>
      {lead && <div class="who">Agent</div>}
      {fold && m.tools?.length ? (
        <details class="tool tools">
          <summary>{toolSummary(m.tools, Date.now())}</summary>
          {calls}
        </details>
      ) : (
        calls
      )}
      <Markdown text={m.text} chatId={chatId} />
    </div>
  );
}

function DiffView({ text }: { text: string }) {
  if (!text.trim()) return <div class="sub">No changes yet.</div>;
  const kind = (l: string) => {
    if (l.startsWith("+++") || l.startsWith("---") || l.startsWith("diff ") || l.startsWith("@@")) return "h";
    if (l.startsWith("+")) return "a";
    if (l.startsWith("-")) return "d";
    return "";
  };
  return (
    <pre class="diff">
      {text.split("\n").map((l, i) => {
        const file = l.startsWith("+++ b/") ? l.slice(6) : null;
        return (
          <div key={i} class={kind(l)} {...(file ? dragPath(file) : {})}>
            {l}
          </div>
        );
      })}
    </pre>
  );
}

// ChatSlot is the chat's model. Between turns the person can switch it; the
// same harness resumes its session, another re-reads the whole chat.
function ChatSlot({
  chat,
  editable,
  onPick,
}: {
  chat: Chat;
  editable: boolean;
  onPick: (slot: string) => void;
}) {
  const slots = rosterSlots();
  const slot = slots.find((s) => s.name === chat.slot);
  if (!editable || !slots.length) return <SlotMark name={chat.slot} named />;
  return (
    <span class="slot-mark chat-slot">
      <SlotIcon icon={slot?.icon ?? "circle"} color={slot?.color} label={chat.slot} />
      <select
        aria-label="Model"
        title="Switch this chat's model. Another harness re-reads the whole chat."
        value={chat.slot}
        onChange={(e) => onPick(e.currentTarget.value)}
      >
        {!slot && <option value={chat.slot}>{chat.slot || chat.model || "Removed model"}</option>}
        {slots.map((s) => (
          <option key={s.name} value={s.name}>
            {s.name}
          </option>
        ))}
      </select>
    </span>
  );
}

export function canMerge(chat: Chat) {
  return (
    chat.role !== "guide" &&
    (chat.commits?.length ?? 0) > (chat.landed ?? 0) &&
    chat.project !== chatsProject &&
    !["working", "blocked", "closed", "merged", "imported"].includes(chat.status)
  );
}

// mergeLabel names the Merge button: Merged once every commit has landed, and
// how many would land when it's more than one.
export function mergeLabel(pending?: number) {
  if (pending === 0) return "✓ Merged";
  return pending && pending > 1 ? `Merge ${pending} ⌥M` : "Merge ⌥M";
}

// closeLabel names the Close button after what closing does: landing the
// commits the chat hasn't merged yet, counted when there are several.
export function closeLabel(chat: Chat, key = " ⌥W") {
  if (!canMerge(chat)) return `Close${key}`;
  const n = unlanded(chat);
  return n > 1 ? `Merge ${n} & close${key}` : `Merge & close${key}`;
}

// chatReplyable keeps the composer on closed and merged chats too: replying
// reopens them. Only imported history is read-only.
export function chatReplyable(chat: Chat) {
  return chat.status !== "imported";
}

// at is a message's time to scroll to and mark, as search links to it.
let focusedChatPane = "";
export function chatShortcut(
  e: Pick<KeyboardEvent, "altKey" | "metaKey" | "ctrlKey" | "shiftKey" | "repeat" | "isComposing" | "code">,
) {
  if (!e.altKey || e.metaKey || e.ctrlKey || e.shiftKey || e.repeat || e.isComposing) return;
  return (
    { KeyM: "merge", KeyW: "close", KeyR: "reopen", KeyD: "diff", KeyQ: "quote" } as Record<string, string>
  )[e.code];
}

// quoteText appends the highlighted text to the draft as a markdown blockquote,
// or returns the draft unchanged when nothing is selected.
export function quoteText(selected: string, draft: string): string {
  const lines = selected.replace(/\r/g, "").trim();
  if (!lines) return draft;
  const head = draft.trimEnd();
  const quote = lines
    .split("\n")
    .map((l) => (l.trim() ? `> ${l.trimEnd()}` : ">"))
    .join("\n");
  return `${head ? `${head}\n\n` : ""}${quote}\n\n`;
}

// selectedIn returns the text highlighted inside el, or "" when the selection
// is empty or reaches outside it.
function selectedIn(el: HTMLElement | null): { text: string; range: Range } | null {
  const sel = getSelection();
  if (!el || !sel || sel.isCollapsed || sel.rangeCount === 0) return null;
  if (!el.contains(sel.anchorNode) || !el.contains(sel.focusNode)) return null;
  const text = sel.toString();
  return text.trim() ? { text, range: sel.getRangeAt(0) } : null;
}

// insertQuote puts the quote in the pane's composer the way typing would, so
// the draft is saved and the box grows, then focuses it with the caret at the end.
function insertQuote(pane: Element | null | undefined, text: string) {
  const box = pane?.querySelector<HTMLTextAreaElement>(".chat-foot textarea");
  if (!box) return;
  box.value = quoteText(text, box.value);
  box.dispatchEvent(new Event("input", { bubbles: true }));
  box.setSelectionRange(box.value.length, box.value.length);
  box.focus({ preventScroll: true });
}

export function ChatView({
  id,
  at,
  commit,
  onClose,
}: {
  id: string;
  at?: number;
  commit?: string;
  onClose?: () => void;
}) {
  const [tab, setTab] = useState<"chat" | "changes">("chat");
  const { chat, msgs, shown, held, load, body, inner, toBottom, onScroll } = useChatSync(id, {
    at,
    follow: tab === "chat",
  });
  const [diff, setDiff] = useState("");
  const [busy, setBusy] = useState("");
  const [picks, setPicks] = useState<number[]>([]);
  const proposalKey = JSON.stringify(chat?.proposal ?? null);
  useEffect(() => setPicks([]), [id, proposalKey]);
  useEffect(() => setTab("chat"), [id]);
  const showDiff = async () => {
    setTab("changes");
    const d = await api<{ diff: string }>(`/api/chats/${id}/diff`);
    setDiff(d.diff);
  };
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      const action = chatShortcut(e);
      const panes = [...document.querySelectorAll<HTMLElement>("[data-chat-pane]")];
      const target =
        document.activeElement?.closest("[data-chat-pane]") ??
        panes.find((p) => p.dataset.chatPane === focusedChatPane) ??
        panes[0];
      if (!action || target?.getAttribute("data-chat-pane") !== id || !chat || busy) return;
      const open = !["merged", "closed", "imported"].includes(chat.status);
      if (action === "quote") {
        const picked = selectedIn(body.current);
        if (picked) {
          e.preventDefault();
          insertQuote(target, picked.text);
        }
      } else if (action === "diff") {
        e.preventDefault();
        if (tab === "chat") void showDiff().catch(fail);
        else setTab("chat");
      } else if (
        (action === "close" && open) ||
        (action === "merge" && canMerge(chat)) ||
        (action === "reopen" && ["closed", "merged"].includes(chat.status))
      ) {
        e.preventDefault();
        void act(action);
      }
    };
    addEventListener("keydown", onKey);
    return () => removeEventListener("keydown", onKey);
  });
  // A Quote button floats above text highlighted in the messages and goes away
  // when the highlight does. It sits inside the scrolling column, so scrolling
  // carries it along without re-measuring. A highlight starting at the top of
  // the column has no room above it, so the button drops below instead.
  const [quoteAt, setQuoteAt] = useState<{ x: number; y: number; below: boolean } | null>(null);
  useEffect(() => {
    const track = () => {
      const picked = tab === "chat" ? selectedIn(body.current) : null;
      const host = inner.current?.getBoundingClientRect();
      if (!picked || !host) return setQuoteAt(null);
      const r = picked.range.getBoundingClientRect();
      const below = r.top - host.top < 36;
      setQuoteAt({ x: r.left + r.width / 2 - host.left, y: (below ? r.bottom : r.top) - host.top, below });
    };
    document.addEventListener("selectionchange", track);
    return () => document.removeEventListener("selectionchange", track);
  }, [tab, body, inner]);
  if (!chat) return null;
  const live = chat.status === "working" || chat.status === "blocked";
  const open = !["merged", "closed", "imported"].includes(chat.status);
  const replyable = chatReplyable(chat);
  const merge = mergeState(chat);
  const proposal = tab === "chat" && open && !live ? chat.proposal : undefined;
  const act = async (name: string) => {
    setBusy(name);
    try {
      if (name === "close") await closeChat(id, true);
      else if (name === "shelve") await shelveChat(id);
      else await post(`/api/chats/${id}/${name}`);
      await load();
    } catch (e) {
      fail(e);
    } finally {
      setBusy("");
    }
  };
  const notices = tab === "chat" && (
    <>
      {chat.notice && <div class="notice">{chat.notice}</div>}
      {chat.recovery && <div class="notice">{chat.recovery}</div>}
      {chat.stray && (
        <div class="notice">
          Files changed while ideating. Approve a concrete plan to keep them, or ask the agent to undo them.
        </div>
      )}
      {chat.checks && !chat.checks.ok && (
        <div class="notice">
          <Checks result={{ ...chat.checks, steps: chat.checks.steps.filter((s) => !s.ok) }} />
        </div>
      )}
      {chat.checks?.warnings?.map((w) => (
        <div key={w} class="notice">
          {w}
        </div>
      ))}
    </>
  );
  return (
    <div
      class="chat"
      data-chat-pane={id}
      onFocusCapture={() => {
        focusedChatPane = id;
      }}
      onPointerDown={() => {
        focusedChatPane = id;
      }}
    >
      <div class="chat-grid">
        <div class="chat-side">
          <div class="row chat-title">
            <div class="t">{chat.title}</div>
            {onClose && (
              <button type="button" class="btn" title="Close this pane" onClick={onClose}>
                ×
              </button>
            )}
          </div>
          <div class="chat-facts">
            <button
              type="button"
              class="chat-id"
              title={`Copy chat ID: ${chat.id}`}
              aria-label={`Copy chat ID: ${chat.id}`}
              onClick={() =>
                void navigator.clipboard
                  .writeText(chat.id)
                  .then(() => showToast("Chat ID copied"))
                  .catch(fail)
              }
            >
              #{chat.id.split("-").at(-1)}
            </button>
            <a href={`#/p/${chat.project}`}>{chat.project === chatsProject ? "Chats" : chat.project}</a>
            <span>
              <ChatSlot
                chat={chat}
                editable={open && !live && !busy}
                onPick={(slot) => void post(`/api/chats/${id}/slot`, { slot }).then(load).catch(fail)}
              />
            </span>
            <span class="chat-runner" title="Where this chat runs. See Settings → Machines.">
              {runnerLabel(chat.sandbox)}
            </span>
            <span>{statusText(chat)}</span>
            {previewStatus(chat.preview, id).text && (
              <span title={previewStatus(chat.preview, id).title}>
                {previewStatus(chat.preview, id).text}
              </span>
            )}
            {chat.approval && (
              <span title={chat.approval.scope}>
                {chat.approval.revoked
                  ? "Approval retired"
                  : chat.approval.completed
                    ? "Approved work completed"
                    : "Plan approved"}
              </span>
            )}
            {chat.tokens ? <span title={tokenSplit(chat.counts)}>{compact(chat.tokens)} tokens</span> : null}
            {(chat.cost > 0 || chat.cost_unknown) && (
              <span>
                {chat.cost_unknown ? "Unknown cost" : money(chat.cost)}
                {chat.billing === "subscription" ? " API equivalent" : ""}
              </span>
            )}
          </div>
          <div class="chat-actions" role="toolbar" aria-label="Chat actions">
            <PreviewControls chat={chat} open={open} />
            <a
              class="btn"
              href={`/api/chats/${id}/export?format=markdown`}
              download
              title="Export conversation text without attachments or tool output"
            >
              Export Markdown
            </a>
            <a
              class="btn"
              href={`/api/chats/${id}/export?format=jsonl`}
              download
              title="Export conversation text without attachments or tool output"
            >
              Export JSONL
            </a>
            <button
              type="button"
              class="btn"
              onClick={() => (tab === "chat" ? void showDiff().catch(fail) : setTab("chat"))}
            >
              {tab === "chat" ? "Changes ⌥D" : "Chat ⌥D"}
            </button>
            {(chat.status === "closed" || chat.status === "merged") && (
              <button type="button" class="btn primary" disabled={!!busy} onClick={() => act("reopen")}>
                {busy === "reopen" ? "Reopening" : "Reopen ⌥R"}
              </button>
            )}
            {open && (
              <>
                {chat.role !== "guide" && (
                  <button
                    type="button"
                    class={`btn ${merge?.pending === 0 ? "merged" : ""}`}
                    disabled={!canMerge(chat) || !!busy}
                    title="Land the commits now and keep working here"
                    onClick={() => act("merge")}
                  >
                    {busy === "merge" ? "Merging" : mergeLabel(merge?.pending)}
                  </button>
                )}
                {unlanded(chat) > 0 && (
                  <button
                    type="button"
                    class="btn"
                    disabled={!!busy}
                    title="Close without merging. The commits stay on the chat's branch for Reopen."
                    onClick={() => act("shelve")}
                  >
                    {busy === "shelve" ? "Shelving" : "Shelve"}
                  </button>
                )}
                <button
                  type="button"
                  class={`btn${canMerge(chat) ? " primary" : ""}`}
                  disabled={!!busy}
                  onClick={() => act("close")}
                >
                  {busy === "close" ? (canMerge(chat) ? "Merging" : "Closing") : closeLabel(chat)}
                </button>
              </>
            )}
          </div>
          {chat.project === chatsProject && <ProjectHandoff key={id} chat={chat} />}
          {notices}
          {chat.parent && <a href={`#/c/${chat.parent}`}>Source conversation</a>}
          <WorkReminders sourceChat={chat.id} />
          <CommitList commits={chat.commits} landed={chat.landed} target={commit} />
        </div>
        <div class={`chat-main${proposal ? " proposing" : ""}`}>
          <div class="chat-body" ref={body} onScroll={onScroll}>
            <div class="chat-inner" ref={inner}>
              {tab === "changes" ? (
                <DiffView text={diff} />
              ) : (
                shown.map((m, i) => (
                  <Message
                    key={`${m.role}-${m.time}`}
                    chatId={id}
                    m={m}
                    lead={m.role === "assistant" && !m.auto && shown[i - 1]?.role === "user"}
                  />
                ))
              )}
              {quoteAt && replyable && (
                <button
                  type="button"
                  class={`btn quote-selection${quoteAt.below ? " below" : ""}`}
                  style={{ left: `${quoteAt.x}px`, top: `${quoteAt.y}px` }}
                  title="Quote in reply (Option+Q)"
                  onMouseDown={(e) => e.preventDefault()}
                  onClick={(e) => {
                    const picked = selectedIn(body.current);
                    if (picked) insertQuote(e.currentTarget.closest("[data-chat-pane]"), picked.text);
                    setQuoteAt(null);
                  }}
                >
                  Quote
                </button>
              )}
            </div>
          </div>
          {tab === "chat" && held && (
            <button type="button" class="btn new-output" onClick={toBottom}>
              New output ↓
            </button>
          )}
          {proposal && (
            <div class="plans">
              <ProposalCard
                proposal={proposal}
                picks={picks}
                setPicks={setPicks}
                reply={(submit) => {
                  const box = body.current
                    ?.closest(".chat")
                    ?.querySelector<HTMLTextAreaElement>(".chat-foot textarea");
                  box?.focus({ preventScroll: true });
                  if (submit)
                    box?.dispatchEvent(
                      new KeyboardEvent("keydown", { key: "Enter", bubbles: true, cancelable: true }),
                    );
                }}
              />
            </div>
          )}
        </div>
        {tab === "chat" && (
          <div class="chat-foot">
            <div class="chat-inner">
              {chat.error && <div class="notice bad">{chat.error}</div>}
              {chat.asks?.map((a) => (
                <ToolReviewCard key={a.id} chat={id} call={a} />
              ))}
              {open && !live && chat.calls?.map((c) => <ToolReviewCard key={c.id} chat={id} call={c} />)}
              {open && !live && cacheExpired(chat) && (
                <div class="notice">
                  This chat's prompt cache has expired. A reply sends its {compact(chat.context ?? 0)} tokens
                  of history again at the full cache-write price. If you don't need that history, a new chat
                  is cheaper.
                </div>
              )}
              {open && live && <RunBar chat={chat} msgs={msgs} />}
              {replyable && (
                <Composer
                  key={id}
                  draft={`chat.${id}`}
                  placeholder={
                    live ? "The agent is working" : picks.length > 0 ? "Add a note (optional)" : "Reply"
                  }
                  status={live ? chat.status : undefined}
                  onStop={() => void act("stop")}
                  effortControl={{
                    query: new URLSearchParams({ chat: id }).toString(),
                    value: chat.effort ?? "",
                    onChange: async (effort) => {
                      await post(`/api/chats/${id}/effort`, { effort });
                      await load();
                    },
                  }}
                  tray={{ project: chat.project, chat: id, defaults: [] }}
                  picked={chat.proposal ? picks.length : 0}
                  actions={workflowActions(chat, picks)}
                  onSend={async (text, images, context, action, codeword) => {
                    toBottom();
                    await post(`/api/chats/${id}/send`, {
                      text,
                      images,
                      context,
                      action,
                      codeword,
                      picks: chat.proposal ? picks : [],
                    });
                    setPicks([]);
                  }}
                />
              )}
            </div>
          </div>
        )}
      </div>
    </div>
  );
}
