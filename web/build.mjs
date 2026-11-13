// Builds src/ into dist/. Code that loads with import() lands in dist/chunks/, so
// dictation's speech runtime only downloads on first use. ONNX Runtime's wasm is
// served from dist/ort/<version>/ instead of a CDN. Each view imports its own
// CSS file, and esbuild bundles them all into dist/app.css.

import { copyFileSync, mkdirSync, readFileSync, rmSync } from "node:fs";
import { build } from "esbuild";

const ort = JSON.parse(readFileSync("node_modules/onnxruntime-web/package.json", "utf8")).version;
const ortDir = `dist/ort/${ort}`;

rmSync("dist/chunks", { recursive: true, force: true });
rmSync("dist/ort", { recursive: true, force: true });
rmSync("dist/fonts", { recursive: true, force: true });
mkdirSync(ortDir, { recursive: true });
for (const f of ["ort-wasm-simd-threaded.jsep.mjs", "ort-wasm-simd-threaded.jsep.wasm"]) {
  copyFileSync(`node_modules/onnxruntime-web/dist/${f}`, `${ortDir}/${f}`);
}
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
  define: { __ORT_PATH__: JSON.stringify(`/ort/${ort}/`) },
  logLevel: "warning",
});
