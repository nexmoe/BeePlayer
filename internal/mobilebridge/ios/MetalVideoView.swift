import Metal
import QuartzCore
import UIKit

// Linked from the app's Go c-archive. Unlike PluginHost.emit this returns
// only after Go has disabled the track and retired the Metal output.
@_silgen_name("beePlayerMetalEvent")
private func metalEvent(_ token: Int64, _ kind: Int32, _ handle: UInt, _ width: Int32, _ height: Int32)

final class MetalVideoView: UIView {
    override class var layerClass: AnyClass { CAMetalLayer.self }
    private var metal: CAMetalLayer { layer as! CAMetalLayer }
    private let token: Int64
    private var mounted = false
    private var disposed = false
    private var attached = false
    private var inactive = false

    init(token: Int64, hdr: Bool) {
        self.token = token
        super.init(frame: .zero)
        isUserInteractionEnabled = false
        inactive = UIApplication.shared.applicationState != .active
        setHDR(hdr)
        metalEvent(token, 0, UInt(bitPattern: Unmanaged.passUnretained(self).toOpaque()), 0, 0)
        for name in [UIApplication.willResignActiveNotification, UIApplication.didEnterBackgroundNotification,
                     UIApplication.willEnterForegroundNotification, UIApplication.didBecomeActiveNotification] {
            NotificationCenter.default.addObserver(self, selector: #selector(lifecycle(_:)), name: name, object: nil)
        }
    }

    required init?(coder: NSCoder) { fatalError() }

    private func send(_ kind: Int32) {
        let size = metal.drawableSize
        metalEvent(token, kind, UInt(bitPattern: Unmanaged.passUnretained(metal).toOpaque()),
                   Int32(size.width), Int32(size.height))
    }

    @objc private func lifecycle(_ notification: Notification) {
        switch notification.name {
        case UIApplication.willResignActiveNotification:
            inactive = true
            send(4)
        case UIApplication.didEnterBackgroundNotification:
            inactive = true
            send(5)
        case UIApplication.willEnterForegroundNotification:
            send(6)
        case UIApplication.didBecomeActiveNotification:
            inactive = false
            send(7)
            updateSurface()
        default: break
        }
    }

    func setHDR(_ enabled: Bool) {
        let format: MTLPixelFormat = enabled ? .rgba16Float : .bgra8Unorm
        if metal.pixelFormat == format && metal.wantsExtendedDynamicRangeContent == enabled { return }
        detach()
        metal.wantsExtendedDynamicRangeContent = enabled
        metal.pixelFormat = format
        metal.colorspace = CGColorSpace(name: enabled ? CGColorSpace.extendedLinearSRGB : CGColorSpace.sRGB)
        updateSurface()
    }

    // The existing manual-hole path supplies DIP bounds. Move out of the
    // hidden PluginViewWindow clip into the same MyGo underlay. ui.NativeView
    // and ui.WebView instead own placement themselves.
    func place(_ rect: CGRect) {
        if !mounted {
            guard let host = superview as? PluginViewWindow, let underlay = host.superview?.superview else { return }
            autoresizingMask = []
            underlay.addSubview(self)
            mounted = true
        }
        frame = rect
        updateSurface()
    }

    override func layoutSubviews() {
        super.layoutSubviews()
        updateSurface()
    }

    override func didMoveToWindow() {
        super.didMoveToWindow()
        if window == nil { detach() } else { updateSurface() }
    }

    private func updateSurface() {
        // The factory creates the plugin window under a hidden clip, before
        // NewPluginView returns to Go. Do not bind its temporary full frame.
        guard !disposed, !inactive, mounted || superview?.superview?.isHidden == false,
              let screen = window?.windowScene?.screen,
              bounds.width > 0, bounds.height > 0 else { return }
        metal.contentsScale = screen.scale
        let size = CGSize(width: (bounds.width * screen.scale).rounded(),
                          height: (bounds.height * screen.scale).rounded())
        let changed = metal.drawableSize != size
        if changed { metal.drawableSize = size }
        if !attached {
            attached = true
            send(1)
        } else if changed { send(2) }
    }

    private func detach() {
        if attached {
            attached = false
            send(3)
        }
    }

    func dispose() {
        disposed = true
        NotificationCenter.default.removeObserver(self)
        detach()
        removeFromSuperview()
    }
}
