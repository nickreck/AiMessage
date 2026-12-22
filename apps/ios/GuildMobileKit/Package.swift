// swift-tools-version: 6.2
import PackageDescription

// The phone app's screens and view models. The Xcode project in ../GuildMobile.xcodeproj only hosts
// RootView; everything testable lives here, on top of AgentKit from the Mac app's package.
let package = Package(
    name: "GuildMobileKit",
    platforms: [.iOS(.v26)],
    products: [
        .library(name: "GuildMobileKit", targets: ["GuildMobileKit"]),
    ],
    dependencies: [
        .package(path: "../../mac"),
    ],
    targets: [
        .target(name: "GuildMobileKit", dependencies: [.product(name: "AgentKit", package: "mac")]),
        .testTarget(name: "GuildMobileKitTests", dependencies: ["GuildMobileKit"]),
    ]
)
