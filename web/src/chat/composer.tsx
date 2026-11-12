import type { RefObject } from "preact";
import { useEffect, useLayoutEffect, useRef, useState } from "preact/hooks";
import type { Attachment, Chat, ContextItem, Slot } from "../shared/api";
import { readImage } from "../shared/api";
import { fail } from "../shared/events";
import { dictationHotkey, matchesHotkey } from "../speech/hotkey";
import { Dictation, type MicState } from "../speech/stt";
import { type EffortControl, EffortSlider } from "./effort";
import { addItem, ContextTray, pathMime, repoPath, type TrayTarget } from "./tray";
import "./composer.css";

// Unsent text is kept in localStorage so it survives a reload. Images only last until
// then, because they can overflow its quota.
const draftImages = new Map<string, Attachment[]>();
let focusedComposer: HTMLElement | null = null;

// cacheExpired is true when replying would rewrite a large history: Claude
// Code's prompt cache lasts an hour after the last model call.
export function cacheExpired(c: Chat): boolean {
  return (c.context ?? 0) >= 50_000 && !!c.context_at && Date.now() - c.context_at > 60 * 60_000;
}

// canSend is true when a draft has something in it (text, images, or picked
// proposal options), no turn is live, and nothing is still saving. Enter also
// waits for dictation to finish transcribing.
export function canSend(d: {
  text: string;
  images: Attachment[];
  status?: string;
  picked: number;
  saving: boolean;
}): boolean {
  return !d.saving && !d.status && (!!d.text.trim() || d.images.length > 0 || d.picked > 0);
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
  effortControl?: EffortControl;
  // tray turns on the context tray, starting from defaults.
  tray?: TrayTarget & { defaults: ContextItem[] };
  // picked is how many proposed options are selected. Any lets Send go without text.
  picked?: number;
  // focus moves the cursor into the box each time it changes to a new truthy value.
  focus?: unknown;
  actions?: { label: string; value: string; disabled?: boolean }[];
  onSend: (text: string, images: Attachment[], context: ContextItem[], action?: string) => Promise<void>;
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
  useLayoutEffect(() => {
    const el = box.current;
    if (!el) return;
    const resize = () => {
      el.style.height = "auto";
      el.style.height = `${el.scrollHeight}px`;
    };
    resize();
    // Wrapping changes when the pane changes width, even without a text edit.
    let width = el.clientWidth;
    const observer = new ResizeObserver(() => {
      if (el.clientWidth === width) return;
      width = el.clientWidth;
      resize();
    });
    observer.observe(el);
    addEventListener("resize", resize);
    return () => {
      observer.disconnect();
      removeEventListener("resize", resize);
    };
  }, [text]);
  useEffect(() => {
    if (text) localStorage.setItem(key, text);
    else localStorage.removeItem(key);
    draftImages.set(key, images);
  }, [key, text, images]);
  useEffect(() => {
    if (JSON.stringify(items) === JSON.stringify(defaults)) localStorage.removeItem(ctxKey);
    else localStorage.setItem(ctxKey, JSON.stringify(items));
  }, [ctxKey, items]);
  useEffect(() => {
    if (props.focus) box.current?.focus();
  }, [props.focus]);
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
  // sending is set the moment a send starts. State would only show it after a
  // render, and a second Enter can land before that.
  const sending = useRef(false);
  // There's no send button: Enter sends, and so does the dictation shortcut.
  // The draft clears at once rather than when the server answers, and comes
  // back if the send fails.
  const send = async (action?: string) => {
    const draft = { text: draftText.current, images, status: props.status, picked: props.picked ?? 0 };
    if (
      sending.current ||
      !canSend({ ...draft, picked: action ? 1 : draft.picked, saving: busy || effortBusy })
    )
      return;
    sending.current = true;
    setBusy(true);
    const context = props.tray ? items : [];
    // Sending can navigate away, and an unmounted composer can't clear these through state.
    localStorage.removeItem(key);
    localStorage.removeItem(ctxKey);
    draftImages.delete(key);
    updateText("");
    setImages([]);
    setItems(defaults);
    try {
      if (action) await props.onSend(draft.text, draft.images, context, action);
      else await props.onSend(draft.text, draft.images, context);
    } catch (e) {
      fail(e);
      // Restored where nothing new was started meanwhile, through storage too
      // in case the composer is gone.
      if (!draftText.current && draft.text) {
        updateText(draft.text);
        localStorage.setItem(key, draft.text);
      }
      if (!draftImages.get(key)?.length && draft.images.length > 0) {
        setImages(draft.images);
        draftImages.set(key, draft.images);
      }
      if (!localStorage.getItem(ctxKey)) setItems(items);
    } finally {
      sending.current = false;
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
            {[{ name: "auto", agent: "Auto", model: "Most short-term quota remaining" }, ...props.roster].map(
              (s) => (
                <button
                  key={s.name}
                  type="button"
                  class={`pill ${props.slot === s.name ? "on" : ""}`}
                  title={`${s.agent}: ${s.model}`}
                  onClick={() => props.onSlot?.(s.name)}
                >
                  {s.name}
                </button>
              ),
            )}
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
        {props.actions?.map((action) => (
          <button
            type="button"
            class="btn"
            key={action.value}
            disabled={busy || effortBusy || !!props.status || action.disabled}
            onClick={() => void send(action.value)}
          >
            {action.label}
          </button>
        ))}
        <span class="spacer" />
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
      </div>
    </section>
  );
}
