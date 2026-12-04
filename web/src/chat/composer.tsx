import { useEffect, useLayoutEffect, useRef, useState } from "preact/hooks";
import type { Attachment, Chat, ContextItem, Slot } from "../shared/api";
import { readImage } from "../shared/api";
import { codeword, withoutCodeword } from "../shared/codeword";
import { fail } from "../shared/events";
import { runnerList } from "../shared/runners";
import { SlotPicker } from "../shared/slots";
import { type EffortControl, EffortSlider } from "./effort";
import { addItem, ContextTray, pathMime, repoPath, type TrayTarget } from "./tray";
import "./composer.css";

// Unsent text is kept in localStorage so it survives a reload. Images only last until
// then, because they can overflow its quota.
const draftImages = new Map<string, Attachment[]>();

export function restoreDraft(
  draft: string,
  { text, images, context }: { text: string; images: Attachment[]; context: ContextItem[] },
): boolean {
  const key = `exo.draft.${draft}`;
  const ctxKey = `exo.ctx.${draft}`;
  if (localStorage.getItem(key) || draftImages.get(key)?.length || localStorage.getItem(ctxKey)) return false;
  if (text) localStorage.setItem(key, text);
  if (images.length) draftImages.set(key, images);
  localStorage.setItem(ctxKey, JSON.stringify(context));
  return true;
}

// cacheExpired is true when replying would rewrite a large history: Claude
// Code's prompt cache lasts an hour after the last model call.
export function cacheExpired(c: Chat): boolean {
  return (c.context ?? 0) >= 50_000 && !!c.context_at && Date.now() - c.context_at > 60 * 60_000;
}

// canSend is true when a draft has something in it (text, images, or picked
// proposal options), no turn is live, and nothing is still saving.
export function canSend(d: {
  text: string;
  images: Attachment[];
  status?: string;
  picked: number;
  saving: boolean;
}): boolean {
  return !d.saving && !d.status && (!!d.text.trim() || d.images.length > 0 || d.picked > 0);
}

export function Composer(props: {
  draft: string;
  roster?: Slot[];
  slot?: string;
  onSlot?: (s: string) => void;
  // runner, with onRunner, adds a picker of where a new chat runs; "" follows the default.
  runner?: string;
  onRunner?: (r: string) => void;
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
  // codeword is set when the send codeword sent the draft.
  onSend: (
    text: string,
    images: Attachment[],
    context: ContextItem[],
    action?: string,
    codeword?: boolean,
  ) => Promise<void>;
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
  const box = useRef<HTMLTextAreaElement>(null);
  const composition = useRef<{ initial?: string; ended: boolean } | null>(null);
  const draftText = useRef(text);
  draftText.current = text;
  const updateText = (value: string) => {
    draftText.current = value;
    setText(value);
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
  // There's no send button: Enter sends, and so does the codeword. The draft clears at once rather than when the server answers, and comes
  // back if the send fails.
  const accepts = (action?: string) =>
    !sending.current &&
    canSend({
      text: draftText.current,
      images,
      status: props.status,
      picked: action ? 1 : (props.picked ?? 0),
      saving: busy || effortBusy,
    });
  const send = async (action?: string, codeword?: boolean) => {
    const draft = { text: draftText.current, images, status: props.status, picked: props.picked ?? 0 };
    if (composition.current || !accepts(action)) return;
    sending.current = true;
    setBusy(true);
    const context = props.tray ? items : [];
    // Sending can navigate away, and an unmounted composer can't clear these through state.
    localStorage.removeItem(key);
    localStorage.removeItem(ctxKey);
    draftImages.delete(key);
    if (box.current) box.current.value = "";
    updateText("");
    setImages([]);
    setItems(defaults);
    try {
      if (action) await props.onSend(draft.text, draft.images, context, action);
      else if (codeword) await props.onSend(draft.text, draft.images, context, undefined, true);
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
  const edited = (value: string) => {
    // Only edits trigger the codeword, never a draft restored on load.
    const initial = composition.current?.initial;
    composition.current = null;
    const rest = value === initial ? null : withoutCodeword(value, codeword());
    updateText(rest ?? value);
    if (rest !== null) void send(undefined, true);
  };
  const latestEdit = useRef(edited);
  latestEdit.current = edited;
  // discard is set after the codeword sends mid-composition. Dictation would
  // otherwise commit its text into the cleared box, so input is dropped until
  // the composition ends and a moment passes, or a few seconds at most.
  const discard = useRef<object | null>(null);
  const endDiscard = (token: object, ms: number) =>
    setTimeout(() => {
      if (discard.current === token) discard.current = null;
    }, ms);
  const drop = (input: HTMLTextAreaElement) => {
    input.value = "";
    updateText("");
  };
  // composing checks text still being composed, so dictating the codeword
  // sends at once instead of when dictation commits.
  const composing = (input: HTMLTextAreaElement) => {
    const value = input.value;
    const rest = value === composition.current?.initial ? null : withoutCodeword(value, codeword());
    updateText(rest ?? value);
    if (rest === null) return;
    // Rewriting the box would disturb the composition, so a draft that can't send keeps the codeword for now.
    if (!accepts()) return updateText(value);
    const token = {};
    discard.current = token;
    endDiscard(token, 5000);
    composition.current = null;
    void send(undefined, true);
    // Moving focus away ends dictation; what it commits on the way out is dropped.
    input.blur();
    input.focus();
  };
  return (
    <section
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
        onCompositionStart={(e) => {
          composition.current = { initial: e.currentTarget.value, ended: false };
        }}
        onCompositionEnd={(e) => {
          const input = e.currentTarget;
          if (discard.current) {
            composition.current = null;
            drop(input);
            endDiscard(discard.current, 250);
            return;
          }
          // The final input can arrive on either side of compositionend.
          // Let it handle the edit if it follows, otherwise read the committed value.
          const ending = { initial: composition.current?.initial, ended: true };
          composition.current = ending;
          setTimeout(() => {
            if (box.current === input && composition.current === ending) latestEdit.current(input.value);
          }, 0);
        }}
        onInput={(e) => {
          if (discard.current) return drop(e.currentTarget);
          if (e.isComposing || composition.current?.ended === false) return composing(e.currentTarget);
          edited(e.currentTarget.value);
        }}
        onPaste={(e) => void addFiles(e.clipboardData?.files ?? [])}
        onKeyDown={(e) => {
          if (e.key === "Enter" && !e.shiftKey && !e.isComposing && !composition.current) {
            e.preventDefault();
            void send();
          }
        }}
      />
      <div class="row">
        {props.roster && (
          <SlotPicker
            name={`slot-${props.draft}`}
            roster={props.roster}
            value={props.slot ?? ""}
            onChange={(s) => props.onSlot?.(s)}
          />
        )}
        {props.onRunner && runnerList().length > 1 && (
          <select
            class="runner-pick"
            aria-label="Where the chat runs"
            title="Where this chat runs. Default follows the project, then Settings → Machines."
            value={props.runner ?? ""}
            onChange={(e) => props.onRunner?.(e.currentTarget.value)}
          >
            <option value="">Default runner</option>
            {runnerList().map((r) => (
              <option key={r.id} value={r.id}>
                {r.id === "host" ? "Here" : `In a ${r.short}`}
              </option>
            ))}
          </select>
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
