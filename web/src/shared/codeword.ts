// The send codeword: typing, pasting or dictating it into a draft sends the
// draft without it. It is a browser preference, kept in localStorage.

export interface Codeword {
  on: boolean;
  prefix: string;
  phrase: string;
}

const key = "exo.codeword";
export const defaultCodeword: Codeword = { on: true, prefix: "computer", phrase: "send message" };

export function codeword(): Codeword {
  try {
    const saved = JSON.parse(localStorage.getItem(key) ?? "null") as Partial<Codeword> | null;
    if (!saved || typeof saved !== "object") return defaultCodeword;
    return {
      on: typeof saved.on === "boolean" ? saved.on : defaultCodeword.on,
      prefix: typeof saved.prefix === "string" ? saved.prefix : defaultCodeword.prefix,
      phrase: typeof saved.phrase === "string" ? saved.phrase : defaultCodeword.phrase,
    };
  } catch {
    return defaultCodeword;
  }
}

// setCodeword saves a choice, or forgets it given null.
export function setCodeword(c: Codeword | null) {
  if (c) localStorage.setItem(key, JSON.stringify(c));
  else localStorage.removeItem(key);
}

// Case, spacing and punctuation don't count, so "Computer, send message." matches.
const ignored = /[\s\p{P}]/u;

// normalize keeps the counted characters, lowercased, with the span of the
// original text each code unit came from.
function normalize(text: string) {
  let out = "";
  const from: number[] = [];
  const to: number[] = [];
  let i = 0;
  for (const ch of text) {
    if (!ignored.test(ch)) {
      for (const unit of ch.toLowerCase()) {
        out += unit;
        from.push(i);
        to.push(i + ch.length);
      }
    }
    i += ch.length;
  }
  return { out, from, to };
}

// withoutCodeword returns the draft with the codeword taken out, or null when
// it doesn't contain one. Spaces before it and punctuation after it go too.
export function withoutCodeword(text: string, c: Codeword): string | null {
  const word = normalize(c.prefix + c.phrase).out;
  if (!c.on || !word) return null;
  const n = normalize(text);
  const at = n.out.indexOf(word);
  if (at < 0) return null;
  let start = n.from[at] ?? 0;
  let end = n.to[at + word.length - 1] ?? text.length;
  while (start > 0 && /\s/.test(text[start - 1] ?? "")) start--;
  while (end < text.length && ignored.test(text[end] ?? "")) end++;
  const before = text.slice(0, start);
  const after = text.slice(end).trimStart();
  return before && after ? `${before} ${after}` : before + after;
}
