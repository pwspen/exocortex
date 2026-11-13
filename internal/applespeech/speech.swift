import AVFoundation
import Foundation
import Speech

@main
struct AppleSpeech {
    static func main() async {
        do {
            guard #available(macOS 26, *) else {
                throw failure("Apple speech recognition requires macOS 26 or later.")
            }
            try await transcribe()
        } catch {
            FileHandle.standardError.write(Data((error.localizedDescription + "\n").utf8))
            exit(1)
        }
    }

    static func failure(_ message: String) -> NSError {
        NSError(domain: "exo.apple-speech", code: 1, userInfo: [NSLocalizedDescriptionKey: message])
    }

    @available(macOS 26, *)
    static func transcribe() async throws {
        guard CommandLine.arguments.count == 3 else {
            throw failure("Expected a WAV path and a language (empty for the system language).")
        }
        guard SpeechTranscriber.isAvailable else {
            throw failure("Apple's speech transcription model is unavailable on this Mac.")
        }
        let language = CommandLine.arguments[2]
        let requested = language.isEmpty ? Locale.current : Locale(identifier: language)
        guard let locale = await SpeechTranscriber.supportedLocale(equivalentTo: requested) else {
            throw failure("Apple speech recognition does not support language \(requested.identifier).")
        }
        let transcriber = SpeechTranscriber(locale: locale, preset: .transcription)
        if let request = try await AssetInventory.assetInstallationRequest(supporting: [transcriber]) {
            try await request.downloadAndInstall()
        }

        let analyzer = SpeechAnalyzer(modules: [transcriber])
        // Read results concurrently so analysis cannot stall waiting for its consumer.
        // The transcription preset emits final results only, so none replace earlier text.
        let results = Task {
            var text = ""
            for try await result in transcriber.results {
                text += String(result.text.characters)
            }
            return text
        }
        do {
            let audio = try AVAudioFile(forReading: URL(fileURLWithPath: CommandLine.arguments[1]))
            if let end = try await analyzer.analyzeSequence(from: audio) {
                try await analyzer.finalizeAndFinish(through: end)
            } else {
                await analyzer.cancelAndFinishNow()
            }
            print(try await results.value)
        } catch {
            await analyzer.cancelAndFinishNow()
            results.cancel()
            throw error
        }
    }
}
