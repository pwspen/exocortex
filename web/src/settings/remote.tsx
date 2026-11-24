import { useCallback, useEffect, useState } from "preact/hooks";
import type { RemoteView } from "../shared/api";
import { api } from "../shared/api";
import { fail } from "../shared/events";
import { FieldsSection } from "./fields";

// RemoteSettings sets the public host and, once there is one, shows the
// phone's sign-in link as a QR code. The image is fetched fresh on each save,
// and the token in it never reaches the page as text.
export function RemoteSettings() {
  const [view, setView] = useState<RemoteView | null>(null);
  const [saves, setSaves] = useState(0);
  const load = useCallback(async () => setView(await api<RemoteView>("/api/remote")), []);
  useEffect(() => {
    load().catch(fail);
  }, [load, saves]);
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
    </>
  );
}
