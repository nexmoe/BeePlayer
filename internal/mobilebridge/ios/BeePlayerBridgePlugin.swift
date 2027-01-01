import AVFoundation
import CloudKit
import MediaPlayer
import Network
import Security
import UIKit
import UIKit.UIGestureRecognizerSubclass
import UniformTypeIdentifiers

final class BeePlayerBridgePlugin: NSObject, MyGoPlugin, UIDocumentPickerDelegate {
    private var views: [Int: MetalVideoView] = [:]
    private weak var lastVideoScreen: UIScreen?
    private var videoScreenID = 0
    private var scopes: [String: URL] = [:]
    private var pickerReply: PluginReply?
    private var tabBarTitlesSeq: Int = 0
    private var tabBarHiddenSeq: Int = 0
    private var playerChromeSeq: Int = 0
    private var proMotionBoostSeq: Int = 0
    private let audio = AVAudioSession.sharedInstance()
    private let lanWakeup = SyncLANWakeup()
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
        center.addObserver(self, selector: #selector(proMotionEnvironmentChanged),
                           name: UIApplication.didBecomeActiveNotification, object: nil)
        center.addObserver(self, selector: #selector(proMotionEnvironmentChanged),
                           name: UIScene.didActivateNotification, object: nil)
        center.addObserver(self, selector: #selector(proMotionEnvironmentChanged),
                           name: Notification.Name.NSProcessInfoPowerStateDidChange, object: nil)
        // Upgrade SurfaceWindow CADisplayLink ranges once initial tab windows mount.
        for delay in [0.0, 0.15, 0.6] {
            DispatchQueue.main.asyncAfter(deadline: .now() + delay) { [weak self] in
                self?.applyProMotionFrameRate()
            }
        }
    }

    @objc private func proMotionEnvironmentChanged() {
        DispatchQueue.main.async { [weak self] in
            self?.applyProMotionFrameRate()
        }
    }

    private func installProMotionObserverIfNeeded() {
        let sceneWindows = UIApplication.shared.connectedScenes
            .compactMap { $0 as? UIWindowScene }
            .flatMap { $0.windows }
        let candidates = sceneWindows.isEmpty ? [Host.shared.window].compactMap { $0 } : sceneWindows
        for win in candidates {
            if win.gestureRecognizers?.contains(where: { $0 is ProMotionTouchObserver }) == true {
                continue
            }
            let observer = ProMotionTouchObserver { [weak self] in
                self?.boostProMotionForInteraction()
            }
            win.addGestureRecognizer(observer)
        }
    }

    private func boostProMotionForInteraction() {
        applyProMotionFrameRate()
        // Re-apply shortly after touch delivery in case MyGo's AnimationFrameRate
        // pacer flushes wire.SetFrameRate(0) asynchronously after touchesBegan.
        proMotionBoostSeq += 1
        let seq = proMotionBoostSeq
        DispatchQueue.main.asyncAfter(deadline: .now() + 0.025) { [weak self] in
            guard let self, self.proMotionBoostSeq == seq else { return }
            self.applyProMotionFrameRate()
        }
    }

    private func applyProMotionFrameRate() {
        installProMotionObserverIfNeeded()
        let lowPower = ProcessInfo.processInfo.isLowPowerModeEnabled
        let fallbackHz = Double((Host.shared.window?.windowScene?.screen ?? UIScreen.main).maximumFramesPerSecond)
        for window in Host.shared.windows.values {
            guard let surface = window as? SurfaceWindow else { continue }
            let screenHz = Double(surface.window?.windowScene?.screen.maximumFramesPerSecond ?? Int(fallbackHz))
            // MyGo defaults SurfaceWindow's CADisplayLink to minimum: 80, which iOS
            // ProMotion frequently satisfies at 80 Hz during custom scrolling. Requesting
            // screenHz (120) keeps active drags/flings at 120 Hz while SurfaceWindow.tick
            // still pauses the link when idle.
            if !lowPower && screenHz > 60 {
                surface.setFrameRate(screenHz)
            } else {
                surface.setFrameRate(0)
            }
        }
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

    private static func friendlyDeviceName() -> String {
        let assigned = UIDevice.current.name.trimmingCharacters(in: .whitespacesAndNewlines)
        let generic: Set<String> = ["", "iPhone", "iPad", "iPod touch", "localhost"]
        if !generic.contains(assigned) {
            return assigned
        }
        var systemInfo = utsname()
        uname(&systemInfo)
        let machine = withUnsafePointer(to: &systemInfo.machine) {
            $0.withMemoryRebound(to: CChar.self, capacity: Int(_SYS_NAMELEN)) {
                String(cString: $0)
            }
        }
        let known: [String: String] = [
            "iPhone15,2": "iPhone 14 Pro", "iPhone15,3": "iPhone 14 Pro Max",
            "iPhone15,4": "iPhone 15", "iPhone15,5": "iPhone 15 Plus",
            "iPhone16,1": "iPhone 15 Pro", "iPhone16,2": "iPhone 15 Pro Max",
            "iPhone17,1": "iPhone 16 Pro", "iPhone17,2": "iPhone 16 Pro Max",
            "iPhone17,3": "iPhone 16", "iPhone17,4": "iPhone 16 Plus", "iPhone17,5": "iPhone 16e",
            "iPhone18,1": "iPhone 17 Pro", "iPhone18,2": "iPhone 17 Pro Max",
            "iPhone18,3": "iPhone 17", "iPhone18,4": "iPhone Air",
            "iPhone19,1": "iPhone 18", "iPhone19,2": "iPhone 18 Pro",
            "iPhone19,3": "iPhone 18 Pro Max", "iPhone19,4": "iPhone Duo",
            "iPad16,1": "iPad mini (A17 Pro)", "iPad16,2": "iPad mini (A17 Pro)",
            "iPad16,3": "iPad Pro 11\"", "iPad16,4": "iPad Pro 11\"",
            "iPad16,5": "iPad Pro 13\"", "iPad16,6": "iPad Pro 13\"",
        ]
        if let mapped = known[machine] {
            return mapped
        }
        let model = UIDevice.current.localizedModel.trimmingCharacters(in: .whitespacesAndNewlines)
        return model.isEmpty ? "iPhone" : model
    }

    func applicationEvent(_ event: ApplicationEvent) {
        guard case .pushMessage(let info) = event,
              let notification = CKNotification(fromRemoteNotificationDictionary: info),
              notification.subscriptionID == "BeePlayerSyncV2" else { return }
        PluginHost.emit("beeplayer", "cloudkit_change", [String: String]())
    }

    func call(_ method: String, _ args: [String: Any], _ reply: @escaping PluginReply) {
        do {
            switch method {
            case "lanWakeupStart":
                guard let vault = args["vaultTag"] as? String, let sender = args["senderTag"] as? String,
                      vault.utf8.count == 32, sender.utf8.count == 16,
                      (vault + sender).allSatisfy({ $0.isHexDigit }) else { throw PluginFailure("InvalidTag") }
                lanWakeup.start(vault: vault, sender: sender)
            case "lanWakeupNudge":
                lanWakeup.nudge()
            case "lanWakeupStop":
                lanWakeup.stop()
            case "syncKeyGet", "syncKeySet", "syncKeyDelete":
                guard let account = args["account"] as? String, !account.isEmpty else {
                    throw PluginFailure("InvalidAccount")
                }
                let value = (args["value"] as? String).flatMap { Data(base64Encoded: $0) }
                if method == "syncKeySet", value?.count != 32 { throw PluginFailure("InvalidKey") }
                // Security.framework calls can block while the keychain is locked.
                DispatchQueue.global(qos: .userInitiated).async {
                    reply(SyncKeychain.perform(method, account: account, value: value))
                }
                return
            case "ckAvailable", "ckFetchRecord", "ckListRecords", "ckSaveRecord",
                 "ckDeleteRecord", "ckFetchChanges", "ckSubscribe", "ckResetZone":
                guard #available(iOS 15.0, *) else { throw PluginFailure("CKUnavailable") }
                Task {
                    do { reply(.success(try await SyncCloudKit.shared.perform(method, args))) }
                    catch let failure as PluginFailure { reply(.failure(failure)) }
                    catch { reply(.failure(SyncCloudKit.failure(error))) }
                }
                return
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
            case "videoCapabilities":
                guard let screen = (views.values.first { $0.window != nil }?.window ?? PluginHost.window)?.windowScene?.screen
                else { throw PluginFailure("NoWindow") }
                if screen !== lastVideoScreen {
                    lastVideoScreen = screen
                    videoScreenID += 1
                }
                var result: [String: Any] = ["displayID": "ios-\(videoScreenID)"]
                if #available(iOS 16.0, *) {
                    let potential = screen.potentialEDRHeadroom
                    result["edrHeadroom"] = screen.currentEDRHeadroom
                    result["potentialHeadroom"] = potential
                    if potential >= 1 {
                        result["hdr"] = potential > 1
                        result["hlg"] = potential > 1
                        result["surfaceHDR"] = potential > 1
                    }
                }
                return reply(.success(result))
            case "requestAudioFocus":
                try audio.setCategory(.playback, mode: .moviePlayback)
                try audio.setActive(true)
            case "abandonAudioFocus":
                try audio.setActive(false, options: .notifyOthersOnDeactivation)
            case "brightness", "setBrightness":
                guard let screen = PluginHost.window?.windowScene?.screen else { throw PluginFailure("NoWindow") }
                if method == "brightness" { return reply(.success(screen.brightness)) }
                screen.brightness = CGFloat(args["value"] as? Double ?? 0)
            case "deviceName":
                return reply(.success(Self.friendlyDeviceName()))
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
            case "tabBarGeometry":
                DispatchQueue.main.async { [weak self] in
                    self?.applyProMotionFrameRate()
                    let tabs = self?.findTabBarController(in: PluginHost.window?.rootViewController)
                    reply(.success(tabs.flatMap(nativeTabBarGeometry)))
                }
                return
            case "setTabBarTitles":
                applyProMotionFrameRate()
                let titles = (args["titles"] as? [String])
                    ?? (args["titles"] as? [Any])?.compactMap { $0 as? String }
                    ?? []
                tabBarTitlesSeq += 1
                let seq = tabBarTitlesSeq
                if !applyTabBarTitles(titles) {
                    DispatchQueue.main.async { [weak self] in
                        guard let self, self.tabBarTitlesSeq == seq else { return }
                        if !self.applyTabBarTitles(titles) {
                            DispatchQueue.main.asyncAfter(deadline: .now() + 0.05) { [weak self] in
                                guard let self, self.tabBarTitlesSeq == seq else { return }
                                if !self.applyTabBarTitles(titles) {
                                    DispatchQueue.main.asyncAfter(deadline: .now() + 0.15) { [weak self] in
                                        guard let self, self.tabBarTitlesSeq == seq else { return }
                                        _ = self.applyTabBarTitles(titles)
                                    }
                                }
                            }
                        }
                    }
                }
            case "setTabBarHidden":
                let hidden = args["hidden"] as? Bool ?? false
                tabBarHiddenSeq += 1
                let seq = tabBarHiddenSeq
                if !applyTabBarHidden(hidden) {
                    DispatchQueue.main.async { [weak self] in
                        guard let self, self.tabBarHiddenSeq == seq else { return }
                        if !self.applyTabBarHidden(hidden) {
                            DispatchQueue.main.asyncAfter(deadline: .now() + 0.05) { [weak self] in
                                guard let self, self.tabBarHiddenSeq == seq else { return }
                                if !self.applyTabBarHidden(hidden) {
                                    DispatchQueue.main.asyncAfter(deadline: .now() + 0.15) { [weak self] in
                                        guard let self, self.tabBarHiddenSeq == seq else { return }
                                        _ = self.applyTabBarHidden(hidden)
                                    }
                                }
                            }
                        }
                    }
                }
            case "setNativePlayerChrome":
                let active = args["active"] as? Bool ?? false
                playerChromeSeq += 1
                let seq = playerChromeSeq
                if active {
                    applyPlayerChrome()
                    DispatchQueue.main.async { [weak self] in
                        guard let self, self.playerChromeSeq == seq else { return }
                        self.applyPlayerChrome()
                    }
                    for delay in [0.05, 0.18, 0.42] {
                        DispatchQueue.main.asyncAfter(deadline: .now() + delay) { [weak self] in
                            guard let self, self.playerChromeSeq == seq else { return }
                            self.applyPlayerChrome()
                        }
                    }
                }
            default: throw PluginFailure("NoMethod", method)
            }
            reply(.success(nil))
        } catch let failure as PluginFailure { reply(.failure(failure)) }
        catch { reply(.failure(PluginFailure("Native", error.localizedDescription))) }
    }

    private func findTabBarController(in root: UIViewController?) -> UITabBarController? {
        guard let root else { return nil }
        if let tbc = root as? UITabBarController { return tbc }
        for child in root.children.reversed() {
            if let found = findTabBarController(in: child) { return found }
        }
        if let presented = root.presentedViewController {
            return findTabBarController(in: presented)
        }
        return nil
    }

    @discardableResult
    private func applyTabBarTitles(_ titles: [String]) -> Bool {
        guard let tbc = findTabBarController(in: PluginHost.window?.rootViewController),
              let controllers = tbc.viewControllers, !controllers.isEmpty else {
            return false
        }
        for (index, vc) in controllers.enumerated() where index < titles.count {
            vc.tabBarItem.title = titles[index]
        }
        return true
    }

    @discardableResult
    private func applyTabBarHidden(_ hidden: Bool) -> Bool {
        guard let tbc = findTabBarController(in: PluginHost.window?.rootViewController) else {
            return false
        }
        if #available(iOS 18.0, *) {
            tbc.setTabBarHidden(hidden, animated: false)
        }
        tbc.tabBar.isHidden = hidden
        tbc.tabBar.alpha = hidden ? 0 : 1
        tbc.tabBar.isUserInteractionEnabled = !hidden
        tbc.view.setNeedsLayout()
        tbc.view.layoutIfNeeded()
        return true
    }

    private func findActiveNavController() -> UINavigationController? {
        guard let root = PluginHost.window?.rootViewController else { return nil }
        if let tbc = findTabBarController(in: root) {
            if let nav = tbc.selectedViewController as? UINavigationController {
                return nav
            }
            if let nav = findPushedNavController(in: tbc.selectedViewController) {
                return nav
            }
        }
        return findPushedNavController(in: root)
    }

    private func findPushedNavController(in root: UIViewController?) -> UINavigationController? {
        guard let root else { return nil }
        if let nav = root as? UINavigationController, nav.viewControllers.count > 1 {
            return nav
        }
        if let tbc = root as? UITabBarController, let vcs = tbc.viewControllers {
            for vc in vcs {
                if let found = findPushedNavController(in: vc) { return found }
            }
        }
        for child in root.children.reversed() {
            if let found = findPushedNavController(in: child) { return found }
        }
        if let presented = root.presentedViewController {
            return findPushedNavController(in: presented)
        }
        return nil
    }

    private func applyPlayerChrome() {
        guard let nav = findActiveNavController(), nav.viewControllers.count > 1 else { return }
        nav.setNavigationBarHidden(true, animated: false)
        nav.topViewController?.navigationItem.backAction = UIAction { _ in }
        nav.interactivePopGestureRecognizer?.isEnabled = false
        #if compiler(>=6.2)
        if #available(iOS 26.0, *) {
            nav.interactiveContentPopGestureRecognizer?.isEnabled = false
        }
        #endif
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

// Passive window-level touch observer that never cancels, delays, or competes
// with UIKit or SurfaceWindow gestures; used solely to keep ProMotion at the
// display's peak refresh rate across drags and inertial flings.
private final class ProMotionTouchObserver: UIGestureRecognizer, UIGestureRecognizerDelegate {
    private let onInteraction: () -> Void

    init(onInteraction: @escaping () -> Void) {
        self.onInteraction = onInteraction
        super.init(target: nil, action: nil)
        cancelsTouchesInView = false
        delaysTouchesBegan = false
        delaysTouchesEnded = false
        requiresExclusiveTouchType = false
        delegate = self
    }

    override func touchesBegan(_ touches: Set<UITouch>, with event: UIEvent) {
        super.touchesBegan(touches, with: event)
        onInteraction()
    }

    override func touchesEnded(_ touches: Set<UITouch>, with event: UIEvent) {
        super.touchesEnded(touches, with: event)
        onInteraction()
        if event.allTouches?.allSatisfy({ $0.phase == .ended || $0.phase == .cancelled }) ?? true {
            state = .failed
        }
    }

    override func touchesCancelled(_ touches: Set<UITouch>, with event: UIEvent) {
        super.touchesCancelled(touches, with: event)
        onInteraction()
        if event.allTouches?.allSatisfy({ $0.phase == .ended || $0.phase == .cancelled }) ?? true {
            state = .failed
        }
    }

    override func canPrevent(_ preventedGestureRecognizer: UIGestureRecognizer) -> Bool { false }
    override func canBePrevented(by preventingGestureRecognizer: UIGestureRecognizer) -> Bool { false }
    func gestureRecognizer(_ gestureRecognizer: UIGestureRecognizer,
                           shouldRecognizeSimultaneouslyWith other: UIGestureRecognizer) -> Bool { true }
}

// All session state and Network callbacks run on the same serial queue.
// Bonjour carries only opaque hints. Never accept data on the advertised port.
private final class SyncLANWakeup: @unchecked Sendable {
    private struct Hint: Hashable {
        let sender, sequence: String
    }
    private static let type = "_beeplayer-sync._udp"
    private let queue = DispatchQueue(label: "io.beeplayer.sync.lan")
    private var listener: NWListener?
    private var browser: NWBrowser?
    private var vault = ""
    private var sender = ""
    private var name = ""
    private var counter: UInt64 = 0
    private var seen = Set<Hint>()
    private var recent = [Hint]()
    private var nextEmit = DispatchTime(uptimeNanoseconds: 0)

    func start(vault: String, sender: String) {
        queue.async { [self] in
            reset()
            guard let listener = try? NWListener(using: .udp) else { return }
            let browser = NWBrowser(for: .bonjourWithTXTRecord(type: Self.type, domain: nil), using: .udp)
            self.vault = vault
            self.sender = sender
            // An omitted service name can expose the user's device name.
            name = UUID().uuidString
            self.listener = listener
            self.browser = browser
            listener.newConnectionHandler = { $0.cancel() }
            listener.stateUpdateHandler = { [weak self, weak listener] state in
                guard let self, let listener, self.listener === listener else { return }
                if case .failed = state { self.reset() }
            }
            browser.stateUpdateHandler = { [weak self, weak browser] state in
                guard let self, let browser, self.browser === browser else { return }
                if case .failed = state { self.reset() }
            }
            browser.browseResultsChangedHandler = { [weak self, weak browser] results, _ in
                guard let self, let browser, self.browser === browser else { return }
                for result in results {
                    if case .bonjour(let txt) = result.metadata { self.receive(txt) }
                }
            }
            advertise()
            listener.start(queue: queue)
            browser.start(queue: queue)
        }
    }

    func nudge() { queue.async { self.advertise() } }
    func stop() { queue.async { self.reset() } }

    private func advertise() {
        guard let listener else { return }
        counter &+= 1
        let seq = "\(counter)-\(UUID().uuidString.prefix(8))"
        let txt = NWTXTRecord(["v": vault, "d": sender, "s": seq])
        listener.service = NWListener.Service(name: name, type: Self.type, txtRecord: txt)
    }

    private func receive(_ txt: NWTXTRecord) {
        guard txt["v"] == vault, let device = txt["d"], !device.isEmpty, device != sender,
              let seq = txt["s"], !seq.isEmpty else { return }
        let hint = Hint(sender: device, sequence: seq)
        guard seen.insert(hint).inserted else { return }
        recent.append(hint)
        if recent.count > 256 { seen.remove(recent.removeFirst()) }
        let now = DispatchTime.now()
        guard now >= nextEmit else { return }
        nextEmit = now + .milliseconds(500)
        PluginHost.emit("beeplayer", "lan_wakeup", [String: String]())
    }

    private func reset() {
        listener?.cancel()
        browser?.cancel()
        listener = nil
        browser = nil
        vault = ""
        sender = ""
        name = ""
        counter = 0
        seen.removeAll()
        recent.removeAll()
        nextEmit = DispatchTime(uptimeNanoseconds: 0)
    }
}

private enum SyncKeychain {
    static func perform(_ method: String, account: String, value: Data?) -> Result<Any?, PluginFailure> {
        // An unsigned build may only be able to access local items. Look for
        // those on a miss too, in case only the original add was denied.
        for synchronizable in [true, false] {
            var query: [String: Any] = [
                kSecClass as String: kSecClassGenericPassword,
                kSecAttrService as String: "io.beeplayer.app.syncv2",
                kSecAttrAccount as String: account
            ]
            if synchronizable { query[kSecAttrSynchronizable as String] = kCFBooleanTrue }
            var status: OSStatus
            switch method {
            case "syncKeyGet":
                query[kSecReturnData as String] = true
                var result: CFTypeRef?
                status = SecItemCopyMatching(query as CFDictionary, &result)
                if status == errSecSuccess {
                    guard let data = result as? Data else { return .failure(PluginFailure("InvalidKey")) }
                    return .success(data.base64EncodedString())
                }
                if status == errSecItemNotFound {
                    if synchronizable { continue }
                    return .failure(PluginFailure("NotFound"))
                }
            case "syncKeySet":
                guard let value else { return .failure(PluginFailure("InvalidKey")) }
                let attrs: [String: Any] = [
                    kSecValueData as String: value,
                    kSecAttrAccessible as String: kSecAttrAccessibleAfterFirstUnlock
                ]
                status = SecItemAdd(query.merging(attrs) { _, new in new } as CFDictionary, nil)
                if status == errSecDuplicateItem {
                    // Updating in place keeps the old key intact if the write fails.
                    status = SecItemUpdate(query as CFDictionary, attrs as CFDictionary)
                }
            case "syncKeyDelete":
                status = SecItemDelete(query as CFDictionary)
                if status == errSecSuccess || status == errSecItemNotFound {
                    if synchronizable { continue }
                    return .success(nil)
                }
            default:
                return .failure(PluginFailure("NoMethod"))
            }
            if status == errSecSuccess { return .success(nil) }
            if status != errSecMissingEntitlement {
                return .failure(PluginFailure("Keychain", "Keychain error \(status)"))
            }
        }
        return .failure(PluginFailure("Unsupported", "Keychain access requires a signed app"))
    }
}

// CKAsset bytes only cross the bridge on explicit checkpoint fetch/save.
// Queries and zone changes request the inline metadata only.
@available(iOS 15.0, *)
private actor SyncCloudKit {
    static let shared = SyncCloudKit()
    private let zone = CKRecordZone(zoneName: "BeePlayerSyncZone")
    private var ready = false

    static func failure(_ error: Error) -> PluginFailure {
        let code: String
        switch (error as? CKError)?.code {
        case .unknownItem: code = "CKNotFound"
        case .serverRecordChanged, .constraintViolation: code = "CKConflict"
        case .changeTokenExpired: code = "CKExpired"
        case .notAuthenticated, .permissionFailure, .missingEntitlement, .badContainer: code = "CKUnavailable"
        default: code = "CloudKit"
        }
        return PluginFailure(code, error.localizedDescription)
    }

    private func encode(_ record: CKRecord, asset: Bool = false) throws -> [String: String] {
        guard let data = record["data"] as? Data else { throw PluginFailure("CKInvalid") }
        var result = ["recordType": record.recordType, "recordName": record.recordID.recordName,
                      "dataB64": data.base64EncodedString()]
        if asset && record.recordType == "SyncCheckpoint" {
            guard let file = (record["asset"] as? CKAsset)?.fileURL else { throw PluginFailure("CKInvalid") }
            result["assetB64"] = try Data(contentsOf: file).base64EncodedString()
        }
        return result
    }

    private func generation(_ data: Data) throws -> Int64 {
        guard let json = try JSONSerialization.jsonObject(with: data) as? [String: Any],
              let value = json["generation"] as? NSNumber else { throw PluginFailure("CKInvalid") }
        return value.int64Value
    }

    private func save(_ db: CKDatabase, _ id: CKRecord.ID, _ args: [String: Any]) async throws {
        guard let kind = args["recordType"] as? String, let raw = args["dataB64"] as? String,
              let data = Data(base64Encoded: raw) else { throw PluginFailure("CKInvalid") }
        var record = CKRecord(recordType: kind, recordID: id)
        // New records have no change tag. Saving one for an existing vault
        // or batch must conflict. Only mutable records inherit the server tag.
        if kind == "SyncDevice" || kind == "SyncCheckpoint" {
            let existing = try await db.records(for: [id], desiredKeys: ["data"])
            guard let result = existing[id] else { throw PluginFailure("CKInvalid") }
            do {
                let old = try result.get()
                guard old.recordType == kind else { throw PluginFailure("CKConflict") }
                if kind == "SyncCheckpoint" {
                    guard let oldData = old["data"] as? Data,
                          try generation(data) > generation(oldData) else { throw PluginFailure("CKConflict") }
                }
                record = old
            } catch let e as CKError where e.code == .unknownItem { }
        }
        record["data"] = data as NSData
        let file = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        defer { try? FileManager.default.removeItem(at: file) }
        if kind == "SyncCheckpoint" {
            guard let raw = args["assetB64"] as? String,
                  let bytes = Data(base64Encoded: raw) else { throw PluginFailure("CKInvalid") }
            try bytes.write(to: file, options: [.atomic, .completeFileProtectionUnlessOpen])
            record["asset"] = CKAsset(fileURL: file)
        }
        _ = try await db.save(record)
    }

    private func changes(_ db: CKDatabase, _ args: [String: Any]) async throws -> [String: Any] {
        var token: CKServerChangeToken?
        if let raw = args["token"] as? String, !raw.isEmpty {
            guard let bytes = Data(base64Encoded: raw),
                  let decoded = try? NSKeyedUnarchiver.unarchivedObject(
                    ofClass: CKServerChangeToken.self, from: bytes) else { throw PluginFailure("CKExpired") }
            token = decoded
        }
        let page = try await db.recordZoneChanges(inZoneWith: zone.zoneID, since: token,
            desiredKeys: ["data"], resultsLimit: max(1, args["limit"] as? Int ?? 100))
        let next = try NSKeyedArchiver.archivedData(withRootObject: page.changeToken, requiringSecureCoding: true)
        let records = try page.modificationResultsByID.values.map { try encode($0.get().record) }
        return ["records": records, "token": next.base64EncodedString(), "more": page.moreComing]
    }

    func perform(_ method: String, _ args: [String: Any]) async throws -> Any? {
        // An explicit container avoids default()'s exception when a debug
        // build has no default iCloud entitlement.
        let identifier = Bundle.main.object(forInfoDictionaryKey: "BeePlayerCloudKitContainer") as? String
            ?? "iCloud.io.beeplayer.app"
        let container = CKContainer(identifier: identifier)
        let db = container.privateCloudDatabase
        let id = CKRecord.ID(recordName: args["recordName"] as? String ?? "unused", zoneID: zone.zoneID)
        switch method {
        case "ckAvailable":
            guard try await container.accountStatus() == .available else {
                throw PluginFailure("CKUnavailable", "Sign in to iCloud to enable sync.")
            }
            if !ready {
                _ = try await db.save(zone)
                ready = true
            }
        case "ckFetchRecord":
            return try encode(await db.record(for: id), asset: true)
        case "ckListRecords":
            guard let kinds = args["recordTypes"] as? [String], !kinds.isEmpty else { throw PluginFailure("CKInvalid") }
            // Enumerate via recordZoneChanges instead of CKQuery so fresh
            // CloudKit containers work without manual recordName query indexes.
            // Read IDs and types only. Historical SyncBatch payloads can dwarf
            // the device and checkpoint metadata by several orders of magnitude.
            var ids = Set<CKRecord.ID>()
            var token: CKServerChangeToken? = nil
            while true {
                let page = try await db.recordZoneChanges(inZoneWith: zone.zoneID, since: token,
                    desiredKeys: [], resultsLimit: 200)
                for (_, result) in page.modificationResultsByID {
                    let record = try result.get().record
                    if kinds.contains(record.recordType) { ids.insert(record.recordID) }
                }
                for deletion in page.deletions { ids.remove(deletion.recordID) }
                if !page.moreComing { break }
                token = page.changeToken
            }
            var rows: [[String: String]] = []
            let selected = Array(ids)
            for start in stride(from: 0, to: selected.count, by: 200) {
                let batch = Array(selected[start..<min(start + 200, selected.count)])
                let results = try await db.records(for: batch, desiredKeys: ["data"])
                for id in batch {
                    guard let result = results[id] else { throw PluginFailure("CKInvalid") }
                    do { rows.append(try encode(result.get())) }
                    catch let error as CKError where error.code == .unknownItem {
                        // Removed between listing and fetching the metadata.
                        continue
                    }
                }
            }
            return rows
        case "ckSaveRecord":
            try await save(db, id, args)
        case "ckDeleteRecord":
            try await db.deleteRecord(withID: id)
        case "ckFetchChanges":
            return try await changes(db, args)
        case "ckSubscribe":
            let sub = CKDatabaseSubscription(subscriptionID: "BeePlayerSyncV2")
            let info = CKSubscription.NotificationInfo()
            info.shouldSendContentAvailable = true
            sub.notificationInfo = info
            _ = try await db.save(sub)
            await MainActor.run { UIApplication.shared.registerForRemoteNotifications() }
        case "ckResetZone":
            try await db.deleteRecordZone(withID: zone.zoneID)
            ready = false
            _ = try await db.save(zone)
            ready = true
        default: throw PluginFailure("NoMethod", method)
        }
        return nil
    }
}
