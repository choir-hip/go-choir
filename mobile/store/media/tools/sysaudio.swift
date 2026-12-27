// WHY THIS IS SWIFT (AGENTS.md: native files outside voice carry their reason): this is a Mac host tool, not part of the app. App Store preview sound is the
// app's own voice, and the only way to take it off the Mac while the simulator plays it is ScreenCaptureKit, which has no Exact or script surface.
// It is compiled by capture-sim.sh into the scratch directory (`swiftc -O`), never shipped, never linked into AutoradioKit, and not counted by
// scripts/check-autoradio-native-boundary (it counts only AutoradioKit, exact-package/apple and AutoradioLab/modules).
//
// Record only the selected app process to a WAV file with ScreenCaptureKit.
// usage: sysaudio <out.wav> <seconds> <app-pid>     (stops early on SIGINT/SIGTERM; needs Screen Recording permission for the terminal)
import ScreenCaptureKit
import AVFoundation
import Foundation

final class Rec: NSObject, SCStreamOutput, SCStreamDelegate {
    var file: AVAudioFile?
    let url: URL
    var frames: Int64 = 0
    init(url: URL) { self.url = url }
    func stream(_ stream: SCStream, didOutputSampleBuffer sb: CMSampleBuffer, of type: SCStreamOutputType) {
        guard type == .audio, sb.isValid, let fd = sb.formatDescription, let asbd = fd.audioStreamBasicDescription else { return }
        guard let fmt = AVAudioFormat(standardFormatWithSampleRate: asbd.mSampleRate, channels: asbd.mChannelsPerFrame) else { return }
        if file == nil {
            let settings: [String: Any] = [AVFormatIDKey: kAudioFormatLinearPCM, AVSampleRateKey: asbd.mSampleRate, AVNumberOfChannelsKey: asbd.mChannelsPerFrame,
                                           AVLinearPCMBitDepthKey: 16, AVLinearPCMIsFloatKey: false, AVLinearPCMIsBigEndianKey: false]
            file = try? AVAudioFile(forWriting: url, settings: settings, commonFormat: .pcmFormatFloat32, interleaved: false)
        }
        let n = AVAudioFrameCount(sb.numSamples)
        guard let buf = AVAudioPCMBuffer(pcmFormat: fmt, frameCapacity: n) else { return }
        buf.frameLength = n
        let st = CMSampleBufferCopyPCMDataIntoAudioBufferList(sb, at: 0, frameCount: Int32(n), into: buf.mutableAudioBufferList)
        if st == noErr { try? file?.write(from: buf); frames += Int64(n) }
    }
    func stream(_ stream: SCStream, didStopWithError error: Error) { FileHandle.standardError.write("stopped: \(error.localizedDescription)\n".data(using: .utf8)!); exit(1) }
}

let args = CommandLine.arguments
guard args.count == 4, let secs = Double(args[2]), secs > 0, let pid = Int32(args[3]), pid > 0 else { print("usage: sysaudio <out.wav> <seconds> <app-pid>"); exit(2) }
let rec = Rec(url: URL(fileURLWithPath: args[1]))
var stream: SCStream?
let done = DispatchSemaphore(value: 0)
signal(SIGINT, SIG_IGN); signal(SIGTERM, SIG_IGN)
let s1 = DispatchSource.makeSignalSource(signal: SIGINT, queue: .main), s2 = DispatchSource.makeSignalSource(signal: SIGTERM, queue: .main)
s1.setEventHandler { done.signal() }; s2.setEventHandler { done.signal() }; s1.resume(); s2.resume()

Task {
    do {
        let content = try await SCShareableContent.excludingDesktopWindows(false, onScreenWindowsOnly: false)
        guard let display = content.displays.first else { print("no display"); exit(1) }
        guard let app = content.applications.first(where: { $0.processID == pid }) else {
            print("Simulator app is unavailable for isolated recording"); exit(1)
        }
        let filter = SCContentFilter(display: display, including: [app], exceptingWindows: [])
        let cfg = SCStreamConfiguration()
        cfg.capturesAudio = true; cfg.excludesCurrentProcessAudio = true; cfg.sampleRate = 48000; cfg.channelCount = 2
        cfg.width = 64; cfg.height = 36; cfg.minimumFrameInterval = CMTime(value: 1, timescale: 1)
        let s = SCStream(filter: filter, configuration: cfg, delegate: rec)
        try s.addStreamOutput(rec, type: .audio, sampleHandlerQueue: DispatchQueue(label: "audio"))
        try await s.startCapture()
        stream = s
        FileHandle.standardError.write("capturing\n".data(using: .utf8)!)
    } catch { print("ERR \(error.localizedDescription)"); exit(1) }
}
DispatchQueue.global().async {
    _ = done.wait(timeout: .now() + secs)
    Task { try? await stream?.stopCapture(); rec.file = nil
        FileHandle.standardError.write("frames \(rec.frames)\n".data(using: .utf8)!); exit(0) }
}
RunLoop.main.run()
