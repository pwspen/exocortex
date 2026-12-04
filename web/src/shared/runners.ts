import type { RunnerSummary } from "./api";

// Where chats run, as the app state last reported it, so chat chips and
// pickers can label a runner without each fetching the catalog.
let runners: RunnerSummary[] = [];
let host = "";

export function setRunners(next: RunnerSummary[], hostName: string) {
  runners = next;
  host = hostName;
}

export function runnerList(): RunnerSummary[] {
  return runners;
}

// runnerLabel names where a chat runs: the machine for host chats, or the
// runner's short label, for one the state doesn't list the id itself.
export function runnerLabel(id: string | undefined): string {
  const key = id || "host";
  if (key === "host") return host ? `on ${host}` : "here";
  const r = runners.find((x) => x.id === key);
  return r ? `in a ${r.short}` : key;
}
