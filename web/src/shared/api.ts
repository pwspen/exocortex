export interface Slot {
  name: string;
  agent: string;
  model: string;
  // icon is one of slotIcons and color one of slotColors, each different for each slot.
  icon?: string;
  color?: string;
}
// AgentInfo is one agent exo can run. Models and error only come with /api/models.
export interface AgentInfo {
  id: string;
  name: string;
  hint: string;
  help: string;
  // settings means the agent has fields of its own, at /api/settings/agent-<id>.
  settings: boolean;
  models?: string[];
  error?: string;
}
export interface ModelInfo {
  roster: Slot[];
  agents: AgentInfo[];
  roles?: ModelRoles;
}
export interface ModelRoles {
  guide?: string[];
  worker?: string[];
}
export interface Toolchain {
  id: string;
  name: string;
  extensions: string[];
  commands: Partial<Record<ToolchainPhase, string[]>> | null;
  // tools are the mise tool names that declare this language in a project's mise.toml.
  tools?: string[];
}
// Checks are required of every language; fixes are optional and run before them after a turn.
export type ToolchainPhase =
  | "format_check"
  | "format_write"
  | "lint"
  | "lint_fix"
  | "types"
  | "types_fallback"
  | "tests";
// MCPServer is a server exo gives chats besides its own. See internal/app/mcp_servers.md.
export interface MCPServer {
  name: string;
  command?: string[];
  url?: string;
  host?: boolean;
  // device is the tailnet name of an idle exo that runs it, from its own MCP clients.
  device?: string;
  projects?: string[];
  allowed?: string[];
}
// ServerProbe is what a server said about itself when exo asked. See internal/app/mcp_probe.go.
export interface ServerProbe {
  name?: string;
  version?: string;
  tools: { name: string; title?: string; description?: string; read_only?: boolean }[];
  skipped?: string;
}
// ImportedServer is a server another client on this machine has set up.
export interface ImportedServer extends MCPServer {
  source: string;
  dropped?: string[];
}
export interface Project {
  queue_target?: number;
  check_policy?: CheckPolicy;
  toolchains?: Toolchain[];
  language_choices?: Record<string, boolean>;
  archived?: boolean;
  slug: string;
  name: string;
  repo: string;
  path: string;
  base: string;
  working: number;
  top: number;
  auto_restart?: boolean;
  // runner is where this project's new chats run; unset follows the default runner.
  runner?: string;
  // merge_turns lands every turn that ends clean with new commits; otherwise
  // work lands when its chat closes. auto_close then closes a chat once a
  // turn's merge lands everything.
  merge_turns?: boolean;
  auto_close?: boolean;
  sync?: boolean;
  prompts?: Record<string, string>;
  // goal is a private goal for a repo whose README can't carry one.
  goal?: string;
}
// Goal is what a project is for: read from its README (file says which), from
// the private setting, or nothing when neither states one.
export interface Goal {
  text: string;
  source: "readme" | "private" | "";
  file?: string;
}
export interface SyncState {
  synced?: number;
  ahead: number;
  behind: number;
  error?: string;
  // Public repos push only through the Push button.
  public?: boolean;
}
export interface CheckPolicy {
  disabled?: string[];
  readme_max_lines?: number;
}
export interface CheckStep {
  lang: string;
  step: string;
  ok: boolean;
  output?: string;
  skipped?: boolean;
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
// ModelReview is one review stage's assessment. A request lists the stages it
// went through; only the last can allow it.
export interface ModelReview {
  stage: string;
  safety?: number;
  threshold: number;
  outcome: "allow" | "deferred" | "unavailable";
  reason?: string;
  summary?: string;
}
export interface ToolReview {
  model_reviews?: ModelReview[];
  // prefix is what Allow for this chat would allow, for a shell command.
  prefix?: string;
  id: string;
  kind: string;
  tool: string;
  server?: string;
  args?: Record<string, unknown>;
  detail?: string;
  cwd?: string;
  boundary?: string;
  scope?: "turn";
  deny_only?: boolean;
  title?: string;
  decision?: "allow" | "deny";
  running?: boolean;
}
export interface WorkItem {
  id: string;
  project: string;
  title: string;
  abstract: string;
  source_chat: string;
  discussion_chat?: string;
  images_chat?: string;
  images?: string[];
  chat?: string;
  state: string;
  // Lane and status are derived by the server; see web/src/tasks/work.md.
  lane?: "decide" | "ready" | "starting" | "in_flight" | "stalled" | "stale" | "closed";
  origin?: "human" | "chat" | "sync" | "guide";
  status?: string;
  can_retry?: boolean;
  created: number;
  updated: number;
  note?: string;
  // source is "guide" and by its chat when the project guide approved; the
  // person's approvals have no by.
  approval?: { id: string; source?: string; by?: string; scope: string; at: number };
  // slot pins the roster slot the work starts on; unset uses the Worker role.
  slot?: string;
}
// Phase is what the model is producing while a chat works. Calling is writing
// a call to tool; waiting is a request out with nothing back yet.
export interface Phase {
  kind: "waiting" | "thinking" | "writing" | "calling";
  tool?: string;
}
export interface Chat {
  // phase comes from chat events and the chat's fetch, never with the chat itself.
  phase?: Phase;
  approval?: { id: string; source: string; scope: string; at: number; completed?: number; revoked?: number };
  parent?: string;
  queue_task?: string;
  role?: "guide" | "worker";
  id: string;
  title: string;
  short?: string;
  project: string;
  // seat is the chat's fixed place on its project's Overview, from 1.
  seat?: number;
  slot: string;
  agent: string;
  model: string;
  // sandbox is the runner the chat runs on; unset means Home's machine.
  sandbox?: string;
  // port is where Home publishes the chat's preview server; preview its state.
  port?: number;
  preview?: Preview;
  status: string;
  // Empty/unset keeps the agent's defaults; otherwise a supported effort level.
  effort?: string;
  unseen: boolean;
  error?: string;
  limited?: boolean;
  checks?: CheckResult;
  cost: number;
  cost_unknown?: boolean;
  recovery?: string;
  notice?: string;
  billing?: string;
  tokens?: number;
  counts?: TokenCounts;
  // Prompt size after the last turn, and when that turn ended. Claude chats only.
  context?: number;
  context_at?: number;
  created: number;
  updated: number;
  since?: number;
  active_ms?: number;
  asks?: ToolReview[];
  proposal?: Proposal;
  calls?: ToolReview[];
  // Unset while ideating. Task means implement mode ends once the picked task
  // commits; stray, that an ideating turn changed files anyway.
  mode?: "implement";
  task?: boolean;
  stray?: boolean;
  // What the branch committed, oldest first; the first landed are on the base.
  commits?: Commit[];
  landed?: number;
}
export interface Commit {
  chat?: string;
  body?: string;
  sha: string;
  title: string;
  adds: number;
  dels: number;
  time: number;
  landed_at?: number;
}
export interface Tool {
  model_reviews?: ModelReview[];
  description?: string;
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
  // Why exo sent an auto message, like "checks" or "calls".
  why?: string;
  images?: string[];
  tools?: Tool[];
  context?: ContextItem[];
  // The options the person picked from the agent's proposal.
  picked?: string[];
  // Set when the send codeword sent it, so the agent read it as maybe dictated.
  codeword?: boolean;
  // Set when it was spoken through the voice route, so the reply is read aloud.
  voice?: boolean;
}
// OpenChat is an open chat in the sidebar and overview. Rank is its attention
// rank: 0 needs an answer, 1 broke, 2 checks failed, 3 finished unseen, -1 none.
export interface OpenChat extends Chat {
  rank: number;
  reason?: string;
}
export interface QuotaWindow {
  agent?: string;
  name: string;
  used: number;
  resets: number;
}
export interface Meter {
  resets?: number;
  unknown_cost?: number;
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
  unknown_billed?: number;
  unknown_equivalent?: number;
  tokens: number;
  input: number;
  output: number;
  cache_read: number;
  cache_write: number;
  turns: number;
}
export interface UsageReport {
  period: string;
  total: UsageRow;
  buckets: UsageRow[];
  projects: UsageRow[];
  models: UsageRow[];
  chats: UsageRow[];
  flows: UsageRow[];
}
// RunPodMeter tracks estimated SkyPilot spending and the hourly rate of active rentals.
export interface RunPodMeter {
  spent: number;
  cap: number;
  burn: number;
  pods: number;
  orphans: number;
  error?: string;
}
export interface RentedPod {
  id: string;
  chat?: string;
  gpu: string;
  count: number;
  rate: number;
  status?: string;
  ends: number;
  alias: string;
  chat_title?: string;
  chat_open: boolean;
}
export type Policy = "allow" | "prompt" | "approve" | "hidden";
export interface ToolView {
  name: string;
  description: string;
  default: Policy;
  policy: Policy;
  policies: Policy[];
  on: boolean;
}
// Field describes one flat setting. See fields/ in the Go code.
export interface Field {
  key: string;
  label: string;
  help?: string;
  kind: "number" | "decimal" | "text" | "multiline" | "bool";
  min: number;
  max?: number;
  placeholder?: string;
  suggest?: string[];
}
export interface SettingsView {
  help?: string;
  fields: Field[];
  values: Record<string, unknown>;
}
// The Context settings page: every case an agent is briefed in, with the form
// that saves the editable segments at the chosen level.
export interface BriefingSegment {
  key: string;
  label: string;
  help?: string;
  where: "system" | "turn" | "hook" | "tool" | "model" | "outside";
  lock?: string;
  global?: boolean;
  editable: boolean;
  text: string;
  placeholder?: string;
  tokens: number;
}
export interface BriefingCase {
  id: string;
  label: string;
  help: string;
  segments: BriefingSegment[];
}
export interface BriefingView {
  project?: string;
  fields: Field[];
  values: Record<string, unknown>;
  cases: BriefingCase[];
  projects: { slug: string; name: string }[];
}
// RemoteView is the public host a phone reaches exo at, empty when off. The
// sign-in link itself only leaves the server as the QR image.
export interface RemoteView {
  host: string;
  // voice_token opens only the voice routes, for a Siri Shortcut to hold.
  voice_token: string;
}
// What runs where; see docs/machines.md. Home is this exo, runners are where
// chats execute, devices are where the person is, rentals are what chats use.
export interface HomeView {
  hostname: string;
  os: string;
  arch: string;
  listen: string;
  public_host?: string;
  service?: string;
  home: string;
  pages: number;
  serve_warn?: string;
}
// A machine on the tailnet; role is home or idle when exo answered there.
export interface PeerView {
  name: string;
  host: string;
  os: string;
  online: boolean;
  role?: string;
  can_move?: boolean;
  // Why an idle peer can't become Home, when it can't.
  note?: string;
}
export interface RunnerView {
  id: string;
  name: string;
  short: string;
  detail: string;
  default: boolean;
  ready: boolean;
  status: string;
  chats: number;
  projects?: string[];
}
export interface RunnerSummary {
  id: string;
  short: string;
}
export interface MachinesView {
  home: HomeView;
  runners: RunnerView[];
  devices: { name: string; roles: string[] }[];
  peers: PeerView[] | null;
  rentals: RentedPod[];
  token_set: boolean;
  tools: ToolView[];
}

export interface RunPodSettings {
  key_hint?: string;
  pods: RentedPod[];
  tools: ToolView[];
}
// A flow is one of exo's model calls that isn't an agent turn: decisions or
// small tasks. Its providers run on this machine or in the cloud. See flows.go.
export type Tier = "local" | "cloud";
export interface FlowProvider {
  id: string;
  name: string;
  tier?: Tier;
  protocol: string;
  agent?: string;
  url?: string;
  model?: string;
  managed?: string;
  secret?: string;
  per_mtok_in?: number;
  per_mtok_out?: number;
  key_hint?: string;
}
export interface FlowInfo {
  error?: string;
  id: string;
  title: string;
  use: string;
  providers: FlowProvider[];
}
export interface LocalDecisionStatus {
  supported: boolean;
  presets: { id: string; label: string }[];
  busy: boolean;
  preset?: string;
  message?: string;
  error?: string;
}
export interface Verdict {
  choice: string;
  model?: string;
  review?: string;
  probabilities: Record<string, number>;
}
export interface FlowRun {
  output: string;
  verdict?: Verdict;
  ms: number;
  cost: number;
  billing: string;
}
export interface AppState {
  projects: Project[];
  chats: OpenChat[];
  roster: Slot[];
  agents: AgentInfo[];
  runners: RunnerSummary[];
  // host is Home's machine name, which labels chats running on it.
  host: string;
  meter: Meter;
  runpod?: RunPodMeter;
  boot: number;
  restart: RestartStatus;
  // commit_magnitude is the commit size limit in powers of ten, one bar block each.
  commit_magnitude: number;
  // Powers of ten that running tiles' token and changed line blocks span, from and to.
  token_blocks?: [number, number];
  line_blocks?: [number, number];
}
export interface RestartInfo {
  backend: boolean;
}
// Service is one of a project's long-lived tasks, run on Home from the merged
// checkout as a systemd user unit. See docs/services.md.
export interface Service {
  name: string;
  task: string;
  state: "unavailable" | "stopped" | "starting" | "up" | "failed";
  // stale means a merge changed the project since it started; waiting that
  // exo polls its idle URL before restarting it.
  stale?: boolean;
  waiting?: boolean;
  url?: string;
  ports?: Record<string, string>;
  warn?: string;
  since?: number;
  restarts?: number;
  error?: string;
  log?: string;
}
export interface RestartStatus {
  running: boolean;
  pending: boolean;
  waiting: number;
  failed: boolean;
  log?: string;
  ui: number;
}
export interface SearchHit {
  ref?: string;
  chat: string;
  project: string;
  title: string;
  status: string;
  updated: number;
  // msg is the matching message's time, absent when the title matched.
  msg?: number;
  role?: string;
  parts: { text: string; hit?: boolean }[];
  score: number;
}
export interface LOCPoint {
  commit: string;
  // n is the commit's position in the project's history; long histories are sampled.
  n?: number;
  time: number;
  total: number;
  by_lang: Record<string, number>;
  // coverage is the tree's test coverage, when its tests ran.
  coverage?: FileCoverage;
}
// FileCoverage counts the units a test run saw: statements for Go, lines otherwise.
export interface FileCoverage {
  covered: number;
  total: number;
}
// A coverage snapshot colours the code map: the base tree's, or the newest
// sampled commit's that has any, named in commit.
export interface CoverageSnapshot {
  commit?: string;
  total: FileCoverage;
  files: Record<string, FileCoverage>;
}
export interface LOCSnapshot {
  tree: string;
  files: Record<string, number> | null;
  error?: string;
}
// A code frame is one sampled commit's lines by file as changes from the
// frame before: absent files are unchanged and 0 means removed.
export interface CodeFrame {
  commit: string;
  n: number;
  time: number;
  files: Record<string, number>;
}
export interface CodeFrames {
  frames: CodeFrame[];
  // pending is how many sampled commits are still being counted.
  pending: number;
}
export interface CommitDay {
  date: string;
  count: number;
}
export interface ProjectUsageDay {
  date: string;
  turns: number;
  input: number;
  output: number;
  cache_read: number;
  cache_write: number;
}
// A friction day counts the person's corrections on a UTC day: held tool
// calls they denied, work requests they dismissed, and chats closed with
// commits that never landed.
export interface FrictionDay {
  date: string;
  denied: number;
  dismissed: number;
  unmerged: number;
}
export interface FrictionEvent {
  kind: "denied" | "dismissed" | "unmerged";
  time: number;
  chat: string;
  title: string;
  detail: string;
}
export interface ProjectFriction {
  days: FrictionDay[];
  events: FrictionEvent[];
}
export interface ProjectDetail {
  goal?: Goal;
  friction?: ProjectFriction;
  friction_error?: string;
  usage_days?: ProjectUsageDay[];
  usage_start?: string;
  usage_error?: string;
  loc_start?: string;
  project: Project;
  // no_origin is a repo exo can publish to GitHub.
  no_origin?: boolean;
  chats: Chat[];
  loc?: LOCPoint[];
  // loc_pending is how many commits are still being counted.
  loc_pending?: number;
  loc_snapshot?: LOCSnapshot;
  coverage?: CoverageSnapshot;
  commits_per_day?: CommitDay[];
  checks?: CheckResult;
  site?: string;
  loc_error?: string;
  restart?: RestartInfo;
  // services is present when the project's exo.json declares any;
  // services_error says why the declaration was refused.
  services?: Service[];
  services_error?: string;
  sync?: SyncState;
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
// ChatEvent is one change to a chat; internal/app/events.md describes the stream.
export interface ChatEvent {
  id: string;
  seq: number;
  count: number;
  chat?: Chat;
  // A phase with no kind means the chat has none now.
  phase?: Phase | { kind: "" };
  msgs?: MsgChange[];
}
// The chat's preview server; see docs/preview.md. url is what this device
// opens. warn says why it reaches only Home's machine.
export interface Preview {
  url?: string;
  running: boolean;
  up: boolean;
  error?: string;
  warn?: string;
  since?: number;
  // ports are the URLs of the extra ports the project's exo.json names.
  ports?: Record<string, string>;
  // address is the project's fixed tailnet URL; shows is the chat it shows now.
  address?: string;
  shows?: string;
}
// A preview came up; sent once per start so a device can open a tab.
export interface PreviewEvent {
  preview: { chat: string; project: string; url: string };
}
// MsgChange is a whole message, or text and tools a message gained.
export interface MsgChange {
  index: number;
  msg?: Msg;
  append?: string;
  tools?: (Tool & { at: number })[];
}

// signedOutEvent fires when the API refuses this browser for want of exo's token.
export const signedOutEvent = "exo-signed-out";

export async function api<T>(path: string, method = "GET", body?: unknown): Promise<T> {
  const init: RequestInit = { method };
  if (body !== undefined) {
    init.headers = { "content-type": "application/json" };
    init.body = JSON.stringify(body);
  }
  const res = await fetch(path, init);
  const data = (await res.json()) as T & { error?: string; signed_out?: boolean };
  if (data.signed_out) dispatchEvent(new Event(signedOutEvent));
  if (!res.ok) {
    throw new Error(data.error ?? `${res.status} ${path}`);
  }
  return data;
}

export const post = <T = unknown>(path: string, body: unknown = {}) => api<T>(path, "POST", body);

// unlanded counts the chat's commits that aren't on the base yet.
export const unlanded = (c: Pick<Chat, "commits" | "landed">) =>
  Math.max((c.commits?.length ?? 0) - (c.landed ?? 0), 0);

// closeChat closes a chat, which lands its commits first. A control that says
// so passes sure; otherwise it asks before landing anything. It returns false
// when the person backs out. Pods the chat rented are offered a stop, and left
// running only if the person says so.
export async function closeChat(id: string, sure = false): Promise<boolean> {
  if (!sure) {
    const n = await api<{ chat: Chat }>(`/api/chats/${id}`).then(
      (d) => unlanded(d.chat),
      () => 0,
    );
    if (
      n &&
      !confirm(
        `Merge ${n === 1 ? "this chat's commit" : `${n} commits`} and close it? Shelve keeps them on the branch.`,
      )
    )
      return false;
  }
  await stopRentedPods(id);
  await post(`/api/chats/${id}/close`);
  return true;
}

// shelveChat closes a chat without merging, asking first when it has commits
// or edits that stay behind on its branch. It returns false when the person backs out.
export async function shelveChat(id: string): Promise<boolean> {
  const changed = await api<{ diff: string }>(`/api/chats/${id}/diff`).then(
    (d) => d.diff.trim() !== "",
    () => true,
  );
  if (
    changed &&
    !confirm("Shelve this chat? Its work stays on its branch unmerged, and the worktree is removed.")
  )
    return false;
  await stopRentedPods(id);
  await post(`/api/chats/${id}/shelve`);
  return true;
}

async function stopRentedPods(id: string) {
  const pods = await api<RunPodSettings>("/api/runpod").then(
    (s) => s.pods.filter((p) => p.chat === id),
    () => [],
  );
  if (pods.length > 0) {
    const list = pods.map((p) => `${p.count}× ${p.gpu} at $${p.rate.toFixed(2)}/h`).join(", ");
    const ask = `This chat rented ${list} on RunPod. Terminate the rentals now? Cancel leaves them running until their deadlines.`;
    if (confirm(ask)) for (const p of pods) await post(`/api/runpod/pods/${p.id}/stop`);
  }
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
