import AVFoundation
import MediaPlayer
import UIKit
import UniformTypeIdentifiers

final class BeePlayerBridgePlugin: NSObject, MyGoPlugin, UIDocumentPickerDelegate {
    private var views: [Int: MetalVideoView] = [:]
    private var scopes: [String: URL] = [:]
    private var pickerReply: PluginReply?
    private let audio = AVAudioSession.sharedInstance()
    private lazy var volumeView = MPVolumeView(frame: CGRect(x: -300, y: 0, width: 200, height: 32))

    override init() {
        super.init()
        PluginHost.registerView("beeplayer") { [weak self] id, args in
            let view = MetalVideoView(token: (args["token"] as? NSNumber)?.int64Value ?? 0,
                                      hdr: args["hdr"] as? Bool ?? false)
            self?.views[id] = view
            return view
        }
        let center = NotificationCenter.default
        center.addObserver(self, selector: #selector(interruption(_:)),
                           name: AVAudioSession.interruptionNotification, object: audio)
        center.addObserver(self, selector: #selector(routeChange(_:)),
                           name: AVAudioSession.routeChangeNotification, object: audio)
    }

    @objc private func interruption(_ note: Notification) {
        guard let raw = note.userInfo?[AVAudioSessionInterruptionTypeKey] as? UInt,
              let type = AVAudioSession.InterruptionType(rawValue: raw) else { return }
        let options = AVAudioSession.InterruptionOptions(rawValue:
            note.userInfo?[AVAudioSessionInterruptionOptionKey] as? UInt ?? 0)
        PluginHost.emit("beeplayer", "audio", [
            "reason": type == .began ? "interruptionBegan" : "interruptionEnded",
            "pause": type == .began, "mayResume": type == .ended && options.contains(.shouldResume)
        ] as [String: Any])
    }

    @objc private func routeChange(_ note: Notification) {
        let raw = note.userInfo?[AVAudioSessionRouteChangeReasonKey] as? UInt ?? 0
        let lost = AVAudioSession.RouteChangeReason(rawValue: raw) == .oldDeviceUnavailable
        PluginHost.emit("beeplayer", "audio", [
            "reason": lost ? "unplugged" : "routeChanged", "pause": lost
        ] as [String: Any])
    }

    func call(_ method: String, _ args: [String: Any], _ reply: @escaping PluginReply) {
        do {
            switch method {
            case "layout", "dispose", "setHDR":
                guard let id = args["id"] as? Int, let view = views[id] else { throw PluginFailure("NoView") }
                switch method {
                case "dispose":
                    views.removeValue(forKey: id)
                    view.dispose()
                case "setHDR": view.setHDR(args["enabled"] as? Bool ?? false)
                default:
                    view.place(CGRect(x: args["x"] as? Double ?? 0, y: args["y"] as? Double ?? 0,
                                      width: args["width"] as? Double ?? 0, height: args["height"] as? Double ?? 0))
                }
            case "requestAudioFocus":
                try audio.setCategory(.playback, mode: .moviePlayback)
                try audio.setActive(true)
            case "abandonAudioFocus":
                try audio.setActive(false, options: .notifyOthersOnDeactivation)
            case "brightness", "setBrightness":
                guard let screen = PluginHost.window?.windowScene?.screen else { throw PluginFailure("NoWindow") }
                if method == "brightness" { return reply(.success(screen.brightness)) }
                screen.brightness = CGFloat(args["value"] as? Double ?? 0)
            case "volume": return reply(.success(audio.outputVolume))
            case "setVolume":
                guard let window = PluginHost.window else { throw PluginFailure("NoWindow") }
                if volumeView.window !== window { window.addSubview(volumeView) }
                guard let slider = volumeView.subviews.compactMap({ $0 as? UISlider }).first else {
                    throw PluginFailure("Unsupported", "No system volume control on this route")
                }
                slider.setValue(Float(args["value"] as? Double ?? 0), animated: false)
                slider.sendActions(for: .touchUpInside)
            case "enterPiP":
                // A CAMetalLayer is not an AVSampleBufferDisplayLayer. Do not
                // deactivate the playback session on an unsupported request.
                throw PluginFailure("Unsupported", "PiP requires a sample-buffer display layer")
            case "pickDirectory":
                guard pickerReply == nil else { throw PluginFailure("Busy") }
                let picker = UIDocumentPickerViewController(forOpeningContentTypes: [.folder], asCopy: false)
                picker.delegate = self
                pickerReply = reply
                PluginHost.present(picker)
                return
            case "startAccessing":
                guard let encoded = args["bookmark"] as? String, let data = Data(base64Encoded: encoded) else {
                    throw PluginFailure("InvalidBookmark")
                }
                var stale = false
                let url = try URL(resolvingBookmarkData: data, options: [.withoutUI],
                                  relativeTo: nil, bookmarkDataIsStale: &stale)
                guard url.startAccessingSecurityScopedResource() else { throw PluginFailure("Permission") }
                let token = UUID().uuidString
                do {
                    let current = stale ? try bookmark(url) : encoded
                    scopes[token] = url
                    return reply(.success(["token": token, "path": url.path, "bookmark": current]))
                } catch {
                    url.stopAccessingSecurityScopedResource()
                    throw error
                }
            case "stopAccessing":
                if let token = args["token"] as? String {
                    scopes.removeValue(forKey: token)?.stopAccessingSecurityScopedResource()
                }
            default: throw PluginFailure("NoMethod", method)
            }
            reply(.success(nil))
        } catch let failure as PluginFailure { reply(.failure(failure)) }
        catch { reply(.failure(PluginFailure("Native", error.localizedDescription))) }
    }

    private func bookmark(_ url: URL) throws -> String {
        // iOS inherits the scope of the URL opened in place by the picker.
        try url.bookmarkData(options: .minimalBookmark, includingResourceValuesForKeys: nil,
                             relativeTo: nil).base64EncodedString()
    }

    func documentPickerWasCancelled(_ controller: UIDocumentPickerViewController) {
        let reply = pickerReply
        pickerReply = nil
        reply?(.failure(PluginFailure("Cancelled")))
    }

    func documentPicker(_ controller: UIDocumentPickerViewController, didPickDocumentsAt urls: [URL]) {
        guard let reply = pickerReply else { return }
        pickerReply = nil
        guard let url = urls.first, url.startAccessingSecurityScopedResource() else {
            return reply(.failure(PluginFailure("Permission")))
        }
        defer { url.stopAccessingSecurityScopedResource() }
        do { reply(.success(try bookmark(url))) }
        catch { reply(.failure(PluginFailure("Bookmark", error.localizedDescription))) }
    }
}
