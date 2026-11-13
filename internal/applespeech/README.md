# applespeech

Apple's on-device SpeechAnalyzer bridge for macOS 26 and later on Apple silicon.
The caller supplies the cache directory and WAV audio; this package never reads app settings.
The embedded Swift helper owns Speech framework calls and is compiled lazily with the host SDK.
Keep stdout for transcript text and diagnostics on stderr. Never fall back to cloud recognition.
Tests use fake compiler and helper processes; native validation requires a Mac with the macOS 26 SDK.
