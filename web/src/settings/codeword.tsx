import { useState } from "preact/hooks";
import { type Codeword, codeword, defaultCodeword, setCodeword } from "../shared/codeword";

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
      <label class="row">
        <input
          type="checkbox"
          checked={c.on}
          onChange={(e) => change({ ...c, on: e.currentTarget.checked })}
        />
        Send when a draft contains the codeword
      </label>
      <div class="row">
        <label class="fields-name" htmlFor="codeword-prefix">
          Prefix
        </label>
        <input
          id="codeword-prefix"
          class="field text"
          value={c.prefix}
          onInput={(e) => change({ ...c, prefix: e.currentTarget.value })}
        />
      </div>
      <div class="row">
        <label class="fields-name" htmlFor="codeword-phrase">
          Phrase
        </label>
        <input
          id="codeword-phrase"
          class="field text"
          value={c.phrase}
          onInput={(e) => change({ ...c, phrase: e.currentTarget.value })}
        />
      </div>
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
