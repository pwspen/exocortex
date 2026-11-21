import { useEffect, useRef, useState } from "preact/hooks";
import type { Toolchain, ToolchainPhase } from "../shared/api";
import { api, post } from "../shared/api";
import { fail, showToast } from "../shared/events";
import { toolchainPhases } from "../shared/toolchains";
import "./toolchains.css";

interface Catalog {
  catalog: Toolchain[];
  builtins: Toolchain[];
}

interface Draft {
  id: string;
  name: string;
  extensions: string;
  commands: Partial<Record<ToolchainPhase, string>>;
}

function toDraft(chain: Toolchain): Draft {
  return {
    ...chain,
    extensions: chain.extensions.join(" "),
    commands: Object.fromEntries(
      toolchainPhases(chain.id).map(([phase]) => [
        phase,
        chain.commands?.[phase]?.length ? JSON.stringify(chain.commands[phase]) : "",
      ]),
    ),
  };
}

function toToolchain(draft: Draft): Toolchain {
  const commands: Toolchain["commands"] = {};
  for (const [phase, label] of toolchainPhases(draft.id)) {
    const text = draft.commands[phase]?.trim();
    if (!text) continue;
    let args: unknown;
    try {
      args = JSON.parse(text);
    } catch {
      throw new Error(`${draft.name} · ${label} needs a JSON array of arguments.`);
    }
    if (!Array.isArray(args) || args.some((arg) => typeof arg !== "string")) {
      throw new Error(`${draft.name} · ${label} needs a JSON array of strings.`);
    }
    commands[phase] = args;
  }
  return {
    id: draft.id,
    name: draft.name.trim(),
    extensions: draft.extensions
      .trim()
      .toLowerCase()
      .split(/[\s,]+/)
      .filter(Boolean),
    commands,
  };
}

export function ToolchainSettings({ onSaved }: { onSaved: () => void }) {
  const [drafts, setDrafts] = useState<Draft[] | null>(null);
  const [builtins, setBuiltins] = useState<Toolchain[]>([]);
  const [saved, setSaved] = useState("");
  const [name, setName] = useState("");
  const [busy, setBusy] = useState(false);
  const openOnMount = useRef("");
  useEffect(() => {
    api<Catalog>("/api/toolchains")
      .then(({ catalog, builtins }) => {
        const next = catalog.map(toDraft);
        setSaved(JSON.stringify(next));
        setDrafts(next);
        setBuiltins(builtins);
      })
      .catch(fail);
  }, []);
  if (!drafts) return <p class="sub">Loading toolchains…</p>;

  const dirty = saved !== JSON.stringify(drafts);
  const edit = (next: Draft) => setDrafts(drafts.map((draft) => (draft.id === next.id ? next : draft)));
  const restore = builtins.filter((chain) => !drafts.some((draft) => draft.id === chain.id));
  const add = () => {
    const id = name
      .trim()
      .toLowerCase()
      .replace(/[^a-z0-9]+/g, "-")
      .replace(/^-|-$/g, "");
    if (!id || drafts.some((draft) => draft.id === id) || builtins.some((chain) => chain.id === id)) {
      fail(new Error("Choose a unique language name or add a built-in language."));
      return;
    }
    openOnMount.current = id;
    setDrafts([...drafts, { id, name: name.trim(), extensions: "", commands: {} }]);
    setName("");
  };
  const save = async () => {
    setBusy(true);
    try {
      const catalog = drafts.map(toToolchain);
      await api("/api/toolchains", "PUT", catalog);
      const next = catalog.map(toDraft);
      setDrafts(next);
      setSaved(JSON.stringify(next));
      showToast("Global defaults saved.");
    } catch (error) {
      fail(error);
    } finally {
      setBusy(false);
    }
  };
  const apply = async () => {
    if (
      !confirm(
        "Apply the saved toolchain definitions to all active projects? Language checkboxes are preserved.",
      )
    ) {
      return;
    }
    setBusy(true);
    try {
      await post("/api/toolchains/apply");
      onSaved();
      showToast("Global defaults applied to active projects.");
    } catch (error) {
      fail(error);
    } finally {
      setBusy(false);
    }
  };

  return (
    <section class="toolchain-settings">
      <h2>Languages &amp; Toolchains</h2>
      <p class="sub">New projects start with these defaults. Existing projects update when you apply them.</p>
      <p class="sub">
        Enter commands as JSON arrays, for example <code>["eslint", "."]</code>. Leave a command blank to skip
        it. Use <code>{"$" + "{files}"}</code> as an argument to pass matching files.
      </p>
      <fieldset disabled={busy}>
        <legend class="sr-only">Global toolchain definitions</legend>
        {drafts.map((draft) => (
          <details
            class="toolchain-editor"
            key={draft.id}
            ref={(element) => {
              if (element && openOnMount.current === draft.id) {
                element.open = true;
                openOnMount.current = "";
              }
            }}
          >
            <summary>
              {draft.name} <span class="sub">{draft.extensions}</span>
            </summary>
            <div class="toolchain-fields">
              <label>
                Name
                <input value={draft.name} onInput={(e) => edit({ ...draft, name: e.currentTarget.value })} />
              </label>
              <label>
                File extensions
                <input
                  value={draft.extensions}
                  placeholder=".ext"
                  onInput={(e) => edit({ ...draft, extensions: e.currentTarget.value })}
                />
              </label>
              {toolchainPhases(draft.id).map(([phase, label]) => (
                <label key={phase}>
                  {label}
                  <input
                    class="toolchain-command"
                    spellcheck={false}
                    value={draft.commands[phase] ?? ""}
                    onInput={(e) =>
                      edit({ ...draft, commands: { ...draft.commands, [phase]: e.currentTarget.value } })
                    }
                  />
                </label>
              ))}
              <button
                type="button"
                class="btn danger"
                onClick={() => setDrafts(drafts.filter((entry) => entry.id !== draft.id))}
              >
                Remove {draft.name}
              </button>
            </div>
          </details>
        ))}
        <div class="row toolchain-actions">
          <input
            aria-label="New language name"
            placeholder="Language name"
            value={name}
            onInput={(e) => setName(e.currentTarget.value)}
            onKeyDown={(e) => {
              if (e.key === "Enter" && name.trim()) add();
            }}
          />
          <button type="button" class="btn" disabled={!name.trim()} onClick={add}>
            Add language
          </button>
          {restore.length > 0 && (
            <select
              aria-label="Add a built-in toolchain"
              value=""
              onChange={(e) => {
                const chain = restore.find((entry) => entry.id === e.currentTarget.value);
                if (chain) setDrafts([...drafts, toDraft(chain)]);
              }}
            >
              <option value="">Add built-in…</option>
              {restore.map((chain) => (
                <option key={chain.id} value={chain.id}>
                  {chain.name}
                </option>
              ))}
            </select>
          )}
        </div>
        <div class="row toolchain-actions">
          <button type="button" class="btn primary" disabled={!dirty} onClick={() => void save()}>
            Save global defaults
          </button>
          <button type="button" class="btn" disabled={dirty} onClick={() => void apply()}>
            Apply to all active projects
          </button>
        </div>
      </fieldset>
    </section>
  );
}
