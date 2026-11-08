# web

The exo UI: Preact and TypeScript, bundled with esbuild into `dist/` and embedded in the Go binary. On exo's own repo, Restart frontend rebuilds it and serves the new build
without restarting the binary.

`npm run build` runs `build.mjs` and `npm run check` lints and typechecks it. Anything loaded with
`import()` is split into `dist/chunks/`, so heavy code like the dictation runtime stays out of `app.js`.
ONNX Runtime's wasm is copied to `dist/ort/<version>/` and served by exo, never from a CDN. The page
is cross-origin isolated (see `serveUI` in `internal/app/restart.go`), so it can't load images or scripts from other
origins.

`src/manifest.json` and the icons make the page installable as its own app window (Chrome's Install app,
Safari's Add to Dock), whose Dock icon shows the attention count. `build.mjs` copies them to `dist/` as
is. The PNGs are rendered from `icon.svg`, so redraw them when it changes.

`npm test` runs focused regressions in `test.mjs`: pure functions called directly, and Preact vnodes
rendered with named hook-state snapshots. These tests do not replace browser interaction or layout testing.

`.npmrc` enforces the one-week dependency rule, so new installs only pick versions at least 7 days old.

The assets.go package embeds dist for the Go app; keep built public URLs stable when moving source.
