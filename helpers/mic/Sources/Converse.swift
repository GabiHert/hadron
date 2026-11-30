// Conversation mode: the microphone and Hadron's speech through one voice-processing unit, so
// Apple's echo canceller hears what Hadron says and removes it from the microphone. That is what
// lets the user talk over Hadron (barge-in) without Hadron hearing itself.
//
//   hadron-mic converse
//
//   hadron-mic converse [--input UID] [--output UID] [--plain]
//
// --plain, or a worn output (headphones, Bluetooth), skips voice processing: nothing Hadron
// plays reaches the microphone then, and Bluetooth headphones stay out of call mode.
//
// stdout: the microphone as 16 kHz mono s16le, as in record mode.
// stdin:  frames of op (1 byte) · id (u32 LE) · length (u32 LE) · payload.
//         'P' plays the payload, 24 kHz mono s16le; 'S' stops what plays; 'Q' quits.
// stderr: lines starting with "@" are events ("@ready", "@done <id>"); anything else is a log.
import AVFoundation
import Foundation

final class Duplex {
    var engine = AVAudioEngine()
    var player = AVAudioPlayerNode()
    let playFormat = AVAudioFormat(commonFormat: .pcmFormatFloat32, sampleRate: 24000, channels: 1, interleaved: false)!
    let resampler = Resampler()
    let out = FileHandle.standardOutput
    let lock = NSLock()
    /// Engines whose voice processing failed. They are kept, never released: their audio units
    /// still deliver property changes on a queue after a failed start, and a released engine
    /// there crashes the helper (EXC_BAD_ACCESS in AVAudioIOUnit::IOUnitPropertyListener).
    var spent: [(AVAudioEngine, AVAudioPlayerNode)] = []
    /// The microphone's own engine in plain mode; with voice processing it is `engine`.
    var inEngine: AVAudioEngine?

    func event(_ s: String) {
        lock.lock()
        FileHandle.standardError.write(Data("@\(s)\n".utf8))
        lock.unlock()
    }

    func log(_ s: String) {
        lock.lock()
        FileHandle.standardError.write(Data("hadron-mic: \(s)\n".utf8))
        lock.unlock()
    }

    /// Starts with echo cancellation when this Mac's audio devices allow it, and without it
    /// otherwise: voice processing fails to start on some device setups (kAudioUnitErr_
    /// FailedInitialization, -10875), for example with virtual or USB devices beside the built-in
    /// ones. "@ready echo" means Hadron may be talked over; "@ready plain" means Hadron must stop
    /// listening while it speaks (half-duplex).
    func start() {
        let chosenIn = deviceArg("--input"), chosenOut = deviceArg("--output")
        let outID = chosenOut.isEmpty ? defaultOutputID() : (deviceID(uid: chosenOut) ?? defaultOutputID())
        if CommandLine.arguments.contains("--plain") || isWorn(outID) {
            startPlain(input: chosenIn, output: chosenOut)
            return
        }
        // Echo cancellation on the chosen devices (or the system's defaults) first. When the
        // defaults fail, try once more with the default devices named outright: voice processing
        // builds its own device pair, and some setups (virtual or USB devices beside the built-in
        // ones) fail only when it picks the pair itself.
        var tries = [(chosenIn, chosenOut)]
        if chosenIn.isEmpty || chosenOut.isEmpty {
            let pinned = (chosenIn.isEmpty ? defaultUID(input: true) : chosenIn, chosenOut.isEmpty ? defaultUID(input: false) : chosenOut)
            if !pinned.0.isEmpty && !pinned.1.isEmpty { tries.append(pinned) }
        }
        for (i, pair) in tries.enumerated() {
            if i > 0 { fresh() }
            do {
                try configure(echo: true, input: pair.0, output: pair.1)
                event("ready echo")
                return
            } catch {
                log("no echo cancellation\(i > 0 ? " on the default devices" : ""): \(error.localizedDescription)")
                teardown()
            }
        }
        // A fresh engine: one whose voice-processing unit failed to initialise does not recover.
        fresh()
        startPlain(input: chosenIn, output: chosenOut)
    }

    /// Without voice processing the microphone and the speaker get an engine each: a failing
    /// speaker, or the two at different sample rates, then cannot stop the microphone, and the
    /// microphone falls back to the next one that starts.
    func startPlain(input: String, output: String) {
        spent.append((engine, player))
        inEngine = openInput(chosen: input, bufferSize: 1024, event: event, log: log) { buffer in
            let samples = self.resampler.convert(buffer)
            if samples.isEmpty { return }
            samples.withUnsafeBufferPointer { p in self.out.write(Data(buffer: p)) }
        }
        for uid in output.isEmpty ? [""] : [output, ""] {
            let e = AVAudioEngine(), p = AVAudioPlayerNode()
            useDevice(e.outputNode, uid: uid, what: "speaker")
            e.attach(p)
            e.connect(p, to: e.mainMixerNode, format: playFormat)
            e.prepare()
            do {
                try e.start()
                p.play()
                engine = e
                player = p
                event("ready plain")
                return
            } catch {
                log("could not start the speaker \(deviceName(uid: uid)): \(error.localizedDescription)")
                spent.append((e, p))
            }
        }
        fail("could not start the speaker \(deviceName(uid: output))", 1)
    }

    func fresh() {
        spent.append((engine, player))
        engine = AVAudioEngine()
        player = AVAudioPlayerNode()
    }

    func configure(echo: Bool, input inUID: String, output outUID: String) throws {
        let input = engine.inputNode
        // The devices first: voice processing is set up for the devices the units use.
        useDevice(input, uid: inUID, what: "microphone")
        useDevice(engine.outputNode, uid: outUID, what: "speaker")
        if echo {
            try input.setVoiceProcessingEnabled(true)
            // Voice processing ducks other apps' audio by default; keep that to the minimum.
            input.voiceProcessingOtherAudioDuckingConfiguration = AVAudioVoiceProcessingOtherAudioDuckingConfiguration(enableAdvancedDucking: false, duckingLevel: .min)
        }
        let format = input.outputFormat(forBus: 0)
        if format.sampleRate == 0 || format.channelCount == 0 { fail("no microphone is available", 4) }
        engine.attach(player)
        engine.connect(player, to: engine.mainMixerNode, format: playFormat)
        input.installTap(onBus: 0, bufferSize: 1024, format: format) { buffer, _ in
            let samples = self.resampler.convert(buffer)
            if samples.isEmpty { return }
            samples.withUnsafeBufferPointer { p in self.out.write(Data(buffer: p)) }
        }
        engine.prepare()
        try engine.start()
        player.play()
    }

    func teardown() {
        player.stop()
        engine.inputNode.removeTap(onBus: 0)
        engine.stop()
        engine.reset()
        try? engine.inputNode.setVoiceProcessingEnabled(false)
        engine.detach(player)
    }

    func play(_ id: UInt32, _ pcm: Data) {
        let n = pcm.count / 2
        guard n > 0, let buf = AVAudioPCMBuffer(pcmFormat: playFormat, frameCapacity: AVAudioFrameCount(n)) else {
            event("done \(id)")
            return
        }
        buf.frameLength = AVAudioFrameCount(n)
        let dst = buf.floatChannelData![0]
        pcm.withUnsafeBytes { raw in
            let src = raw.bindMemory(to: Int16.self)
            for i in 0..<n { dst[i] = Float(Int16(littleEndian: src[i])) / 32768 }
        }
        if !player.isPlaying { player.play() }
        player.scheduleBuffer(buf, completionCallbackType: .dataPlayedBack) { _ in self.event("done \(id)") }
    }

    /// Stops within one buffer; the stopped buffer's completion still reports done.
    func stopPlayback() {
        player.stop()
        player.play()
    }

    func quit() -> Never {
        player.stop()
        if let e = inEngine {
            e.inputNode.removeTap(onBus: 0)
            e.stop()
        } else {
            engine.inputNode.removeTap(onBus: 0)
        }
        engine.stop()
        exit(0)
    }
}

func readExact(_ h: FileHandle, _ n: Int) -> Data? {
    var d = Data()
    while d.count < n {
        let chunk = h.readData(ofLength: n - d.count)
        if chunk.isEmpty { return nil }
        d.append(chunk)
    }
    return d
}

func u32(_ d: Data, _ at: Int) -> UInt32 {
    return d.subdata(in: at..<at + 4).withUnsafeBytes { $0.loadUnaligned(as: UInt32.self) }.littleEndian
}

func runConverse() -> Never {
    guard allowed() else { fail("microphone permission is denied", 2) }
    let duplex = Duplex()
    duplex.start()
    signal(SIGTERM, SIG_IGN)
    let term = DispatchSource.makeSignalSource(signal: SIGTERM, queue: .main)
    term.setEventHandler { duplex.quit() }
    term.resume()
    DispatchQueue.global().async {
        let input = FileHandle.standardInput
        while true {
            guard let head = readExact(input, 9) else { DispatchQueue.main.async { duplex.quit() }; return }
            let op = head[head.startIndex]
            let id = u32(head, head.startIndex + 1)
            let n = Int(u32(head, head.startIndex + 5))
            var payload = Data()
            if n > 0 {
                guard let p = readExact(input, n) else { DispatchQueue.main.async { duplex.quit() }; return }
                payload = p
            }
            switch op {
            case UInt8(ascii: "P"): DispatchQueue.main.async { duplex.play(id, payload) }
            case UInt8(ascii: "S"): DispatchQueue.main.async { duplex.stopPlayback() }
            case UInt8(ascii: "Q"): DispatchQueue.main.async { duplex.quit() }
            default: break
            }
        }
    }
    dispatchMain()
}
