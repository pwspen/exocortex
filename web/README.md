# web

The exo UI: Preact and TypeScript, bundled with esbuild into `dist/` and embedded in the Go binary. On exo's own repo, Restart frontend rebuilds it and serves the new build
without restarting the binary.

`npm run build` builds it and `npm run check` lints and typechecks it. `.npmrc` enforces the one-week
dependency rule, so new installs only pick versions at least 7 days old.
