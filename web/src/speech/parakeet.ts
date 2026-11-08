// NVIDIA Parakeet TDT 0.6B v2, run in the browser by parakeet.js. Only stt.ts
// imports this, with import(), so it ships as its own chunk. Model files come
// from Hugging Face once and parakeet.js keeps them in IndexedDB.

import { fromHub } from "parakeet.js";
import type { Backend, Engine } from "./stt";

declare const __ORT_PATH__: string;

interface GPU {
  requestAdapter(): Promise<{ features: Set<string> } | null>;
}

async function pick(choice: Backend): Promise<"webgpu" | "wasm"> {
  if (choice !== "auto") return choice;
  const gpu = (navigator as Navigator & { gpu?: GPU }).gpu;
  const adapter = await gpu?.requestAdapter().catch(() => null);
  return adapter?.features.has("shader-f16") ? "webgpu" : "wasm";
}

const mb = (n: number) => `${Math.round(n / 1e6).toLocaleString()} MB`;

export async function loadParakeet(
  choice: Backend,
  progress: (detail: string) => void,
): Promise<{ engine: Engine; backend: string }> {
  const backend = await pick(choice);
  const files = new Map<string, { loaded: number; total: number }>();
  const model = await fromHub("parakeet-tdt-0.6b-v2", {
    backend,
    encoderQuant: backend === "webgpu" ? "fp16" : "int8",
    decoderQuant: "int8",
    wasmPaths: __ORT_PATH__,
    progress: ({ file, loaded, total }) => {
      files.set(file, { loaded, total });
      let got = 0;
      let all = 0;
      for (const f of files.values()) {
        got += f.loaded;
        all += f.total;
      }
      progress(`Downloading the speech model, ${mb(got)} of ${mb(all)}`);
    },
  });
  progress("Starting the speech model");
  return {
    backend,
    engine: { transcribe: async (pcm) => (await model.transcribe(pcm, 16000)).utterance_text },
  };
}
