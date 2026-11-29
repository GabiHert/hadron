// hadron-mic records the default microphone as 16 kHz mono signed 16-bit little-endian PCM on
// stdout, until stdin closes or it gets SIGTERM. Hadron starts it when the user holds the
// dictation key and stops it on release. Adapted from Phonon's audiocap.
//
//   hadron-mic record [--input UID]                 record until stopped
//   hadron-mic converse [--input UID] [--output UID] record and play at once, with echo
//                                                   cancellation (Converse.swift)
//   hadron-mic devices [--watch]                    the audio devices as JSON (Devices.swift)
//   hadron-mic play [--output UID] [--volume V] FILE play a WAV on the chosen speaker
//   hadron-mic status   print the microphone permission (authorized, denied, restricted,
//                       not_determined) and exit
//
// Exit codes: 0 done, 1 failure, 2 microphone denied, 4 no input device.
import AVFoundation
import Foundation

setvbuf(stdout, nil, _IONBF, 0)

func fail(_ message: String, _ code: Int32) -> Never {
    FileHandle.standardError.write(Data("hadron-mic: \(message)\n".utf8))
    exit(code)
}

func statusName(_ s: AVAuthorizationStatus) -> String {
    switch s {
    case .authorized: return "authorized"
    case .denied: return "denied"
    case .restricted: return "restricted"
    default: return "not_determined"
    }
}

func allowed() -> Bool {
    switch AVCaptureDevice.authorizationStatus(for: .audio) {
    case .authorized: return true
    case .notDetermined:
        let sem = DispatchSemaphore(value: 0)
        var ok = false
        AVCaptureDevice.requestAccess(for: .audio) { granted in
            ok = granted
            sem.signal()
        }
        sem.wait()
        return ok
    default: return false
    }
}

let args = CommandLine.arguments.dropFirst()
switch args.first ?? "record" {
case "status":
    print(statusName(AVCaptureDevice.authorizationStatus(for: .audio)))
    exit(0)
case "record":
    break
case "converse":
    runConverse()
case "devices":
    runDevices(watch: args.contains("--watch"))
case "play":
    runPlay()
default:
    fail("usage: hadron-mic record | converse | devices | play | status", 1)
}

guard allowed() else { fail("microphone permission is denied", 2) }

let engine = AVAudioEngine()
let input = engine.inputNode
useDevice(input, uid: deviceArg("--input"), what: "microphone")
let format = input.outputFormat(forBus: 0)
if format.sampleRate == 0 || format.channelCount == 0 { fail("no microphone is available", 4) }
let resampler = Resampler()
let out = FileHandle.standardOutput
input.installTap(onBus: 0, bufferSize: 2048, format: format) { buffer, _ in
    let samples = resampler.convert(buffer)
    if samples.isEmpty { return }
    samples.withUnsafeBufferPointer { p in
        // Int16 is little-endian on Apple silicon, which is the wire format.
        out.write(Data(buffer: p))
    }
}
engine.prepare()
do { try engine.start() } catch { fail("could not start the microphone: \(error.localizedDescription)", 1) }

func stop() -> Never {
    input.removeTap(onBus: 0)
    engine.stop()
    exit(0)
}

signal(SIGTERM, SIG_IGN)
let term = DispatchSource.makeSignalSource(signal: SIGTERM, queue: .main)
term.setEventHandler { stop() }
term.resume()
// A closed stdin (Hadron let go, or exited) stops the recording too.
DispatchQueue.global().async {
    while true {
        let d = FileHandle.standardInput.availableData
        if d.isEmpty { DispatchQueue.main.async { stop() }; return }
    }
}
dispatchMain()
