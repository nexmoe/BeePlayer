import BeePlayerCore
import QuartzCore
import SwiftUI
import UIKit

/// Callbacks for Siri Remote hardware gestures bound directly to the Metal playback surface.
public struct RemotePlaybackGestureCallbacks {
    public var onSelectLongPressChanged: (Bool) -> Void
    public var onArrowHoldChanged: (SeekDirection, Bool) -> Void
    public var onJogPanDelta: (Double) -> Void
    public var onJogEnded: () -> Void
    public var onPlayPausePressed: () -> Void

    public init(
        onSelectLongPressChanged: @escaping (Bool) -> Void,
        onArrowHoldChanged: @escaping (SeekDirection, Bool) -> Void,
        onJogPanDelta: @escaping (Double) -> Void,
        onJogEnded: @escaping () -> Void,
        onPlayPausePressed: @escaping () -> Void
    ) {
        self.onSelectLongPressChanged = onSelectLongPressChanged
        self.onArrowHoldChanged = onArrowHoldChanged
        self.onJogPanDelta = onJogPanDelta
        self.onJogEnded = onJogEnded
        self.onPlayPausePressed = onPlayPausePressed
    }
}

/// `UIViewRepresentable` wrapping a `CAMetalLayer`-backed view wired to `libmpv`
/// (`vo=gpu-next`, `gpu-api=vulkan`, `gpu-context=moltenvk`, `hwdec=videotoolbox`, EDR enabled)
/// with synchronous background `vo=null` teardown and Siri Remote gesture bindings.
public struct MPVMetalVideoView: UIViewRepresentable {
    @ObservedObject public var controller: MPVPlayerController
    public let streamURL: URL
    public let headers: [String: String]
    public let startPositionSec: Double
    public let settings: CinemaSettings
    public let dynamicRange: DynamicRangeFormat
    public let gestures: RemotePlaybackGestureCallbacks

    public init(
        controller: MPVPlayerController,
        streamURL: URL,
        headers: [String: String],
        startPositionSec: Double,
        settings: CinemaSettings,
        dynamicRange: DynamicRangeFormat,
        gestures: RemotePlaybackGestureCallbacks
    ) {
        self.controller = controller
        self.streamURL = streamURL
        self.headers = headers
        self.startPositionSec = startPositionSec
        self.settings = settings
        self.dynamicRange = dynamicRange
        self.gestures = gestures
    }

    public func makeCoordinator() -> Coordinator {
        Coordinator(controller: controller, gestures: gestures)
    }

    public func makeUIView(context: Context) -> MPVMetalContainerView {
        let view = MPVMetalContainerView()
        view.backgroundColor = .black
        context.coordinator.bindLifecycleNotifications()
        context.coordinator.installRemoteGestures(on: view)

        controller.attach(
            metalLayer: view.metalLayer,
            url: streamURL,
            headers: headers,
            startPosition: startPositionSec,
            settings: settings,
            dynamicRange: dynamicRange
        )
        return view
    }

    public func updateUIView(_ uiView: MPVMetalContainerView, context: Context) {
        context.coordinator.gestures = gestures
        uiView.metalLayer.contentsScale = uiView.window?.screen.scale ?? UIScreen.main.scale
        uiView.syncSublayerFrames()
    }

    public static func dismantleUIView(_ uiView: MPVMetalContainerView, coordinator: Coordinator) {
        coordinator.unbindLifecycleNotifications()
        Task { @MainActor in
            coordinator.controller.shutdown()
        }
    }

    // MARK: - Coordinator (Background `vo=null` Guard + Siri Remote Recognizers)

    public final class Coordinator: NSObject {
        let controller: MPVPlayerController
        var gestures: RemotePlaybackGestureCallbacks
        private var observers: [NSObjectProtocol] = []
        private var lastPanTranslationX: CGFloat = 0

        init(controller: MPVPlayerController, gestures: RemotePlaybackGestureCallbacks) {
            self.controller = controller
            self.gestures = gestures
        }

        func bindLifecycleNotifications() {
            let center = NotificationCenter.default
            observers.append(
                center.addObserver(forName: UIApplication.willResignActiveNotification, object: nil, queue: .main) { [weak self] _ in
                    Task { @MainActor in
                        self?.controller.teardownVideoOutputForBackground()
                    }
                }
            )
            observers.append(
                center.addObserver(forName: UIApplication.didEnterBackgroundNotification, object: nil, queue: .main) { [weak self] _ in
                    Task { @MainActor in
                        self?.controller.teardownVideoOutputForBackground()
                    }
                }
            )
            observers.append(
                center.addObserver(forName: UIApplication.willEnterForegroundNotification, object: nil, queue: .main) { [weak self] _ in
                    Task { @MainActor in
                        self?.controller.reattachVideoOutput()
                    }
                }
            )
        }

        func unbindLifecycleNotifications() {
            let center = NotificationCenter.default
            observers.forEach { center.removeObserver($0) }
            observers.removeAll()
        }

        func installRemoteGestures(on view: UIView) {
            // Long-press Select -> temporary 2x playback speed
            let selectLong = UILongPressGestureRecognizer(target: self, action: #selector(handleSelectLongPress(_:)))
            selectLong.allowedPressTypes = [NSNumber(value: UIPress.PressType.select.rawValue)]
            selectLong.minimumPressDuration = 0.35
            view.addGestureRecognizer(selectLong)

            // Long-press Left / Right -> progressive hold seek (2x -> 5x -> 15x -> 30x)
            let leftLong = UILongPressGestureRecognizer(target: self, action: #selector(handleLeftLongPress(_:)))
            leftLong.allowedPressTypes = [NSNumber(value: UIPress.PressType.leftArrow.rawValue)]
            leftLong.minimumPressDuration = 0.30
            view.addGestureRecognizer(leftLong)

            let rightLong = UILongPressGestureRecognizer(target: self, action: #selector(handleRightLongPress(_:)))
            rightLong.allowedPressTypes = [NSNumber(value: UIPress.PressType.rightArrow.rawValue)]
            rightLong.minimumPressDuration = 0.30
            view.addGestureRecognizer(rightLong)

            // Siri Remote touchpad pan / Jog Wheel fine scrubbing while paused
            let pan = UIPanGestureRecognizer(target: self, action: #selector(handleTouchpadPan(_:)))
            view.addGestureRecognizer(pan)

            // Dedicated Play/Pause hardware button
            let playPause = UITapGestureRecognizer(target: self, action: #selector(handlePlayPause(_:)))
            playPause.allowedPressTypes = [NSNumber(value: UIPress.PressType.playPause.rawValue)]
            view.addGestureRecognizer(playPause)
        }

        @objc private func handleSelectLongPress(_ recognizer: UILongPressGestureRecognizer) {
            switch recognizer.state {
            case .began:
                gestures.onSelectLongPressChanged(true)
            case .ended, .cancelled, .failed:
                gestures.onSelectLongPressChanged(false)
            default:
                break
            }
        }

        @objc private func handleLeftLongPress(_ recognizer: UILongPressGestureRecognizer) {
            switch recognizer.state {
            case .began:
                gestures.onArrowHoldChanged(.backward, true)
            case .ended, .cancelled, .failed:
                gestures.onArrowHoldChanged(.backward, false)
            default:
                break
            }
        }

        @objc private func handleRightLongPress(_ recognizer: UILongPressGestureRecognizer) {
            switch recognizer.state {
            case .began:
                gestures.onArrowHoldChanged(.forward, true)
            case .ended, .cancelled, .failed:
                gestures.onArrowHoldChanged(.forward, false)
            default:
                break
            }
        }

        @objc private func handleTouchpadPan(_ recognizer: UIPanGestureRecognizer) {
            let translation = recognizer.translation(in: recognizer.view)
            switch recognizer.state {
            case .began:
                lastPanTranslationX = translation.x
            case .changed:
                let dx = translation.x - lastPanTranslationX
                lastPanTranslationX = translation.x
                // Maps fine Siri Remote touchpad / Jog Wheel motion to seconds
                let deltaSeconds = Double(dx) * 0.12
                if abs(deltaSeconds) > 0.01 {
                    gestures.onJogPanDelta(deltaSeconds)
                }
            case .ended, .cancelled, .failed:
                lastPanTranslationX = 0
                gestures.onJogEnded()
            default:
                break
            }
        }

        @objc private func handlePlayPause(_ recognizer: UITapGestureRecognizer) {
            if recognizer.state == .ended {
                gestures.onPlayPausePressed()
            }
        }
    }
}

public final class MPVMetalContainerView: UIView {
    public override class var layerClass: AnyClass {
        CAMetalLayer.self
    }

    public var metalLayer: CAMetalLayer {
        // swiftlint:disable:next force_cast
        layer as! CAMetalLayer
    }

    public override func layoutSubviews() {
        super.layoutSubviews()
        syncSublayerFrames()
    }

    public func syncSublayerFrames() {
        metalLayer.drawableSize = CGSize(
            width: bounds.width * contentScaleFactor,
            height: bounds.height * contentScaleFactor
        )
        metalLayer.sublayers?.forEach { $0.frame = bounds }
    }
}
