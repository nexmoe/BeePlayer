// swift-tools-version: 5.9
import PackageDescription

let package = Package(
    name: "BeePlayerTV",
    defaultLocalization: "en",
    platforms: [
        .tvOS(.v17),
        .macOS(.v14),
    ],
    products: [
        .library(
            name: "BeePlayerCore",
            targets: ["BeePlayerCore"]
        ),
    ],
    targets: [
        .target(
            name: "BeePlayerCore",
            path: "Sources/BeePlayerCore"
        ),
        .testTarget(
            name: "BeePlayerCoreTests",
            dependencies: ["BeePlayerCore"],
            path: "Tests/BeePlayerCoreTests"
        ),
    ]
)
