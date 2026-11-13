# Dictation behavior

Dictation shortcuts are opt-in and saved per browser in Settings → Models → Dictation. The shortcut targets the
focused or last-focused composer (first visible composer if neither exists). Its second press waits for
all transcription before sending; failed transcription keeps the draft. Clicking the mic only stops,
without sending. Navigation or unmounting must never submit a dictation draft.

## Apple speech on macOS 26

On a server running macOS 26 or later on Apple silicon, **Settings → Models → Dictation** offers
**Apple speech (macOS 26+)**. It uses SpeechAnalyzer and SpeechTranscriber on the server's Mac,
including when a browser connects from another device. Audio is never sent to a cloud recognizer.
Parakeet remains the default; other servers do not offer the Apple provider.

First use compiles the bundled Swift helper with Xcode Command Line Tools and a macOS 26 SDK
(`xcode-select --install` if needed), caching it under `~/.exo/cache/apple-speech` (or `EXO_HOME`).
Apple downloads missing language assets once and manages them system-wide. A first clip may take
several minutes; Apple requests allow up to ten minutes, including setup. Failed setup can be retried.
No API key or server URL is needed. The language field accepts a locale such as `en-US`; leave it
empty to use the Mac's system language. Unsupported languages report an error without falling back.

Each clip uses a private temporary WAV, deleted after the helper exits, and counts as a free speech
flow call. The browser still owns microphone permission, voice detection and draft insertion.
SpeechAnalyzer needs no SFSpeechRecognizer authorization or access to the Mac's microphone.

The Swift source is exempt from exo's language checks because those checks have no Swift toolchain.
Validate it natively with `xcrun swiftc -parse-as-library -O internal/applespeech/speech.swift -o /tmp/exo-apple-speech`,
then run `/tmp/exo-apple-speech /path/to/clip.wav en-US`; stdout should contain only the transcript.
