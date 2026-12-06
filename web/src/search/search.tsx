import { useEffect, useRef, useState } from "preact/hooks";
import type { AppState, SearchHit } from "../shared/api";
import { api } from "../shared/api";
import { ago } from "../shared/format";
import "./search.css";

// The query outlives the page, so going back to search from a result finds it.
let lastQuery = "";

// primeSearch sets the query the search page opens with, for the Overview's
// ended pane to hand over what was typed there.
export function primeSearch(q: string) {
  lastQuery = q;
}

const hitLink = (h: SearchHit) => (h.msg ? `#/c/${h.chat}/${h.msg}` : `#/c/${h.chat}`);

// SearchPage ranks ended chats by keyword as you type, in one project or all.
export function SearchPage({ state, slug }: { state: AppState | null; slug?: string }) {
  const [q, setQ] = useState(lastQuery);
  const [status, setStatus] = useState("");
  const [agent, setAgent] = useState("");
  const [model, setModel] = useState("");
  const [after, setAfter] = useState("");
  const [before, setBefore] = useState("");
  const [hits, setHits] = useState<SearchHit[] | null>(null);
  const [error, setError] = useState("");
  const seq = useRef(0);
  const input = useRef<HTMLInputElement>(null);
  useEffect(() => input.current?.focus(), []);
  useEffect(() => {
    lastQuery = q;
    const n = ++seq.current;
    if (!q.trim() && !status && !agent && !model && !after && !before) {
      setHits(null);
      setError("");
      return;
    }
    const params = new URLSearchParams({ q, project: slug ?? "", status, agent, model });
    if (after) params.set("after", String(Date.parse(`${after}T00:00:00Z`)));
    if (before) params.set("before", String(Date.parse(`${before}T00:00:00Z`)));
    const t = setTimeout(() => {
      api<SearchHit[]>(`/api/search?${params}`)
        .then((h) => {
          if (n !== seq.current) return;
          setHits(h);
          setError("");
        })
        .catch((e: unknown) => n === seq.current && setError(e instanceof Error ? e.message : String(e)));
    }, 60);
    return () => clearTimeout(t);
  }, [q, slug, status, agent, model, after, before]);
  const names = new Map(state?.projects.map((p) => [p.slug, p.name]));
  return (
    <div class="page search">
      <h1>Search</h1>
      <p class="sub">
        Search private history by keyword and filters. The last word matches as a prefix while you type.
      </p>
      <div class="row search-bar">
        <input
          ref={input}
          type="search"
          placeholder="Keywords, chat reference or commit hash"
          value={q}
          onInput={(e) => setQ(e.currentTarget.value)}
          onKeyDown={(e) => {
            if (e.key === "Enter" && hits?.[0]) location.hash = hitLink(hits[0]);
            if (e.key === "Escape") e.currentTarget.blur();
          }}
        />
        <select
          value={slug ?? ""}
          onChange={(e) => {
            const v = e.currentTarget.value;
            location.hash = v ? `#/search/${v}` : "#/search";
          }}
        >
          <option value="">All projects</option>
          {state?.projects.map((p) => (
            <option key={p.slug} value={p.slug}>
              {p.name}
            </option>
          ))}
        </select>
      </div>
      <div class="row search-filters">
        <select aria-label="Status" value={status} onChange={(e) => setStatus(e.currentTarget.value)}>
          <option value="">Ended chats</option>
          {["merged", "closed", "imported", "idle", "interrupted", "working", "blocked"].map((s) => (
            <option key={s} value={s}>
              {s}
            </option>
          ))}
        </select>
        <select aria-label="Agent" value={agent} onChange={(e) => setAgent(e.currentTarget.value)}>
          <option value="">All agents</option>
          {state?.agents.map((a) => (
            <option key={a.id} value={a.id}>
              {a.name}
            </option>
          ))}
        </select>
        <input
          aria-label="Model"
          placeholder="Model"
          value={model}
          onInput={(e) => setModel(e.currentTarget.value)}
        />
        <label>
          Updated from <input type="date" value={after} onInput={(e) => setAfter(e.currentTarget.value)} />
        </label>
        <label>
          Before <input type="date" value={before} onInput={(e) => setBefore(e.currentTarget.value)} />
        </label>
      </div>
      {error && <p class="sub">{error}</p>}
      {hits?.length === 0 && <p class="sub">No chats match.</p>}
      <div class="hits">
        {hits?.map((h) => (
          <a key={h.chat} class="hit" href={hitLink(h)}>
            <div class="hit-head">
              <span class="hit-title">{h.title}</span>
              <span class="hit-meta">
                {[slug ? "" : (names.get(h.project) ?? h.project), h.status, ago(h.updated)]
                  .filter(Boolean)
                  .join(" · ")}
              </span>
            </div>
            <div class="hit-text">
              {h.role === "user" && <span class="hit-role">You: </span>}
              {h.parts.map((p, i) => (p.hit ? <mark key={i}>{p.text}</mark> : p.text))}
            </div>
          </a>
        ))}
      </div>
    </div>
  );
}
