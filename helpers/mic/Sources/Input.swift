// Opening a microphone: an engine of its own (no speaker on it), a tap in the device's own
// format, and the next microphone when one fails to start. One engine for the microphone and
// the speaker fails to start (-10875) on some setups, for example when they run at different
// sample rates or the default input is a virtual driver.
import AVFoundation
import Foundation

/// Engines that failed to start. They are kept, never released: their audio units may still
/// deliver property changes on a queue, and a released engine there crashes the helper.
var spentEngines: [AVAudioEngine] = []

/// Starts the first microphone that works, from inputCandidates(chosen:), and taps it. It logs
/// each one that fails, says "@input <name>" for the one in use, and exits with a message
/// naming the device when none starts (code 4 when none has an input channel).
func openInput(chosen: String, bufferSize: AVAudioFrameCount, event: (String) -> Void, log: (String) -> Void, onBuffer: @escaping (AVAudioPCMBuffer) -> Void) -> AVAudioEngine {
    let candidates = inputCandidates(chosen: chosen)
    var firstError = ""
    var anyChannels = false
    for uid in candidates.isEmpty ? [""] : candidates {
        let name = deviceName(uid: uid)
        let engine = AVAudioEngine()
        let input = engine.inputNode
        useDevice(input, uid: uid, what: "microphone")
        let format = input.outputFormat(forBus: 0)
        if format.sampleRate == 0 || format.channelCount == 0 {
            log("the microphone \(name) has no input channel")
            spentEngines.append(engine)
            continue
        }
        anyChannels = true
        // nil: the tap takes the bus's own format, which always matches the hardware.
        input.installTap(onBus: 0, bufferSize: bufferSize, format: nil) { buffer, _ in onBuffer(buffer) }
        engine.prepare()
        do {
            try engine.start()
            event("input \(name)")
            return engine
        } catch {
            let msg = "could not start the microphone \(name): \(error.localizedDescription)"
            log(msg)
            if firstError.isEmpty { firstError = msg }
            input.removeTap(onBus: 0)
            spentEngines.append(engine)
        }
    }
    if !anyChannels { fail("no microphone is available", 4) }
    fail(firstError.isEmpty ? "could not start the microphone" : firstError, 1)
}
