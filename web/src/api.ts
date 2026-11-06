export interface Slot {
  name: string;
  agent: string;
  model: string;
}
export interface ModelInfo {
  roster: Slot[];
  subagent_model?: string;
  claude: string[];
  opencode: string[];
  opencode_error?: string;
}
export interface AllowlistInfo {
  bash: string[];
  defaults: string[];
}
export interface Project {
  slug: string;
  name: string;
  repo: string;
  path: string;
  base: string;
  open: number;
  working: number;
  attention: number;
  top: number;
  site?: string;
  grace?: boolean;
  auto_restart?: boolean;
}
export interface CheckStep {
  lang: string;
  step: string;
  ok: boolean;
  output?: string;
}
export interface CheckResult {
  ok: boolean;
  time: number;
  steps: CheckStep[];
  warnings?: string[];
}
export interface Option {
  label: string;
  value: string;
  description?: string;
}
// Proposal is the options a turn ended on, from exo's propose or ask tool.
// Picking a plan starts implementing it.
export interface Proposal {
  plan?: boolean;
  question?: string;
  multi?: boolean;
  options: Option[];
}
// Ask is a tool approval the agent is blocked on.
export interface Ask {
  id: string;
  kind: "permission";
  tool?: string;
  detail?: string;
}
export interface Chat {
  id: string;
  title: string;
  short?: string;
  project: string;
  slot: string;
  agent: string;
  model: string;
  status: string;
  // Empty/unset keeps the agent's defaults; otherwise a supported effort level.
  effort?: string;
  unseen: boolean;
  error?: string;
  checks?: CheckResult;
  cost: number;
  billing?: string;
  tokens?: number;
  // Prompt size after the last turn, and when that turn ended. Claude chats only.
  context?: number;
  context_at?: number;
  created: number;
  updated: number;
  since?: number;
  asks?: Ask[];
  proposal?: Proposal;
  // Set when the approval classifier is off: every shell command runs unasked.
  auto_approve?: boolean;
  // Unset while ideating. Task means implement mode ends once the picked task
  // commits; stray, that an ideating turn changed files anyway.
  mode?: "implement";
  task?: boolean;
  stray?: boolean;
  // What the branch committed, oldest first.
  commits?: Commit[];
}
export interface Commit {
  sha: string;
  title: string;
  adds: number;
  dels: number;
  time: number;
}
export interface Tool {
  name: string;
  input?: string;
  output?: string;
  error?: boolean;
  // start and end are when the tool ran, in ms.
  start?: number;
  end?: number;
}
export interface Msg {
  role: "user" | "assistant";
  text: string;
  time: number;
  model?: string;
  auto?: boolean;
  images?: string[];
  tools?: Tool[];
  context?: ContextItem[];
  // The options the person picked from the agent's proposal.
  picked?: string[];
}
// OpenChat is an open chat in the sidebar and overview. Rank is its attention
// rank: 0 needs an answer, 1 broke, 2 checks failed, 3 finished unseen, -1 none.
export interface OpenChat extends Chat {
  rank: number;
  reason?: string;
  activity?: string;
}
export interface QuotaWindow {
  name: string;
  used: number;
  resets: number;
}
export interface Meter {
  spent: number;
  limit: number;
  period: string;
  quota: QuotaWindow[];
  tokens: Record<string, TokenCounts>;
}
export interface TokenCounts {
  input: number;
  output: number;
  cache_read: number;
  cache_write: number;
}
export interface UsageRow {
  key: string;
  label?: string;
  billed: number;
  equivalent: number;
  tokens: number;
  cached: number;
  turns: number;
}
export interface UsageReport {
  period: string;
  total: UsageRow;
  buckets: UsageRow[];
  projects: UsageRow[];
  models: UsageRow[];
  chats: UsageRow[];
}
export interface AppState {
  projects: Project[];
  chats: OpenChat[];
  roster: Slot[];
  meter: Meter;
  boot: number;
  restart: RestartStatus;
}
export interface SessionInfo {
  id: string;
  title: string;
  messages: number;
  time: number;
  branch?: string;
  images: number;
  redactions: number;
  imported: boolean;
}
export interface RestartInfo {
  backend: boolean;
}
export interface RestartStatus {
  running: boolean;
  pending: boolean;
  waiting: number;
  failed: boolean;
  log?: string;
  ui: number;
}
export interface LOCPoint {
  commit: string;
  time: number;
  total: number;
  by_lang: Record<string, number>;
}
export interface Lane {
  chat?: string;
  name: string;
  status: string;
  from: number;
  // to is the series index the lane landed at, or -1 while it is still open.
  to: number;
  commits?: number[];
  count: number;
  start: number;
  end?: number;
}
export interface ProjectDetail {
  project: Project;
  chats: Chat[];
  loc: LOCPoint[];
  lanes: Lane[];
  checks?: CheckResult;
  site?: string;
  branches: string[];
  loc_error?: string;
  restart?: RestartInfo;
}
export interface GithubRepo {
  nameWithOwner: string;
  isPrivate: boolean;
}
export interface ImportReport {
  path: string;
  repo: string;
  name: string;
  cloned: boolean;
  added: boolean;
  base: string;
  branches: string[];
  languages: Record<string, number>;
  monorepo: boolean;
  folders: string[];
  missing_tools: string[];
  other_hook: boolean;
  not_installed: boolean;
  checks: CheckResult;
}
export interface Attachment {
  mime: string;
  data: string;
}
// ContextItem is something attached from the context tray: "map" is the file
// map, "file" a repo-relative path. The server fills in label, tokens and err.
export interface ContextItem {
  kind: "map" | "file";
  path?: string;
  label?: string;
  tokens?: number;
  err?: string;
}
export interface ChatEvent {
  chat: Chat;
  last?: Msg;
}

export async function api<T>(path: string, method = "GET", body?: unknown): Promise<T> {
  const init: RequestInit = { method };
  if (body !== undefined) {
    init.headers = { "content-type": "application/json" };
    init.body = JSON.stringify(body);
  }
  const res = await fetch(path, init);
  const data = (await res.json()) as T & { error?: string };
  if (!res.ok) {
    throw new Error(data.error ?? `${res.status} ${path}`);
  }
  return data;
}

export const post = <T = unknown>(path: string, body: unknown = {}) => api<T>(path, "POST", body);

// closeChat closes a chat, asking first only when it has commits or edits to lose.
// It returns false when the person backs out.
export async function closeChat(id: string): Promise<boolean> {
  const changed = await api<{ diff: string }>(`/api/chats/${id}/diff`).then(
    (d) => d.diff.trim() !== "",
    () => true,
  );
  if (changed && !confirm("Close this chat? Its branch stays, but the worktree is removed.")) return false;
  await post(`/api/chats/${id}/close`);
  return true;
}

export function readImage(file: File): Promise<Attachment> {
  return new Promise((resolve, reject) => {
    const reader = new FileReader();
    reader.onload = () => {
      const url = String(reader.result);
      resolve({ mime: file.type, data: url.slice(url.indexOf(",") + 1) });
    };
    reader.onerror = () => reject(reader.error);
    reader.readAsDataURL(file);
  });
}
