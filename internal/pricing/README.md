# pricing

Public API rates for models whose harness reports tokens without dollars, today Codex.
Rates come from models.dev's open catalog: `openai.json` is a bundled snapshot of its `openai`
section, and a cache file at the caller's path keeps the last download, refreshed about weekly in
the background. Lookups are by exact model ID; anything missing is unknown, never free.

Rules:

- The caller supplies the cache path and the download function. An empty path or nil download keeps
  the catalog offline at the snapshot, which is what tests and the agent test hosts rely on.
- Never import app or agent. Rates are plain data; billing attribution stays with the adapters.
- Refresh the snapshot with the same field names when prices change; it must always parse.
- Tests use fake downloads and temporary cache files, never the network.
