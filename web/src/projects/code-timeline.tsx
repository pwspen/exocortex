import { useEffect, useMemo, useRef, useState } from "preact/hooks";
import type { CodeFrames } from "../shared/api";
import { api } from "../shared/api";
import {
  depthOf,
  expandFrames,
  frameAt,
  type Layout,
  layoutFrames,
  parentOf,
  tweenLayout,
} from "./code-layout";
import { CodePath } from "./code-map";
import type { HistoryRange } from "./history-range";
import "./code-timeline.css";

// Playback covers the range in about 15 seconds, between 2 and 12 commits a second.
const playRate = (frames: number) => Math.min(12, Math.max(2, frames / 15));
const captureSize = 900;
const isoDate = (time: number) => new Date(time).toISOString().slice(0, 10);

interface Paint {
  background: string;
  text: string;
  fill: Record<string, string>;
  stroke: Record<string, string>;
}

// paint reads the map's colours as the page resolves them, so the video
// matches the theme in view.
function paint(svg: SVGSVGElement): Paint {
  const fill: Record<string, string> = {};
  const stroke: Record<string, string> = {};
  for (const kind of ["root", "folder", "file"]) {
    const probe = document.createElementNS("http://www.w3.org/2000/svg", "circle");
    probe.setAttribute("class", kind);
    svg.append(probe);
    const style = getComputedStyle(probe);
    fill[kind] = style.fill;
    stroke[kind] = style.stroke;
    probe.remove();
  }
  let background = "rgba(0, 0, 0, 0)";
  for (
    let el: Element | null = svg;
    el && /rgba\(.*, 0\)$|transparent/.test(background);
    el = el.parentElement
  ) {
    background = getComputedStyle(el).backgroundColor;
  }
  return { background, text: getComputedStyle(svg).color, fill, stroke };
}

export function CodeTimeline({
  slug,
  range,
  rootName,
  version,
}: {
  slug: string;
  range: HistoryRange;
  rootName: string;
  // version changes when the history has new counts, so frames reload.
  version: string;
}) {
  const [data, setData] = useState<CodeFrames | null>(null);
  const [error, setError] = useState("");
  const [pos, setPos] = useState(Number.POSITIVE_INFINITY);
  const [playing, setPlaying] = useState(false);
  const [recording, setRecording] = useState(false);
  const [path, setPath] = useState("");
  const breadcrumb = useRef<HTMLElement>(null);
  const svg = useRef<SVGSVGElement>(null);
  const posRef = useRef(pos);
  posRef.current = pos;
  useEffect(() => {
    let active = true;
    api<CodeFrames>(`/api/projects/${slug}/code-frames?${new URLSearchParams(range).toString()}`)
      .then((next) => {
        if (!active) return;
        setError("");
        setData(next);
      })
      .catch((err) => {
        if (active) setError(err instanceof Error ? err.message : String(err));
      });
    return () => {
      active = false;
    };
  }, [slug, range.from, range.to, version]);
  const frames = data?.frames ?? [];
  const { layouts, totals } = useMemo(() => {
    const maps = expandFrames(frames);
    return {
      layouts: layoutFrames(maps),
      totals: maps.map((files) => Object.values(files).reduce((sum, n) => sum + n, 0)),
    };
  }, [frames]);
  const last = Math.max(0, frames.length - 1);
  const view = useMemo(() => (layouts.some((l) => l.has(path)) ? path : ""), [layouts, path]);
  const span = useMemo(() => Math.max(...layouts.map((l) => l.get(view)?.r ?? 0), 1) * 2.06, [layouts, view]);
  useEffect(() => {
    if (!playing) return;
    let raf = 0;
    let before = performance.now();
    const rate = playRate(frames.length);
    const step = (now: number) => {
      const next = Math.min(posRef.current + ((now - before) / 1000) * rate, last);
      before = now;
      setPos(next);
      if (next >= last) setPlaying(false);
      else raf = requestAnimationFrame(step);
    };
    raf = requestAnimationFrame(step);
    return () => cancelAnimationFrame(raf);
  }, [playing, frames.length, last]);
  if (error) return <p class="notice bad">{error}</p>;
  if (!data) return <p class="sub">Loading history…</p>;
  if (!frames.length) {
    return (
      <p class="sub" role="status">
        {data.pending ? `Counting ${data.pending} commits…` : "No counted commits in this range."}
      </p>
    );
  }
  const at = frameAt(layouts, pos);
  const shown = at.t > 0.5 ? Math.min(at.index + 1, last) : at.index;
  const frame = frames[shown];
  const circles = tweenLayout(at.a, at.b, at.t);
  const centre = circles.find((c) => c.path === view) ?? { x: 0, y: 0 };
  const inView = view ? circles.filter((c) => c.path === view || c.path.startsWith(`${view}/`)) : circles;
  const labelSize = span / 29;
  const labelDepth = depthOf(view) + 1;
  const zoomTo = (next: string) => {
    setPath(next);
    breadcrumb.current?.focus();
  };
  const zoomFromCircle = (target: string) => {
    let folder = target;
    while (folder && parentOf(folder) !== view) folder = parentOf(folder);
    if (folder) zoomTo(folder);
  };
  const play = () => {
    if (playing) {
      setPlaying(false);
      return;
    }
    if (pos >= last) setPos(0);
    setPlaying(true);
  };
  const record = () => {
    const el = svg.current;
    if (!el || typeof MediaRecorder === "undefined") return;
    setPlaying(false);
    setRecording(true);
    void captureVideo(el, layouts, totals, frames, view, span, rootName)
      .then((blob) => {
        const a = document.createElement("a");
        a.href = URL.createObjectURL(blob);
        a.download = `${slug}-code-${range.from || "start"}-${range.to}.${blob.type.includes("mp4") ? "mp4" : "webm"}`;
        a.click();
        setTimeout(() => URL.revokeObjectURL(a.href), 60_000);
      })
      .catch((err) => setError(err instanceof Error ? err.message : String(err)))
      .finally(() => setRecording(false));
  };
  return (
    <div class="code-map code-timeline">
      <div class="row code-map-title">
        <CodePath path={view} rootName={rootName} navRef={breadcrumb} onZoom={zoomTo} />
        <span class="sub">
          {(totals[shown] ?? 0).toLocaleString()} lines · {isoDate(frame?.time ?? 0)} · commit {frame?.n ?? 0}
        </span>
      </div>
      <div class="code-timeline-controls">
        <button type="button" class="btn sm" onClick={play} disabled={recording || frames.length < 2}>
          {playing ? "Pause" : "Play"}
        </button>
        <input
          type="range"
          min={0}
          max={last}
          step={0.01}
          value={Math.min(pos, last)}
          disabled={recording}
          aria-label="Commit in history"
          aria-valuetext={`${isoDate(frame?.time ?? 0)}, commit ${frame?.n ?? 0}`}
          onInput={(e) => {
            setPlaying(false);
            setPos(Number(e.currentTarget.value));
          }}
        />
        <span class="code-timeline-at sub">
          {shown + 1}/{frames.length}
        </span>
        <button
          type="button"
          class="btn sm"
          onClick={record}
          disabled={recording || frames.length < 2 || typeof MediaRecorder === "undefined"}
          title="Play the range once and save it as a video"
        >
          {recording ? "Recording…" : "Save video"}
        </button>
      </div>
      {data.pending > 0 && <p class="sub">Counting {data.pending} more commits…</p>}
      <div class="code-map-content">
        <svg
          ref={svg}
          aria-hidden="true"
          viewBox={`${centre.x - span / 2} ${centre.y - span / 2} ${span} ${span}`}
        >
          {inView.map((c) => {
            const zoomable = c.folder && c.path !== view;
            return (
              // biome-ignore lint/a11y/noStaticElementInteractions: The breadcrumb offers the way back up.
              <circle
                key={c.path}
                class={c.path === view ? "root" : c.folder ? "folder" : "file"}
                data-zoom={zoomable ? "true" : undefined}
                cx={c.x}
                cy={c.y}
                r={Math.max(c.r, 0)}
                onClick={zoomable ? () => zoomFromCircle(c.path) : undefined}
              >
                <title>{c.path || rootName}</title>
              </circle>
            );
          })}
          {inView.map((c) => {
            if (depthOf(c.path) !== labelDepth) return null;
            const available = Math.floor(c.r / (labelSize * 0.34));
            if (available < 5) return null;
            const name = c.path.slice(c.path.lastIndexOf("/") + 1);
            return (
              <text key={c.path} x={c.x} y={c.y} font-size={labelSize}>
                {name.length > available ? `${name.slice(0, available - 1)}…` : name}
              </text>
            );
          })}
        </svg>
      </div>
    </div>
  );
}

// captureVideo plays the whole range onto a canvas and records it.
async function captureVideo(
  svg: SVGSVGElement,
  layouts: Layout[],
  totals: number[],
  frames: CodeFrames["frames"],
  view: string,
  span: number,
  rootName: string,
): Promise<Blob> {
  const colors = paint(svg);
  const canvas = document.createElement("canvas");
  canvas.width = canvas.height = captureSize;
  const ctx = canvas.getContext("2d");
  if (!ctx) throw new Error("Canvas drawing is unavailable.");
  const type = ["video/webm;codecs=vp9", "video/webm", "video/mp4"].find((t) =>
    MediaRecorder.isTypeSupported(t),
  );
  const recorder = new MediaRecorder(canvas.captureStream(30), {
    mimeType: type,
    videoBitsPerSecond: 8_000_000,
  });
  const chunks: Blob[] = [];
  recorder.ondataavailable = (e) => chunks.push(e.data);
  const stopped = new Promise<void>((resolve) => {
    recorder.onstop = () => resolve();
  });
  const last = Math.max(0, layouts.length - 1);
  const rate = playRate(layouts.length);
  const scale = captureSize / span;
  const draw = (pos: number) => {
    const at = frameAt(layouts, pos);
    const circles = tweenLayout(at.a, at.b, at.t);
    const centre = circles.find((c) => c.path === view) ?? { x: 0, y: 0 };
    ctx.fillStyle = colors.background;
    ctx.fillRect(0, 0, captureSize, captureSize);
    ctx.lineWidth = 1;
    for (const c of circles) {
      if (view && c.path !== view && !c.path.startsWith(`${view}/`)) continue;
      const kind = c.path === view ? "root" : c.folder ? "folder" : "file";
      ctx.beginPath();
      ctx.arc(
        (c.x - centre.x) * scale + captureSize / 2,
        (c.y - centre.y) * scale + captureSize / 2,
        Math.max(c.r, 0) * scale,
        0,
        Math.PI * 2,
      );
      ctx.fillStyle = colors.fill[kind] ?? "transparent";
      ctx.fill();
      ctx.strokeStyle = colors.stroke[kind] ?? "transparent";
      ctx.stroke();
    }
    const shown = at.t > 0.5 ? Math.min(at.index + 1, last) : at.index;
    const frame = frames[shown];
    if (frame) {
      ctx.fillStyle = colors.text;
      ctx.font = `${captureSize / 32}px system-ui, sans-serif`;
      ctx.textBaseline = "bottom";
      ctx.textAlign = "left";
      ctx.fillText(
        `${view || rootName} · ${isoDate(frame.time)}`,
        captureSize / 40,
        captureSize - captureSize / 40,
      );
      ctx.textAlign = "right";
      const total = totals[shown] ?? 0;
      ctx.fillText(
        `${total.toLocaleString()} lines`,
        captureSize - captureSize / 40,
        captureSize - captureSize / 40,
      );
    }
  };
  recorder.start();
  await new Promise<void>((resolve) => {
    let pos = 0;
    let before = performance.now();
    const step = (now: number) => {
      pos = Math.min(pos + ((now - before) / 1000) * rate, last);
      before = now;
      draw(pos);
      if (pos >= last) setTimeout(resolve, 1500);
      else requestAnimationFrame(step);
    };
    requestAnimationFrame(step);
  });
  recorder.stop();
  await stopped;
  return new Blob(chunks, { type: recorder.mimeType || "video/webm" });
}
