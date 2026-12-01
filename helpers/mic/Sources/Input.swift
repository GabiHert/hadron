// Opening a microphone, so that it starts on any Mac: each device is tried two ways, and the
// next device when both fail.
//
// 1. AVCaptureSession: macOS opens the device by its UID and converts to 16 kHz mono itself, so
//    there is no audio unit, tap or format to negotiate. Meeting-app and remote-desktop drivers
//    that make an audio engine fail (-10875, -10868) work here.
// 2. AVAudioEngine, microphone only: a tap in the format the device runs at, converted to 16 kHz
//    mono afterwards. It does not move an engine to another device and then trust the format it
//    reports (a stale format there fails engine start with -10868); a format that does not match
//    the device is a failure to report, never a tap to install (that would crash the helper).
//
// Every failure names the device, the way and the stage: device, open, session, format,
// converter, tap, engine start, start.
import AVFoundation
import CoreMedia
import Foundation

/// A microphone that is running; stop ends it.
protocol InputHandle: AnyObject {
    func stop()
}

/// What went wrong with one device one way.
struct InputFailure: Error {
    let name: String
    let way: String
    let stage: String
    let message: String
    var line: String { "could not start the microphone \(name) (\(way), \(stage)): \(message)" }
}

/// Engines and sessions that failed: kept, never released, since their audio units may still
/// deliver property changes on a queue and a released one there crashes the helper.
var spentEngines: [AVAudioEngine] = []
var spentInputs: [AnyObject] = []

/// 16 kHz mono signed 16-bit little-endian: what Hadron reads.
let wireSettings: [String: Any] = [
    AVFormatIDKey: kAudioFormatLinearPCM,
    AVSampleRateKey: 16000,
    AVNumberOfChannelsKey: 1,
    AVLinearPCMBitDepthKey: 16,
    AVLinearPCMIsFloatKey: false,
    AVLinearPCMIsBigEndianKey: false,
    AVLinearPCMIsNonInterleaved: false,
]

final class CaptureInput: NSObject, InputHandle, AVCaptureAudioDataOutputSampleBufferDelegate {
    let session = AVCaptureSession()
    let queue = DispatchQueue(label: "hadron-mic.capture")
    let onPCM: (Data) -> Void
    let first = DispatchSemaphore(value: 0)
    var gotFirst = false
    var wrongFormat = ""
    var runtimeError = ""
    var observer: NSObjectProtocol?

    init(onPCM: @escaping (Data) -> Void) { self.onPCM = onPCM }

    func captureOutput(_ output: AVCaptureOutput, didOutput sb: CMSampleBuffer, from connection: AVCaptureConnection) {
        if !gotFirst {
            gotFirst = true
            if let desc = CMSampleBufferGetFormatDescription(sb), let p = CMAudioFormatDescriptionGetStreamBasicDescription(desc) {
                let a = p.pointee
                if a.mSampleRate != 16000 || a.mChannelsPerFrame != 1 || a.mBitsPerChannel != 16 || a.mFormatFlags & kAudioFormatFlagIsFloat != 0 || a.mFormatFlags & kAudioFormatFlagIsBigEndian != 0 {
                    wrongFormat = "\(Int(a.mSampleRate)) Hz, \(a.mChannelsPerFrame) channels, \(a.mBitsPerChannel) bit"
                }
            }
            first.signal()
        }
        if !wrongFormat.isEmpty { return }
        guard let bb = CMSampleBufferGetDataBuffer(sb) else { return }
        let n = CMBlockBufferGetDataLength(bb)
        if n == 0 { return }
        var d = Data(count: n)
        let st = d.withUnsafeMutableBytes { CMBlockBufferCopyDataBytes(bb, atOffset: 0, dataLength: n, destination: $0.baseAddress!) }
        if st == kCMBlockBufferNoErr { onPCM(d) }
    }

    func stop() {
        session.stopRunning()
        if let o = observer { NotificationCenter.default.removeObserver(o) }
    }
}

/// Opens uid (empty: the system default) through AVCaptureSession.
func startCapture(uid: String, name: String, onPCM: @escaping (Data) -> Void) -> Result<InputHandle, InputFailure> {
    let way = "capture"
    let dev = uid.isEmpty ? AVCaptureDevice.default(for: .audio) : AVCaptureDevice(uniqueID: uid)
    guard let dev = dev else { return .failure(InputFailure(name: name, way: way, stage: "device", message: "macOS lists no capture device for it")) }
    let c = CaptureInput(onPCM: onPCM)
    spentInputs.append(c)
    let input: AVCaptureDeviceInput
    do { input = try AVCaptureDeviceInput(device: dev) } catch {
        return .failure(InputFailure(name: name, way: way, stage: "open", message: error.localizedDescription))
    }
    let out = AVCaptureAudioDataOutput()
    out.audioSettings = wireSettings
    out.setSampleBufferDelegate(c, queue: c.queue)
    c.session.beginConfiguration()
    guard c.session.canAddInput(input) else { c.session.commitConfiguration(); return .failure(InputFailure(name: name, way: way, stage: "session", message: "the session does not take this device")) }
    c.session.addInput(input)
    guard c.session.canAddOutput(out) else { c.session.commitConfiguration(); return .failure(InputFailure(name: name, way: way, stage: "session", message: "the session does not take an audio output")) }
    c.session.addOutput(out)
    c.session.commitConfiguration()
    c.observer = NotificationCenter.default.addObserver(forName: .AVCaptureSessionRuntimeError, object: c.session, queue: nil) { n in
        let e = n.userInfo?[AVCaptureSessionErrorKey] as? NSError
        c.runtimeError = e?.localizedDescription ?? "a runtime error"
        c.first.signal()
    }
    c.session.startRunning()
    // Silence still arrives as audio (zeros), so nothing in 3 s means the device did not start.
    if c.first.wait(timeout: .now() + 3) == .timedOut || !c.gotFirst {
        let why = c.runtimeError.isEmpty ? "no audio arrived within 3 seconds" : c.runtimeError
        c.stop()
        return .failure(InputFailure(name: name, way: way, stage: "start", message: why))
    }
    if !c.wrongFormat.isEmpty {
        c.stop()
        return .failure(InputFailure(name: name, way: way, stage: "converter", message: "macOS gave \(c.wrongFormat), not 16 kHz mono 16 bit"))
    }
    return .success(c)
}

final class EngineInput: InputHandle {
    let engine: AVAudioEngine
    init(_ e: AVAudioEngine) { engine = e }
    func stop() {
        engine.inputNode.removeTap(onBus: 0)
        engine.stop()
    }
}

/// Opens uid (empty: the system default) with an AVAudioEngine that has only the microphone.
func startEngine(uid: String, name: String, bufferSize: AVAudioFrameCount, onPCM: @escaping (Data) -> Void) -> Result<InputHandle, InputFailure> {
    let way = "engine"
    guard let hw = inputHardware(uid: uid), hw.rate > 0, hw.channels > 0 else {
        return .failure(InputFailure(name: name, way: way, stage: "device", message: "it has no input channel"))
    }
    let engine = AVAudioEngine()
    spentEngines.append(engine)
    let input = engine.inputNode
    // Only a device other than the default is set on the unit; the default needs no switch.
    if !uid.isEmpty && uid != defaultUID(input: true) {
        guard let unit = input.audioUnit, var id = deviceID(uid: uid) else {
            return .failure(InputFailure(name: name, way: way, stage: "device", message: "it is not connected"))
        }
        let st = AudioUnitSetProperty(unit, kAudioOutputUnitProperty_CurrentDevice, kAudioUnitScope_Global, 0, &id, UInt32(MemoryLayout<AudioDeviceID>.size))
        if st != noErr { return .failure(InputFailure(name: name, way: way, stage: "device", message: "error \(st)")) }
    }
    // The tap must be in the format the node gives; it must also be the device's own rate.
    let format = input.outputFormat(forBus: 0)
    if format.sampleRate == 0 || format.channelCount == 0 || abs(format.sampleRate - hw.rate) > 1 {
        return .failure(InputFailure(name: name, way: way, stage: "format", message: "the engine reports \(Int(format.sampleRate)) Hz, \(format.channelCount) channels; the device runs at \(Int(hw.rate)) Hz"))
    }
    let resampler = Resampler()
    guard resampler.canConvert(from: format) else {
        return .failure(InputFailure(name: name, way: way, stage: "converter", message: "no converter from \(Int(format.sampleRate)) Hz, \(format.channelCount) channels to 16 kHz mono"))
    }
    input.installTap(onBus: 0, bufferSize: bufferSize, format: format) { buffer, _ in
        let samples = resampler.convert(buffer)
        if samples.isEmpty { return }
        samples.withUnsafeBufferPointer { onPCM(Data(buffer: $0)) }
    }
    engine.prepare()
    do { try engine.start() } catch {
        input.removeTap(onBus: 0)
        return .failure(InputFailure(name: name, way: way, stage: "engine start", message: error.localizedDescription))
    }
    return .success(EngineInput(engine))
}

/// Watches the first audio of a microphone for any sound: a real microphone never gives exact
/// zeros, so only zeros means a driver with nothing behind it (a remote-desktop or meeting
/// app's virtual microphone with no session) or a microphone macOS gives Hadron silence from.
final class SoundProbe {
    private let lock = NSLock()
    private var heard = false
    let sem = DispatchSemaphore(value: 0)
    func see(_ d: Data) {
        lock.lock()
        defer { lock.unlock() }
        if heard { return }
        if d.contains(where: { $0 != 0 }) {
            heard = true
            sem.signal()
        }
    }
}

/// How long a microphone may give only digital silence before the next one is tried.
let silenceProbe: DispatchTimeInterval = .milliseconds(1500)

/// Starts the first microphone that works from inputCandidates(chosen:), each through
/// AVCaptureSession, then an audio engine. One that starts but gives only digital silence is
/// set aside for the next; when every one is silent, the first silent one is used anyway (the
/// orb then says there is no sound). It logs each failure, says "@input <name>" for the one in
/// use, and exits with a message naming the device and stage when none starts (code 4 when
/// there is no microphone at all).
func openInput(chosen: String, bufferSize: AVAudioFrameCount, event: (String) -> Void, log: (String) -> Void, onPCM: @escaping (Data) -> Void) -> InputHandle {
    let candidates = inputCandidates(chosen: chosen)
    var failures: [InputFailure] = []
    var silent: (uid: String, name: String, engine: Bool)?
    for uid in candidates.isEmpty ? [""] : candidates {
        let name = deviceName(uid: uid)
        let probe = SoundProbe()
        let feed: (Data) -> Void = { probe.see($0); onPCM($0) }
        let ways: [(Bool, () -> Result<InputHandle, InputFailure>)] = [
            (false, { startCapture(uid: uid, name: name, onPCM: feed) }),
            (true, { startEngine(uid: uid, name: name, bufferSize: bufferSize, onPCM: feed) }),
        ]
        for (isEngine, attempt) in ways {
            switch attempt() {
            case .success(let h):
                if probe.sem.wait(timeout: .now() + silenceProbe) == .success {
                    event("input \(name)")
                    return h
                }
                h.stop()
                let f = InputFailure(name: name, way: isEngine ? "engine" : "capture", stage: "silence", message: "it gives only digital silence (nothing is connected to it, or macOS gives Hadron no sound from it)")
                log(f.line + "; trying the next microphone")
                failures.append(f)
                if silent == nil { silent = (uid, name, isEngine) }
            case .failure(let f):
                log(f.line)
                failures.append(f)
                continue
            }
            // A silent device is silent whichever way it is opened: go on to the next device.
            break
        }
    }
    if let s = silent {
        let again = s.engine ? startEngine(uid: s.uid, name: s.name, bufferSize: bufferSize, onPCM: onPCM) : startCapture(uid: s.uid, name: s.name, onPCM: onPCM)
        if case .success(let h) = again {
            log("every microphone gives only silence; using \(s.name)")
            event("input \(s.name)")
            return h
        }
    }
    if candidates.isEmpty && AVCaptureDevice.default(for: .audio) == nil { fail("no microphone is available", 4) }
    guard let first = failures.first else { fail("could not start the microphone", 1) }
    let others = Array(Set(failures.dropFirst().map(\.name).filter { $0 != first.name })).sorted()
    fail(first.line + (others.isEmpty ? "" : "; also tried \(others.joined(separator: ", "))"), 1)
}
