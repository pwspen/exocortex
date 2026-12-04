import { useState } from "preact/hooks";
import type { StartChat } from "../chat/start";
import { newChatItems } from "../chat/tray";
import type { CommitDay, FrictionEvent, ProjectFriction } from "../shared/api";
import { fail } from "../shared/events";
import { ago } from "../shared/format";
import { ActivityPlot } from "./activity-plot";
import type { HistoryRange } from "./history-range";
import "./friction.css";

const kindLabel: Record<FrictionEvent["kind"], string> = {
  denied: "Denied",
  dismissed: "Dismissed",
  unmerged: "Closed unmerged",
};

// frictionReviewPrompt asks an agent to read the corrections as one set and
// find what they share, so the cause is fixed once rather than per instance.
export function frictionReviewPrompt(range: HistoryRange, events: FrictionEvent[]) {
  const lines = events.map((e) => {
    const when = new Date(e.time).toISOString().slice(0, 10);
    const chat = e.chat ? ` (chat ${e.chat}${e.title ? `: ${e.title}` : ""})` : "";
    return `- ${when} ${kindLabel[e.kind].toLowerCase()}${chat}: ${e.detail}`;
  });
  return (
    `Review the friction between me and the agents in this project from ${range.from} to ${range.to}: ` +
    "the tool calls I denied, the work requests I dismissed, and the chats I closed without landing their commits. " +
    "Read the chats listed with exo read_chat. Look for what the corrections have in common rather than treating them one by one: " +
    "a structural cause, a missing data model, a gap in the READMEs or checks, or drift between what I ask for and the goal stated in the project's README. " +
    "Report the common causes you find, then propose plans that fix each cause as a family, or propose changing the README's goal.\n\n" +
    `${lines.join("\n")}`
  );
}

export function FrictionPanel({
  slug,
  range,
  friction,
  commits,
  error,
  startChat,
}: {
  slug: string;
  range: HistoryRange;
  friction?: ProjectFriction;
  commits: CommitDay[];
  error?: string;
  startChat: StartChat;
}) {
  const [starting, setStarting] = useState(false);
  if (error) return <p class="notice bad">{error}</p>;
  const events = friction?.events ?? [];
  const review = async () => {
    setStarting(true);
    try {
      await startChat({
        project: slug,
        slot: "auto",
        text: frictionReviewPrompt(range, events),
        images: [],
        context: newChatItems,
      });
    } catch (e) {
      fail(e);
    } finally {
      setStarting(false);
    }
  };
  return (
    <div class="friction">
      <ActivityPlot
        mode="friction"
        range={range}
        friction={friction?.days ?? []}
        commits={commits}
        usage={[]}
      />
      <div class="row friction-head">
        <h3>Corrections in range</h3>
        <button type="button" class="btn sm" disabled={starting || !events.length} onClick={review}>
          {starting ? "Starting…" : "Review friction"}
        </button>
      </div>
      {events.length ? (
        <ul class="friction-events">
          {events.map((e) => (
            <li key={`${e.kind}:${e.chat}:${e.time}`}>
              <span class={`friction-kind ${e.kind}`}>{kindLabel[e.kind]}</span>
              <span class="friction-detail">{e.detail}</span>
              {e.chat && (
                <a href={`#/c/${e.chat}`} title={e.title}>
                  {e.title || "Open conversation"}
                </a>
              )}
              <small>{ago(e.time)}</small>
            </li>
          ))}
        </ul>
      ) : (
        <p class="sub">No corrections recorded in this range.</p>
      )}
    </div>
  );
}
