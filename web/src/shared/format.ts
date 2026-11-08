import type { AgentInfo, Meter, RunPodMeter, TokenCounts } from "./api";

export function ago(ms: number): string {
  const s = (Date.now() - ms) / 1000;
  if (s < 60) return "just now";
  if (s < 3600) return `${Math.floor(s / 60)}m ago`;
  if (s < 86400) return `${Math.floor(s / 3600)}h ago`;
  return `${Math.floor(s / 86400)}d ago`;
}

export function elapsed(ms: number): string {
  const s = (Date.now() - ms) / 1000;
  if (s < 60) return "under a minute";
  if (s < 3600) return `${Math.floor(s / 60)}m`;
  if (s < 86400) return `${Math.floor(s / 3600)}h`;
  return `${Math.floor(s / 86400)}d`;
}

// untilShort is a duration rounded to the nearest whole m, h or d, never mixed:
// 2h31m is 3h, 2h29m is 2h.
export function untilShort(ms: number): string {
  const m = Math.round(ms / 60_000);
  if (m < 60) return `${Math.max(m, 1)}m`;
  const h = Math.round(ms / 3_600_000);
  if (h < 24) return `${h}h`;
  return `${Math.round(ms / 86_400_000)}d`;
}

export const money = (n: number) => (n > 0 && n < 0.01 ? `$${n.toFixed(4)}` : `$${n.toFixed(2)}`);

// runpodBar is RunPod's column of the top bar: today's spending against the
// daily cap, what the pods burn, and the one thing most worth a look.
export function runpodBar(m: RunPodMeter): { spent: string; pods: string; warn: string } {
  const pods = m.pods === 0 ? "No pods" : `${m.pods} pod${m.pods === 1 ? "" : "s"} · ${money(m.burn)}/h`;
  let warn = "";
  if (m.error) warn = "Can't reach RunPod";
  else if (m.orphans > 0) warn = `${m.orphans} from ended chats`;
  else if (m.today >= m.cap) warn = "Over the daily cap";
  return { spent: `${money(m.today)} of ${money(m.cap)}`, pods, warn };
}

export function compact(n: number): string {
  if (n >= 1e6) return `${(n / 1e6).toFixed(1)}M`;
  if (n >= 1e3) return `${(n / 1e3).toFixed(1)}K`;
  return String(n);
}

// tokenSplit reads out the four token kinds, or "" when there are none.
// agentTokens is a line per agent that used tokens in the meter's period.
export function agentTokens(meter: Meter, agents: AgentInfo[]): string[] {
  return agents.flatMap((a) => {
    const split = tokenSplit(meter.tokens[a.id]);
    return split ? [`${a.name}: ${split}`] : [];
  });
}

export function tokenSplit(t?: TokenCounts): string {
  if (!t || t.input + t.output + t.cache_read + t.cache_write === 0) return "";
  const parts: [string, number][] = [
    ["in", t.input],
    ["out", t.output],
    ["cache read", t.cache_read],
    ["cache write", t.cache_write],
  ];
  return parts.map(([label, n]) => `${label} ${compact(n)}`).join(" · ");
}

const quotaNames: Record<string, string> = { five_hour: "5h", seven_day: "7d" };
export function quotaName(name: string): string {
  const minutes = /^(\d+)m$/.exec(name);
  if (minutes && Number(minutes[1]) > 0) {
    const n = Number(minutes[1]);
    if (n % 1440 === 0) return `${n / 1440}d`;
    if (n % 60 === 0) return `${n / 60}h`;
  }
  return quotaNames[name] ?? name.replaceAll("_", " ");
}
