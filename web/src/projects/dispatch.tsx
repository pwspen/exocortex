import { useEffect, useState } from "preact/hooks";
import { api } from "../shared/api";

interface Allocation {
  supported: boolean;
  harness: string;
  share: number;
  used: number;
  target: number;
  reason: string;
  guide_tokens: number;
  worker_tokens: number;
}

function Share({ row, save }: { row: Allocation; save: (share: number) => Promise<void> }) {
  const [draft, setDraft] = useState(String(row.share));
  const [busy, setBusy] = useState(false);
  if (!row.supported && !row.share)
    return (
      <p>
        {row.harness} · {row.reason}
      </p>
    );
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
          {row.harness} daily share{" "}
          <input
            type="number"
            min="0"
            max="100"
            step="1"
            required
            value={draft}
            onInput={(e) => setDraft(e.currentTarget.value)}
          />{" "}
          %
        </label>
        <button class="btn sm" type="submit" disabled={busy || draft === "" || Number(draft) === row.share}>
          Save
        </button>
        <span>{row.reason}</span>
      </div>
      <div class="meta">
        Estimated weekly quota used today {(row.used * 100).toFixed(2)}% · target{" "}
        {(row.target * 100).toFixed(2)}% · Guide {row.guide_tokens.toLocaleString()} tokens · Worker{" "}
        {row.worker_tokens.toLocaleString()} tokens
      </div>
    </form>
  );
}

export function ProjectDispatch({ slug }: { slug: string }) {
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
  if (!rows.length && !error) return null;
  return (
    <section class="box" aria-label="Automatic dispatch">
      <h2>Automatic dispatch</h2>
      <p class="meta">
        Allocate a share of each harness’s daily subscription capacity. A positive share enables automatic
        starts for approved work. Daily usage resets at midnight UTC.
      </p>
      {rows.map((row) => (
        <Share
          key={`${row.harness}:${row.share}`}
          row={row}
          save={async (share) => {
            try {
              await api(path, "PUT", { harness: row.harness, share });
              setVersion((n) => n + 1);
            } catch (err) {
              setError(String(err));
            }
          }}
        />
      ))}
      {error && <p role="alert">{error}</p>}
    </section>
  );
}
