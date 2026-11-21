// Builds src/ into dist/. Code that loads with import() lands in dist/chunks/,
// so it only downloads on first use. Each view imports its own CSS file, and
// esbuild bundles them all into dist/app.css.

import { copyFileSync, mkdirSync, rmSync } from "node:fs";
import { build } from "esbuild";

rmSync("dist/chunks", { recursive: true, force: true });
// Older builds put dictation's ONNX Runtime here; keep it out of the binary.
rmSync("dist/ort", { recursive: true, force: true });
rmSync("dist/fonts", { recursive: true, force: true });
mkdirSync("dist", { recursive: true });
for (const f of ["index.html", "manifest.json", "icon.svg", "icon-192.png", "icon-512.png"]) {
  copyFileSync(`src/${f}`, `dist/${f}`);
}

await build({
  entryPoints: { app: "src/app/main.tsx" },
  outdir: "dist",
  bundle: true,
  splitting: true,
  minify: true,
  format: "esm",
  target: "es2022",
  jsx: "automatic",
  jsxImportSource: "preact",
  chunkNames: "chunks/[name]-[hash]",
  assetNames: "fonts/[name]-[hash]",
  loader: { ".woff2": "file", ".woff": "file", ".ttf": "file" },
  logLevel: "warning",
});
