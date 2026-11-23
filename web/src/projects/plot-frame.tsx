import { useLayoutEffect, useRef, useState } from "preact/hooks";

// Measure the actual drawing area so SVG labels stay at reading size at every width.
export function usePlotSize() {
  const ref = useRef<HTMLDivElement>(null);
  const [size, setSize] = useState({ width: 600, height: 250 });
  useLayoutEffect(() => {
    const el = ref.current;
    if (!el) return;
    const observer = new ResizeObserver(([entry]) => {
      if (!entry) return;
      const { width, height } = entry.contentRect;
      if (width && height) setSize({ width, height });
    });
    observer.observe(el);
    return () => observer.disconnect();
  }, []);
  return { ref, ...size };
}
export const panelStyle = { display: "flex", flexDirection: "column", height: "100%", gap: 8 } as const;
export const frameStyle = { position: "relative", flex: "1 0 150px", minWidth: 0 } as const;
export const svgStyle = { position: "absolute", inset: 0, width: "100%", height: "100%" } as const;
export const compact = (count: number) =>
  count.toLocaleString(undefined, { notation: "compact", maximumFractionDigits: 1 });
export function gridTicks(max: number, height: number) {
  const step = Math.max(1, max / Math.max(2, Math.floor(height / 64)));
  const power = 10 ** Math.floor(Math.log10(step));
  const stride = ([1, 2, 5, 10].find((n) => n * power >= step) ?? 10) * power;
  return Array.from({ length: Math.max(1, Math.ceil(max / stride)) + 1 }, (_, i) => i * stride);
}
