import { useCallback, useEffect, useState } from "preact/hooks";
import type { RemoteView } from "../shared/api";
import { api } from "../shared/api";
import { fail } from "../shared/events";
import { FieldsSection } from "./fields";

// RemoteSettings sets the public host and, once there is one, shows the
// phone's sign-in link as a QR code and the voice token for a Siri Shortcut.
// The sign-in image is fetched fresh on each save, and the token in it never
// reaches the page as text. The voice token does: it opens only the voice
// routes and has to be pasted into the shortcut.
export function RemoteSettings() {
  const [view, setView] = useState<RemoteView | null>(null);
  const [saves, setSaves] = useState(0);
  const [copied, setCopied] = useState(false);
  const load = useCallback(async () => setView(await api<RemoteView>("/api/remote")), []);
  useEffect(() => {
    load().catch(fail);
  }, [load, saves]);
  const reset = async () => {
    setView(await api<RemoteView>("/api/remote/voice/reset", "POST"));
    setSaves((n) => n + 1);
  };
  const copy = async () => {
    if (!view) return;
    await navigator.clipboard.writeText(view.voice_token);
    setCopied(true);
    setTimeout(() => setCopied(false), 1500);
  };
  return (
    <>
      <FieldsSection id="remote" onSaved={() => setSaves((n) => n + 1)} />
      {view?.host && (
        <div class="fields remote-signin">
          <h2>Sign the phone in</h2>
          <p class="sub">
            Install Tailscale on the phone and connect it to the same tailnet, then scan this with its camera.
            The link sets the sign-in cookie once, like <code>exo open</code> does here. Add the page to the
            home screen for an app of its own. <code>exo open --remote</code> prints the same code in a
            terminal.
          </p>
          <img
            class="remote-qr"
            src={`/api/remote/signin.png?v=${saves}`}
            width={320}
            height={320}
            alt={`Sign-in QR code for https://${view.host}/`}
          />
          <p class="sub">https://{view.host}/</p>
        </div>
      )}
      {view?.host && (
        <div class="fields remote-signin">
          <h2>Voice from a Siri Shortcut</h2>
          <p class="sub">
            A shortcut lets you use exo with the phone in your pocket: Siri asks what you want, exo acts on it
            and Siri speaks the answer. This token opens only the voice routes, so a shortcut never holds the
            sign-in token. Scan it or copy it, then build the shortcut below.
          </p>
          <img
            class="remote-qr"
            src={`/api/remote/voice.png?v=${saves}`}
            width={320}
            height={320}
            alt="Voice token as a QR code"
          />
          <p class="sub remote-token">
            <code>{view.voice_token}</code>
          </p>
          <div class="row">
            <button type="button" class="btn" onClick={() => void copy().catch(fail)}>
              {copied ? "Copied" : "Copy token"}
            </button>
            <button type="button" class="btn danger" onClick={() => void reset().catch(fail)}>
              Reset token
            </button>
          </div>
          <p class="sub">
            Shortcut <b>exo</b>: Ask for Input (Text) → Get Contents of URL, <code>POST</code>{" "}
            <code>https://{view.host}/api/voice/say</code>, header <code>Authorization: Bearer</code> plus the
            token, JSON body with <code>text</code> set to Provided Input → Get Dictionary Value{" "}
            <code>text</code> → Speak Text. Say "Hey Siri, exo" and then "stop", "allow", "deny", "pick two",
            "what's up", "new chat on exocortex, fix the sidebar", "switch to sidebar icons", or anything else
            as a reply to the current chat.
          </p>
          <p class="sub">
            Shortcut <b>exo next</b>: Get Contents of URL, <code>GET</code>{" "}
            <code>https://{view.host}/api/voice/next?wait=25</code> with the same header → Get Dictionary
            Value <code>text</code> → Speak Text. It waits up to 25 seconds for the next thing worth hearing:
            a reply, a question with numbered options, or an approval to allow or deny. Repeat it a few times
            in a loop for a longer wait. The guide has the full recipe.
          </p>
        </div>
      )}
    </>
  );
}
