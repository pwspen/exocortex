import type { ComponentChildren } from "preact";
import { useCallback, useEffect, useRef, useState } from "preact/hooks";
import type { FlowInfo, FlowProvider, FlowRun, LocalDecisionStatus } from "../shared/api";
import { api, post } from "../shared/api";
import { SettingInput } from "../shared/controls";
import { fail, showToast } from "../shared/events";
import { money } from "../shared/format";
import "./flows.css";

// The settings pages of exo's flows: which provider each uses, their URLs,
// models and keys, and a Try it that runs one input through two providers.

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
  const savedURL = p.managed ? "" : (p.url ?? "");
  const savedModel = p.managed ? "" : (p.model ?? "");
  const [url, setUrl] = useState(savedURL);
  const [model, setModel] = useState(savedModel);
  const [busy, setBusy] = useState(false);
  useEffect(() => {
    setUrl(savedURL);
    setModel(savedModel);
  }, [savedURL, savedModel]);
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
  // A custom endpoint saves once it has both a URL and a model.
  const commit = () => {
    if (busy || (url === savedURL && model === savedModel)) return;
    if (p.managed && (!url.trim() || !model.trim())) return;
    void run(() => api(`/api/flows/${flow.id}/providers/${p.id}`, "PUT", { url, model }), "Saved");
  };
  const showModel = !p.agent;
  return (
    <div class={`provider${used ? " on" : ""}`}>
      <label class="row">
        <input
          type="radio"
          name={`flow-${flow.id}`}
          checked={used}
          disabled={busy}
          onChange={() =>
            run(
              () => api(`/api/flows/${flow.id}/use`, "PUT", { provider: p.id }),
              `${flow.title} now uses ${p.name}`,
            )
          }
        />
        <strong>{p.name}</strong>
        {p.agent ? (
          <span class="sub">
            {p.agent} · {p.model}
          </span>
        ) : p.managed ? (
          <span class="sub">Managed by exo · {p.model}</span>
        ) : null}
        <span class="sub">{price(p)}</span>
      </label>
      {p.tier === "local" && (
        <p class="sub provider-fields">
          {p.managed ? "Enter a URL and model to switch to a custom endpoint" : "Current local endpoint"}
        </p>
      )}
      {(p.url !== undefined || showModel) && (
        <div class="row provider-fields">
          {(p.url !== undefined || p.managed) && (
            <input
              class="field provider-url"
              value={url}
              aria-label="System One base URL"
              placeholder={p.managed ? "Custom System One base URL" : "System One base URL"}
              onInput={(e) => setUrl(e.currentTarget.value)}
              onChange={commit}
              onKeyDown={(e) => e.key === "Enter" && commit()}
            />
          )}
          {showModel && (
            <input
              class="field"
              value={model}
              aria-label="Model"
              placeholder="Model"
              onInput={(e) => setModel(e.currentTarget.value)}
              onChange={commit}
              onKeyDown={(e) => e.key === "Enter" && commit()}
            />
          )}
        </div>
      )}
      {p.secret && !p.managed && (
        <div class="row provider-fields">
          <SettingInput
            type="password"
            autocomplete="off"
            aria-label={`${p.name} API key`}
            placeholder={p.key_hint ? `Saved key ending ${p.key_hint}` : `Paste a ${p.name} API key`}
            value=""
            clear
            done="Key saved"
            save={async (key) => {
              await api(`/api/keys/${p.secret}`, "PUT", { key });
              await onChange();
            }}
          />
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
      {p.tier === "local" && <LocalDecisionInstall managed={p.managed} onChange={onChange} />}
    </div>
  );
}

const localDecisionPath = "/api/decisions/local";

function LocalDecisionInstall({ managed, onChange }: { managed?: string; onChange: () => Promise<void> }) {
  const [status, setStatus] = useState<LocalDecisionStatus>();
  const [preset, setPreset] = useState("");
  const [starting, setStarting] = useState(false);
  useEffect(() => {
    api<LocalDecisionStatus>(localDecisionPath).then(setStatus).catch(fail);
  }, []);
  useEffect(() => {
    if (!status?.busy) return;
    let cancelled = false;
    let timer: number;
    const poll = async () => {
      try {
        const next = await api<LocalDecisionStatus>(localDecisionPath);
        if (cancelled) return;
        setStatus(next);
        if (!next.busy && !next.error) void onChange().catch(fail);
        if (!next.busy) return;
      } catch {
        // Keep polling through transient connection errors.
      }
      if (!cancelled) timer = window.setTimeout(poll, 1000);
    };
    timer = window.setTimeout(poll, 1000);
    return () => {
      cancelled = true;
      window.clearTimeout(timer);
    };
  }, [onChange, status?.busy]);
  if (!status) return null;
  if (!status.supported) {
    return (
      <p class="sub provider-fields">
        Managed MLX installation requires Apple Silicon and macOS 14 or newer.
      </p>
    );
  }
  const selected = preset || status.preset || managed || status.presets[0]?.id || "";
  const install = async () => {
    setStarting(true);
    try {
      const next = await post<LocalDecisionStatus>(localDecisionPath, { preset: selected });
      setStatus(next);
      if (!next.busy && !next.error) await onChange();
    } catch (e) {
      fail(e);
    } finally {
      setStarting(false);
    }
  };
  return (
    <>
      <p class="sub provider-fields" id="local-install-help">
        Installing a managed model updates the Local endpoint after verification.
      </p>
      <div class="row provider-fields">
        <select
          class="field"
          aria-label="Managed model to install"
          aria-describedby="local-install-help"
          value={selected}
          disabled={starting || status.busy}
          onChange={(e) => setPreset(e.currentTarget.value)}
        >
          {status.presets.map((option) => (
            <option key={option.id} value={option.id}>
              {option.label}
            </option>
          ))}
        </select>
        <button type="button" class="btn" disabled={starting || status.busy || !selected} onClick={install}>
          {status.busy
            ? "Installing…"
            : status.error && selected === status.preset
              ? "Retry"
              : selected === managed
                ? "Reinstall"
                : "Install"}
        </button>
      </div>
      {status.message && (
        <p class="sub provider-fields" role="status">
          {status.message}
        </p>
      )}
      {status.error && (
        <p class="bad provider-fields" role="alert">
          {status.error}
        </p>
      )}
    </>
  );
}

// FlowPage is a flow's settings section: what it's for, its providers, then Try it.
export function FlowPage({
  id,
  intro,
  Try,
}: {
  id: string;
  intro: ComponentChildren;
  Try: (p: { flow: FlowInfo }) => ComponentChildren;
}) {
  const { flow, load } = useFlow(id);
  if (!flow) return <p class="sub">Loading</p>;
  return (
    <div class="flows">
      <p class="sub">{intro}</p>
      <h2>Model or provider</h2>
      {flow.error && (
        <p class="bad" role="alert">
          {flow.error}
        </p>
      )}
      <FlowProviders flow={flow} onChange={load} />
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
        Roster models use their agent’s existing sign-in. Edit them in <a href="#/settings/models">Agents</a>.{" "}
        Provider API keys stay in exo’s <code>~/.exo/secrets.json</code>. Every call shows up on the Usage
        page.
      </p>
    </>
  );
}

type Outcome = { run?: FlowRun; error?: string };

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
      {r.verdict?.model && <div class="sub">Reported model · {r.verdict.model}</div>}
      <div>{r.verdict?.review || r.output || <span class="sub">Nothing</span>}</div>
      {r.verdict?.probabilities && (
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

// VoiceTry reads one utterance the way the voice route would, without acting on it.
export function VoiceTry({ flow }: { flow: FlowInfo }) {
  const [text, setText] = useState("");
  return (
    <TryIt flow={flow}>
      {(run) => (
        <>
          <textarea
            class="field try-input"
            rows={2}
            placeholder="Something you'd say, like: tell the sidebar chat to also update the docs"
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
                  post<FlowRun>(`/api/flows/voice/run?provider=${encodeURIComponent(provider)}`, { text }),
                )
              }
            >
              Read it
            </button>
          </div>
        </>
      )}
    </TryIt>
  );
}
