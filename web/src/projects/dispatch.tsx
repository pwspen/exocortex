import { useEffect, useState } from "preact/hooks";
import { api } from "../shared/api";
import { FieldRow, SettingInput } from "../shared/controls";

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

function usage(row: Allocation): string {
  return (
    `Estimated weekly quota used today ${(row.used * 100).toFixed(2)}% · target ` +
    `${(row.target * 100).toFixed(2)}% · Guide ${row.guide_tokens.toLocaleString()} tokens · Worker ` +
    `${row.worker_tokens.toLocaleString()} tokens · Other project usage ${row.other_tokens.toLocaleString()} tokens`
  );
}

// ProjectDispatch is the project's automatic dispatch settings, with how much
// of each harness's daily share it has used, refreshed every 15 seconds.
export function ProjectDispatch({
  slug,
  target,
  onTarget,
}: {
  slug: string;
  target: number;
  onTarget: (target: number) => void;
}) {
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
  return (
    <section class="fields project-dispatch" aria-labelledby="dispatch-title">
      <h2 id="dispatch-title">Automatic dispatch</h2>
      <p class="sub">
        exo starts approved Ready work within each harness's daily share. All project subscription activity
        counts toward the share. 0 leaves starts manual.
      </p>
      <FieldRow
        id="dispatch-queue-target"
        label="Queue target"
        help="Keep this many tasks ready or awaiting approval. 0 pauses proposals."
      >
        <SettingInput
          id="dispatch-queue-target"
          class="number"
          type="number"
          min={0}
          step={1}
          value={String(target)}
          save={async (v) => {
            await api(`/api/projects/${slug}/queue-target`, "PUT", { target: Number(v) });
            onTarget(Number(v));
          }}
        />
      </FieldRow>
      {rows.map((row) =>
        row.supported || row.share ? (
          <FieldRow
            key={row.harness}
            id={`dispatch-${row.harness}`}
            label={`${row.harness} daily share, %`}
            help={row.supported ? `${row.reason}. ${usage(row)}` : row.reason}
          >
            <SettingInput
              id={`dispatch-${row.harness}`}
              class="number"
              type="number"
              min={0}
              max={100}
              step={1}
              value={String(row.share)}
              save={async (v) => {
                await api(path, "PUT", { harness: row.harness, share: Number(v) });
                setVersion((n) => n + 1);
              }}
            />
          </FieldRow>
        ) : (
          <p key={row.harness} class="sub">
            {row.harness}: {row.reason}
          </p>
        ),
      )}
      {error && <p class="notice bad">{error}</p>}
    </section>
  );
}
