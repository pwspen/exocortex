# Chat plots

Agents show interactive plots by writing a `*.plot.json` spec in the chat worktree and embedding it
like an image: `![caption](out/loss.plot.json)`. The agent briefing (`plotGuide`) describes the format,
so agents need no plotting library and can write it from any language.

```json
{
  "title": "Training loss",
  "kind": "line",
  "x": { "label": "step", "log": false, "time": false, "values": [1, 2, 3] },
  "y": { "label": "loss", "log": true },
  "series": [
    { "name": "train", "y": [0.9, 0.5, 0.2] },
    { "name": "eval", "kind": "points", "x": [1, 3], "y": [1.0, 0.4] }
  ]
}
```

`kind` is `line`, `points` or `bars`, set for the whole plot or per series. A series uses its own `x`,
else `x.values`, else its indices. A null `y` leaves a gap; `x` values can't be null. A time axis takes
Unix seconds. `log` sets the starting scale; the reader can switch either axis.

Capture works like image capture: reads stay inside the worktree. `normalizePlot` checks that the
spec can be drawn and stores a canonical copy that keeps only these fields, named by its hash
beside the chat's images. That copy survives the worktree. A spec that fails validation stays as a
plain local link, so the chat shows "Plot unavailable". Limits: 20 MiB per file, 50 series, a million points.

The web UI renders plot links as slots after sanitizing Markdown, then lazily loads `web/src/chat/plot.tsx`,
which draws with uPlot. Series are merged onto one sorted x. On a log axis, zero and negative values are
left out. Readers can drag to zoom (a box, or one axis when the drag is mostly along it), double-click or
press Reset zoom, toggle log scales, click a legend entry to hide a series, and download the JSON.
Colors come from the theme's accent and language tokens.
