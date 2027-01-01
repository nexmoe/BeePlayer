import UIKit

@MainActor
func nativeTabBarGeometry(_ controller: UITabBarController) -> [String: CGFloat]? {
    let bar = controller.tabBar
    guard let content = controller.selectedViewController?.viewIfLoaded,
          bar.window != nil, !bar.isHidden, bar.alpha > 0 else { return nil }

    controller.view.layoutIfNeeded()
    let viewport = content.bounds
    let barFrame = bar.convert(bar.bounds, to: content)
    guard !barFrame.isEmpty else { return nil }

    let vertical = barFrame.height > barFrame.width
    var frame = barFrame
    if #available(iOS 26.0, *) {
        // UIKit's tabBar can span the edge, while its floating control is laid
        // out inside that band. Find the largest dock-sized view in the band,
        // excluding the selected page and the tab bar's outer container.
        var dock = CGRect.zero
        func visit(_ view: UIView) {
            guard view !== content, !view.isHidden, view.alpha > 0 else { return }
            let candidate = view.convert(view.bounds, to: content)
            if view !== bar, candidate != barFrame, viewport.contains(candidate), candidate.intersects(barFrame) {
                let fitsDock = vertical
                    ? (36...100).contains(candidate.width) && candidate.height >= candidate.width * 2
                        && candidate.height < viewport.height
                    : (32...90).contains(candidate.height) && candidate.width >= candidate.height * 2
                        && candidate.maxY >= barFrame.midY
                if fitsDock, candidate.width * candidate.height > dock.width * dock.height {
                    dock = candidate
                }
            }
            view.subviews.forEach(visit)
        }
        visit(controller.view)
        if !dock.isEmpty {
            frame = dock
        } else if vertical {
            return nil
        }
    }

    return ["x": frame.minX - viewport.minX, "y": frame.minY - viewport.minY,
            "width": frame.width, "height": frame.height,
            "viewportWidth": viewport.width, "viewportHeight": viewport.height]
}
