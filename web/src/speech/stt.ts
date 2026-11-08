// Dictation: the mic, voice detection, and an Engine that turns each spoken clip
// into text. The engine is the speech flow's provider from exo's settings:
// Parakeet runs in the browser and loads with import() on first use, so its
// runtime stays out of app.js; any other provider is a call to exo, which holds
// its key.

import { api, type FlowInfo, type FlowRun } from "../shared/api";

export interface Engine {
  transcribe(pcm: Float32Array): Promise<string>;
}

// Backend is where Parakeet runs: WebGPU with an fp16 encoder (1.2 GB) or wasm
// with int8 (650 MB). Auto picks WebGPU when the GPU does fp16.
export type Backend = "auto" | "webgpu" | "wasm";
const backendKey = "exo.stt.backend";
const loadedKey = "exo.stt.loaded";
export const backendChoice = (): Backend => {
  const b = localStorage.getItem(backendKey);
  return b === "webgpu" || b === "wasm" ? b : "auto";
};
export function setBackendChoice(b: Backend) {
  if (b === "auto") localStorage.removeItem(backendKey);
  else localStorage.setItem(backendKey, b);
  parakeet = null;
  engine = null;
}
// downloaded is the backend whose model files are already in the browser's cache.
export const downloaded = () => localStorage.getItem(loadedKey) ?? "";

let parakeet: Promise<Engine> | null = null;
let engine: Promise<Engine> | null = null;
let report: (detail: string) => void = () => {};

// loadParakeetEngine starts the model loading once per page. progress gets
// download status while this call is the one waiting.
export function loadParakeetEngine(progress: (detail: string) => void): Promise<Engine> {
  report = progress;
  if (!parakeet) {
    const p = import("./parakeet").then(async (m) => {
      const { engine: e, backend } = await m.loadParakeet(backendChoice(), (d) => report(d));
      localStorage.setItem(loadedKey, backend);
      return e;
    });
    p.catch(() => {
      if (parakeet === p) parakeet = null;
    });
    parakeet = p;
  }
  return parakeet;
}

// runSpeech sends one clip to exo for a provider that doesn't run in the browser.
export async function runSpeech(provider: string, pcm: Float32Array): Promise<FlowRun> {
  const res = await fetch(`/api/flows/speech/run?provider=${encodeURIComponent(provider)}`, {
    method: "POST",
    headers: { "content-type": "application/octet-stream" },
    // A copy owns its whole buffer, as a request body must.
    body: new Float32Array(pcm),
  });
  const data = (await res.json()) as FlowRun & { error?: string };
  if (!res.ok) throw new Error(data.error ?? `${res.status} transcribing`);
  return data;
}

// engineFor is a provider's engine, loading Parakeet if that's the one.
export function engineFor(provider: string, progress: (detail: string) => void): Promise<Engine> {
  if (provider === "parakeet") return loadParakeetEngine(progress);
  return Promise.resolve({ transcribe: async (pcm) => (await runSpeech(provider, pcm)).output });
}

// loadEngine is the engine of the provider in use, asked of exo once per page
// or after the provider changes.
export function loadEngine(progress: (detail: string) => void): Promise<Engine> {
  report = progress;
  if (!engine) {
    const p = api<FlowInfo[]>("/api/flows").then((fs) =>
      engineFor(fs.find((f) => f.id === "speech")?.use ?? "parakeet", (d) => report(d)),
    );
    p.catch(() => {
      if (engine === p) engine = null;
    });
    engine = p;
  }
  return engine;
}

// forgetEngine makes the next dictation ask exo again which provider to use.
export function forgetEngine() {
  engine = null;
}

// forgetModel deletes the downloaded model files.
export function forgetModel() {
  parakeet = null;
  engine = null;
  localStorage.removeItem(loadedKey);
  indexedDB.deleteDatabase("parakeet-cache-db");
}

export type MicState = "off" | "loading" | "listening" | "hearing" | "transcribing";

// The worklet hands the main thread 20 ms frames of mono audio.
const worklet = `
class Frames extends AudioWorkletProcessor {
  buf = new Float32Array(Math.round(sampleRate / 50));
  n = 0;
  process(inputs) {
    const ch = inputs[0]?.[0];
    if (!ch) return true;
    for (let i = 0; i < ch.length; i++) {
      this.buf[this.n++] = ch[i];
      if (this.n === this.buf.length) {
        this.port.postMessage(this.buf.slice());
        this.n = 0;
      }
    }
    return true;
  }
}
registerProcessor("exo-frames", Frames);
`;

const frameMs = 20;
const startFrames = 3; // loud frames in a row that start a clip
const prerollFrames = 15; // kept from before the start, so first syllables survive
const endSilenceMs = 700;
const maxClipMs = 25_000;
const minVoicedMs = 300;
const minLevel = 0.008;

const rms = (f: Float32Array) => {
  let s = 0;
  for (const x of f) s += x * x;
  return Math.sqrt(s / f.length);
};

// resample averages runs of input samples down to 16 kHz, which Parakeet wants.
function resample(frames: Float32Array[], rate: number): Float32Array {
  const total = frames.reduce((n, f) => n + f.length, 0);
  const all = new Float32Array(total);
  let at = 0;
  for (const f of frames) {
    all.set(f, at);
    at += f.length;
  }
  if (rate === 16000) return all;
  const step = rate / 16000;
  const out = new Float32Array(Math.floor(total / step));
  for (let i = 0; i < out.length; i++) {
    const a = Math.floor(i * step);
    const b = Math.max(a + 1, Math.floor((i + 1) * step));
    let s = 0;
    for (let j = a; j < b; j++) s += all[j] ?? 0;
    out[i] = s / (b - a);
  }
  return out;
}

// Dictation listens hands-free: each stretch of speech becomes a clip, and each
// clip's text goes to onText in order. It never sends anything itself.
export class Dictation {
  private stream?: MediaStream;
  private ctx?: AudioContext;
  private floor = 0;
  private run = 0;
  private preroll: Float32Array[] = [];
  private clip: Float32Array[] | null = null;
  private voiced = 0;
  private quiet = 0;
  private pending = 0;
  private chain: Promise<void> = Promise.resolve();
  private on = false;
  private failed = false;
  private ready = false;

  get active() {
    return this.on;
  }

  constructor(
    private onText: (text: string) => void,
    private onState: (s: MicState, detail?: string) => void,
    private onError: (e: unknown) => void,
    private load: (progress: (detail: string) => void) => Promise<Engine> = loadEngine,
  ) {}

  async start() {
    this.on = true;
    this.onState("loading", "Loading the speech model");
    try {
      const [, stream] = await Promise.all([
        this.load((d) => this.on && this.onState("loading", d)),
        navigator.mediaDevices.getUserMedia({
          audio: { channelCount: 1, echoCancellation: true, noiseSuppression: true },
        }),
      ]);
      this.stream = stream;
      if (!this.on) return this.stop();
      const ctx = new AudioContext();
      this.ctx = ctx;
      const url = URL.createObjectURL(new Blob([worklet], { type: "text/javascript" }));
      await ctx.audioWorklet.addModule(url);
      URL.revokeObjectURL(url);
      if (!this.on) return;
      const node = new AudioWorkletNode(ctx, "exo-frames");
      node.port.onmessage = (e: MessageEvent<Float32Array>) => this.frame(e.data);
      // A node only runs while connected to the output, so feed it into silence.
      const mute = ctx.createGain();
      mute.gain.value = 0;
      ctx.createMediaStreamSource(stream).connect(node).connect(mute).connect(ctx.destination);
      this.ready = true;
      this.show();
    } catch (e) {
      this.failed = true;
      this.stop();
      this.onError(e);
    }
  }

  // stop ends listening. Speech already heard is still transcribed.
  stop() {
    this.on = false;
    if (this.clip) this.endClip();
    for (const t of this.stream?.getTracks() ?? []) t.stop();
    void this.ctx?.close();
    this.stream = undefined;
    this.ctx = undefined;
    this.show();
  }

  // Hotkey submission waits for every clip, including the one flushed by stop.
  // Any failed clip keeps the partial draft from being sent automatically.
  async finish(): Promise<boolean> {
    this.stop();
    await this.chain;
    return this.ready && !this.failed;
  }

  private show() {
    if (!this.on) this.onState(this.pending > 0 ? "transcribing" : "off");
    else if (this.clip) this.onState("hearing");
    else this.onState(this.pending > 0 ? "transcribing" : "listening");
  }

  private frame(f: Float32Array) {
    if (!this.on) return;
    const level = rms(f);
    const loud = level > Math.max(this.floor * 3, minLevel);
    if (!this.clip) {
      // The noise floor follows the room while nobody is speaking.
      this.floor = this.floor === 0 ? level : this.floor * 0.95 + Math.min(level, this.floor * 2) * 0.05;
      this.preroll.push(f);
      if (this.preroll.length > prerollFrames) this.preroll.shift();
      this.run = loud ? this.run + 1 : 0;
      if (this.run >= startFrames) {
        this.clip = this.preroll;
        this.preroll = [];
        this.voiced = this.run;
        this.quiet = 0;
        this.show();
      }
      return;
    }
    this.clip.push(f);
    if (loud) {
      this.voiced++;
      this.quiet = 0;
    } else this.quiet++;
    if (this.quiet * frameMs >= endSilenceMs || this.clip.length * frameMs >= maxClipMs) this.endClip();
  }

  private endClip() {
    const clip = this.clip;
    this.clip = null;
    this.run = 0;
    if (clip && this.voiced * frameMs >= minVoicedMs && this.ctx) {
      const pcm = resample(clip, this.ctx.sampleRate);
      this.pending++;
      this.chain = this.chain.then(async () => {
        try {
          const text = (await (await this.load(() => {})).transcribe(pcm)).trim();
          if (text) this.onText(text);
        } catch (e) {
          this.failed = true;
          this.onError(e);
        } finally {
          this.pending--;
          this.show();
        }
      });
    }
    this.show();
  }
}
