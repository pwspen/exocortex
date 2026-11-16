import { useEffect, useState } from "preact/hooks";
import type { GithubRepo, ImportReport, Project } from "../shared/api";
import { api, post } from "../shared/api";
import { Checks } from "../shared/components";
import { fail } from "../shared/events";

function ImportDetails({
  report,
  onDone,
  onBack,
}: {
  report: ImportReport;
  onDone: () => void;
  onBack: () => void;
}) {
  const [base, setBase] = useState(report.base);
  const [mono, setMono] = useState(report.monorepo);
  const [busy, setBusy] = useState(false);
  const failed = report.checks.steps.filter((s) => !s.ok);
  const langs = Object.entries(report.languages).sort((a, b) => b[1] - a[1]);
  const add = async () => {
    setBusy(true);
    try {
      const added = await post<Project[]>("/api/projects", {
        path: report.path,
        monorepo: mono,
        base,
      });
      onDone();
      const first = added[0];
      if (first) location.hash = `#/p/${first.slug}`;
    } catch (e) {
      fail(e);
    } finally {
      setBusy(false);
    }
  };
  return (
    <div class="page">
      <h1>{report.name}</h1>
      <p class="sub">
        {report.path}
        {report.cloned ? " · cloned" : ""}
      </p>
      {report.added && <div class="notice">This project is already added.</div>}
      {report.other_hook && (
        <div class="notice">
          This repo already has a pre-commit hook. exo will leave it in place, so its checks won't run at
          commit. They still run after each agent turn and before merges.
        </div>
      )}
      {report.missing_tools.length > 0 && (
        <div class="notice">Not installed on this machine: {report.missing_tools.join(", ")}</div>
      )}
      {report.not_installed && (
        <div class="notice">
          Its JavaScript dependencies aren't installed here, so type checks may fail for that reason alone.
          Chats install them in their own worktrees.
        </div>
      )}
      <h2>Languages</h2>
      <p class="sub">
        {langs.length > 0
          ? langs.map(([lang, n]) => `${lang}: ${n} ${n === 1 ? "file" : "files"}`).join(", ")
          : "No supported languages found."}
      </p>
      <h2>Checks</h2>
      {failed.length === 0 ? (
        <p class="sub">Everything passes.</p>
      ) : (
        <Checks result={{ ...report.checks, steps: failed }} />
      )}
      <h2>Setup</h2>
      <label class="row" style={{ marginBottom: 8 }}>
        Base branch
        <select
          class="field"
          style={{ width: "auto" }}
          value={base}
          onChange={(e) => setBase(e.currentTarget.value)}
        >
          {report.branches.map((b) => (
            <option key={b} value={b}>
              {b}
            </option>
          ))}
        </select>
      </label>
      {report.folders.length > 1 && (
        <p>
          <label class="row">
            <input type="checkbox" checked={mono} onChange={(e) => setMono(e.currentTarget.checked)} />
            Add each top-level folder as its own project
          </label>
        </p>
      )}
      <p class="sub">Adding installs Git hooks. Conversation history stays in exo’s private database.</p>
      <div class="row">
        <button type="button" class="btn primary" disabled={busy} onClick={add}>
          {busy ? "Adding" : "Add project"}
        </button>
        <button type="button" class="btn" onClick={onBack}>
          Back
        </button>
      </div>
    </div>
  );
}

// The GitHub choice is remembered per browser, so it's set once.
const githubKey = "exo.new-on-github";

function NewProject({ onAdded }: { onAdded: () => void }) {
  const [name, setName] = useState("");
  const [busy, setBusy] = useState(false);
  const [github, setGithub] = useState(() => localStorage.getItem(githubKey) === "1");
  const create = async () => {
    setBusy(true);
    try {
      const added = await post<Project[]>("/api/projects/new", { name, github });
      onAdded();
      const first = added[0];
      if (first) location.hash = `#/p/${first.slug}`;
    } catch (e) {
      fail(e);
    } finally {
      setBusy(false);
    }
  };
  return (
    <>
      <h2>New project</h2>
      <p class="sub">
        Starts an empty repo with a README in your first scan folder. Checks are enforced from the start.
      </p>
      <form
        class="row"
        onSubmit={(e) => {
          e.preventDefault();
          void create();
        }}
      >
        <input
          class="field"
          style={{ flex: 1 }}
          placeholder="my-project"
          value={name}
          onInput={(e) => setName(e.currentTarget.value)}
        />
        <button class="btn primary" disabled={busy || !name.trim()} type="submit">
          {busy ? "Creating" : "Create"}
        </button>
      </form>
      <p>
        <label class="row">
          <input
            type="checkbox"
            checked={github}
            onChange={(e) => {
              setGithub(e.currentTarget.checked);
              localStorage.setItem(githubKey, e.currentTarget.checked ? "1" : "0");
            }}
          />
          Also create a private GitHub repo and keep it synced
        </label>
      </p>
    </>
  );
}

export function AddProject({ onAdded }: { onAdded: () => void }) {
  const [source, setSource] = useState("");
  const [found, setFound] = useState<string[]>([]);
  const [github, setGithub] = useState<GithubRepo[]>([]);
  const [report, setReport] = useState<ImportReport | null>(null);
  const [busy, setBusy] = useState("");
  useEffect(() => {
    api<string[]>("/api/scan").then(setFound).catch(fail);
    // Not everyone has gh, and local repos work without it.
    api<GithubRepo[]>("/api/import/github")
      .then(setGithub)
      .catch(() => {});
  }, []);
  const inspect = async (s: string) => {
    setBusy(s);
    try {
      setReport(await post<ImportReport>("/api/import/inspect", { source: s }));
    } catch (e) {
      fail(e);
    } finally {
      setBusy("");
    }
  };
  if (report) return <ImportDetails report={report} onDone={onAdded} onBack={() => setReport(null)} />;
  const q = source.trim().toLowerCase();
  const local = new Set(found.map((p) => p.split("/").pop()?.toLowerCase()));
  const remote = github
    .filter(
      (r) =>
        !local.has(r.nameWithOwner.split("/")[1]?.toLowerCase()) && r.nameWithOwner.toLowerCase().includes(q),
    )
    .slice(0, 12);
  return (
    <div class="page">
      <h1>Add project</h1>
      <NewProject onAdded={onAdded} />
      <h2>Existing repo</h2>
      <p class="sub">
        Paste a local path, a folder inside a repo, or a GitHub repo. Nothing changes until you confirm.
      </p>
      <form
        class="row"
        onSubmit={(e) => {
          e.preventDefault();
          void inspect(source);
        }}
      >
        <input
          class="field"
          style={{ flex: 1 }}
          placeholder="~/projects/my-repo or owner/repo"
          value={source}
          onInput={(e) => setSource(e.currentTarget.value)}
        />
        <button class="btn primary" disabled={!!busy || !q} type="submit">
          Inspect
        </button>
      </form>
      {busy && (
        <p class="sub">Inspecting {busy}. Checks can take a minute, and GitHub repos are cloned first.</p>
      )}
      {found.length > 0 && <h2>On this machine</h2>}
      {found
        .filter((p) => p.toLowerCase().includes(q))
        .map((p) => (
          <button key={p} type="button" class="item" disabled={!!busy} onClick={() => inspect(p)}>
            <span class="main t">{p}</span>
          </button>
        ))}
      {remote.length > 0 && <h2>On GitHub</h2>}
      {remote.map((r) => (
        <button
          key={r.nameWithOwner}
          type="button"
          class="item"
          disabled={!!busy}
          onClick={() => inspect(r.nameWithOwner)}
        >
          <span class="main t">{r.nameWithOwner}</span>
          <span class="s">{r.isPrivate ? "Private" : "Public"}</span>
        </button>
      ))}
    </div>
  );
}
