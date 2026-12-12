import { useState } from "preact/hooks";
import { Switch } from "../shared/controls";
import { previewAutoOpen, setPreviewAutoOpen } from "../shared/preview";

// PreviewSettings decides whether this device opens a tab when a chat's
// preview server comes up. Saved in this browser only.
export function PreviewSettings() {
  const [on, setOn] = useState(previewAutoOpen);
  return (
    <div class="fields">
      <h2>Preview tabs</h2>
      <p class="sub">
        A chat's preview server is the project's web interface, reachable from every device on your tailnet.
        Open a tab here whenever one comes up. Saved in this browser only; a browser may still block a tab
        opened without a click, and the chat header always links to it.
      </p>
      <Switch
        on={on}
        label="Open a tab when a chat's preview comes up"
        toggle={(next) => {
          setPreviewAutoOpen(next);
          setOn(next);
        }}
      />
    </div>
  );
}
