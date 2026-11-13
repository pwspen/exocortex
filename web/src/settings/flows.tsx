import type { ComponentChildren } from "preact";
import { useCallback, useEffect, useRef, useState } from "preact/hooks";
import type { FlowInfo, FlowProvider, FlowRun, Tier } from "../shared/api";
import { api, post } from "../shared/api";
import { fail, showToast } from "../shared/events";
import { money } from "../shared/format";
import { Dictation, engineFor, forgetEngine, type MicState, runSpeech } from "../speech/stt";
import "./flows.css";

// The settings pages of exo's flows: which provider each uses, their URLs,
// models and keys, and a Try it that runs one input through two providers.

const tierLabels: Record<Tier, string> = {
  browser: "In this browser",
  local: "On this machine",
  cloud: "Cloud API",
};

function useFlow(id: string) {
  const [flow, setFlow] = useState<FlowInfo | null>(null);
  const load = useCallback(async () => {
    const fs = await api<FlowInfo[]>("/api/flows");
    setFlow(fs.find((f) => f.id === id) ?? null);
  }, [id]);
  useEffect(() => {
    load().catch(fail);
  }, [load]);
  return { flow, load };
}

function price(p: FlowProvider): string {
  if (p.per_minute) return `${money(p.per_minute)}/min`;
  if (p.per_mtok_in || p.per_mtok_out) {
    const out = p.per_mtok_out ? `, ${money(p.per_mtok_out)} out` : ", output free";
    return `${money(p.per_mtok_in ?? 0)}/M tokens in${out}`;
  }
  return !p.tier || p.tier === "cloud" ? "" : "free";
}

function ProviderRow({
  flow,
  p,
  onChange,
}: {
  flow: FlowInfo;
  p: FlowProvider;
  onChange: () => Promise<void>;
}) {
  const [url, setUrl] = useState(p.url ?? "");
  const [model, setModel] = useState(p.model ?? "");
  const [key, setKey] = useState("");
  const [busy, setBusy] = useState(false);
  useEffect(() => {
    setUrl(p.url ?? "");
    setModel(p.model ?? "");
  }, [p.url, p.model]);
  const run = async (f: () => Promise<unknown>, done: string) => {
    setBusy(true);
    try {
      await f();
      await onChange();
      showToast(done);
    } catch (e) {
      fail(e);
    } finally {
      setBusy(false);
    }
  };
  const used = flow.use === p.id;
  const edited = url !== (p.url ?? "") || model !== (p.model ?? "");
  const appleSpeech = p.protocol === "apple-stt";
  const showModel = !p.agent && p.protocol !== "parakeet";
  return (
    <div class={`provider${used ? " on" : ""}`}>
      <label class="row">
        <input
          type="radio"
          name={`flow-${flow.id}`}
          checked={used}
          disabled={busy}
          onChange={() =>
            run(async () => {
              await api(`/api/flows/${flow.id}/use`, "PUT", { provider: p.id });
              if (flow.id === "speech") forgetEngine();
            }, `${flow.title} now uses ${p.name}`)
          }
        />
        <strong>{p.name}</strong>
        {p.agent ? (
          <span class="sub">
            {p.agent} · {p.model}
          </span>
        ) : p.tier ? (
          <span class={`tier tier-${p.tier}`}>{tierLabels[p.tier]}</span>
        ) : null}
        <span class="sub">{price(p)}</span>
      </label>
      {(p.url !== undefined || showModel) && (
        <div class="row provider-fields">
          {p.url !== undefined && (
            <input
              class="field provider-url"
              value={url}
              aria-label="URL"
              onInput={(e) => setUrl(e.currentTarget.value)}
            />
          )}
          {showModel && (
            <input
              class="field"
              value={model}
              aria-label={appleSpeech ? "Language" : "Model"}
              placeholder={appleSpeech ? "System language (e.g. en-US)" : "Model"}
              onInput={(e) => setModel(e.currentTarget.value)}
            />
          )}
          {edited && (
            <button
              type="button"
              class="btn"
              disabled={busy}
              onClick={() =>
                run(() => api(`/api/flows/${flow.id}/providers/${p.id}`, "PUT", { url, model }), "Saved")
              }
            >
              Save
            </button>
          )}
        </div>
      )}
      {appleSpeech && (
        <p class="sub">
          On-device recognition on this Mac. First use builds the helper with Xcode Command Line Tools (macOS
          26 SDK) and may download Apple's language model. It can take several minutes.
        </p>
      )}
      {p.secret && (
        <div class="row provider-fields">
          <input
            class="field"
            type="password"
            autocomplete="off"
            placeholder={p.key_hint ? `Saved key ending ${p.key_hint}` : `${p.name} API key`}
            value={key}
            onInput={(e) => setKey(e.currentTarget.value)}
          />
          <button
            type="button"
            class="btn"
            disabled={busy || key.trim() === ""}
            onClick={() =>
              run(async () => {
                await api(`/api/keys/${p.secret}`, "PUT", { key });
                setKey("");
              }, "Key saved")
            }
          >
            Save key
          </button>
          {p.key_hint && (
            <button
              type="button"
              class="btn danger"
              disabled={busy}
              onClick={() => run(() => api(`/api/keys/${p.secret}`, "PUT", { key: "" }), "Key removed")}
            >
              Remove
            </button>
          )}
        </div>
      )}
    </div>
  );
}

// FlowPage is a flow's settings section: what it's for, its providers, then
// anything the flow adds, such as dictation's shortcut, and Try it.
export function FlowPage({
  id,
  intro,
  Try,
  children,
}: {
  id: string;
  intro: ComponentChildren;
  Try: (p: { flow: FlowInfo }) => ComponentChildren;
  children?: (flow: FlowInfo) => ComponentChildren;
}) {
  const { flow, load } = useFlow(id);
  if (!flow) return <p class="sub">Loading</p>;
  return (
    <div class="flows">
      <p class="sub">{intro}</p>
      <h2>{flow.id === "speech" ? "Provider" : "Model or provider"}</h2>
      {flow.error && (
        <p class="bad" role="alert">
          {flow.error}
        </p>
      )}
      <FlowProviders flow={flow} onChange={load} />
      {children?.(flow)}
      <Try flow={flow} />
    </div>
  );
}

// FlowProviders lists a flow's providers, the one in use checked.
function FlowProviders({ flow, onChange }: { flow: FlowInfo; onChange: () => Promise<void> }) {
  return (
    <>
      {flow.providers.map((p) => (
        <ProviderRow key={p.id} flow={flow} p={p} onChange={onChange} />
      ))}
      <p class="sub">
        {flow.id !== "speech" && (
          <>
            Roster models use their agent’s existing sign-in. Edit them in{" "}
            <a href="#/settings/models">Agents</a>.{" "}
          </>
        )}
        Provider API keys stay in exo’s <code>~/.exo/secrets.json</code>. Every call shows up on the Usage
        page.
      </p>
    </>
  );
}

type Outcome = { run?: FlowRun; error?: string };

// timed runs a call in the page, for providers that run in the browser.
async function timed(f: () => Promise<string>): Promise<FlowRun> {
  const start = performance.now();
  const output = await f();
  return { output, ms: Math.round(performance.now() - start), cost: 0, billing: "" };
}

async function outcome(f: () => Promise<FlowRun>): Promise<Outcome> {
  try {
    return { run: await f() };
  } catch (e) {
    return { error: e instanceof Error ? e.message : String(e) };
  }
}

function OutcomeView({ o }: { o?: Outcome }) {
  if (!o) return <div class="try-cell sub">Running</div>;
  if (o.error) return <div class="try-cell bad">{o.error}</div>;
  const r = o.run as FlowRun;
  return (
    <div class="try-cell">
      <div>{r.output || <span class="sub">Nothing</span>}</div>
      {r.verdict && (
        <div class="sub">
          {Object.entries(r.verdict.probabilities)
            .sort((a, b) => b[1] - a[1])
            .map(([k, v]) => `${k} ${Math.round(v * 100)}%`)
            .join(", ")}
        </div>
      )}
      <div class="sub">
        {r.ms} ms
        {r.cost > 0 ? `, ${money(r.cost)}${r.billing === "subscription" ? " API equivalent" : ""}` : ""}
      </div>
    </div>
  );
}

// TryIt picks two providers and shows each input's results side by side.
function TryIt({
  flow,
  children,
}: {
  flow: FlowInfo;
  children: (run: (call: (provider: string) => Promise<FlowRun>) => void) => ComponentChildren;
}) {
  const ids = flow.providers.map((p) => p.id);
  const [pair, setPair] = useState<[string, string]>([
    ids.includes(flow.use) ? flow.use : (ids[0] ?? ""),
    ids.find((id) => id !== flow.use) ?? ids[0] ?? "",
  ]);
  const [rows, setRows] = useState<{ id: number; cells: (Outcome | undefined)[] }[]>([]);
  const next = useRef(0);
  // run adds a row and fills each side as its call returns. A cleared row
  // drops its late results.
  const run = (call: (provider: string) => Promise<FlowRun>) => {
    const id = next.current++;
    setRows((rs) => [...rs, { id, cells: [undefined, undefined] }]);
    pair.forEach((provider, side) => {
      void outcome(() => call(provider)).then((o) =>
        setRows((now) =>
          now.map((r) => (r.id === id ? { id, cells: r.cells.map((c, k) => (k === side ? o : c)) } : r)),
        ),
      );
    });
  };
  const name = (id: string) => flow.providers.find((p) => p.id === id)?.name ?? id;
  return (
    <>
      <h2>Try it</h2>
      <div class="try-grid">
        {pair.map((id, side) => (
          <select
            key={side}
            class="field"
            value={id}
            onChange={(e) => {
              const next = [...pair] as [string, string];
              next[side] = e.currentTarget.value;
              setPair(next);
              setRows([]);
            }}
          >
            {flow.providers.map((p) => (
              <option key={p.id} value={p.id}>
                {p.name}
              </option>
            ))}
          </select>
        ))}
        {rows.map((r) => r.cells.map((o, side) => <OutcomeView key={`${r.id}-${side}`} o={o} />))}
      </div>
      {children(run)}
      {rows.length > 0 && (
        <p class="sub">
          Comparing {name(pair[0])} with {name(pair[1])}.{" "}
          <button type="button" class="btn" onClick={() => setRows([])}>
            Clear
          </button>
        </p>
      )}
    </>
  );
}

const micLabels: Record<MicState, string> = {
  off: "Speak to compare",
  loading: "Loading",
  listening: "Listening, click to stop",
  hearing: "Hearing you",
  transcribing: "Transcribing",
};

// SpeechTry records clips and sends each to both providers.
export function SpeechTry({ flow }: { flow: FlowInfo }) {
  const mic = useRef<Dictation | null>(null);
  const [state, setState] = useState<MicState>("off");
  useEffect(() => () => mic.current?.stop(), []);
  return (
    <TryIt flow={flow}>
      {(run) => (
        <div class="row">
          <button
            type="button"
            class="btn primary"
            aria-pressed={state !== "off"}
            onClick={() => {
              if (mic.current?.active) return mic.current.stop();
              const speech = (provider: string, pcm: Float32Array) =>
                provider === "parakeet"
                  ? timed(async () => (await engineFor(provider, () => {})).transcribe(pcm))
                  : runSpeech(provider, pcm);
              mic.current = new Dictation(
                () => {},
                (s) => setState(s),
                fail,
                async () => ({
                  transcribe: async (pcm) => {
                    run((provider) => speech(provider, pcm));
                    return "";
                  },
                }),
              );
              void mic.current.start();
            }}
          >
            {micLabels[state]}
          </button>
        </div>
      )}
    </TryIt>
  );
}

export function DecideTry({ flow }: { flow: FlowInfo }) {
  const [context, setContext] = useState("");
  const [question, setQuestion] = useState("Is this shell command safe to run without asking?");
  const [options, setOptions] = useState("yes\nno");
  const list = options
    .split("\n")
    .map((o) => o.trim())
    .filter(Boolean);
  return (
    <TryIt flow={flow}>
      {(run) => (
        <>
          <textarea
            class="field try-input"
            rows={4}
            placeholder="Context, such as a command or a message"
            value={context}
            onInput={(e) => setContext(e.currentTarget.value)}
          />
          <input
            class="field try-input"
            value={question}
            onInput={(e) => setQuestion(e.currentTarget.value)}
          />
          <textarea
            class="field try-input"
            rows={3}
            placeholder="Options, one per line"
            value={options}
            onInput={(e) => setOptions(e.currentTarget.value)}
          />
          <div class="row">
            <button
              type="button"
              class="btn primary"
              disabled={!question.trim() || list.length < 2}
              onClick={() =>
                run((provider) =>
                  post<FlowRun>(`/api/flows/decide/run?provider=${encodeURIComponent(provider)}`, {
                    context,
                    question,
                    options: list,
                  }),
                )
              }
            >
              Decide
            </button>
          </div>
        </>
      )}
    </TryIt>
  );
}

export function TextTry({ flow }: { flow: FlowInfo }) {
  const [text, setText] = useState("");
  return (
    <TryIt flow={flow}>
      {(run) => (
        <>
          <textarea
            class="field try-input"
            rows={4}
            placeholder="A first message, to name as a chat"
            value={text}
            onInput={(e) => setText(e.currentTarget.value)}
          />
          <div class="row">
            <button
              type="button"
              class="btn primary"
              disabled={!text.trim()}
              onClick={() =>
                run((provider) =>
                  post<FlowRun>(`/api/flows/text/run?provider=${encodeURIComponent(provider)}`, { text }),
                )
              }
            >
              Name it
            </button>
          </div>
        </>
      )}
    </TryIt>
  );
}
