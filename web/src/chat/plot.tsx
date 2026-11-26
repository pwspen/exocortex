import { render } from "preact";
import { useEffect, useRef, useState } from "preact/hooks";
import uPlot from "uplot";

// The spec agents write as *.plot.json; the server normalizes it on capture. See internal/app/plots.md.
type Kind = "line" | "points" | "bars";
type Num = number | null;
export type PlotSpec = {
  title?: string;
  kind?: Kind;
  x: { label?: string; log?: boolean; time?: boolean; values?: number[] };
  y: { label?: string; log?: boolean };
  series: { name: string; kind?: Kind; x?: number[]; y: Num[] }[];
};

// uPlot draws every series against one sorted x, so series with their own x are merged onto the union.
export function plotData(spec: PlotSpec, logX: boolean, logY: boolean): Num[][] {
  const own = spec.series.some((s) => s.x);
  const xsOf = (s: PlotSpec["series"][number]) => s.x ?? spec.x.values ?? s.y.map((_, i) => i);
  let x: number[];
  let ys: Num[][];
  if (!own) {
    x = spec.x.values ?? Array.from({ length: Math.max(...spec.series.map((s) => s.y.length)) }, (_, i) => i);
    ys = spec.series.map((s) => x.map((_, i) => s.y[i] ?? null));
  } else {
    x = [...new Set(spec.series.flatMap(xsOf))].sort((a, b) => a - b);
    const at = new Map(x.map((v, i) => [v, i]));
    ys = spec.series.map((s) => {
      const row: Num[] = x.map(() => null);
      xsOf(s).forEach((v, i) => {
        row[at.get(v) ?? 0] = s.y[i] ?? null;
      });
      return row;
    });
  }
  // A log axis can't place zero or negative values; leave them out rather than fail.
  const keep = x.map((v) => !logX || v > 0);
  const pick = <T,>(row: T[]) => row.filter((_, i) => keep[i]);
  return [pick(x), ...ys.map((row) => pick(row).map((v) => (logY && v !== null && v <= 0 ? null : v)))];
}

const palette = [
  "--accent",
  "--lang-2",
  "--lang-3",
  "--lang-4",
  "--lang-5",
  "--lang-6",
  "--lang-1",
  "--lang-7",
];

// Theme variables use light-dark(), which canvas can't parse, so let the browser resolve them.
function themeColors(el: HTMLElement) {
  const probe = document.createElement("span");
  el.appendChild(probe);
  const color = (name: string) => {
    probe.style.color = `var(${name})`;
    return getComputedStyle(probe).color;
  };
  const colors = { series: palette.map(color), text: color("--muted"), grid: color("--line") };
  probe.remove();
  return colors;
}

// Bars need half a step of room at each end and a baseline at zero.
const barRange: uPlot.Range.Function = (u, min, max) => {
  const x = u.data[0];
  let step = max - min || 1;
  for (let i = 1; i < x.length; i++) step = Math.min(step, (x[i] ?? 0) - (x[i - 1] ?? 0) || step);
  return [min - step / 2, max + step / 2];
};
const fromZero: uPlot.Range.Function = (_, min, max) => {
  const lo = Math.min(0, min);
  const hi = Math.max(0, max);
  const pad = (hi - lo || 1) * 0.05;
  return [lo < 0 ? lo - pad : 0, hi > 0 ? hi + pad : 0];
};

function options(
  spec: PlotSpec,
  width: number,
  logX: boolean,
  logY: boolean,
  el: HTMLElement,
): uPlot.Options {
  const theme = themeColors(el);
  const axis = (label?: string): uPlot.Axis => ({
    label,
    stroke: theme.text,
    grid: { stroke: theme.grid, width: 1 },
    ticks: { stroke: theme.grid, width: 1 },
  });
  const own = spec.series.some((s) => s.x);
  const bars = spec.series.some((s) => (s.kind ?? spec.kind) === "bars");
  return {
    width,
    height: 280,
    cursor: { drag: { x: true, y: true, uni: 30 } },
    scales: {
      x: { time: !!spec.x.time, distr: logX ? 3 : 1, range: bars && !logX ? barRange : undefined },
      y: { distr: logY ? 3 : 1, range: bars && !logY ? fromZero : undefined },
    },
    axes: [axis(spec.x.label), axis(spec.y.label)],
    series: [
      { label: spec.x.label || "x" },
      ...spec.series.map((s, i): uPlot.Series => {
        const stroke = theme.series[i % theme.series.length];
        const kind = s.kind ?? spec.kind ?? "line";
        const base = { label: s.name, stroke, spanGaps: own };
        if (kind === "points")
          return { ...base, paths: () => null, points: { show: true, size: 6, fill: stroke } };
        if (kind === "bars")
          return {
            ...base,
            fill: stroke,
            paths: uPlot.paths.bars?.({ size: [0.6, 64] }),
            points: { show: false },
          };
        return { ...base, width: 2 };
      }),
    ],
  };
}

function Plot({ src, caption }: { src: string; caption: string }) {
  const [spec, setSpec] = useState<PlotSpec | null>(null);
  const [failed, setFailed] = useState(false);
  const [logX, setLogX] = useState(false);
  const [logY, setLogY] = useState(false);
  const box = useRef<HTMLDivElement>(null);
  const chart = useRef<uPlot | null>(null);

  useEffect(() => {
    let live = true;
    fetch(src)
      .then((r) => (r.ok ? r.json() : Promise.reject()))
      .then((s: PlotSpec) => {
        if (!live) return;
        setSpec(s);
        setLogX(!!s.x.log);
        setLogY(!!s.y.log);
      })
      .catch(() => live && setFailed(true));
    return () => {
      live = false;
    };
  }, [src]);

  useEffect(() => {
    const el = box.current;
    if (!spec || !el) return;
    const u = new uPlot(
      options(spec, el.clientWidth, logX, logY, el),
      plotData(spec, logX, logY) as uPlot.AlignedData,
      el,
    );
    chart.current = u;
    const resize = new ResizeObserver(() => u.setSize({ width: el.clientWidth, height: 280 }));
    resize.observe(el);
    return () => {
      resize.disconnect();
      u.destroy();
      chart.current = null;
    };
  }, [spec, logX, logY]);

  if (failed) return <span class="plot-missing">Plot unavailable: {caption || src}</span>;
  const title = spec?.title || caption;
  const reset = () => {
    const u = chart.current;
    const x = u?.data[0];
    if (u && x?.length) u.setScale("x", { min: x[0] ?? 0, max: x[x.length - 1] ?? 0 });
  };
  return (
    <figure class="plot">
      <figcaption>
        <span class="plot-title">{title}</span>
        <button type="button" aria-pressed={logX} onClick={() => setLogX(!logX)}>
          Log x
        </button>
        <button type="button" aria-pressed={logY} onClick={() => setLogY(!logY)}>
          Log y
        </button>
        <button type="button" onClick={reset} title="Or double-click the plot">
          Reset zoom
        </button>
        <a href={src} download>
          JSON
        </a>
      </figcaption>
      <div class="plot-canvas" ref={box} />
    </figure>
  );
}

export function mountPlot(el: HTMLElement) {
  render(<Plot src={el.dataset.plot ?? ""} caption={el.dataset.caption ?? ""} />, el);
}
