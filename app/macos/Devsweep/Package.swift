// swift-tools-version: 6.2
import PackageDescription

let package = Package(
    name: "Devsweep",
    platforms: [.macOS("26.0")],
    dependencies: [
        .package(path: "../DevsweepKit"),
    ],
    targets: [
        .executableTarget(
            name: "Devsweep",
            dependencies: [.product(name: "DevsweepKit", package: "DevsweepKit")]
        ),
    ]
)
