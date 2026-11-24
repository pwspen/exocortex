import { useEffect, useState } from "preact/hooks";
import { api } from "../shared/api";

interface Allocation {
  supported: boolean;
  harness: string;
  share: number;
  used: number;
  target: number;
  reason: string;
  other_tokens: number;
  guide_tokens: number;
  worker_tokens: number;
}

function NumberSetting({
  label,
  value,
  max,
  suffix,
  save,
}: {
  label: string;
  value: number;
  max?: number;
  suffix?: string;
  save: (value: number) => Promise<void>;
}) {
  const [draft, setDraft] = useState(String(value));
  const [busy, setBusy] = useState(false);
  return (
    <form
      class="line-item"
      onSubmit={async (e) => {
        e.preventDefault();
        setBusy(true);
        try {
          await save(Number(draft));
        } finally {
          setBusy(false);
        }
      }}
    >
      <div class="row">
        <label>
          {label}{" "}
          <input
            type="number"
            min="0"
            max={max}
            step="1"
            required
            value={draft}
            onInput={(e) => setDraft(e.currentTarget.value)}
          />{" "}
          {suffix}
        </label>
        <button class="btn sm" type="submit" disabled={busy || draft === "" || Number(draft) === value}>
          Save
        </button>
      </div>
    </form>
  );
}

export function ProjectDispatch({ slug, target }: { slug: string; target: number }) {
  const [rows, setRows] = useState<Allocation[]>([]);
  const [error, setError] = useState("");
  const [version, setVersion] = useState(0);
  const path = `/api/projects/${slug}/dispatch`;
  useEffect(() => {
    let active = true;
    let timer: ReturnType<typeof setTimeout>;
    async function refresh() {
      try {
        const next = await api<Allocation[]>(path);
        if (active) {
          setRows(next);
          setError("");
        }
      } catch (err) {
        if (active) setError(String(err));
      } finally {
        if (active) timer = setTimeout(refresh, 15000);
      }
    }
    void refresh();
    return () => {
      active = false;
      clearTimeout(timer);
    };
  }, [path, version]);
  async function save(url: string, body: unknown) {
    try {
      await api(url, "PUT", body);
      setVersion((n) => n + 1);
    } catch (err) {
      setError(String(err));
    }
  }
  return (
    <section class="box" aria-label="Automatic dispatch">
      <h2>Automatic dispatch</h2>
      <NumberSetting
        key={target}
        label="Queue target"
        value={target}
        save={(target) => save(`/api/projects/${slug}/queue-target`, { target })}
      />
      <p class="meta">
        Keep this many tasks ready or awaiting approval. Set 0 to pause proposals. All project subscription
        activity counts toward the daily share.
      </p>
      {rows.map((row) => (
        <div key={row.harness} class="line-item">
          {row.supported || row.share ? (
            <NumberSetting
              key={row.share}
              label={`${row.harness} daily share`}
              value={row.share}
              max={100}
              suffix="%"
              save={(share) => save(path, { harness: row.harness, share })}
            />
          ) : (
            row.harness
          )}
          <span>{row.reason}</span>
          {row.supported && (
            <div class="meta">
              Estimated weekly quota used today {(row.used * 100).toFixed(2)}% · target{" "}
              {(row.target * 100).toFixed(2)}% · Guide {row.guide_tokens.toLocaleString()} tokens · Worker{" "}
              {row.worker_tokens.toLocaleString()} tokens · Other project usage{" "}
              {row.other_tokens.toLocaleString()} tokens
            </div>
          )}
        </div>
      ))}
      {error && <p role="alert">{error}</p>}
    </section>
  );
}
