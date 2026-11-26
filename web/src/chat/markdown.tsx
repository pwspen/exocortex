import DOMPurify from "dompurify";
import katex from "katex";
import { Marked, Renderer, type TokenizerExtension, type Tokens } from "marked";
import { render } from "preact";
import { useEffect, useMemo, useRef } from "preact/hooks";
import "katex/dist/katex.min.css";
import "uplot/dist/uPlot.min.css";
import "./markdown.css";
import "./plot.css";

const escapeHTML = (text: string) =>
  text.replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;").replace(/"/g, "&quot;");

export function imageSource(chatId: string, source: string) {
  if (/^(https?:|data:|\/api\/)/i.test(source)) return source;
  return `/api/chats/${chatId}/local-image?path=${encodeURIComponent(source)}`;
}

function escaped(text: string, at: number) {
  let slashes = 0;
  while (at > 0 && text[--at] === "\\") slashes++;
  return slashes % 2 === 1;
}

function mathToken(src: string, block: boolean) {
  const opening = block ? /^( {0,3})(\$\$|\\\[)/.exec(src) : /^(\$\$|\$|\\\(|\\\[)/.exec(src);
  if (!opening) return;
  const delimiter = opening[block ? 2 : 1];
  if (!delimiter) return;
  const from = opening[0].length;
  const end = delimiter === "\\(" ? "\\)" : delimiter === "\\[" ? "\\]" : delimiter;
  const display = delimiter === "$$" || delimiter === "\\[";
  if (delimiter === "$" && /^\s/.test(src.slice(from))) return;
  let to = src.indexOf(end, from);
  while (to >= 0 && escaped(src, to)) to = src.indexOf(end, to + end.length);
  // A single-dollar expression stays on one line and cannot close at a price's dollar sign.
  if (delimiter === "$") {
    if (to >= 0 && (/\s$|\n/.test(src.slice(from, to)) || /[\d$]/.test(src[to + 1] ?? ""))) return;
    if (to < 0 && /^\d/.test(src.slice(from))) return;
  }
  const complete = to >= 0;
  // Preserve unfinished TeX literally until its closing delimiter arrives.
  if (!complete) to = display ? src.length : src.indexOf("\n", from);
  if (to < 0) to = src.length;
  const raw = src.slice(0, to + (complete ? end.length : 0));
  return { type: block ? "blockMath" : "math", raw, text: src.slice(from, to), display, complete };
}

function mathHTML(token: Tokens.Generic) {
  const tag = token.type === "blockMath" ? "div" : "span";
  let html: string;
  try {
    if (!token.complete || token.text.length > 20000) throw new Error("Incomplete or oversized equation");
    html = katex.renderToString(token.text, {
      displayMode: token.display,
      throwOnError: true,
      trust: false,
      strict: "ignore",
      maxSize: 20,
      maxExpand: 1000,
    });
  } catch {
    return `<${tag} class="math-source">${escapeHTML(token.raw)}</${tag}>`;
  }
  return token.display
    ? `<${tag} class="math-display" tabindex="0" role="region" aria-label="Equation">${html}</${tag}>`
    : `<span class="math-inline">${html}</span>`;
}

const extensions = [
  {
    name: "blockMath",
    level: "block",
    start: (src: string) => src.search(/^ {0,3}(?:\$\$|\\\[)/m),
    tokenizer: (src: string) => mathToken(src, true),
    renderer: mathHTML,
  },
  {
    name: "math",
    level: "inline",
    start: (src: string) => src.search(/\$|\\[([]/),
    tokenizer(src: string) {
      if (!this.lexer.state.inRawBlock) return mathToken(src, false);
    },
    renderer: mathHTML,
  },
  {
    name: "citation",
    level: "inline",
    start: (src: string) => src.indexOf("\uE200cite"),
    tokenizer(src: string) {
      if (this.lexer.state.inRawBlock) return;
      const match = /^\uE200cite(?:\uE202[^\uE201]*)?(?:\uE201|$)/.exec(src);
      if (match) return { type: "citation", raw: match[0] };
    },
    renderer(token: Tokens.Generic) {
      const refs = token.raw
        .replace(/^\uE200cite|\uE201$/g, "")
        .split("\uE202")
        .filter(Boolean)
        .join(", ");
      return `<span class="citation-unavailable" title="${escapeHTML(refs || "Source metadata unavailable")}">[source unavailable]</span>`;
    },
  },
] satisfies (TokenizerExtension & { renderer: (token: Tokens.Generic) => string })[];

// Produces HTML for the renderer and syntax regressions; only Markdown may insert it, after sanitizing.
export function markdownHTML(text: string, chatId = "") {
  const parser = new Marked({
    extensions,
    renderer: {
      image({ href, text }) {
        const src = escapeHTML(chatId ? imageSource(chatId, href) : href);
        // Plots render after sanitizing; see Markdown below.
        if (/\.plot\.json$/i.test(href.split(/[?#]/)[0] ?? "")) {
          return `<span class="md-plot" data-plot="${src}" data-caption="${escapeHTML(text)}"></span>`;
        }
        return `<img src="${src}" alt="${escapeHTML(text)} (image unavailable if missing)">`;
      },
      table(token) {
        const table = Renderer.prototype.table.call(this, token);
        return `<div class="markdown-table" tabindex="0" role="region" aria-label="Table">${table}</div>`;
      },
    },
  });
  return parser.parse(text, { async: false });
}

export function Markdown({ text, chatId = "" }: { text: string; chatId?: string }) {
  const html = useMemo(() => DOMPurify.sanitize(markdownHTML(text, chatId)), [text, chatId]);
  const ref = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const slots = [...(ref.current?.querySelectorAll<HTMLElement>("[data-plot]") ?? [])];
    if (!slots.length) return;
    let live = true;
    import("./plot").then(({ mountPlot }) => live && slots.forEach(mountPlot));
    return () => {
      live = false;
      for (const el of slots) render(null, el);
    };
  }, [html]);
  return <div class="md" ref={ref} dangerouslySetInnerHTML={{ __html: html }} />;
}
