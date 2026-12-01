// Audio devices: the list for the Microphone and Speaker pickers, and choosing one for an engine.
//
//   hadron-mic devices          print the devices as one JSON line and exit
//   hadron-mic devices --watch  print them, then again on every change, until stdin closes
//
// A device is named by its UID, which stays the same across restarts and replugging.
import AVFoundation
import CoreAudio
import Foundation

private func prop(_ selector: AudioObjectPropertySelector, _ scope: AudioObjectPropertyScope = kAudioObjectPropertyScopeGlobal) -> AudioObjectPropertyAddress {
    AudioObjectPropertyAddress(mSelector: selector, mScope: scope, mElement: kAudioObjectPropertyElementMain)
}

private func deviceIDs() -> [AudioDeviceID] {
    var addr = prop(kAudioHardwarePropertyDevices)
    var size: UInt32 = 0
    guard AudioObjectGetPropertyDataSize(AudioObjectID(kAudioObjectSystemObject), &addr, 0, nil, &size) == noErr else { return [] }
    var ids = [AudioDeviceID](repeating: 0, count: Int(size) / MemoryLayout<AudioDeviceID>.size)
    guard AudioObjectGetPropertyData(AudioObjectID(kAudioObjectSystemObject), &addr, 0, nil, &size, &ids) == noErr else { return [] }
    return ids
}

private func string(_ id: AudioObjectID, _ selector: AudioObjectPropertySelector) -> String {
    var addr = prop(selector)
    var value: Unmanaged<CFString>?
    var size = UInt32(MemoryLayout<Unmanaged<CFString>?>.size)
    guard AudioObjectGetPropertyData(id, &addr, 0, nil, &size, &value) == noErr, let v = value else { return "" }
    return v.takeRetainedValue() as String
}

private func uint32(_ id: AudioObjectID, _ addr: AudioObjectPropertyAddress) -> UInt32? {
    var a = addr
    var value: UInt32 = 0
    var size = UInt32(MemoryLayout<UInt32>.size)
    guard AudioObjectHasProperty(id, &a), AudioObjectGetPropertyData(id, &a, 0, nil, &size, &value) == noErr else { return nil }
    return value
}

private func channels(_ id: AudioDeviceID, _ scope: AudioObjectPropertyScope) -> Int {
    var addr = prop(kAudioDevicePropertyStreamConfiguration, scope)
    var size: UInt32 = 0
    guard AudioObjectGetPropertyDataSize(id, &addr, 0, nil, &size) == noErr, size > 0 else { return 0 }
    let raw = UnsafeMutableRawPointer.allocate(byteCount: Int(size), alignment: MemoryLayout<AudioBufferList>.alignment)
    defer { raw.deallocate() }
    guard AudioObjectGetPropertyData(id, &addr, 0, nil, &size, raw) == noErr else { return 0 }
    let list = UnsafeMutableAudioBufferListPointer(raw.assumingMemoryBound(to: AudioBufferList.self))
    return list.reduce(0) { $0 + Int($1.mNumberChannels) }
}

private func transportName(_ t: UInt32) -> String {
    switch t {
    case kAudioDeviceTransportTypeBuiltIn: return "builtin"
    case kAudioDeviceTransportTypeUSB: return "usb"
    case kAudioDeviceTransportTypeBluetooth, kAudioDeviceTransportTypeBluetoothLE: return "bluetooth"
    case kAudioDeviceTransportTypeVirtual: return "virtual"
    case kAudioDeviceTransportTypeAggregate, kAudioDeviceTransportTypeAutoAggregate: return "aggregate"
    case kAudioDeviceTransportTypeHDMI, kAudioDeviceTransportTypeDisplayPort: return "display"
    case kAudioDeviceTransportTypeAirPlay: return "airplay"
    default: return "other"
    }
}

private func defaultDevice(_ selector: AudioObjectPropertySelector) -> AudioDeviceID {
    uint32(AudioObjectID(kAudioObjectSystemObject), prop(selector)) ?? 0
}

/// Whether an output is worn: the built-in jack with headphones in, Bluetooth audio, or a device
/// that says so in its name. Worn outputs leak no sound into the microphone.
private func worn(_ id: AudioDeviceID, transport: String, name: String) -> Bool {
    if transport == "bluetooth" { return true }
    let n = name.lowercased()
    if ["headphone", "headset", "airpods", "earbuds", "buds", "earphone"].contains(where: n.contains) { return true }
    if transport == "builtin", let src = uint32(id, prop(kAudioDevicePropertyDataSource, kAudioDevicePropertyScopeOutput)) {
        return src == 0x6864_706E // 'hdpn'
    }
    return false
}

/// The system's default output, or 0.
func defaultOutputID() -> AudioDeviceID { defaultDevice(kAudioHardwarePropertyDefaultOutputDevice) }

/// Whether this output is worn (headphones or Bluetooth); false for 0.
func isWorn(_ id: AudioDeviceID) -> Bool {
    if id == 0 { return false }
    return worn(id, transport: transportName(uint32(id, prop(kAudioDevicePropertyTransportType)) ?? 0), name: string(id, kAudioObjectPropertyName))
}

/// The device's name, or its UID when it has none.
func deviceName(uid: String) -> String {
    guard let id = deviceID(uid: uid) else { return uid.isEmpty ? "the system default" : uid }
    let n = string(id, kAudioObjectPropertyName)
    return n.isEmpty ? uid : n
}

/// Microphones to try, in order: the chosen one (or the system default), then the built-in
/// microphone, then other real microphones. Virtual and aggregate inputs (meeting apps' and
/// remote-desktop drivers) are tried only when chosen or the default.
func inputCandidates(chosen: String) -> [String] {
    var out: [String] = []
    let first = chosen.isEmpty ? defaultUID(input: true) : chosen
    if !first.isEmpty { out.append(first) }
    var builtin: [String] = [], others: [String] = []
    for id in deviceIDs() where channels(id, kAudioDevicePropertyScopeInput) > 0 {
        let uid = string(id, kAudioDevicePropertyDeviceUID)
        let t = transportName(uint32(id, prop(kAudioDevicePropertyTransportType)) ?? 0)
        if uid.isEmpty || uid == first || t == "aggregate" || t == "virtual" || uid.hasPrefix("CADefaultDeviceAggregate") { continue }
        if t == "builtin" { builtin.append(uid) } else { others.append(uid) }
    }
    return out + builtin + others
}

/// The input device's own format as CoreAudio reports it (nominal rate, input channels): the
/// chosen one, or the system default for an empty UID.
func inputHardware(uid: String) -> (rate: Double, channels: Int)? {
    let id = uid.isEmpty ? defaultDevice(kAudioHardwarePropertyDefaultInputDevice) : (deviceID(uid: uid) ?? 0)
    if id == 0 { return nil }
    var addr = prop(kAudioDevicePropertyNominalSampleRate)
    var rate: Float64 = 0
    var size = UInt32(MemoryLayout<Float64>.size)
    guard AudioObjectGetPropertyData(id, &addr, 0, nil, &size, &rate) == noErr else { return nil }
    return (rate, channels(id, kAudioDevicePropertyScopeInput))
}

func deviceList() -> [String: Any] {
    let defIn = defaultDevice(kAudioHardwarePropertyDefaultInputDevice)
    let defOut = defaultDevice(kAudioHardwarePropertyDefaultOutputDevice)
    var inputs: [[String: Any]] = []
    var outputs: [[String: Any]] = []
    for id in deviceIDs() {
        let uid = string(id, kAudioDevicePropertyDeviceUID)
        let name = string(id, kAudioObjectPropertyName)
        let transport = transportName(uint32(id, prop(kAudioDevicePropertyTransportType)) ?? 0)
        // Aggregates are made by apps (voice processing makes one); they are not a choice.
        if uid.isEmpty || transport == "aggregate" || uid.hasPrefix("CADefaultDeviceAggregate") { continue }
        if channels(id, kAudioDevicePropertyScopeInput) > 0 {
            inputs.append(["uid": uid, "name": name, "transport": transport, "default": id == defIn])
        }
        if channels(id, kAudioDevicePropertyScopeOutput) > 0 {
            outputs.append(["uid": uid, "name": name, "transport": transport, "default": id == defOut,
                            "headphones": worn(id, transport: transport, name: name)])
        }
    }
    return ["inputs": inputs, "outputs": outputs]
}

func printDevices() {
    guard let data = try? JSONSerialization.data(withJSONObject: deviceList(), options: [.sortedKeys]) else { return }
    FileHandle.standardOutput.write(data)
    FileHandle.standardOutput.write(Data("\n".utf8))
}

/// The UID of the system's default microphone (input) or speaker; empty when there is none.
func defaultUID(input: Bool) -> String {
    let id = defaultDevice(input ? kAudioHardwarePropertyDefaultInputDevice : kAudioHardwarePropertyDefaultOutputDevice)
    return id == 0 ? "" : string(id, kAudioDevicePropertyDeviceUID)
}

/// The device with this UID, or nil when it is not connected.
func deviceID(uid: String) -> AudioDeviceID? {
    deviceIDs().first { string($0, kAudioDevicePropertyDeviceUID) == uid }
}

/// Points an engine's input or output unit at a device. An empty UID keeps the system default; a
/// device that is not connected is logged and the default is used.
func useDevice(_ node: AVAudioIONode, uid: String, what: String) {
    if uid.isEmpty { return }
    guard let id = deviceID(uid: uid) else {
        FileHandle.standardError.write(Data("hadron-mic: the chosen \(what) is not connected; using the system default\n".utf8))
        return
    }
    guard let unit = node.audioUnit else { return }
    var dev = id
    let st = AudioUnitSetProperty(unit, kAudioOutputUnitProperty_CurrentDevice, kAudioUnitScope_Global, 0, &dev, UInt32(MemoryLayout<AudioDeviceID>.size))
    if st != noErr {
        FileHandle.standardError.write(Data("hadron-mic: could not use the chosen \(what) (\(st)); using the system default\n".utf8))
    }
}

/// `--input UID` and `--output UID` from the arguments; empty when left out.
func deviceArg(_ name: String) -> String {
    let args = Array(CommandLine.arguments)
    if let i = args.firstIndex(of: name), i + 1 < args.count { return args[i + 1] }
    return ""
}

/// Prints the list again on every change, once per burst (plugging in a device sends several).
final class DeviceWatcher {
    var pending = false
    var watched = Set<AudioDeviceID>()
    lazy var changed: AudioObjectPropertyListenerBlock = { [unowned self] _, _ in
        if self.pending { return }
        self.pending = true
        DispatchQueue.main.asyncAfter(deadline: .now() + 0.25) {
            self.pending = false
            printDevices()
            self.watchSources()
        }
    }

    func start() {
        for sel in [kAudioHardwarePropertyDevices, kAudioHardwarePropertyDefaultInputDevice, kAudioHardwarePropertyDefaultOutputDevice] {
            var addr = prop(sel)
            AudioObjectAddPropertyListenerBlock(AudioObjectID(kAudioObjectSystemObject), &addr, .main, changed)
        }
        watchSources()
    }

    /// Headphones in or out of the built-in jack change the output's data source.
    func watchSources() {
        for id in deviceIDs() where !watched.contains(id) {
            var addr = prop(kAudioDevicePropertyDataSource, kAudioDevicePropertyScopeOutput)
            if AudioObjectHasProperty(id, &addr) {
                AudioObjectAddPropertyListenerBlock(id, &addr, .main, changed)
            }
            watched.insert(id)
        }
    }
}

func runDevices(watch: Bool) -> Never {
    printDevices()
    if !watch { exit(0) }
    let watcher = DeviceWatcher()
    watcher.start()
    DispatchQueue.global().async {
        while !FileHandle.standardInput.availableData.isEmpty {}
        exit(0)
    }
    withExtendedLifetime(watcher) { dispatchMain() }
}

/// Plays a WAV file on the chosen speaker; for read-aloud when one is chosen (afplay cannot pick).
///
///   hadron-mic play --output UID --volume 0.8 FILE
///
/// It exits when the file has played, or at once when stdin closes or on SIGTERM.
func runPlay() -> Never {
    let args = Array(CommandLine.arguments)
    guard let path = args.last, args.count > 2, FileManager.default.fileExists(atPath: path) else { fail("usage: hadron-mic play [--output UID] [--volume V] FILE", 1) }
    let volume = Float(deviceArg("--volume")) ?? 1
    let engine = AVAudioEngine()
    let player = AVAudioPlayerNode()
    let file: AVAudioFile
    do { file = try AVAudioFile(forReading: URL(fileURLWithPath: path)) } catch { fail("cannot read \(path): \(error.localizedDescription)", 1) }
    useDevice(engine.outputNode, uid: deviceArg("--output"), what: "speaker")
    engine.attach(player)
    engine.connect(player, to: engine.mainMixerNode, format: file.processingFormat)
    player.volume = max(0, min(1, volume))
    do { try engine.start() } catch { fail("could not start the speaker: \(error.localizedDescription)", 1) }
    player.scheduleFile(file, at: nil, completionCallbackType: .dataPlayedBack) { _ in
        DispatchQueue.main.async { engine.stop(); exit(0) }
    }
    player.play()
    signal(SIGTERM, SIG_IGN)
    let term = DispatchSource.makeSignalSource(signal: SIGTERM, queue: .main)
    term.setEventHandler { player.stop(); engine.stop(); exit(0) }
    term.resume()
    DispatchQueue.global().async {
        while !FileHandle.standardInput.availableData.isEmpty {}
        DispatchQueue.main.async { player.stop(); engine.stop(); exit(0) }
    }
    dispatchMain()
}
