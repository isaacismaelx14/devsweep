// swift-tools-version: 6.2
import PackageDescription

let package = Package(
    name: "Devsweep",
    platforms: [.macOS("26.0")],
    dependencies: [
        .package(path: "../DevsweepKit"),
        // The only third-party dependency, and only in the app target: DevsweepKit
        // has none. It updates the app from the appcast on GitHub releases.
        .package(url: "https://github.com/sparkle-project/Sparkle.git", from: "2.10.1"),
    ],
    targets: [
        .executableTarget(
            name: "Devsweep",
            dependencies: [
                .product(name: "DevsweepKit", package: "DevsweepKit"),
                .product(name: "Sparkle", package: "Sparkle"),
            ],
            linkerSettings: [
                // build.sh copies Sparkle.framework to Contents/Frameworks.
                .unsafeFlags(["-Xlinker", "-rpath", "-Xlinker", "@executable_path/../Frameworks"]),
            ]
        ),
    ]
)
