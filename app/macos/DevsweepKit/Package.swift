// swift-tools-version: 6.2
import PackageDescription

let package = Package(
    name: "DevsweepKit",
    platforms: [.macOS("26.0")],
    products: [
        .library(name: "DevsweepKit", targets: ["DevsweepKit"]),
    ],
    targets: [
        .target(name: "DevsweepKit"),
        .testTarget(name: "DevsweepKitTests", dependencies: ["DevsweepKit"]),
    ]
)
