import { useState } from "preact/hooks";
import { type Codeword, codeword, defaultCodeword, setCodeword } from "../shared/codeword";
import { FieldRow, Switch } from "../shared/controls";

// CodewordSettings edits the send codeword, which belongs to this browser.
export function CodewordSettings() {
  const [c, setC] = useState<Codeword>(codeword);
  const change = (next: Codeword) => {
    setC(next);
    setCodeword(next);
  };
  const phrase = `${c.prefix} ${c.phrase}`.trim();
  return (
    <div class="fields">
      <h2>Send codeword</h2>
      <p class="sub">
        Typing, pasting or dictating the codeword into a message box sends the draft without it. Case, spacing
        and punctuation don't matter. Saved in this browser only.
      </p>
      <Switch
        on={c.on}
        label="Send when a draft contains the codeword"
        toggle={(on) => change({ ...c, on })}
      />
      <FieldRow id="codeword-prefix" label="Prefix">
        <input
          id="codeword-prefix"
          class="field text"
          value={c.prefix}
          onInput={(e) => change({ ...c, prefix: e.currentTarget.value })}
        />
      </FieldRow>
      <FieldRow id="codeword-phrase" label="Phrase">
        <input
          id="codeword-phrase"
          class="field text"
          value={c.phrase}
          onInput={(e) => change({ ...c, phrase: e.currentTarget.value })}
        />
      </FieldRow>
      <p class="sub">{phrase ? `Say or type “${phrase}” to send.` : "Add a phrase to use the codeword."}</p>
      <button
        type="button"
        class="btn"
        onClick={() => {
          setCodeword(null);
          setC(defaultCodeword);
        }}
      >
        Reset to default
      </button>
    </div>
  );
}
