import type { RefObject } from "preact";
import { useEffect, useRef, useState } from "preact/hooks";
import type { Attachment, Chat, ContextItem, Slot } from "./api";
import { readImage } from "./api";
import { type EffortControl, EffortSlider } from "./effort";
import { dictationHotkey, matchesHotkey } from "./hotkey";
import { Dictation, type MicState } from "./stt";
import { addItem, ContextTray, pathMime, repoPath, type TrayTarget } from "./tray";
import { fail } from "./util";

// Unsent text is kept in localStorage so it survives a reload. Images only last until
// then, because they can overflow its quota.
const draftImages = new Map<string, Attachment[]>();
let focusedComposer: HTMLElement | null = null;

// cacheExpired is true when replying would rewrite a large history: Claude
// Code's prompt cache lasts an hour after the last model call.
export function cacheExpired(c: Chat): boolean {
  return (c.context ?? 0) >= 50_000 && !!c.context_at && Date.now() - c.context_at > 60 * 60_000;
}

const micTitles: Record<MicState, string> = {
  off: "Dictate",
  loading: "Loading the speech model",
  listening: "Listening. Click to stop",
  hearing: "Hearing you. Click to stop",
  transcribing: "Transcribing",
};

// Clicking the mic keeps text in the draft. Only the shortcut's stop action
// waits for transcription and submits, and never after unmounting.
function MicButton(props: {
  onText: (text: string) => void;
  onSend: () => Promise<void>;
  onFinishing: (value: boolean) => void;
  composer: RefObject<HTMLElement | null>;
}) {
  const [state, setState] = useState<MicState>("off");
  const [detail, setDetail] = useState("");
  const mic = useRef<Dictation | null>(null);
  const latest = useRef(props);
  latest.current = props;
  const mounted = useRef(true);
  const finishing = useRef(false);
  useEffect(() => {
    mounted.current = true;
    const onKey = (e: KeyboardEvent) => {
      if (!matchesHotkey(e, dictationHotkey())) return;
      const target =
        document.activeElement?.closest(".composer") ??
        (focusedComposer?.isConnected ? focusedComposer : document.querySelector(".composer"));
      if (target !== latest.current.composer.current) return;
      e.preventDefault();
      e.stopImmediatePropagation();
      if (e.repeat || finishing.current) return;
      if (mic.current) {
        finishing.current = true;
        latest.current.onFinishing(true);
        void mic.current
          .finish()
          .then(async (ok) => {
            if (ok && mounted.current) await latest.current.onSend();
          })
          .catch(fail)
          .finally(() => {
            finishing.current = false;
            mic.current = null;
            if (mounted.current) latest.current.onFinishing(false);
          });
      } else toggle();
    };
    addEventListener("keydown", onKey, true);
    return () => {
      mounted.current = false;
      removeEventListener("keydown", onKey, true);
      mic.current?.stop();
    };
  }, []);
  const toggle = () => {
    if (finishing.current) return;
    if (mic.current) {
      mic.current.stop();
      return;
    }
    mic.current = new Dictation(
      (text) => {
        if (mounted.current) latest.current.onText(text);
      },
      (s, d) => {
        if (!mounted.current) return;
        setState(s);
        setDetail(d ?? "");
        if (s === "off" && !finishing.current) mic.current = null;
      },
      fail,
    );
    void mic.current.start();
  };
  const on = state !== "off";
  const title = detail || micTitles[state];
  return (
    <button
      type="button"
      class={`run mic ${on ? "on" : ""} ${state === "hearing" ? "hearing" : ""}`}
      title={title}
      aria-label={title}
      aria-pressed={on}
      onClick={toggle}
    >
      {state === "loading" || state === "transcribing" ? (
        <span class="spin" aria-hidden="true" />
      ) : (
        <svg viewBox="0 0 16 16" aria-hidden="true">
          <rect x="6" y="2" width="4" height="8" rx="2" />
          <path d="M3.5 7.5a4.5 4.5 0 0 0 9 0M8 12v2" fill="none" />
        </svg>
      )}
    </button>
  );
}

export function Composer(props: {
  draft: string;
  roster?: Slot[];
  slot?: string;
  onSlot?: (s: string) => void;
  placeholder: string;
  // status is the agent's run state, "working" or "blocked", while a turn is live.
  status?: string;
  // onStop adds the stop button, enabled while status is set.
  onStop?: () => void;
  // onMode adds the Think / Build switch. Unset mode means Think, not hidden.
  mode?: string;
  onMode?: (implement: boolean) => void;
  effortControl?: EffortControl;
  // tray turns on the context tray, starting from defaults.
  tray?: TrayTarget & { defaults: ContextItem[] };
  onSend: (text: string, images: Attachment[], context: ContextItem[]) => Promise<void>;
}) {
  const key = `exo.draft.${props.draft}`;
  const ctxKey = `exo.ctx.${props.draft}`;
  const defaults = props.tray?.defaults ?? [];
  const [items, setItems] = useState<ContextItem[]>(() => {
    try {
      return JSON.parse(localStorage.getItem(ctxKey) ?? "") as ContextItem[];
    } catch {
      return defaults;
    }
  });
  const [text, setText] = useState(() => localStorage.getItem(key) ?? "");
  const [images, setImages] = useState(() => draftImages.get(key) ?? []);
  const [drag, setDrag] = useState(false);
  const [busy, setBusy] = useState(false);
  const [effortBusy, setEffortBusy] = useState(false);
  const [finishing, setFinishing] = useState(false);
  const composer = useRef<HTMLElement>(null);
  const box = useRef<HTMLTextAreaElement>(null);
  const draftText = useRef(text);
  draftText.current = text;
  const updateText = (value: string) => {
    draftText.current = value;
    setText(value);
  };
  // dictate puts text at the cursor, or at the end if the box isn't focused.
  const dictate = (said: string) => {
    const el = box.current;
    const focused = !!el && document.activeElement === el;
    const cur = draftText.current;
    const at = focused && el ? el.selectionEnd : cur.length;
    const before = cur.slice(0, at);
    const after = cur.slice(at);
    const ins = (before && !/\s$/.test(before) ? " " : "") + said + (after && !/^\s/.test(after) ? " " : "");
    if (focused) requestAnimationFrame(() => el?.setSelectionRange(at + ins.length, at + ins.length));
    updateText(before + ins + after);
  };
  useEffect(() => {
    if (text) localStorage.setItem(key, text);
    else localStorage.removeItem(key);
    draftImages.set(key, images);
  }, [key, text, images]);
  useEffect(() => {
    if (JSON.stringify(items) === JSON.stringify(defaults)) localStorage.removeItem(ctxKey);
    else localStorage.setItem(ctxKey, JSON.stringify(items));
  }, [ctxKey, items]);
  const addPath = async (raw: string) => {
    if (!props.tray) return;
    const path = await repoPath(props.tray, raw);
    if (path) setItems((cur) => addItem(cur, { kind: "file", path }));
    else fail(new Error(`${raw} isn't a file in this repo`));
  };
  const addFiles = async (files: Iterable<File>) => {
    const pics = [...files].filter((f) => f.type.startsWith("image/"));
    const read = await Promise.all(pics.map(readImage));
    setImages((cur) => [...cur, ...read]);
  };
  const canSend = !busy && !effortBusy && !props.status && !finishing && (!!text.trim() || images.length > 0);
  const spinning = busy || props.status === "working";
  const goTitle =
    props.status === "working"
      ? "The agent is working"
      : props.status === "blocked"
        ? "The agent is waiting on you"
        : busy
          ? "Sending"
          : "Send (Enter)";
  const send = async () => {
    if (busy || effortBusy || props.status || (!draftText.current.trim() && images.length === 0)) return;
    setBusy(true);
    try {
      await props.onSend(draftText.current, images, props.tray ? items : []);
      // Sending can navigate away, and an unmounted composer can't clear these through state.
      localStorage.removeItem(key);
      localStorage.removeItem(ctxKey);
      draftImages.delete(key);
      updateText("");
      setImages([]);
      setItems(defaults);
    } catch (e) {
      fail(e);
    } finally {
      setBusy(false);
    }
  };
  return (
    <section
      ref={composer}
      onFocusIn={() => {
        focusedComposer = composer.current;
      }}
      onPointerDown={() => {
        focusedComposer = composer.current;
      }}
      aria-label="Message"
      class={`composer ${drag ? "drag" : ""}`}
      onDragOver={(e) => {
        e.preventDefault();
        setDrag(true);
      }}
      onDragLeave={() => setDrag(false)}
      onDrop={(e) => {
        e.preventDefault();
        setDrag(false);
        const path = e.dataTransfer?.getData(pathMime);
        if (path) void addPath(path).catch(fail);
        else void addFiles(e.dataTransfer?.files ?? []);
      }}
    >
      {props.tray && <ContextTray target={props.tray} items={items} setItems={setItems} />}
      {images.length > 0 && (
        <div class="thumbs">
          {images.map((img, i) => (
            <button
              key={img.data.slice(0, 40)}
              type="button"
              class="pill"
              title="Remove"
              onClick={() => setImages(images.filter((_, j) => j !== i))}
            >
              <img src={`data:${img.mime};base64,${img.data}`} alt="Attachment" />
            </button>
          ))}
        </div>
      )}
      <textarea
        ref={box}
        rows={2}
        value={text}
        placeholder={props.placeholder}
        onInput={(e) => updateText(e.currentTarget.value)}
        onPaste={(e) => void addFiles(e.clipboardData?.files ?? [])}
        onKeyDown={(e) => {
          if (e.key === "Enter" && !e.shiftKey && !finishing) {
            e.preventDefault();
            void send();
          }
        }}
      />
      <div class="row">
        {props.roster && (
          <div class="pills">
            {props.roster.map((s) => (
              <button
                key={s.name}
                type="button"
                class={`pill ${props.slot === s.name ? "on" : ""}`}
                title={`${s.agent}: ${s.model}`}
                onClick={() => props.onSlot?.(s.name)}
              >
                {s.name}
              </button>
            ))}
          </div>
        )}
        {props.effortControl && (
          <EffortSlider
            key={props.effortControl.query}
            {...props.effortControl}
            disabled={busy || !!props.status}
            onBusy={setEffortBusy}
          />
        )}
        <span class="spacer" />
        {props.onMode && (
          <button
            type="button"
            class={`switch${props.mode === "implement" ? " on" : ""}`}
            role="switch"
            aria-checked={props.mode === "implement"}
            aria-label="Build mode"
            title={
              props.mode === "implement"
                ? "Build: the agent edits files and commits before each turn ends"
                : "Think: the agent reads and discusses but doesn't edit"
            }
            onClick={() => props.onMode?.(props.mode !== "implement")}
          >
            <span class="mode-icon think" title="Think" aria-hidden="true">
              <svg viewBox="0 0 24 24" aria-hidden="true">
                <path d="M12 18V5a3 3 0 0 0-5.8-1A4 4 0 0 0 3 10a4 4 0 0 0 .5 7A4 4 0 0 0 12 18Zm0 0V5a3 3 0 0 1 5.8-1A4 4 0 0 1 21 10a4 4 0 0 1-.5 7A4 4 0 0 1 12 18ZM8 8c0 2-1 3-3 3m11-3c0 2 1 3 3 3M7 16c2 0 3 1 3 3m7-3c-2 0-3 1-3 3" />
              </svg>
            </span>
            <span class="knob" aria-hidden="true" />
            <span class="mode-icon build" title="Build" aria-hidden="true">
              <svg viewBox="0 0 24 24" aria-hidden="true">
                <path d="m14 13-8 8a2.1 2.1 0 0 1-3-3l8-8m-2-3 6-6 7 7-6 6zM12 4l7 7" />
              </svg>
            </span>
          </button>
        )}
        <MicButton onText={dictate} onSend={send} onFinishing={setFinishing} composer={composer} />
        {props.onStop && (
          <button
            type="button"
            class="run stop"
            title={props.status ? "Stop the agent" : "Nothing is running"}
            aria-label="Stop"
            disabled={!props.status}
            onClick={props.onStop}
          >
            <svg viewBox="0 0 16 16" aria-hidden="true">
              <rect x="4" y="4" width="8" height="8" rx="1.5" />
            </svg>
          </button>
        )}
        <button
          type="button"
          class={`run go ${spinning ? "spinning" : ""} ${props.status === "blocked" ? "blocked" : ""}`}
          title={goTitle}
          aria-label={goTitle}
          aria-busy={spinning}
          disabled={!canSend}
          onClick={send}
        >
          {spinning ? (
            <span class="spin" aria-hidden="true" />
          ) : (
            <svg viewBox="0 0 16 16" aria-hidden="true">
              <path d="M8 13V3M3.5 7.5 8 3l4.5 4.5" fill="none" />
            </svg>
          )}
        </button>
      </div>
    </section>
  );
}
