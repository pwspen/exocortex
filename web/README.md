# web

The exo UI: Preact and TypeScript, bundled with esbuild into `dist/` and embedded in the Go binary. On exo's own repo, Restart frontend rebuilds it and serves the new build
without restarting the binary.

`npm run build` runs `build.mjs` and `npm run check` lints and typechecks it. Anything loaded with
`import()` is split into `dist/chunks/`, so heavy code like the dictation runtime stays out of `app.js`.
ONNX Runtime's wasm is copied to `dist/ort/<version>/` and served by exo, never from a CDN. The page
is cross-origin isolated (see `serveUI` in `restart.go`), so it can't load images or scripts from other
origins.

`.npmrc` enforces the one-week dependency rule, so new installs only pick versions at least 7 days old.
